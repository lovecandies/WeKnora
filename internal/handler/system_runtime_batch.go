package handler

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/hibiken/asynq"
)

const (
	maxBatchCancelRuntimeTasks = 200
	maxRuntimeTaskIDLength     = 256
	maxRuntimeTaskScopeLength  = 128
)

// BatchCancelRuntimeTasksRequest identifies a bounded selection of pending
// tasks. The optional scope filters are rechecked against each fresh task
// projection, so a stale selection cannot cancel work outside the requested
// knowledge base or document.
type BatchCancelRuntimeTasksRequest struct {
	TaskIDs         []string `json:"task_ids"`
	KnowledgeBaseID string   `json:"knowledge_base_id"`
	KnowledgeID     string   `json:"knowledge_id"`
}

// RuntimeTaskCancellationResult reports one task without exposing raw errors.
type RuntimeTaskCancellationResult struct {
	TaskID string `json:"task_id"`
	Status string `json:"status"` // cancelled, skipped, or failed
	Reason string `json:"reason,omitempty"`
}

// BatchCancelRuntimeTasksResponse preserves partial success and per-item
// outcomes.
type BatchCancelRuntimeTasksResponse struct {
	Success   bool                            `json:"success"`
	Cancelled int                             `json:"cancelled"`
	Skipped   int                             `json:"skipped"`
	Failed    int                             `json:"failed"`
	Results   []RuntimeTaskCancellationResult `json:"results"`
}

// BatchCancelRuntimeTasks cancels selected pending document work using the
// business cancellation path, which also updates document state and removes
// sibling tasks. Only pending tasks that currently advertise the cancel action
// are handled; state and scope are re-read for every task before acting.
// @Summary      Cancel selected pending document tasks
// @Tags         System Admin
// @Accept       json
// @Produce      json
// @Param        queue   path string                                    true "Queue name"
// @Param        request body handler.BatchCancelRuntimeTasksRequest    true "Task selection"
// @Success      200 {object} handler.BatchCancelRuntimeTasksResponse
// @Failure      400 {object} map[string]string
// @Failure      503 {object} map[string]string
// @Router       /system/admin/runtime/queues/{queue}/tasks/batch-cancel [post]
func (h *SystemHandler) BatchCancelRuntimeTasks(c *gin.Context) {
	queue := c.Param("queue")
	if !isKnownRuntimeQueue(queue) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid queue"})
		return
	}
	var req BatchCancelRuntimeTasksRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request parameters"})
		return
	}
	ids, ok := normalizeBatchRuntimeTaskIDs(req.TaskIDs)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Provide between 1 and 200 distinct, non-empty task IDs",
		})
		return
	}
	req.KnowledgeBaseID = strings.TrimSpace(req.KnowledgeBaseID)
	req.KnowledgeID = strings.TrimSpace(req.KnowledgeID)
	if len(req.KnowledgeBaseID) > maxRuntimeTaskScopeLength ||
		len(req.KnowledgeID) > maxRuntimeTaskScopeLength {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Knowledge scope filter is too long"})
		return
	}

	inspector, supported := h.taskInspector.(interfaces.RuntimeTaskInspector)
	if !supported || h.knowledgeSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Business cancellation is unavailable"})
		return
	}

	response := BatchCancelRuntimeTasksResponse{
		Results: make([]RuntimeTaskCancellationResult, 0, len(ids)),
	}
	for _, id := range ids {
		result := h.cancelPendingRuntimeTask(c.Request.Context(), inspector, queue, id, req)
		switch result.Status {
		case "cancelled":
			response.Cancelled++
		case "skipped":
			response.Skipped++
		default:
			response.Failed++
		}
		response.Results = append(response.Results, result)
	}
	response.Success = response.Failed == 0
	c.JSON(http.StatusOK, response)
}

func normalizeBatchRuntimeTaskIDs(raw []string) ([]string, bool) {
	ids := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, value := range raw {
		id := strings.TrimSpace(value)
		if id == "" || len(id) > maxRuntimeTaskIDLength {
			return nil, false
		}
		if _, duplicate := seen[id]; duplicate {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
		if len(ids) > maxBatchCancelRuntimeTasks {
			return nil, false
		}
	}
	return ids, len(ids) > 0
}

func (h *SystemHandler) cancelPendingRuntimeTask(
	ctx context.Context,
	inspector interfaces.RuntimeTaskInspector,
	queue, taskID string,
	req BatchCancelRuntimeTasksRequest,
) RuntimeTaskCancellationResult {
	result := RuntimeTaskCancellationResult{TaskID: taskID, Status: "failed"}
	if ctx.Err() != nil {
		result.Reason = "request_cancelled"
		return result
	}

	task, available, err := inspector.GetRuntimeTask(ctx, queue, taskID)
	if !available {
		result.Reason = "queue_unavailable"
		return result
	}
	if errors.Is(err, asynq.ErrTaskNotFound) || errors.Is(err, asynq.ErrQueueNotFound) ||
		(err == nil && task == nil) {
		result.Status, result.Reason = "skipped", "task_unavailable"
		return result
	}
	if err != nil {
		result.Reason = "inspection_failed"
		return result
	}
	if task.State != types.RuntimeTaskPending {
		result.Status, result.Reason = "skipped", "not_pending"
		return result
	}
	if (req.KnowledgeBaseID != "" && task.KnowledgeBaseID != req.KnowledgeBaseID) ||
		(req.KnowledgeID != "" && task.KnowledgeID != req.KnowledgeID) {
		result.Status, result.Reason = "skipped", "outside_scope"
		return result
	}
	if !task.Allows(types.RuntimeTaskActionCancel) ||
		task.TenantID == 0 || task.KnowledgeID == "" {
		result.Status, result.Reason = "skipped", "not_cancellable"
		return result
	}

	orphanPurged, err := h.cancelRuntimeTask(ctx, inspector, queue, taskID, task)
	if err != nil {
		logger.Errorf(ctx, "batch cancel runtime queue task queue=%s task=%s: %v", queue, taskID, err)
		result.Reason = "cancellation_failed"
		return result
	}

	details := map[string]string{
		"batch":             "true",
		"task_type":         task.Type,
		"from_state":        string(task.State),
		"knowledge_base_id": task.KnowledgeBaseID,
		"knowledge_id":      task.KnowledgeID,
		"tenant_id":         strconv.FormatUint(task.TenantID, 10),
	}
	if orphanPurged {
		details["orphan_purge"] = "true"
	}
	h.emitQueueTaskAudit(
		ctx, types.AuditActionSystemQueueTaskCancelled, queue, taskID, details)
	result.Status = "cancelled"
	return result
}

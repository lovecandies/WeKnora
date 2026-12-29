package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/hibiken/asynq"
)

type batchCancelKnowledgeCall struct {
	knowledgeID string
	attempt     int
	tenantID    uint64
}

type batchCancelKnowledgeRecorder struct {
	calls []batchCancelKnowledgeCall
	errs  map[string]error
}

func (r *batchCancelKnowledgeRecorder) CancelKnowledgeParseAttempt(
	ctx context.Context, knowledgeID string, attempt int,
) (*types.Knowledge, error) {
	tenantID, _ := ctx.Value(types.TenantIDContextKey).(uint64)
	r.calls = append(r.calls, batchCancelKnowledgeCall{
		knowledgeID: knowledgeID, attempt: attempt, tenantID: tenantID,
	})
	if err := r.errs[knowledgeID]; err != nil {
		return nil, err
	}
	return &types.Knowledge{ID: knowledgeID, TenantID: tenantID}, nil
}

type batchCancelInspector struct {
	*runtimeTaskTestInspector
	getErrs map[string]error
}

func (i *batchCancelInspector) GetRuntimeTask(
	ctx context.Context, queue, taskID string,
) (*types.RuntimeTaskInfo, bool, error) {
	if err := i.getErrs[taskID]; err != nil {
		return nil, true, err
	}
	return i.runtimeTaskTestInspector.GetRuntimeTask(ctx, queue, taskID)
}

func batchCancelContext(
	t *testing.T, queue, body string,
) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Params = gin.Params{{Key: "queue", Value: queue}}
	ctx.Request = httptest.NewRequest(http.MethodPost, "/batch-cancel", bytes.NewBufferString(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	return ctx, recorder
}

func decodeBatchCancelResponse(t *testing.T, recorder *httptest.ResponseRecorder) BatchCancelRuntimeTasksResponse {
	t.Helper()
	var response BatchCancelRuntimeTasksResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v, body=%s", err, recorder.Body.String())
	}
	return response
}

func TestBatchCancelRuntimeTasksCancelsOnlyMatchingPendingTasks(t *testing.T) {
	gin.SetMode(gin.TestMode)
	inspector := &runtimeTaskTestInspector{tasks: []types.RuntimeTaskInfo{
		{
			ID: "task-cancel", Queue: types.QueueDefault, Type: types.TypeDocumentProcess,
			State: types.RuntimeTaskPending, TenantID: 42, KnowledgeBaseID: "kb-1",
			KnowledgeID: "knowledge-1", ParseAttempt: 4,
			AllowedActions: []types.RuntimeTaskAction{types.RuntimeTaskActionCancel},
		},
		{
			ID: "task-active", Queue: types.QueueDefault, Type: types.TypeDocumentProcess,
			State: types.RuntimeTaskActive, TenantID: 42, KnowledgeBaseID: "kb-1",
			KnowledgeID: "knowledge-2", ParseAttempt: 4,
			AllowedActions: []types.RuntimeTaskAction{types.RuntimeTaskActionCancel},
		},
		{
			ID: "task-outside-scope", Queue: types.QueueDefault, Type: types.TypeDocumentProcess,
			State: types.RuntimeTaskPending, TenantID: 42, KnowledgeBaseID: "kb-2",
			KnowledgeID: "knowledge-3", ParseAttempt: 4,
			AllowedActions: []types.RuntimeTaskAction{types.RuntimeTaskActionCancel},
		},
		{
			ID: "task-no-actions", Queue: types.QueueDefault, Type: types.TypeDocumentProcess,
			State: types.RuntimeTaskPending, TenantID: 42, KnowledgeBaseID: "kb-1",
			KnowledgeID: "knowledge-4", ParseAttempt: 4,
		},
	}}
	recorder := &batchCancelKnowledgeRecorder{}
	handler := &SystemHandler{taskInspector: inspector, knowledgeSvc: recorder}
	ctx, responseRecorder := batchCancelContext(t, types.QueueDefault, `{
		"task_ids": ["task-cancel", "task-active", "task-outside-scope", "task-no-actions", "task-cancel"],
		"knowledge_base_id": " kb-1 "
	}`)

	handler.BatchCancelRuntimeTasks(ctx)
	if responseRecorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", responseRecorder.Code, responseRecorder.Body.String())
	}
	response := decodeBatchCancelResponse(t, responseRecorder)
	if !response.Success || response.Cancelled != 1 || response.Skipped != 3 || response.Failed != 0 {
		t.Fatalf("unexpected summary: %+v", response)
	}
	if len(response.Results) != 4 {
		t.Fatalf("results = %d, want 4 deduplicated tasks", len(response.Results))
	}
	if response.Results[0].TaskID != "task-cancel" || response.Results[0].Status != "cancelled" {
		t.Fatalf("first result = %+v", response.Results[0])
	}
	wantReasons := map[string]string{
		"task-active":        "not_pending",
		"task-outside-scope": "outside_scope",
		"task-no-actions":    "not_cancellable",
	}
	for _, result := range response.Results[1:] {
		if result.Status != "skipped" || result.Reason != wantReasons[result.TaskID] {
			t.Fatalf("unexpected skipped result: %+v", result)
		}
	}
	if len(recorder.calls) != 1 {
		t.Fatalf("cancellation calls = %d, want 1", len(recorder.calls))
	}
	if got := recorder.calls[0]; got.knowledgeID != "knowledge-1" ||
		got.attempt != 4 || got.tenantID != 42 {
		t.Fatalf("cancellation context = %+v", got)
	}
}

func TestBatchCancelRuntimeTasksHandlesOrphansAndPartialFailures(t *testing.T) {
	gin.SetMode(gin.TestMode)
	inspector := &runtimeTaskTestInspector{tasks: []types.RuntimeTaskInfo{
		{
			ID: "task-orphan", Queue: types.QueueMultimodal, Type: types.TypeImageMultimodal,
			State: types.RuntimeTaskPending, TenantID: 42, KnowledgeBaseID: "kb-1",
			KnowledgeID: "knowledge-gone", ParseAttempt: 2,
			AllowedActions: []types.RuntimeTaskAction{types.RuntimeTaskActionCancel},
		},
		{
			ID: "task-error", Queue: types.QueueMultimodal, Type: types.TypeImageMultimodal,
			State: types.RuntimeTaskPending, TenantID: 42, KnowledgeBaseID: "kb-1",
			KnowledgeID: "knowledge-error", ParseAttempt: 2,
			AllowedActions: []types.RuntimeTaskAction{types.RuntimeTaskActionCancel},
		},
	}}
	recorder := &batchCancelKnowledgeRecorder{errs: map[string]error{
		"knowledge-gone":  repository.ErrKnowledgeNotFound,
		"knowledge-error": errors.New("database unavailable"),
	}}
	handler := &SystemHandler{taskInspector: inspector, knowledgeSvc: recorder}
	ctx, responseRecorder := batchCancelContext(t, types.QueueMultimodal,
		`{"task_ids":["task-orphan","task-error"]}`)

	handler.BatchCancelRuntimeTasks(ctx)
	if responseRecorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", responseRecorder.Code, responseRecorder.Body.String())
	}
	response := decodeBatchCancelResponse(t, responseRecorder)
	if response.Success || response.Cancelled != 1 || response.Skipped != 0 || response.Failed != 1 {
		t.Fatalf("unexpected summary: %+v", response)
	}
	if inspector.forceDeleted != "task-orphan" {
		t.Fatalf("forceDeleted = %q, want task-orphan", inspector.forceDeleted)
	}
	if response.Results[0].Status != "cancelled" || response.Results[1].Status != "failed" ||
		response.Results[1].Reason != "cancellation_failed" {
		t.Fatalf("unexpected results: %+v", response.Results)
	}
}

func TestBatchCancelRuntimeTasksClassifiesInspectionOutcomes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	inspector := &batchCancelInspector{
		runtimeTaskTestInspector: &runtimeTaskTestInspector{tasks: []types.RuntimeTaskInfo{
			{
				ID: "task-pending", Queue: types.QueueDefault, Type: types.TypeDocumentProcess,
				State: types.RuntimeTaskPending, TenantID: 42, KnowledgeID: "knowledge-1",
				AllowedActions: []types.RuntimeTaskAction{types.RuntimeTaskActionCancel},
			},
		}},
		getErrs: map[string]error{
			"task-vanished": asynq.ErrTaskNotFound,
			"task-broken":   errors.New("redis unavailable"),
		},
	}
	recorder := &batchCancelKnowledgeRecorder{}
	handler := &SystemHandler{taskInspector: inspector, knowledgeSvc: recorder}
	ctx, responseRecorder := batchCancelContext(t, types.QueueDefault,
		`{"task_ids":["task-pending","task-vanished","task-broken"]}`)

	handler.BatchCancelRuntimeTasks(ctx)
	if responseRecorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", responseRecorder.Code, responseRecorder.Body.String())
	}
	response := decodeBatchCancelResponse(t, responseRecorder)
	if response.Cancelled != 1 || response.Skipped != 1 || response.Failed != 1 {
		t.Fatalf("unexpected summary: %+v", response)
	}
	if response.Results[1].Reason != "task_unavailable" || response.Results[2].Reason != "inspection_failed" {
		t.Fatalf("unexpected reasons: %+v", response.Results)
	}
}

func TestBatchCancelRuntimeTasksValidatesInputAndAvailability(t *testing.T) {
	gin.SetMode(gin.TestMode)
	inspector := &runtimeTaskTestInspector{}
	handler := &SystemHandler{taskInspector: inspector, knowledgeSvc: &batchCancelKnowledgeRecorder{}}

	cases := []struct {
		name       string
		queue      string
		body       string
		wantStatus int
	}{
		{"unknown queue", "unknown", `{"task_ids":["task-1"]}`, http.StatusBadRequest},
		{"empty list", types.QueueDefault, `{"task_ids":[]}`, http.StatusBadRequest},
		{"blank id", types.QueueDefault, `{"task_ids":[" "] }`, http.StatusBadRequest},
		{"long scope", types.QueueDefault, `{"task_ids":["task-1"],"knowledge_id":"` +
			strings.Repeat("x", maxRuntimeTaskScopeLength+1) + `"}`, http.StatusBadRequest},
		{"malformed json", types.QueueDefault, `{`, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, recorder := batchCancelContext(t, tc.queue, tc.body)
			handler.BatchCancelRuntimeTasks(ctx)
			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d, body=%s",
					recorder.Code, tc.wantStatus, recorder.Body.String())
			}
		})
	}

	manyIDs := make([]string, maxBatchCancelRuntimeTasks+1)
	for i := range manyIDs {
		manyIDs[i] = "task-" + strings.Repeat("x", i+1)
	}
	body, _ := json.Marshal(map[string]any{"task_ids": manyIDs})
	ctx, recorder := batchCancelContext(t, types.QueueDefault, string(body))
	handler.BatchCancelRuntimeTasks(ctx)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("too many ids status = %d, body=%s", recorder.Code, recorder.Body.String())
	}

	unavailable := &SystemHandler{taskInspector: inspector}
	ctx, recorder = batchCancelContext(t, types.QueueDefault, `{"task_ids":["task-1"]}`)
	unavailable.BatchCancelRuntimeTasks(ctx)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("unavailable status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
}

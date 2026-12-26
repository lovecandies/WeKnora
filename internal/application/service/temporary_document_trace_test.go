package service

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	files "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

type traceTaskEnqueuer struct {
	tasks []*asynq.Task
}

func (q *traceTaskEnqueuer) Enqueue(task *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	q.tasks = append(q.tasks, task)
	return &asynq.TaskInfo{}, nil
}

func TestTemporaryDocumentCreatePropagatesModelActivityInTaskPayload(t *testing.T) {
	repo := &attachmentLifecycleRepo{docs: map[string]*types.TemporaryDocument{}}
	queue := &traceTaskEnqueuer{}
	svc := &temporaryDocumentService{
		repo:         repo,
		fileService:  files.NewLocalFileService(t.TempDir(), ""),
		taskEnqueuer: queue,
	}
	activity := types.ModelActivity{
		Source: "chat", ChannelID: "channel-1", AgentID: "agent-1", KBID: "kb-1", TaskID: "task-1",
	}
	ctx := types.WithModelActivity(context.Background(), activity)
	body := []byte("attachment text")

	doc, err := svc.Create(
		ctx, 7, "session-1", "trace.txt", "text/plain", int64(len(body)),
		bytes.NewReader(body), types.TemporaryDocumentCreateOptions{},
	)
	require.NoError(t, err)
	require.Len(t, queue.tasks, 1)
	task := queue.tasks[0]
	require.Equal(t, types.TypeTemporaryDocumentProcess, task.Type())

	var payload types.TemporaryDocumentTaskPayload
	require.NoError(t, json.Unmarshal(task.Payload(), &payload))
	require.Equal(t, uint64(7), payload.TenantID)
	require.Equal(t, doc.ID, payload.DocumentID)
	require.NotNil(t, payload.ModelActivity)
	require.Equal(t, activity, *payload.ModelActivity)
}

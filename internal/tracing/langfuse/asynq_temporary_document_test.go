package langfuse

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"go.opentelemetry.io/otel/trace"
)

func TestTemporaryDocumentTaskPayloadCarriesTraceparent(t *testing.T) {
	m, _ := newTestManager(t)

	upstreamCtx, upstreamSpan := m.Tracer().Start(context.Background(), "chat-request")
	defer upstreamSpan.End()
	remoteTraceID := upstreamSpan.SpanContext().TraceID()

	payload := &types.TemporaryDocumentTaskPayload{
		TenantID: 7, DocumentID: "doc-1",
	}
	InjectTracing(upstreamCtx, payload)
	if payload.LangfuseTraceparent == "" {
		t.Fatal("InjectTracing did not stamp a traceparent on TemporaryDocumentTaskPayload")
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	var workerTraceID trace.TraceID
	mw := AsynqMiddleware()(asynq.HandlerFunc(func(ctx context.Context, task *asynq.Task) error {
		if task.Type() != types.TypeTemporaryDocumentProcess {
			t.Fatalf("task type = %q", task.Type())
		}
		workerTraceID = trace.SpanContextFromContext(ctx).TraceID()
		return nil
	}))
	if err := mw.ProcessTask(context.Background(), asynq.NewTask(types.TypeTemporaryDocumentProcess, raw)); err != nil {
		t.Fatalf("worker failed: %v", err)
	}
	if workerTraceID != remoteTraceID {
		t.Fatalf("worker trace id = %s, want upstream %s", workerTraceID, remoteTraceID)
	}
}

package feishu

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/im"
	"github.com/gin-gonic/gin"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

func TestParseCallbackAcceptsGroupMessageWithoutMentionWhenGateDisabled(t *testing.T) {
	gin.SetMode(gin.TestMode)

	adapter, err := NewAdapter(RegionFeishu, "app", "secret", "", "", "")
	if err != nil {
		t.Fatalf("NewAdapter: %v", err)
	}
	adapter.SetRequireMention(false)

	body := `{"header":{"event_type":"im.message.receive_v1"},"event":{"message":{` +
		`"message_id":"om_1","message_type":"text","chat_type":"group","chat_id":"oc_group",` +
		`"content":"{\"text\":\"hello group\"}","mentions":[]}}}`
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewBufferString(body))
	ctx.Request.Header.Set("Content-Type", "application/json")

	got, err := adapter.ParseCallback(ctx)
	if err != nil {
		t.Fatalf("ParseCallback: %v", err)
	}
	if got == nil {
		t.Fatal("ParseCallback() = nil, want a group message when require_mention is disabled")
	}
	if got.ChatType != im.ChatTypeGroup || got.Content != "hello group" {
		t.Fatalf("ParseCallback() = %+v", got)
	}
}

func TestConvertEventAcceptsGroupMessageWithoutMentionWhenGateDisabled(t *testing.T) {
	event := &larkim.P2MessageReceiveV1{
		Event: &larkim.P2MessageReceiveV1Data{
			Message: &larkim.EventMessage{
				MessageType: stringPtr("text"),
				ChatType:    stringPtr("group"),
				ChatId:      stringPtr("oc_group"),
				MessageId:   stringPtr("om_message"),
				Content:     stringPtr(`{"text":"hello group"}`),
			},
			Sender: &larkim.EventSender{
				SenderId: &larkim.UserId{OpenId: stringPtr("ou_sender")},
			},
		},
	}
	got := convertEventWithRequireMention(RegionFeishu, "ou_bot", event, false)
	if got == nil {
		t.Fatal("convertEventWithRequireMention() = nil, want a group message when require_mention is disabled")
	}
	if got.ChatType != im.ChatTypeGroup || got.Content != "hello group" {
		t.Fatalf("convertEventWithRequireMention() = %+v", got)
	}
}

func TestFactoryAppliesRequireMentionToAdapter(t *testing.T) {
	disabled := false
	channel := &im.IMChannel{
		Platform:       "feishu",
		Mode:           "webhook",
		RequireMention: &disabled,
		Credentials:    im.Credentials(`{"app_id":"app","app_secret":"secret"}`),
	}
	adapter, stop, err := NewFactory(RegionFeishu)(
		context.Background(), channel, func(context.Context, *im.IncomingMessage) error {
			return nil
		},
	)
	if err != nil {
		t.Fatalf("NewFactory: %v", err)
	}
	if stop != nil {
		t.Fatal("webhook factory returned a stop function")
	}
	feishuAdapter, ok := adapter.(*Adapter)
	if !ok {
		t.Fatalf("adapter type = %T, want *Adapter", adapter)
	}
	if feishuAdapter.requireMention {
		t.Fatal("factory did not apply require_mention=false")
	}
}

func TestLongConnClientSetRequireMention(t *testing.T) {
	client := NewLongConnClient(RegionFeishu, "app", "secret", "", nil, nil)
	if !client.requireMention {
		t.Fatal("NewLongConnClient() default requireMention = false, want true")
	}
	client.SetRequireMention(false)
	if client.requireMention {
		t.Fatal("SetRequireMention(false) did not disable the gate")
	}
}

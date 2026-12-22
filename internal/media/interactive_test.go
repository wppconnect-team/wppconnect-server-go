package media

import (
	"testing"

	"github.com/polymorfa/hypermeow/proto/waE2E"
	"github.com/polymorfa/hypermeow/types/events"
	"google.golang.org/protobuf/proto"
)

func TestNativeQuickReplyKeepsButtonsWebhookShape(t *testing.T) {
	for _, tc := range []struct {
		name, params string
		wantID       string
	}{
		{"quick_reply", `{"id":"option-1","other":"ignored"}`, "option-1"},
		{"quick_reply", `{"id":42}`, ""},
		{"quick_reply", `{"id":" "}`, ""},
		{"another_flow", `{"id":"option-1"}`, ""},
	} {
		resp := &waE2E.InteractiveResponseMessage{
			Body: &waE2E.InteractiveResponseMessage_Body{Text: proto.String("Selected")},
			InteractiveResponseMessage: &waE2E.InteractiveResponseMessage_NativeFlowResponseMessage_{
				NativeFlowResponseMessage: &waE2E.InteractiveResponseMessage_NativeFlowResponseMessage{
					Name: proto.String(tc.name), ParamsJSON: proto.String(tc.params),
				},
			},
		}
		out := Event(&events.Message{Message: &waE2E.Message{InteractiveResponseMessage: resp}})
		if tc.wantID == "" {
			if _, exists := out["selectedId"]; exists || out["type"] == "buttons_response" {
				t.Fatalf("unexpected selection for %s %s: %v", tc.name, tc.params, out)
			}
		} else if out["type"] != "buttons_response" || out["selectedId"] != tc.wantID || out["body"] != "Selected" {
			t.Fatalf("unexpected webhook selection: %v", out)
		}
	}
}

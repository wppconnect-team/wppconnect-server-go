package messages

import (
	"encoding/json"
	"github.com/polymorfa/hypermeow/proto/waE2E"
	"github.com/wppconnect-team/wppconnect-server-go/internal/history"
	"google.golang.org/protobuf/proto"
	"strings"
	"testing"
	"time"
)

func TestInteractiveButtonsUseNativeQuickReplies(t *testing.T) {
	msg, err := Interactive("send-buttons", "Title", "Choose", "Footer", "", []Choice{
		{ID: "reply-1", Text: "Yes"},
		{ID: "reply-2", Text: "No"},
	})
	if err != nil {
		t.Fatal(err)
	}
	interactive := msg.GetInteractiveMessage()
	buttons := interactive.GetNativeFlowMessage().GetButtons()
	if msg.GetButtonsMessage() != nil || len(buttons) != 2 || interactive.GetBody().GetText() != "Choose" ||
		interactive.GetHeader().GetTitle() != "Title" || interactive.GetFooter().GetText() != "Footer" {
		t.Fatalf("unexpected interactive message: %v", msg)
	}
	for i, expected := range []map[string]string{
		{"id": "reply-1", "display_text": "Yes"},
		{"id": "reply-2", "display_text": "No"},
	} {
		var params map[string]string
		if err := json.Unmarshal([]byte(buttons[i].GetButtonParamsJSON()), &params); err != nil ||
			buttons[i].GetName() != "quick_reply" || params["id"] != expected["id"] || params["display_text"] != expected["display_text"] {
			t.Fatalf("button %d = %v (%v)", i, buttons[i], err)
		}
	}
}

func TestActionsEnforceOwnershipWindowAndSafeQuotes(t *testing.T) {
	now := time.Now()
	r := history.Record{ID: "id", Chat: "123@g.us", Sender: "456@s.whatsapp.net", Timestamp: now.Unix(), Content: map[string]any{"body": "safe text"}, Message: &waE2E.Message{Conversation: proto.String("safe text"), MessageContextInfo: &waE2E.MessageContextInfo{MessageSecret: []byte("private")}}}
	msg, err := Text("reply", []string{"456@s.whatsapp.net"}, &r)
	if err != nil {
		t.Fatal(err)
	}
	quote := msg.GetExtendedTextMessage().GetContextInfo().GetQuotedMessage()
	if quote.GetMessageContextInfo() != nil || quote.GetConversation() != "safe text" {
		t.Fatal("private quote leaked")
	}
	for _, kind := range []string{"edit-message", "delete-message"} {
		if _, err = Action(kind, r, "edit", now); err == nil {
			t.Fatal("foreign ownership accepted")
		}
	}
	r.FromMe = true
	r.Timestamp = now.Add(-21 * time.Minute).Unix()
	if _, err = Action("edit-message", r, "edit", now); err == nil {
		t.Fatal("expired edit accepted")
	}
	r.Deleted = true
	if _, err = Text("reply", nil, &r); err == nil {
		t.Fatal("deleted quote accepted")
	}
	for _, kind := range []string{"send-buttons", "send-list"} {
		if _, err = Interactive(kind, "", "body", "", "Choose", []Choice{{ID: "x", Text: "Yes"}, {ID: "x", Text: "No"}}); err == nil {
			t.Fatal("duplicate choice accepted")
		}
	}
	if _, err = Text(strings.Repeat("a", 65537), nil, nil); err == nil {
		t.Fatal("oversized text accepted")
	}
}

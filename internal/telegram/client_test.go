package telegram

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientMethods(t *testing.T) {
	var calledPaths []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calledPaths = append(calledPaths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/botTEST_TOKEN/getUpdates":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"result": []map[string]any{
					{
						"update_id": 10,
						"message": map[string]any{
							"message_id": 1,
							"chat":       map[string]any{"id": 99},
							"from":       map[string]any{"id": 99},
							"text":       "/remote",
						},
					},
				},
			})
		case "/botTEST_TOKEN/sendMessage", "/botTEST_TOKEN/answerCallbackQuery":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": true})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := NewClient("TEST_TOKEN").WithBaseURL(srv.URL)
	ctx := context.Background()

	updates, err := client.GetUpdates(ctx, 0, 1)
	if err != nil {
		t.Fatalf("GetUpdates: %v", err)
	}
	if len(updates) != 1 || updates[0].UpdateID != 10 || updates[0].Message.Text != "/remote" {
		t.Fatalf("unexpected updates: %+v", updates)
	}

	if err := client.SendMessage(ctx, 99, "hello", nil); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if err := client.AnswerCallbackQuery(ctx, "cb1", "ok", false); err != nil {
		t.Fatalf("AnswerCallbackQuery: %v", err)
	}

	if len(calledPaths) != 3 {
		t.Errorf("expected 3 API calls, got %d", len(calledPaths))
	}
}

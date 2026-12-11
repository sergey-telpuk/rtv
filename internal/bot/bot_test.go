package bot

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/sergey-telpuk/rtv/internal/telegram"
	"github.com/sergey-telpuk/rtv/internal/tv"
)

type sentMessage struct {
	chatID int64
	text   string
	markup *telegram.InlineKeyboardMarkup
}

type answeredCallback struct {
	id        string
	text      string
	showAlert bool
}

type fakeTelegramAPI struct {
	messages  []sentMessage
	callbacks []answeredCallback
}

func (f *fakeTelegramAPI) GetUpdates(ctx context.Context, offset int64, timeoutSec int) ([]telegram.Update, error) {
	return nil, context.Canceled
}

func (f *fakeTelegramAPI) SendMessage(ctx context.Context, chatID int64, text string, markup *telegram.InlineKeyboardMarkup) error {
	f.messages = append(f.messages, sentMessage{chatID: chatID, text: text, markup: markup})
	return nil
}

func (f *fakeTelegramAPI) AnswerCallbackQuery(ctx context.Context, callbackQueryID, text string, showAlert bool) error {
	f.callbacks = append(f.callbacks, answeredCallback{id: callbackQueryID, text: text, showAlert: showAlert})
	return nil
}

type failingController struct {
	err error
}

func (f *failingController) SendKey(ctx context.Context, key tv.Key) error { return f.err }
func (f *failingController) Name() string                                  { return "failing" }
func (f *failingController) Close() error                                  { return nil }

func silentLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestBotCommandsAndAuthorization(t *testing.T) {
	api := &fakeTelegramAPI{}
	mockTV := tv.NewMockController()
	allowed := map[int64]struct{}{1001: {}}
	b := New(api, mockTV, allowed, silentLogger())
	ctx := context.Background()

	// Unauthorized user is rejected.
	b.HandleUpdate(ctx, telegram.Update{
		Message: &telegram.Message{
			From: &telegram.User{ID: 9999},
			Chat: telegram.Chat{ID: 9999},
			Text: "/start",
		},
	})
	if len(api.messages) != 1 || !strings.Contains(api.messages[0].text, "Доступ запрещён") || api.messages[0].markup != nil {
		t.Fatalf("expected unauthorized rejection without keyboard, got %+v", api.messages)
	}

	// Authorized /start returns greeting with inline remote keyboard.
	b.HandleUpdate(ctx, telegram.Update{
		Message: &telegram.Message{
			From: &telegram.User{ID: 1001},
			Chat: telegram.Chat{ID: 1001},
			Text: "/start",
		},
	})
	if len(api.messages) != 2 || api.messages[1].markup == nil || len(api.messages[1].markup.InlineKeyboard) != 5 {
		t.Fatalf("expected /start with 5-row inline keyboard, got %+v", api.messages[1])
	}

	// Authorized /remote returns keyboard.
	b.HandleUpdate(ctx, telegram.Update{
		Message: &telegram.Message{
			From: &telegram.User{ID: 1001},
			Chat: telegram.Chat{ID: 1001},
			Text: "/remote@my_tv_bot",
		},
	})
	if len(api.messages) != 3 || api.messages[2].markup == nil {
		t.Fatalf("expected /remote with keyboard")
	}

	// Authorized /help returns help text.
	b.HandleUpdate(ctx, telegram.Update{
		Message: &telegram.Message{
			From: &telegram.User{ID: 1001},
			Chat: telegram.Chat{ID: 1001},
			Text: "/help",
		},
	})
	if len(api.messages) != 4 || !strings.Contains(api.messages[3].text, "/remote") {
		t.Fatalf("expected /help response, got %+v", api.messages[3])
	}
}

func TestBotCallbackDispatchesToTV(t *testing.T) {
	api := &fakeTelegramAPI{}
	mockTV := tv.NewMockController()
	allowed := map[int64]struct{}{1001: {}}
	b := New(api, mockTV, allowed, silentLogger())
	ctx := context.Background()

	// Unauthorized callback is rejected.
	b.HandleUpdate(ctx, telegram.Update{
		CallbackQuery: &telegram.CallbackQuery{
			ID:   "cb-unauth",
			From: telegram.User{ID: 9999},
			Data: "key:KEY_VOLUP",
		},
	})
	if len(api.callbacks) != 1 || !api.callbacks[0].showAlert {
		t.Fatalf("expected alert for unauthorized callback, got %+v", api.callbacks)
	}
	if len(mockTV.State().History) != 0 {
		t.Fatalf("expected no keys sent for unauthorized user")
	}

	// Authorized callback sends key to TV.
	b.HandleUpdate(ctx, telegram.Update{
		CallbackQuery: &telegram.CallbackQuery{
			ID:   "cb-vol",
			From: telegram.User{ID: 1001},
			Data: "key:KEY_VOLUP",
		},
	})
	if len(api.callbacks) != 2 || api.callbacks[1].showAlert || api.callbacks[1].text != "Громкость +" {
		t.Fatalf("unexpected callback answer: %+v", api.callbacks[1])
	}
	if mockTV.State().Volume != 21 {
		t.Fatalf("expected mock TV volume 21, got %d", mockTV.State().Volume)
	}
}

func TestBotCallbackReportsTVError(t *testing.T) {
	api := &fakeTelegramAPI{}
	ctrl := &failingController{err: errors.New("connection refused")}
	b := New(api, ctrl, map[int64]struct{}{1001: {}}, silentLogger())

	b.HandleUpdate(context.Background(), telegram.Update{
		CallbackQuery: &telegram.CallbackQuery{
			ID:   "cb-err",
			From: telegram.User{ID: 1001},
			Data: "key:KEY_POWER",
		},
	})
	if len(api.callbacks) != 1 || !api.callbacks[0].showAlert || !strings.Contains(api.callbacks[0].text, "connection refused") {
		t.Fatalf("expected error alert, got %+v", api.callbacks)
	}
}

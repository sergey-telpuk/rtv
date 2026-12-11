package bot

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/sergey-telpuk/rtv/internal/telegram"
	"github.com/sergey-telpuk/rtv/internal/tv"
)

const (
	callbackKeyPrefix = "key:"
	pollTimeoutSec    = 30
	tvActionTimeout   = 15 * time.Second
	errorRetryDelay   = 3 * time.Second
)

// Bot handles Telegram updates and dispatches remote commands to a TV controller.
type Bot struct {
	api          telegram.API
	tv           tv.Controller
	allowedUsers map[int64]struct{}
	logger       *slog.Logger
}

// New creates a new Bot instance.
func New(api telegram.API, controller tv.Controller, allowedUsers map[int64]struct{}, logger *slog.Logger) *Bot {
	if logger == nil {
		logger = slog.Default()
	}
	allowedCopy := make(map[int64]struct{}, len(allowedUsers))
	for id := range allowedUsers {
		allowedCopy[id] = struct{}{}
	}
	return &Bot{
		api:          api,
		tv:           controller,
		allowedUsers: allowedCopy,
		logger:       logger,
	}
}

// Run starts long polling for Telegram updates until ctx is cancelled.
func (b *Bot) Run(ctx context.Context) error {
	b.logger.Info("starting telegram bot", "driver", b.tv.Name(), "allowed_users", len(b.allowedUsers))

	var offset int64
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		updates, err := b.api.GetUpdates(ctx, offset, pollTimeoutSec)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			b.logger.Error("failed to fetch updates", "error", err)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(errorRetryDelay):
			}
			continue
		}

		for _, upd := range updates {
			if upd.UpdateID >= offset {
				offset = upd.UpdateID + 1
			}
			b.HandleUpdate(ctx, upd)
		}
	}
}

// HandleUpdate processes a single Telegram update (message or callback query).
func (b *Bot) HandleUpdate(ctx context.Context, upd telegram.Update) {
	if upd.Message != nil {
		b.handleMessage(ctx, upd.Message)
		return
	}
	if upd.CallbackQuery != nil {
		b.handleCallback(ctx, upd.CallbackQuery)
	}
}

func (b *Bot) isAllowed(userID int64) bool {
	_, ok := b.allowedUsers[userID]
	return ok
}

func (b *Bot) handleMessage(ctx context.Context, msg *telegram.Message) {
	if msg.From == nil {
		return
	}
	if !b.isAllowed(msg.From.ID) {
		b.logger.Warn("unauthorized message rejected", "user_id", msg.From.ID, "username", msg.From.Username)
		text := fmt.Sprintf("Доступ запрещён.\nВаш Telegram ID: %d", msg.From.ID)
		if err := b.api.SendMessage(ctx, msg.Chat.ID, text, nil); err != nil {
			b.logger.Error("failed to send unauthorized reply", "error", err)
		}
		return
	}

	cmd := parseCommand(msg.Text)
	switch cmd {
	case "/start":
		text := fmt.Sprintf("Привет! Это пульт управления Samsung Smart TV (%s).\nВыберите действие на клавиатуре ниже:", b.tv.Name())
		if err := b.api.SendMessage(ctx, msg.Chat.ID, text, RemoteKeyboard()); err != nil {
			b.logger.Error("failed to send /start response", "error", err)
		}
	case "/remote":
		if err := b.api.SendMessage(ctx, msg.Chat.ID, "Пульт управления Samsung TV:", RemoteKeyboard()); err != nil {
			b.logger.Error("failed to send /remote response", "error", err)
		}
	case "/help":
		if err := b.api.SendMessage(ctx, msg.Chat.ID, helpText(), nil); err != nil {
			b.logger.Error("failed to send /help response", "error", err)
		}
	default:
		text := "Неизвестная команда. Используйте /remote, чтобы открыть пульт, или /help для справки."
		if err := b.api.SendMessage(ctx, msg.Chat.ID, text, nil); err != nil {
			b.logger.Error("failed to send fallback response", "error", err)
		}
	}
}

func (b *Bot) handleCallback(ctx context.Context, cb *telegram.CallbackQuery) {
	if !b.isAllowed(cb.From.ID) {
		b.logger.Warn("unauthorized callback rejected", "user_id", cb.From.ID, "username", cb.From.Username)
		if err := b.api.AnswerCallbackQuery(ctx, cb.ID, "Доступ запрещён", true); err != nil {
			b.logger.Error("failed to answer unauthorized callback", "error", err)
		}
		return
	}

	if !strings.HasPrefix(cb.Data, callbackKeyPrefix) {
		_ = b.api.AnswerCallbackQuery(ctx, cb.ID, "Неизвестное действие", false)
		return
	}

	key := tv.Key(strings.TrimPrefix(cb.Data, callbackKeyPrefix))
	if !tv.ValidKey(key) {
		_ = b.api.AnswerCallbackQuery(ctx, cb.ID, "Неподдерживаемая кнопка", false)
		return
	}

	actionCtx, cancel := context.WithTimeout(ctx, tvActionTimeout)
	defer cancel()

	if err := b.tv.SendKey(actionCtx, key); err != nil {
		b.logger.Error("failed to send key to tv", "key", key, "user_id", cb.From.ID, "error", err)
		errMsg := fmt.Sprintf("Ошибка: %v", err)
		if len(errMsg) > 180 {
			errMsg = errMsg[:177] + "..."
		}
		if ansErr := b.api.AnswerCallbackQuery(ctx, cb.ID, errMsg, true); ansErr != nil {
			b.logger.Error("failed to answer error callback", "error", ansErr)
		}
		return
	}

	b.logger.Info("sent key to tv", "key", key, "user_id", cb.From.ID)
	if err := b.api.AnswerCallbackQuery(ctx, cb.ID, tv.KeyLabel(key), false); err != nil {
		b.logger.Error("failed to answer callback", "error", err)
	}
}

func parseCommand(text string) string {
	fields := strings.Fields(strings.TrimSpace(text))
	if len(fields) == 0 {
		return ""
	}
	cmd := fields[0]
	if idx := strings.Index(cmd, "@"); idx != -1 {
		cmd = cmd[:idx]
	}
	return strings.ToLower(cmd)
}

func helpText() string {
	return strings.Join([]string{
		"Управление Samsung Smart TV через Telegram:",
		"",
		"Команды:",
		"/start — приветствие и открытие пульта",
		"/remote — открыть интерактивный пульт",
		"/help — показать эту справку",
		"",
		"Доступные кнопки на пульте:",
		"• Питание, Источник, Без звука",
		"• Громкость +/-, Канал +/-",
		"• Стрелки, OK, Назад, Домой, Меню",
		"",
		"При первом подключении подтвердите запрос «Разрешить» на экране телевизора — токен сохранится автоматически.",
	}, "\n")
}

// RemoteKeyboard builds the inline keyboard layout for the TV remote control.
func RemoteKeyboard() *telegram.InlineKeyboardMarkup {
	btn := func(text string, key tv.Key) telegram.InlineKeyboardButton {
		return telegram.InlineKeyboardButton{
			Text:         text,
			CallbackData: callbackKeyPrefix + string(key),
		}
	}

	return &telegram.InlineKeyboardMarkup{
		InlineKeyboard: [][]telegram.InlineKeyboardButton{
			{
				btn("⏻ Питание", tv.KeyPower),
				btn("📺 Источник", tv.KeySource),
				btn("🔇 Без звука", tv.KeyMute),
			},
			{
				btn("🔊 Громк +", tv.KeyVolUp),
				btn("⬆️", tv.KeyUp),
				btn("CH +", tv.KeyChUp),
			},
			{
				btn("⬅️", tv.KeyLeft),
				btn("OK", tv.KeyEnter),
				btn("➡️", tv.KeyRight),
			},
			{
				btn("🔉 Громк -", tv.KeyVolDown),
				btn("⬇️", tv.KeyDown),
				btn("CH -", tv.KeyChDown),
			},
			{
				btn("↩️ Назад", tv.KeyReturn),
				btn("🏠 Домой", tv.KeyHome),
				btn("☰ Меню", tv.KeyMenu),
			},
		},
	}
}

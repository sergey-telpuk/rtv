package bot

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/sergey-telpuk/rtv/internal/telegram"
	"github.com/sergey-telpuk/rtv/internal/tv"
	"github.com/sergey-telpuk/rtv/internal/youtube"
)

const (
	callbackKeyPrefix   = "key:"
	callbackAppPrefix   = "app:"
	callbackVideoPrefix = "yt:"
	ytResultLimit       = 6
	ytTitleCacheSize    = 200
	maxButtonTitleRunes = 48
	pollTimeoutSec      = 30
	tvActionTimeout     = 15 * time.Second
	errorRetryDelay     = 3 * time.Second
)

// Bot handles Telegram updates and dispatches remote commands to a TV controller.
type Bot struct {
	api          telegram.API
	tv           tv.Controller
	allowedUsers map[int64]struct{}
	logger       *slog.Logger
	webAppURL    string
	webLink      func(userID int64) (string, error)
	youtube      youtube.Searcher

	titlesMu sync.Mutex
	titles   map[string]string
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

// WithYouTube enables the /yt search command.
func (b *Bot) WithYouTube(s youtube.Searcher) *Bot {
	b.youtube = s
	return b
}

// WithWebLink enables /web, which replies with a personal link to the built-in web remote.
func (b *Bot) WithWebLink(link func(userID int64) (string, error)) *Bot {
	b.webLink = link
	return b
}

// WithWebAppURL enables the "Open Remote App" Mini App button on /start and /remote.
// The URL must be a public https:// address of the built-in web UI.
func (b *Bot) WithWebAppURL(url string) *Bot {
	b.webAppURL = strings.TrimSpace(url)
	return b
}

func (b *Bot) keyboard() *telegram.InlineKeyboardMarkup {
	kb := RemoteKeyboard()
	if b.webAppURL == "" {
		return kb
	}
	row := []telegram.InlineKeyboardButton{{
		Text:   "📱 Open Remote App",
		WebApp: &telegram.WebAppInfo{URL: b.webAppURL},
	}}
	kb.InlineKeyboard = append([][]telegram.InlineKeyboardButton{row}, kb.InlineKeyboard...)
	return kb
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
		text := fmt.Sprintf("Access denied.\nYour Telegram ID: %d", msg.From.ID)
		if err := b.api.SendMessage(ctx, msg.Chat.ID, text, nil); err != nil {
			b.logger.Error("failed to send unauthorized reply", "error", err)
		}
		return
	}

	cmd := parseCommand(msg.Text)
	switch cmd {
	case "/start":
		text := fmt.Sprintf("Hello! This is a Samsung Smart TV remote control (%s).\nChoose an action below:", b.tv.Name())
		if b.webLink != nil {
			text += "\n\nFull remote with a number pad and YouTube search: /web (phone on the home Wi-Fi)."
		}
		if err := b.api.SendMessage(ctx, msg.Chat.ID, text, b.keyboard()); err != nil {
			b.logger.Error("failed to send /start response", "error", err)
		}
	case "/remote":
		if err := b.api.SendMessage(ctx, msg.Chat.ID, "Samsung TV Remote:", b.keyboard()); err != nil {
			b.logger.Error("failed to send /remote response", "error", err)
		}
	case "/yt":
		b.handleYouTubeSearch(ctx, msg.Chat.ID, commandArgs(msg.Text))
	case "/web":
		b.handleWebLink(ctx, msg.Chat.ID, msg.From.ID)
	case "/help":
		if err := b.api.SendMessage(ctx, msg.Chat.ID, helpText(), nil); err != nil {
			b.logger.Error("failed to send /help response", "error", err)
		}
	default:
		text := "Unknown command. Use /remote to open the remote control, or /help for usage info."
		if err := b.api.SendMessage(ctx, msg.Chat.ID, text, nil); err != nil {
			b.logger.Error("failed to send fallback response", "error", err)
		}
	}
}

func (b *Bot) handleCallback(ctx context.Context, cb *telegram.CallbackQuery) {
	if !b.isAllowed(cb.From.ID) {
		b.logger.Warn("unauthorized callback rejected", "user_id", cb.From.ID, "username", cb.From.Username)
		if err := b.api.AnswerCallbackQuery(ctx, cb.ID, "Access denied", true); err != nil {
			b.logger.Error("failed to answer unauthorized callback", "error", err)
		}
		return
	}

	switch {
	case strings.HasPrefix(cb.Data, callbackAppPrefix):
		b.handleAppCallback(ctx, cb, strings.TrimPrefix(cb.Data, callbackAppPrefix), "")
		return
	case strings.HasPrefix(cb.Data, callbackVideoPrefix):
		b.handleAppCallback(ctx, cb, "youtube", strings.TrimPrefix(cb.Data, callbackVideoPrefix))
		return
	}

	if !strings.HasPrefix(cb.Data, callbackKeyPrefix) {
		_ = b.api.AnswerCallbackQuery(ctx, cb.ID, "Unknown action", false)
		return
	}

	key := tv.Key(strings.TrimPrefix(cb.Data, callbackKeyPrefix))
	if !tv.ValidKey(key) {
		_ = b.api.AnswerCallbackQuery(ctx, cb.ID, "Unsupported button", false)
		return
	}

	actionCtx, cancel := context.WithTimeout(ctx, tvActionTimeout)
	defer cancel()

	if err := b.tv.SendKey(actionCtx, key); err != nil {
		b.logger.Error("failed to send key to tv", "key", key, "user_id", cb.From.ID, "error", err)
		errMsg := fmt.Sprintf("Error: %v", err)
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

func (b *Bot) handleYouTubeSearch(ctx context.Context, chatID int64, query string) {
	reply := func(text string, markup *telegram.InlineKeyboardMarkup) {
		if err := b.api.SendMessage(ctx, chatID, text, markup); err != nil {
			b.logger.Error("failed to send /yt response", "error", err)
		}
	}
	if b.youtube == nil {
		reply("YouTube search is not available.", nil)
		return
	}
	if query == "" {
		reply("Usage: /yt <search query>\nExample: /yt lofi hip hop", nil)
		return
	}

	searchCtx, cancel := context.WithTimeout(ctx, tvActionTimeout)
	defer cancel()
	videos, err := b.youtube.Search(searchCtx, query, ytResultLimit)
	if err != nil {
		b.logger.Error("youtube search failed", "query", query, "error", err)
		reply("YouTube search failed. Please try again later.", nil)
		return
	}
	if len(videos) == 0 {
		reply(fmt.Sprintf("Nothing found on YouTube for %q.", query), nil)
		return
	}

	lines := []string{fmt.Sprintf("YouTube results for %q — tap a video to play it on the TV:", query), ""}
	rows := make([][]telegram.InlineKeyboardButton, 0, len(videos))
	for i, v := range videos {
		b.rememberTitle(v.ID, v.Title)
		line := fmt.Sprintf("%d. %s", i+1, v.Title)
		if v.Channel != "" {
			line += " — " + v.Channel
		}
		if v.Duration != "" {
			line += " (" + v.Duration + ")"
		}
		lines = append(lines, line)
		rows = append(rows, []telegram.InlineKeyboardButton{{
			Text:         fmt.Sprintf("▶️ %d. %s", i+1, truncateRunes(v.Title, maxButtonTitleRunes)),
			CallbackData: callbackVideoPrefix + v.ID,
		}})
	}
	reply(strings.Join(lines, "\n"), &telegram.InlineKeyboardMarkup{InlineKeyboard: rows})
}

func (b *Bot) handleWebLink(ctx context.Context, chatID, userID int64) {
	text := "The web remote is disabled on this server (WEB_URL=off)."
	if b.webLink != nil {
		link, err := b.webLink(userID)
		if err != nil {
			b.logger.Error("failed to build web remote link", "error", err)
			text = "Cannot determine the web remote address. Set WEB_URL (e.g. http://192.168.1.50:8080) in the bot config."
		} else {
			text = strings.Join([]string{
				"🌐 Web remote (TV preview, number pad, YouTube search):",
				link,
				"",
				"Open it on a phone or computer connected to the same Wi-Fi as the TV. " +
					"The link is personal — don't share it. It stays valid for 30 days; send /web again for a new one.",
			}, "\n")
		}
	}
	if err := b.api.SendMessage(ctx, chatID, text, nil); err != nil {
		b.logger.Error("failed to send /web response", "error", err)
	}
}

func (b *Bot) handleAppCallback(ctx context.Context, cb *telegram.CallbackQuery, slug, videoID string) {
	app, ok := tv.AppBySlug(slug)
	if !ok || (videoID != "" && !tv.ValidYouTubeID(videoID)) {
		_ = b.api.AnswerCallbackQuery(ctx, cb.ID, "Unsupported action", false)
		return
	}
	opts := tv.LaunchOptions{VideoID: videoID, Title: b.title(videoID)}

	actionCtx, cancel := context.WithTimeout(ctx, tvActionTimeout)
	defer cancel()

	if err := tv.LaunchApp(actionCtx, b.tv, app, opts); err != nil {
		b.logger.Error("failed to launch app", "app", app.Name, "video_id", videoID, "user_id", cb.From.ID, "error", err)
		errMsg := fmt.Sprintf("Cannot open %s: %v", app.Name, err)
		if len(errMsg) > 180 {
			errMsg = errMsg[:177] + "..."
		}
		_ = b.api.AnswerCallbackQuery(ctx, cb.ID, errMsg, true)
		return
	}

	b.logger.Info("launched app", "app", app.Name, "video_id", videoID, "user_id", cb.From.ID)
	answer := app.Name
	if videoID != "" {
		answer = "▶️ " + truncateRunes(opts.Title, 150)
	}
	if err := b.api.AnswerCallbackQuery(ctx, cb.ID, answer, false); err != nil {
		b.logger.Error("failed to answer callback", "error", err)
	}
}

func (b *Bot) rememberTitle(videoID, title string) {
	b.titlesMu.Lock()
	defer b.titlesMu.Unlock()
	if b.titles == nil || len(b.titles) >= ytTitleCacheSize {
		b.titles = make(map[string]string)
	}
	b.titles[videoID] = title
}

func (b *Bot) title(videoID string) string {
	if videoID == "" {
		return ""
	}
	b.titlesMu.Lock()
	defer b.titlesMu.Unlock()
	if t, ok := b.titles[videoID]; ok {
		return t
	}
	return videoID
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func commandArgs(text string) string {
	text = strings.TrimSpace(text)
	if i := strings.IndexAny(text, " \t\n"); i != -1 {
		return strings.TrimSpace(text[i+1:])
	}
	return ""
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
		"Control your Samsung Smart TV via Telegram:",
		"",
		"Commands:",
		"/start — welcome message and open remote",
		"/remote — open the inline remote control",
		"/yt <query> — search YouTube and play a video on the TV",
		"/web — link to the full web remote (same Wi-Fi as the TV)",
		"/help — show this help message",
		"",
		"Available remote buttons:",
		"• Power, Source, Mute",
		"• Volume +/-, Channel +/-",
		"• Arrows, OK, Back, Home, Menu",
		"• YouTube — open the YouTube app",
		"",
		"Send /web for the full remote with a number pad, YouTube search and a live TV preview.",
		"",
		"On first connection, approve the \"Allow\" prompt on your TV screen — the pairing token is saved automatically.",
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
				btn("⏻ Power", tv.KeyPower),
				btn("📺 Source", tv.KeySource),
				btn("🔇 Mute", tv.KeyMute),
			},
			{
				btn("🔊 Vol +", tv.KeyVolUp),
				btn("⬆️", tv.KeyUp),
				btn("CH +", tv.KeyChUp),
			},
			{
				btn("⬅️", tv.KeyLeft),
				btn("OK", tv.KeyEnter),
				btn("➡️", tv.KeyRight),
			},
			{
				btn("🔉 Vol -", tv.KeyVolDown),
				btn("⬇️", tv.KeyDown),
				btn("CH -", tv.KeyChDown),
			},
			{
				btn("↩️ Back", tv.KeyReturn),
				btn("🏠 Home", tv.KeyHome),
				btn("☰ Menu", tv.KeyMenu),
				{Text: "▶️ YouTube", CallbackData: callbackAppPrefix + "youtube"},
			},
		},
	}
}

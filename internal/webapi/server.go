package webapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/sergey-telpuk/rtv/internal/diagnose"
	"github.com/sergey-telpuk/rtv/internal/discovery"
	"github.com/sergey-telpuk/rtv/internal/remoteapp"
	"github.com/sergey-telpuk/rtv/internal/timer"
	"github.com/sergey-telpuk/rtv/internal/tv"
	"github.com/sergey-telpuk/rtv/internal/youtube"
	webui "github.com/sergey-telpuk/rtv/web"
)

const (
	defaultInitDataMaxAge = 24 * time.Hour
	keyActionTimeout      = 15 * time.Second
	sseHeartbeat          = 20 * time.Second
	maxKeyBodyBytes       = 4 << 10
	maxTextBodyBytes      = 16 << 10
	maxTitleLength        = 140
	searchResultLimit     = 12
	launchDedupWindow     = 1500 * time.Millisecond
)

// Config configures the web UI server.
type Config struct {
	// Addr is the listen address, e.g. ":8080".
	Addr string
	// BotToken is used to verify Telegram Mini App initData signatures.
	BotToken string
	// AllowedUsers lists Telegram user IDs allowed to control the TV.
	AllowedUsers map[int64]struct{}
	// DevMode allows requests without Telegram initData (plain browser access).
	DevMode bool
	// InitDataMaxAge limits how old initData may be; defaults to 24h.
	InitDataMaxAge time.Duration
	// YouTube searches videos for GET /api/youtube/search; nil disables search.
	YouTube youtube.Searcher
	// CORSOrigins lists browser origins (e.g. the GitHub Pages UI) allowed to call the API; "*" allows any.
	CORSOrigins []string
	// Setup enables the Android app's TV discovery and pairing API (/api/tv…) and serves the UI
	// without the Telegram script.
	Setup TVSetup
	// DataDir enables the app features that keep files (timer, history, viewing time, media sharing).
	// It requires Setup.
	DataDir string
	// DebugTimerScale speeds the timer up (RTV_TIMER_SCALE=60: one "minute" lasts a second); verification only.
	DebugTimerScale string
	// DebugUsageInterval overrides the viewing-time check interval; verification only.
	DebugUsageInterval time.Duration
}

// TVSetup finds, selects and pairs the TV in the Android remote app.
type TVSetup interface {
	Current() remoteapp.TVInfo
	Verify(ctx context.Context) remoteapp.TVInfo
	MarkDisconnected(err error)
	Discover(ctx context.Context) ([]discovery.Device, error)
	Select(ctx context.Context, ip, driver string) (remoteapp.TVInfo, error)
	Pair(ctx context.Context) (remoteapp.TVInfo, error)
	StartPIN(ctx context.Context, force bool) (remoteapp.TVInfo, error)
	SubmitPIN(ctx context.Context, pin string) (remoteapp.TVInfo, error)
	Diagnose(ctx context.Context, ip string) (diagnose.Report, error)
}

// Server serves the remote control web UI and its JSON API.
type Server struct {
	cfg    Config
	tv     *tv.ObservableController
	logger *slog.Logger
	now    func() time.Time

	launchMu   sync.Mutex
	launchSig  string
	launchAt   time.Time
	launchLast tv.KeyEvent

	feat *features
}

// New creates a web UI server bound to the given controller.
func New(cfg Config, controller *tv.ObservableController, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.InitDataMaxAge == 0 {
		cfg.InitDataMaxAge = defaultInitDataMaxAge
	}
	allowed := make(map[int64]struct{}, len(cfg.AllowedUsers))
	for id := range cfg.AllowedUsers {
		allowed[id] = struct{}{}
	}
	cfg.AllowedUsers = allowed
	s := &Server{cfg: cfg, tv: controller, logger: logger, now: time.Now}
	if cfg.Setup != nil && cfg.DataDir != "" {
		s.feat = newFeatures(s)
	}
	return s
}

// Handler returns the HTTP handler with static files and API routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServer(http.FS(webui.Assets)))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /api/state", s.requireAuth(s.handleState))
	mux.HandleFunc("POST /api/key", s.requireAuth(s.handleKey))
	mux.HandleFunc("POST /api/text", s.requireAuth(s.handleText))
	mux.HandleFunc("POST /api/app", s.requireAuth(s.handleApp))
	mux.HandleFunc("GET /api/youtube/search", s.requireAuth(s.handleYouTubeSearch))
	mux.HandleFunc("GET /api/events", s.requireAuth(s.handleEvents))
	if s.cfg.Setup != nil {
		index := appIndexHTML()
		serveIndex := func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(index)
		}
		mux.HandleFunc("GET /{$}", serveIndex)
		mux.HandleFunc("GET /index.html", serveIndex)
		mux.HandleFunc("GET /api/tv", s.requireAuth(s.handleTVInfo))
		mux.HandleFunc("POST /api/tv/discover", s.requireAuth(s.handleTVDiscover))
		mux.HandleFunc("POST /api/tv/select", s.requireAuth(s.handleTVSelect))
		mux.HandleFunc("POST /api/tv/pair", s.requireAuth(s.handleTVPair))
		mux.HandleFunc("POST /api/tv/pin/start", s.requireAuth(s.handleTVPinStart))
		mux.HandleFunc("POST /api/tv/pin", s.requireAuth(s.handleTVPinSubmit))
		mux.HandleFunc("POST /api/tv/diagnose", s.requireAuth(s.handleTVDiagnose))
		if s.feat != nil {
			s.registerFeatures(mux)
		}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(r.URL.Path, "/api/") && s.applyCORS(w, r) {
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// applyCORS sets CORS headers for allowed origins and reports whether the
// request was a preflight that has been fully answered.
func (s *Server) applyCORS(w http.ResponseWriter, r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" || !s.originAllowed(origin) {
		return false
	}
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", origin)
	h.Add("Vary", "Origin")
	if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
		h.Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
		h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Telegram-Init-Data")
		h.Set("Access-Control-Max-Age", "600")
		w.WriteHeader(http.StatusNoContent)
		return true
	}
	return false
}

func (s *Server) originAllowed(origin string) bool {
	for _, allowed := range s.cfg.CORSOrigins {
		if allowed == "*" || strings.EqualFold(strings.TrimRight(allowed, "/"), origin) {
			return true
		}
	}
	return false
}

// Run listens on Config.Addr and serves HTTP until ctx is cancelled.
func (s *Server) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.cfg.Addr)
	if err != nil {
		return err
	}
	return s.Serve(ctx, ln)
}

// Serve serves HTTP on ln until ctx is cancelled.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	s.startBackground(ctx)
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}

	errCh := make(chan error, 1)
	go func() {
		s.logger.Info("starting web UI", "addr", ln.Addr().String(), "dev_mode", s.cfg.DevMode)
		errCh <- srv.Serve(ln)
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown web UI: %w", err)
		}
		return ctx.Err()
	}
}

type ctxKey struct{}

// requireAuth accepts Telegram Mini App initData ("Authorization: tma …") or a web remote link
// token from the bot's /web command ("Authorization: Link …").
func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		initData, linkToken := credentialsFromRequest(r)
		var userID int64
		switch {
		case initData != "":
			user, err := ValidateInitData(initData, s.cfg.BotToken, s.cfg.InitDataMaxAge, s.now())
			if err != nil {
				s.logger.Warn("rejected web app request", "error", err, "remote", r.RemoteAddr)
				writeError(w, http.StatusUnauthorized, "Invalid Telegram session. Please reopen the app from the bot.")
				return
			}
			userID = user.ID
		case linkToken != "":
			id, err := ValidateLinkToken(s.cfg.BotToken, linkToken, s.now())
			if err != nil {
				s.logger.Warn("rejected web remote link", "error", err, "remote", r.RemoteAddr)
				msg := "This web remote link is invalid. Send /web to the bot for a new one."
				if errors.Is(err, errLinkExpired) {
					msg = "This web remote link has expired. Send /web to the bot for a new one."
				}
				writeError(w, http.StatusUnauthorized, msg)
				return
			}
			userID = id
		case s.cfg.DevMode:
			next(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, int64(0))))
			return
		default:
			writeError(w, http.StatusUnauthorized, "Send /web to the Telegram bot and open the personal link it replies with.")
			return
		}

		if _, ok := s.cfg.AllowedUsers[userID]; !ok {
			s.logger.Warn("unauthorized web app user", "user_id", userID)
			writeError(w, http.StatusForbidden, fmt.Sprintf("Access denied. Your Telegram ID: %d", userID))
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, userID)))
	}
}

func credentialsFromRequest(r *http.Request) (initData, linkToken string) {
	if auth := r.Header.Get("Authorization"); auth != "" {
		if scheme, value, ok := strings.Cut(auth, " "); ok {
			switch {
			case strings.EqualFold(scheme, "tma"):
				return strings.TrimSpace(value), ""
			case strings.EqualFold(scheme, "link"):
				return "", strings.TrimSpace(value)
			}
		}
	}
	return strings.TrimSpace(r.Header.Get("X-Telegram-Init-Data")), ""
}

type tvState struct {
	Power   bool       `json:"power"`
	Volume  int        `json:"volume"`
	Muted   bool       `json:"muted"`
	Channel int        `json:"channel"`
	Source  string     `json:"source"`
	App     string     `json:"app"`
	Video   *videoInfo `json:"video"`
}

type videoInfo struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type stateResponse struct {
	Driver string `json:"driver"`
	// Caps tells the UI how Power and text entry behave on the selected TV.
	Caps  tv.Capabilities `json:"caps"`
	Live  bool            `json:"live"`
	Seq   uint64          `json:"seq"`
	State *tvState        `json:"state"`
	Key   string          `json:"key,omitempty"`
	App   string          `json:"app,omitempty"`
	Label string          `json:"label,omitempty"`
	// Note explains how a Power press went, without claiming the TV switched off.
	Note string `json:"note,omitempty"`
}

func (s *Server) snapshot(seq uint64) stateResponse {
	resp := stateResponse{Driver: s.tv.Name(), Caps: s.tv.Capabilities(), Seq: seq}
	if st, ok := s.tv.State(); ok {
		resp.Live = true
		resp.State = &tvState{
			Power:   st.PowerOn,
			Volume:  st.Volume,
			Muted:   st.Muted,
			Channel: st.Channel,
			Source:  st.Source,
			App:     st.App,
		}
		if st.VideoID != "" {
			resp.State.Video = &videoInfo{ID: st.VideoID, Title: st.VideoTitle}
		}
	}
	return resp
}

func (s *Server) eventSnapshot(ev tv.KeyEvent) stateResponse {
	resp := s.snapshot(ev.Seq)
	if ev.App != "" {
		resp.App = ev.App
		resp.Label = ev.App
		if ev.Video.VideoID != "" {
			title := ev.Video.Title
			if title == "" {
				title = ev.Video.VideoID
			}
			resp.Label = "▶ " + title
		}
		return resp
	}
	resp.Key = string(ev.Key)
	resp.Label = tv.KeyLabel(ev.Key)
	resp.Note = ev.Note
	return resp
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.snapshot(s.tv.Seq()))
}

func (s *Server) handleKey(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key string `json:"key"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxKeyBodyBytes)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON body.")
		return
	}
	key := tv.Key(strings.ToUpper(strings.TrimSpace(req.Key)))
	if !tv.ValidKey(key) {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("Unsupported key %q.", req.Key))
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), keyActionTimeout)
	defer cancel()

	userID, _ := r.Context().Value(ctxKey{}).(int64)
	ev, err := s.tv.SendKeyEvent(ctx, key)
	if err != nil {
		s.logger.Error("web UI failed to send key", "key", key, "user_id", userID, "error", err)
		if s.cfg.Setup != nil {
			s.cfg.Setup.MarkDisconnected(err)
		}
		writeError(w, http.StatusBadGateway, fmt.Sprintf("TV error: %v", err))
		return
	}
	s.logger.Info("web UI sent key", "key", key, "user_id", userID)
	writeJSON(w, http.StatusOK, s.eventSnapshot(ev))
}

func (s *Server) handleText(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text   string `json:"text"`
		Commit bool   `json:"commit"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxTextBodyBytes)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON body.")
		return
	}
	if !tv.ValidText(req.Text) {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("Text is too long (at most %d characters).", tv.MaxTextRunes))
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), keyActionTimeout)
	defer cancel()

	userID, _ := r.Context().Value(ctxKey{}).(int64)
	if err := s.tv.SendText(ctx, req.Text, req.Commit); err != nil {
		if errors.Is(err, tv.ErrTextUnsupported) {
			writeError(w, http.StatusNotImplemented, err.Error())
			return
		}
		s.logger.Error("web UI failed to send text", "chars", len([]rune(req.Text)), "user_id", userID, "error", err)
		if s.cfg.Setup != nil {
			s.cfg.Setup.MarkDisconnected(err)
		}
		writeError(w, http.StatusBadGateway, fmt.Sprintf("TV error: %v", err))
		return
	}
	s.logger.Info("web UI sent text", "chars", len([]rune(req.Text)), "commit", req.Commit, "user_id", userID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "caps": s.tv.Capabilities()})
}

func (s *Server) handleApp(w http.ResponseWriter, r *http.Request) {
	var req struct {
		App     string `json:"app"`
		VideoID string `json:"videoId"`
		Title   string `json:"title"`
		// Metadata from the search result, kept for the history.
		Channel     string `json:"channel"`
		Thumbnail   string `json:"thumbnail"`
		Duration    string `json:"duration"`
		DurationSec int    `json:"durationSec"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxKeyBodyBytes)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON body.")
		return
	}
	app, ok := tv.AppBySlug(req.App)
	if !ok {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("Unsupported app %q.", req.App))
		return
	}
	opts := tv.LaunchOptions{VideoID: strings.TrimSpace(req.VideoID), Title: truncate(strings.TrimSpace(req.Title), maxTitleLength)}
	meta := launchMeta{Channel: strings.TrimSpace(req.Channel), Thumbnail: strings.TrimSpace(req.Thumbnail), DurationSec: req.DurationSec}
	if meta.DurationSec <= 0 {
		meta.DurationSec = parseDuration(req.Duration)
	}
	if opts.VideoID != "" && (app != tv.AppYouTube || !tv.ValidYouTubeID(opts.VideoID)) {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("Invalid video ID %q.", req.VideoID))
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), keyActionTimeout)
	defer cancel()

	userID, _ := r.Context().Value(ctxKey{}).(int64)

	// A client resend (double tap, WebView retry) must not launch twice: replay the first answer.
	sig := app.Name + "|" + opts.VideoID
	s.launchMu.Lock()
	defer s.launchMu.Unlock()
	if s.launchSig == sig && s.now().Sub(s.launchAt) < launchDedupWindow {
		s.logger.Info("web UI ignored duplicate app launch", "app", app.Name, "video_id", opts.VideoID, "user_id", userID)
		writeJSON(w, http.StatusOK, s.eventSnapshot(s.launchLast))
		return
	}
	ev, err := s.tv.LaunchAppEvent(ctx, app, opts)
	if err != nil {
		s.logger.Error("web UI failed to launch app", "app", app.Name, "user_id", userID, "error", err)
		status := http.StatusBadGateway
		if errors.Is(err, tv.ErrAppLaunchUnsupported) {
			status = http.StatusNotImplemented
		}
		writeError(w, status, fmt.Sprintf("Cannot open %s: %v", app.Name, err))
		return
	}
	s.launchSig, s.launchAt, s.launchLast = sig, s.now(), ev
	s.recordLaunch(app, opts, meta)
	s.logger.Info("web UI launched app", "app", app.Name, "video_id", opts.VideoID, "user_id", userID)
	writeJSON(w, http.StatusOK, s.eventSnapshot(ev))
}

func (s *Server) handleYouTubeSearch(w http.ResponseWriter, r *http.Request) {
	if s.cfg.YouTube == nil {
		writeError(w, http.StatusNotImplemented, "YouTube search is disabled on this server.")
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" {
		writeError(w, http.StatusBadRequest, "Enter something to search for.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), keyActionTimeout)
	defer cancel()
	videos, err := s.cfg.YouTube.Search(ctx, query, searchResultLimit)
	if err != nil {
		s.logger.Error("youtube search failed", "error", err)
		writeError(w, http.StatusBadGateway, "YouTube search failed. Please try again.")
		return
	}
	if videos == nil {
		videos = []youtube.Video{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": videos})
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "Streaming is not supported.")
		return
	}

	events, unsubscribe := s.tv.Subscribe()
	defer unsubscribe()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	send := func(resp stateResponse) error {
		data, err := json.Marshal(resp)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "event: state\ndata: %s\n\n", data); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	}

	if err := send(s.snapshot(s.tv.Seq())); err != nil {
		return
	}

	var timerEvents <-chan timer.Event
	if s.feat != nil {
		ch, unsub := s.feat.timer.Subscribe()
		defer unsub()
		timerEvents = ch
	}

	heartbeat := time.NewTicker(sseHeartbeat)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-events:
			if err := send(s.eventSnapshot(ev)); err != nil {
				return
			}
		case tev := <-timerEvents:
			data, err := json.Marshal(map[string]any{"kind": tev.Kind, "state": tev.State})
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "event: timer\ndata: %s\n\n", data); err != nil {
				return
			}
			flusher.Flush()
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

package webapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sergey-telpuk/rtv/internal/discovery"
	"github.com/sergey-telpuk/rtv/internal/dlna"
	"github.com/sergey-telpuk/rtv/internal/lan"
	"github.com/sergey-telpuk/rtv/internal/settings"
	"github.com/sergey-telpuk/rtv/internal/timer"
	"github.com/sergey-telpuk/rtv/internal/tv"
	"github.com/sergey-telpuk/rtv/internal/viewing"
)

// features holds the app-only services that keep state in the data directory.
type features struct {
	settings *settings.Store
	timer    *timer.Manager
	usage    *viewing.Usage
	history  *viewing.History
	sampler  *viewing.Sampler
	files    *dlna.FileServer

	dlnaMu   sync.Mutex
	renderer dlna.Renderer
	rendIP   string
	cast     *castInfo
}

type castInfo struct {
	Name      string `json:"name"`
	MIME      string `json:"mime"`
	StartedAt int64  `json:"startedAtMs"`
}

func newFeatures(s *Server) *features {
	dir := s.cfg.DataDir
	f := &features{
		settings: settings.Open(dir),
		usage:    viewing.OpenUsage(dir),
		history:  viewing.OpenHistory(dir),
		files:    &dlna.FileServer{Dir: filepath.Join(dir, "share")},
	}
	unit := time.Minute
	if v, err := strconv.ParseFloat(s.cfg.DebugTimerScale, 64); err == nil && v >= 1 {
		unit = time.Duration(float64(time.Minute) / v)
	}
	f.timer = timer.New(timer.Options{Dir: dir, Sender: s.tv, Logger: s.logger, Unit: unit, PowerNote: s.tv.LastPowerNote})
	interval := viewing.DefaultInterval
	if s.cfg.DebugUsageInterval > 0 {
		interval = s.cfg.DebugUsageInterval
	}
	f.sampler = &viewing.Sampler{Usage: f.usage, Interval: interval, Target: func() (string, []int, bool) {
		info := s.cfg.Setup.Current()
		if !info.Configured || info.Device == nil {
			return "", nil, false
		}
		switch info.Device.Driver {
		case discovery.DriverSamsungEncrypted:
			return info.Device.IP, []int{8000, 8080}, true
		case discovery.DriverSamsungLegacy:
			return info.Device.IP, []int{55000}, true
		default:
			return info.Device.IP, []int{8001, 8002, 8080}, true
		}
	}}
	return f
}

// startBackground runs the timer and the usage sampler until ctx ends.
func (s *Server) startBackground(ctx context.Context) {
	if s.feat == nil {
		return
	}
	go s.feat.timer.Run(ctx)
	go s.feat.sampler.Run(ctx)
	go func() {
		events, unsub := s.feat.timer.Subscribe()
		defer unsub()
		for {
			select {
			case <-ctx.Done():
				return
			case ev := <-events:
				if ev.Kind == "end" && ev.State.Last != nil && ev.State.Last.Mode == timer.ModeStop {
					s.feat.history.Add(viewing.Entry{Kind: viewing.KindStop, StartedAtMs: ev.State.Last.EndedAtMs})
				}
			}
		}
	}()
}

func (s *Server) registerFeatures(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings", s.requireAuth(s.handleSettingsGet))
	mux.HandleFunc("POST /api/settings", s.requireAuth(s.handleSettingsSet))
	mux.HandleFunc("GET /api/timer", s.requireAuth(s.handleTimerGet))
	mux.HandleFunc("POST /api/timer", s.requireAuth(s.handleTimerStart))
	mux.HandleFunc("DELETE /api/timer", s.requireAuth(s.handleTimerCancel))
	mux.HandleFunc("POST /api/timer/extend", s.requireAuth(s.handleTimerExtend))
	mux.HandleFunc("POST /api/timer/tick", s.requireAuth(s.handleTimerTick))
	mux.HandleFunc("GET /api/history", s.requireAuth(s.handleHistoryGet))
	mux.HandleFunc("DELETE /api/history", s.requireAuth(s.handleHistoryClear))
	mux.HandleFunc("GET /api/usage", s.requireAuth(s.handleUsage))
	mux.HandleFunc("POST /api/usage/tick", s.requireAuth(s.handleUsageTick))
	mux.HandleFunc("GET /api/apps", s.requireAuth(s.handleApps))
	mux.HandleFunc("POST /api/dlna/cast", s.requireAuth(s.handleDLNACast))
	mux.HandleFunc("POST /api/dlna/stop", s.requireAuth(s.handleDLNAControl("stop")))
	mux.HandleFunc("POST /api/dlna/pause", s.requireAuth(s.handleDLNAControl("pause")))
	mux.HandleFunc("POST /api/dlna/play", s.requireAuth(s.handleDLNAControl("play")))
	mux.HandleFunc("POST /api/dlna/seek", s.requireAuth(s.handleDLNAControl("seek")))
	mux.HandleFunc("GET /api/dlna/status", s.requireAuth(s.handleDLNAStatus))
	mux.HandleFunc("POST /api/dlna/upload", s.requireAuth(s.handleDLNAUpload))
}

func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxKeyBodyBytes)).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON body.")
		return false
	}
	return true
}

func tzParam(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("tz"))
	if err != nil || n < -14*60 || n > 14*60 {
		return 0
	}
	return n
}

// ---------- settings ----------

func (s *Server) handleSettingsGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.feat.settings.Get())
}

func (s *Server) handleSettingsSet(w http.ResponseWriter, r *http.Request) {
	var p settings.Patch
	if !decodeBody(w, r, &p) {
		return
	}
	v, err := s.feat.settings.Update(p)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// ---------- timer ----------

func (s *Server) handleTimerGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.feat.timer.Snapshot())
}

func (s *Server) handleTimerStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Minutes  float64    `json:"minutes"`
		Mode     timer.Mode `json:"mode"`
		PowerOff *bool      `json:"powerOff"`
		Title    string     `json:"title"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	powerOff := s.feat.settings.Get().TimerPowerOff
	if req.PowerOff != nil {
		powerOff = *req.PowerOff
	}
	st, err := s.feat.timer.Start(req.Minutes, req.Mode, powerOff, truncate(strings.TrimSpace(req.Title), maxTitleLength))
	if err != nil {
		writeError(w, http.StatusBadRequest, capitalize(err.Error())+".")
		return
	}
	s.logger.Info("timer started", "minutes", st.Minutes, "mode", st.Mode, "power_off", st.PowerOff)
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleTimerCancel(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.feat.timer.Cancel())
}

func (s *Server) handleTimerExtend(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Minutes float64 `json:"minutes"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	st, err := s.feat.timer.Extend(req.Minutes)
	if err != nil {
		writeError(w, http.StatusConflict, capitalize(err.Error())+".")
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleTimerTick(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.feat.timer.Tick())
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// ---------- history and usage ----------

func (s *Server) handleHistoryGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.feat.history.Report(s.feat.usage, s.now(), tzParam(r)))
}

func (s *Server) handleHistoryClear(w http.ResponseWriter, r *http.Request) {
	s.feat.history.Clear()
	writeJSON(w, http.StatusOK, s.feat.history.Report(s.feat.usage, s.now(), tzParam(r)))
}

func (s *Server) handleUsage(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.feat.usage.Summarize(s.now(), tzParam(r)))
}

func (s *Server) handleUsageTick(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	s.feat.sampler.Sample(ctx)
	writeJSON(w, http.StatusOK, s.feat.usage.Summarize(s.now(), tzParam(r)))
}

// parseDuration reads "12:34" or "1:02:03" from search results.
func parseDuration(text string) int {
	parts := strings.Split(strings.TrimSpace(text), ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0
	}
	total := 0
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return 0
		}
		total = total*60 + n
	}
	return total
}

type launchMeta struct {
	Channel     string
	Thumbnail   string
	DurationSec int
}

// recordLaunch notes a successful launch from the app for the history and the "last launch" time.
func (s *Server) recordLaunch(app tv.App, opts tv.LaunchOptions, meta launchMeta) {
	if s.feat == nil {
		return
	}
	now := s.now()
	if app == tv.AppYouTube {
		s.feat.usage.NoteLaunch(now)
	}
	if opts.VideoID == "" {
		s.feat.history.Add(viewing.Entry{Kind: viewing.KindApp, StartedAtMs: now.UnixMilli()})
		return
	}
	thumb := meta.Thumbnail
	if !strings.HasPrefix(thumb, "https://i.ytimg.com/") {
		thumb = "https://i.ytimg.com/vi/" + opts.VideoID + "/mqdefault.jpg"
	}
	s.feat.history.Add(viewing.Entry{
		Kind: viewing.KindVideo, VideoID: opts.VideoID, Title: opts.Title, Channel: truncate(meta.Channel, maxTitleLength),
		Thumbnail: thumb, DurationSec: meta.DurationSec, StartedAtMs: now.UnixMilli(),
	})
}

// ---------- DIAL apps ----------

func (s *Server) handleApps(w http.ResponseWriter, r *http.Request) {
	info := s.cfg.Setup.Current()
	apps := []tv.DIALAppInfo{}
	if info.Configured && info.Device != nil && (info.Device.Driver == discovery.DriverSamsungEncrypted || info.Device.Driver == discovery.DriverSamsungLegacy) {
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		apps = tv.FindDIALApps(ctx, info.Device.IP, info.Device.DIALURL)
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": apps})
}

// ---------- DLNA ----------

const dlnaHint = "Old Samsung TVs play H.264 MP4 video and JPEG photos reliably. HEVC (H.265), MKV, WebM and many phone-made videos may not play."

var riskyExt = map[string]bool{".mkv": true, ".webm": true, ".avi": true, ".mov": true, ".3gp": true, ".wmv": true, ".mpg": true, ".mpeg": true}

func (s *Server) dlnaRenderer(ctx context.Context) (dlna.Renderer, string, error) {
	info := s.cfg.Setup.Current()
	if !info.Configured || info.Device == nil {
		return dlna.Renderer{}, "", tv.ErrNoTV
	}
	ip := info.Device.IP
	f := s.feat
	f.dlnaMu.Lock()
	if f.rendIP == ip && f.renderer.ControlURL != "" {
		r := f.renderer
		f.dlnaMu.Unlock()
		return r, ip, nil
	}
	f.dlnaMu.Unlock()
	r, err := dlna.Find(ctx, ip, discovery.CachedSSDPLocations(ip))
	if err != nil {
		return dlna.Renderer{}, ip, err
	}
	f.dlnaMu.Lock()
	f.renderer, f.rendIP = r, ip
	f.dlnaMu.Unlock()
	return r, ip, nil
}

func (s *Server) dlnaSoap(ctx context.Context) (*dlna.Soap, string, error) {
	r, ip, err := s.dlnaRenderer(ctx)
	if err != nil {
		return nil, ip, err
	}
	return &dlna.Soap{ControlURL: r.ControlURL}, ip, nil
}

func (s *Server) handleDLNACast(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	name, err := dlna.CleanName(req.Name)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid file name.")
		return
	}
	mime, class, ok := dlna.Classify(name)
	if !ok {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("Cannot send %q: only photos, videos and music are supported (MP4, JPEG, MP3 and similar).", name))
		return
	}
	if _, err := s.feat.files.Stat(name); err != nil {
		writeError(w, http.StatusNotFound, err.Error()+".")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	soap, tvIP, err := s.dlnaSoap(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, capitalize(err.Error()))
		return
	}
	local, err := lan.Address(net.JoinHostPort(tvIP, "52235"))
	if err != nil {
		writeError(w, http.StatusBadGateway, "Cannot find this phone's Wi-Fi address. Is it connected to the same Wi-Fi as the TV?")
		return
	}
	mediaURL, err := s.feat.files.URLFor(local, name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, capitalize(err.Error()))
		return
	}
	s.feat.files.Prune(name)
	media := dlna.Media{URL: mediaURL, Title: strings.TrimSuffix(name, filepath.Ext(name)), MIME: mime, Class: class}
	_ = soap.Stop(ctx)
	if err := soap.SetURI(ctx, media); err != nil {
		writeError(w, http.StatusBadGateway, "The TV refused the file: "+err.Error())
		return
	}
	if err := soap.Play(ctx); err != nil {
		writeError(w, http.StatusBadGateway, "The TV would not start it: "+err.Error())
		return
	}
	s.feat.dlnaMu.Lock()
	s.feat.cast = &castInfo{Name: name, MIME: mime, StartedAt: s.now().UnixMilli()}
	s.feat.dlnaMu.Unlock()
	s.logger.Info("dlna cast started", "name", name, "mime", mime)
	hint := dlnaHint
	if riskyExt[strings.ToLower(filepath.Ext(name))] {
		hint = "This format often does not play on old Samsung TVs. If the TV shows an error or stays black, convert it to H.264 MP4. " + dlnaHint
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": name, "mime": mime, "hint": hint})
}

func (s *Server) handleDLNAControl(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Seconds int `json:"seconds"`
		}
		if action == "seek" && !decodeBody(w, r, &req) {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		soap, _, err := s.dlnaSoap(ctx)
		if err != nil {
			writeError(w, http.StatusBadGateway, capitalize(err.Error()))
			return
		}
		switch action {
		case "stop":
			err = soap.Stop(ctx)
			s.feat.dlnaMu.Lock()
			s.feat.cast = nil
			s.feat.dlnaMu.Unlock()
		case "pause":
			err = soap.Pause(ctx)
		case "play":
			err = soap.Play(ctx)
		case "seek":
			err = soap.Seek(ctx, req.Seconds)
		}
		if err != nil {
			writeError(w, http.StatusBadGateway, capitalize(err.Error()))
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}

func (s *Server) handleDLNAStatus(w http.ResponseWriter, r *http.Request) {
	s.feat.dlnaMu.Lock()
	cast := s.feat.cast
	s.feat.dlnaMu.Unlock()
	resp := map[string]any{"casting": cast != nil, "cast": cast, "hint": dlnaHint}
	if cast != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		if soap, _, err := s.dlnaSoap(ctx); err == nil {
			resp["position"] = soap.Status(ctx)
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDLNAUpload(w http.ResponseWriter, r *http.Request) {
	name, err := dlna.CleanName(r.URL.Query().Get("name"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid file name.")
		return
	}
	if _, _, ok := dlna.Classify(name); !ok {
		writeError(w, http.StatusBadRequest, "Only photos, videos and music can be sent to the TV.")
		return
	}
	if err := s.feat.files.Save(name, r.Body); err != nil {
		writeError(w, http.StatusInternalServerError, "Could not store the file: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": name})
}

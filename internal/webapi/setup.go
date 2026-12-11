package webapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/sergey-telpuk/rtv/internal/discovery"
	"github.com/sergey-telpuk/rtv/internal/tv"
	webui "github.com/sergey-telpuk/rtv/web"
)

const (
	discoverTimeout = 12 * time.Second
	diagnoseTimeout = 40 * time.Second
)

// appIndexHTML is index.html without the Telegram script (which would load from the internet on
// every start) and marked for the app layout.
func appIndexHTML() []byte {
	data, err := fs.ReadFile(webui.Assets, "index.html")
	if err != nil {
		return []byte("index.html missing")
	}
	var out bytes.Buffer
	for _, line := range strings.SplitAfter(string(data), "\n") {
		if strings.Contains(line, "telegram-web-app.js") {
			continue
		}
		out.WriteString(line)
	}
	return bytes.Replace(out.Bytes(), []byte("<body>"), []byte(`<body class="in-app">`), 1)
}

func (s *Server) handleTVInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.cfg.Setup.Current())
}

func (s *Server) handleTVDiscover(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), discoverTimeout)
	defer cancel()
	devices, err := s.cfg.Setup.Discover(ctx)
	if err != nil && len(devices) == 0 && !errors.Is(err, context.DeadlineExceeded) {
		s.logger.Warn("tv discovery failed", "error", err)
		writeError(w, http.StatusServiceUnavailable, "Cannot search for TVs: "+err.Error()+". Is the phone connected to Wi-Fi?")
		return
	}
	if devices == nil {
		devices = []discovery.Device{}
	}
	s.logger.Info("tv discovery finished", "found", len(devices))
	writeJSON(w, http.StatusOK, map[string]any{"devices": devices})
}

func (s *Server) handleTVSelect(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IP string `json:"ip"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxKeyBodyBytes)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON body.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), keyActionTimeout)
	defer cancel()
	info, err := s.cfg.Setup.Select(ctx, strings.TrimSpace(req.IP))
	if err != nil {
		s.logger.Warn("tv select failed", "ip", req.IP, "error", err)
		writeError(w, http.StatusBadGateway, fmt.Sprintf("%v. Check that the TV is on and on the same Wi-Fi.", err))
		return
	}
	s.logger.Info("tv selected", "ip", info.Device.IP, "name", info.Device.Name, "driver", info.Device.Driver, "tls", info.Device.UseTLS)
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleTVPair(w http.ResponseWriter, r *http.Request) {
	info, err := s.cfg.Setup.Pair(r.Context())
	if err != nil {
		s.logger.Warn("tv pairing failed", "error", err)
		kind, msg := "error", err.Error()
		var pe *tv.PairError
		switch {
		case errors.Is(err, tv.ErrNoTV):
			msg = "Choose your TV first."
		case errors.Is(err, tv.ErrEncryptedTV):
			kind = "unsupported"
		case errors.As(err, &pe):
			kind = pe.Kind
			for _, a := range pe.Attempts {
				s.logger.Warn("tv pairing attempt", "endpoint", a.Endpoint, "outcome", a.Outcome, "detail", a.Detail, "events", a.Events, "ms", a.ElapsedMS)
			}
		case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
			kind = tv.OutcomeTimeout
			msg = "The TV did not answer in time. Keep the TV on, choose Allow on its screen when it asks, then try again."
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": msg, "kind": kind})
		return
	}
	s.logger.Info("tv paired")
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleTVDiagnose(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IP string `json:"ip"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxKeyBodyBytes)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "Invalid JSON body.")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), diagnoseTimeout)
	defer cancel()
	report, err := s.cfg.Setup.Diagnose(ctx, strings.TrimSpace(req.IP))
	if err != nil {
		msg := err.Error()
		if errors.Is(err, tv.ErrNoTV) {
			msg = "Choose your TV or enter its IP address first."
		}
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

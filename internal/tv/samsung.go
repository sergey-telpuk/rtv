package tv

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	defaultSamsungAppName = "RTV Telegram Bot"
	defaultSamsungTLSPort = 8002
	defaultSamsungWSPort  = 8001
	defaultHandshakeWait  = 15 * time.Second
	pairEndpointWait      = 35 * time.Second
	defaultWriteTimeout   = 5 * time.Second
)

// SamsungConfig configures the Samsung Smart TV Tizen WebSocket driver.
type SamsungConfig struct {
	Host             string
	Port             int
	UseTLS           bool
	AppName          string
	Token            string
	TokenFile        string
	MAC              string
	HandshakeTimeout time.Duration
	Dialer           *websocket.Dialer
	// Fallback lets the driver try the other remote channel (wss:8002 / ws:8001) when the
	// configured one cannot be reached, and remember the one that works.
	Fallback bool
}

// SamsungController controls a Samsung Smart TV over the Tizen WebSocket API (ports 8001/8002).
type SamsungController struct {
	cfg SamsungConfig

	// cancelMu guards cancelPair, which Close uses to stop a pairing that holds mu while it waits
	// for the user.
	cancelMu   sync.Mutex
	cancelPair context.CancelFunc

	mu        sync.Mutex
	conn      *websocket.Conn
	token     string
	pairTrace []RemoteAttempt
}

type samsungKeyCommand struct {
	Method string           `json:"method"`
	Params samsungKeyParams `json:"params"`
}

type samsungKeyParams struct {
	Cmd          string `json:"Cmd"`
	DataOfCmd    string `json:"DataOfCmd"`
	Option       string `json:"Option"`
	TypeOfRemote string `json:"TypeOfRemote"`
}

// NewSamsungController creates a new Samsung Smart TV WebSocket controller.
func NewSamsungController(cfg SamsungConfig) (*SamsungController, error) {
	if strings.TrimSpace(cfg.Host) == "" {
		return nil, errors.New("samsung tv host is required")
	}
	if cfg.AppName == "" {
		cfg.AppName = defaultSamsungAppName
	}
	if cfg.Port == 0 {
		if cfg.UseTLS {
			cfg.Port = defaultSamsungTLSPort
		} else {
			cfg.Port = defaultSamsungWSPort
		}
	}
	if cfg.HandshakeTimeout <= 0 {
		cfg.HandshakeTimeout = defaultHandshakeWait
	}

	token := strings.TrimSpace(cfg.Token)
	if token == "" && cfg.TokenFile != "" {
		if data, err := os.ReadFile(cfg.TokenFile); err == nil {
			token = strings.TrimSpace(string(data))
		}
	}

	return &SamsungController{
		cfg:   cfg,
		token: token,
	}, nil
}

func (s *SamsungController) Name() string {
	scheme := "ws"
	if s.cfg.UseTLS {
		scheme = "wss"
	}
	return fmt.Sprintf("samsung (%s://%s:%d)", scheme, s.cfg.Host, s.cfg.Port)
}

// Token returns the currently stored pairing token.
func (s *SamsungController) Token() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.token
}

func (s *SamsungController) endpoint() Endpoint {
	return Endpoint{TLS: s.cfg.UseTLS, Port: s.cfg.Port}
}

// Endpoint returns the remote channel in use (after Pair, the one that worked).
func (s *SamsungController) Endpoint() Endpoint {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.endpoint()
}

// PairTrace returns the attempts of the last Pair call, newest last.
func (s *SamsungController) PairTrace() []RemoteAttempt {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]RemoteAttempt(nil), s.pairTrace...)
}

func (s *SamsungController) adopt(sess remoteSession, ep Endpoint) {
	s.cfg.UseTLS, s.cfg.Port = ep.TLS, ep.Port
	if sess.token != "" && sess.token != s.token {
		s.token = sess.token
		_ = s.persistToken(s.token)
	}
	s.conn = sess.conn
}

// connectLocked opens the remote channel for key presses. With Fallback it also tries the other
// channel when the configured one cannot be reached.
func (s *SamsungController) connectLocked(ctx context.Context) error {
	if s.conn != nil {
		return nil
	}
	endpoints := []Endpoint{s.endpoint()}
	if s.cfg.Fallback {
		endpoints = append(endpoints, s.endpoint().other())
	}
	var attempts []RemoteAttempt
	for _, ep := range endpoints {
		sess := dialRemote(ctx, s.cfg.Dialer, s.cfg.Host, ep, s.cfg.AppName, s.token, s.cfg.HandshakeTimeout, false)
		attempts = append(attempts, sess.attempt)
		if sess.conn != nil {
			s.adopt(sess, ep)
			return nil
		}
		if sess.attempt.Outcome == OutcomeUnauthorized || sess.attempt.Outcome == OutcomeTimeout {
			break
		}
	}
	return newPairError(attempts)
}

func (s *SamsungController) persistToken(token string) error {
	if s.cfg.TokenFile == "" {
		return nil
	}
	dir := filepath.Dir(s.cfg.TokenFile)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	return os.WriteFile(s.cfg.TokenFile, []byte(token+"\n"), 0o600)
}

// Pair connects to the TV so it shows its "Allow" prompt, and returns once the user accepted
// (the pairing token is then saved to TokenFile). An already paired TV accepts right away.
// It tries wss:8002 first, then ws:8001, and fails with a *PairError holding what each said.
func (s *SamsungController) Pair(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s.cancelMu.Lock()
	s.cancelPair = cancel
	s.cancelMu.Unlock()

	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeConnLocked()
	s.pairTrace = nil

	endpoints := []Endpoint{s.endpoint()}
	if s.cfg.Fallback {
		endpoints = []Endpoint{EndpointTLS, EndpointPlain}
	}
	deadline := time.Now().Add(s.cfg.HandshakeTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}

	token := s.token
	for i := 0; i < len(endpoints); i++ {
		ep := endpoints[i]
		remaining := time.Until(deadline)
		if remaining < time.Second {
			break
		}
		wait := remaining
		if i < len(endpoints)-1 && wait > pairEndpointWait {
			wait = pairEndpointWait
		}
		sess := dialRemote(ctx, s.cfg.Dialer, s.cfg.Host, ep, s.cfg.AppName, token, wait, true)
		s.pairTrace = append(s.pairTrace, sess.attempt)
		switch {
		case sess.conn != nil:
			s.adopt(sess, ep)
			return nil
		case sess.attempt.Outcome == OutcomeUnauthorized && token != "":
			// A saved token the TV no longer knows: ask again as a new remote.
			token = ""
			s.token = ""
			i--
		case sess.attempt.Outcome == OutcomeTimeout:
			// The TV did show its prompt and nobody answered; another channel would only repeat it.
			return newPairError(s.pairTrace)
		}
	}
	return newPairError(s.pairTrace)
}

// Verify checks that the TV is reachable and returns ms.channel.connect.
// For TLS TVs without a saved pairing token, it fails immediately instead of popping up a prompt.
func (s *SamsungController) Verify(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.UseTLS && s.token == "" && s.cfg.TokenFile != "" {
		return errors.New("TV is not paired yet")
	}
	s.closeConnLocked()
	return s.connectLocked(ctx)
}

func (s *SamsungController) SendKey(ctx context.Context, key Key) error {
	if !ValidKey(key) {
		return fmt.Errorf("unsupported key: %q", key)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.connectLocked(ctx); err != nil {
		if key == KeyPower && s.cfg.MAC != "" {
			if wolErr := SendWakeOnLAN(s.cfg.MAC); wolErr == nil {
				return nil
			}
		}
		return err
	}

	if err := s.writeKeyLocked(ctx, key); err != nil {
		// Connection may have been closed by the TV while idle; reconnect once and retry.
		s.closeConnLocked()
		if connErr := s.connectLocked(ctx); connErr != nil {
			return connErr
		}
		if retryErr := s.writeKeyLocked(ctx, key); retryErr != nil {
			s.closeConnLocked()
			return retryErr
		}
	}

	return nil
}

func (s *SamsungController) writeKeyLocked(ctx context.Context, key Key) error {
	cmd := samsungKeyCommand{
		Method: "ms.remote.control",
		Params: samsungKeyParams{
			Cmd:          "Click",
			DataOfCmd:    tizenKeyCode(key),
			Option:       "false",
			TypeOfRemote: "SendRemoteKey",
		},
	}

	if err := s.writeJSONLocked(ctx, cmd); err != nil {
		return fmt.Errorf("send key %s: %w", key, err)
	}
	return nil
}

func (s *SamsungController) writeJSONLocked(ctx context.Context, v any) error {
	deadline := time.Now().Add(defaultWriteTimeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = s.conn.SetWriteDeadline(deadline)
	defer func() { _ = s.conn.SetWriteDeadline(time.Time{}) }()
	return s.conn.WriteJSON(v)
}

type samsungAppLaunchCommand struct {
	Method string                 `json:"method"`
	Params samsungAppLaunchParams `json:"params"`
}

type samsungAppLaunchParams struct {
	Event string               `json:"event"`
	To    string               `json:"to"`
	Data  samsungAppLaunchData `json:"data"`
}

type samsungAppLaunchData struct {
	AppID      string `json:"appId"`
	ActionType string `json:"action_type"`
	MetaTag    string `json:"metaTag,omitempty"`
}

// LaunchApp starts a Tizen app via the "ed.apps.launch" WebSocket event, falling back to
// the REST API (POST /api/v2/applications/<id> on port 8001). The REST fallback cannot
// pass a video, so the app then opens on its home screen.
func (s *SamsungController) LaunchApp(ctx context.Context, app App, opts LaunchOptions) error {
	cmd := samsungAppLaunchCommand{
		Method: "ms.channel.emit",
		Params: samsungAppLaunchParams{
			Event: "ed.apps.launch",
			To:    "host",
			Data:  samsungAppLaunchData{AppID: app.ID, ActionType: "DEEP_LINK", MetaTag: opts.deepLink()},
		},
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	wsErr := s.connectLocked(ctx)
	if wsErr == nil {
		if wsErr = s.writeJSONLocked(ctx, cmd); wsErr != nil {
			s.closeConnLocked()
			if wsErr = s.connectLocked(ctx); wsErr == nil {
				if wsErr = s.writeJSONLocked(ctx, cmd); wsErr != nil {
					s.closeConnLocked()
				}
			}
		}
	}
	if wsErr == nil {
		return nil
	}

	if restErr := s.launchAppRESTLocked(ctx, app); restErr != nil {
		return fmt.Errorf("launch %s: websocket: %v; rest: %w", app.Name, wsErr, restErr)
	}
	return nil
}

func (s *SamsungController) launchAppRESTLocked(ctx context.Context, app App) error {
	endpoint := fmt.Sprintf("http://%s/api/v2/applications/%s",
		net.JoinHostPort(s.cfg.Host, fmt.Sprintf("%d", defaultSamsungWSPort)), url.PathEscape(app.ID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: defaultHandshakeWait}).Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("unexpected status %s from %s", resp.Status, endpoint)
	}
	return nil
}

func (s *SamsungController) closeConnLocked() {
	if s.conn != nil {
		_ = s.conn.Close()
		s.conn = nil
	}
}

func (s *SamsungController) Close() error {
	s.cancelMu.Lock()
	if s.cancelPair != nil {
		s.cancelPair()
	}
	s.cancelMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeConnLocked()
	return nil
}

// SendWakeOnLAN broadcasts a Wake-on-LAN magic packet for the given MAC address.
func SendWakeOnLAN(macAddr string) error {
	hwAddr, err := net.ParseMAC(strings.TrimSpace(macAddr))
	if err != nil {
		return fmt.Errorf("invalid MAC address %q: %w", macAddr, err)
	}
	if len(hwAddr) != 6 {
		return fmt.Errorf("expected 6-byte MAC address, got %d bytes", len(hwAddr))
	}

	packet := make([]byte, 6+16*6)
	for i := 0; i < 6; i++ {
		packet[i] = 0xFF
	}
	for i := 0; i < 16; i++ {
		copy(packet[6+i*6:], hwAddr)
	}

	conn, err := net.DialUDP("udp", nil, &net.UDPAddr{
		IP:   net.IPv4bcast,
		Port: 9,
	})
	if err != nil {
		return fmt.Errorf("dial udp for wake-on-lan: %w", err)
	}
	defer func() { _ = conn.Close() }()

	_, err = conn.Write(packet)
	return err
}

package tv

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/sergey-telpuk/rtv/internal/tv/smartcrypto"
)

const (
	defaultEncryptedPairingPort = 8080
	defaultEncryptedSocketPort  = 8000
	defaultEncryptedAppID       = "12345"
	defaultEncryptedUserID      = "654321"
	defaultEncryptedDeviceID    = "7e509404-9d7c-46b4-8f6a-e2a9668ad184"
	defaultEncryptedTimeout     = 10 * time.Second
	socketIOConnectSettle       = 200 * time.Millisecond
)

var (
	// ErrPINRequired indicates the TV requires a PIN pairing handshake before commands can be sent.
	ErrPINRequired = errors.New("PIN pairing required: enter the PIN shown on your TV")
	// ErrSessionExpired indicates the saved encrypted session was rejected and needs re-pairing.
	ErrSessionExpired = errors.New("TV pairing session expired: enter a new PIN from the TV")
	// ErrWrongPIN indicates the 4-digit PIN entered by the user did not match the TV.
	ErrWrongPIN = smartcrypto.ErrWrongPIN
)

// SamsungEncryptedConfig configures the 2014–2015 Samsung H/J series encrypted remote driver
// (HTTP PIN pairing on port 8080 + encrypted socket.io commands on port 8000).
type SamsungEncryptedConfig struct {
	Host        string
	PairingPort int
	SocketPort  int
	AppID       string
	UserID      string
	DeviceID    string
	SessionFile string
	MAC         string
	DIALURL     string
	// ResolveDIAL finds the DIAL Application-URL on the first launch when DIALURL is empty.
	ResolveDIAL DIALResolver
	// OnDIALResolved is called when a launch learns a (new) DIAL Application-URL.
	OnDIALResolved func(appURL string)
	Timeout        time.Duration
	Dialer         *websocket.Dialer
}

type encryptedSession struct {
	SessionID string `json:"session_id"`
	CtxHex    string `json:"ctx"`
	DeviceID  string `json:"device_id,omitempty"`
	AppID     string `json:"app_id,omitempty"`
	UserID    string `json:"user_id,omitempty"`
}

// SamsungEncryptedController controls 2014–2015 Samsung H/J series TVs using SmartView SPC pairing.
type SamsungEncryptedController struct {
	cfg    SamsungEncryptedConfig
	client *http.Client
	dialer *websocket.Dialer
	yt     *dialLauncher
	power  powerNote

	mu             sync.Mutex
	writeMu        sync.Mutex
	conn           *websocket.Conn
	sessionID      string
	ctxKey         []byte
	sessionExpired bool
}

// NewSamsungEncryptedController creates a controller for a 2014–2015 encrypted Samsung TV.
func NewSamsungEncryptedController(cfg SamsungEncryptedConfig) (*SamsungEncryptedController, error) {
	if strings.TrimSpace(cfg.Host) == "" {
		return nil, errors.New("samsung encrypted tv host is required")
	}
	if cfg.PairingPort == 0 {
		cfg.PairingPort = defaultEncryptedPairingPort
	}
	if cfg.SocketPort == 0 {
		cfg.SocketPort = defaultEncryptedSocketPort
	}
	if cfg.AppID == "" {
		cfg.AppID = defaultEncryptedAppID
	}
	if cfg.UserID == "" {
		cfg.UserID = defaultEncryptedUserID
	}
	if cfg.DeviceID == "" {
		cfg.DeviceID = defaultEncryptedDeviceID
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultEncryptedTimeout
	}

	dialer := cfg.Dialer
	if dialer == nil {
		dialer = &websocket.Dialer{
			HandshakeTimeout: cfg.Timeout,
		}
	}

	s := &SamsungEncryptedController{
		cfg:    cfg,
		client: &http.Client{Timeout: cfg.Timeout},
		dialer: dialer,
		yt:     newDIALLauncher(cfg.Host, cfg.DIALURL, cfg.ResolveDIAL, cfg.OnDIALResolved),
	}
	s.loadSession()
	return s, nil
}

func (s *SamsungEncryptedController) Name() string {
	return fmt.Sprintf("samsung_encrypted (%s:%d)", s.cfg.Host, s.cfg.SocketPort)
}

// HasSession reports whether a persisted pairing session is currently loaded.
func (s *SamsungEncryptedController) HasSession() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hasSessionLocked()
}

func (s *SamsungEncryptedController) hasSessionLocked() bool {
	return s.sessionID != "" && len(s.ctxKey) == 16 && !s.sessionExpired
}

func (s *SamsungEncryptedController) loadSession() {
	if s.cfg.SessionFile == "" {
		return
	}
	raw, err := os.ReadFile(s.cfg.SessionFile)
	if err != nil {
		return
	}
	var sess encryptedSession
	if err := json.Unmarshal(raw, &sess); err != nil {
		return
	}
	ctxKey, err := hex.DecodeString(strings.TrimSpace(sess.CtxHex))
	if err != nil || len(ctxKey) != 16 || strings.TrimSpace(sess.SessionID) == "" {
		return
	}
	s.sessionID = strings.TrimSpace(sess.SessionID)
	s.ctxKey = ctxKey
	if sess.DeviceID != "" {
		s.cfg.DeviceID = sess.DeviceID
	}
	if sess.AppID != "" {
		s.cfg.AppID = sess.AppID
	}
	if sess.UserID != "" {
		s.cfg.UserID = sess.UserID
	}
}

func (s *SamsungEncryptedController) persistSessionLocked() error {
	if s.cfg.SessionFile == "" {
		return nil
	}
	dir := filepath.Dir(s.cfg.SessionFile)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	sess := encryptedSession{
		SessionID: s.sessionID,
		CtxHex:    strings.ToUpper(hex.EncodeToString(s.ctxKey)),
		DeviceID:  s.cfg.DeviceID,
		AppID:     s.cfg.AppID,
		UserID:    s.cfg.UserID,
	}
	data, err := json.MarshalIndent(sess, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.cfg.SessionFile, data, 0o600)
}

func (s *SamsungEncryptedController) clearSessionLocked() {
	s.sessionID = ""
	s.ctxKey = nil
	s.closeConnLocked()
	if s.cfg.SessionFile != "" {
		_ = os.Remove(s.cfg.SessionFile)
	}
}

// ClearSession removes the stored pairing session and closes the socket connection.
func (s *SamsungEncryptedController) ClearSession() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessionExpired = false
	s.clearSessionLocked()
}

func (s *SamsungEncryptedController) pairingBaseURL() string {
	return fmt.Sprintf("http://%s", net.JoinHostPort(s.cfg.Host, strconv.Itoa(s.cfg.PairingPort)))
}

func (s *SamsungEncryptedController) pairingStepURL(step int, extra string) string {
	q := url.Values{}
	q.Set("step", strconv.Itoa(step))
	q.Set("app_id", s.cfg.AppID)
	q.Set("device_id", s.cfg.DeviceID)
	u := fmt.Sprintf("%s/ws/pairing?%s", s.pairingBaseURL(), q.Encode())
	if extra != "" {
		u += "&" + extra
	}
	return u
}

// ShowPIN asks the TV to display its 4-digit pairing PIN overlay via CloudPINPage.
// When force is true and the PIN page is already running, it closes and re-opens it.
func (s *SamsungEncryptedController) ShowPIN(ctx context.Context, force bool) error {
	pinURL := s.pairingBaseURL() + "/ws/apps/CloudPINPage"

	running := false
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pinURL, nil)
	if err != nil {
		return err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("TV did not respond on port %d: %w", s.cfg.PairingPort, err)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	_ = resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("TV PIN service returned %s", resp.Status)
	}
	lower := strings.ToLower(string(body))
	if strings.Contains(lower, "<state>running</state>") {
		running = true
	}

	if running && !force {
		return nil
	}
	if running && force {
		_ = s.closePINPage(ctx)
		select {
		case <-time.After(250 * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	postReq, err := http.NewRequestWithContext(ctx, http.MethodPost, pinURL, strings.NewReader("pin4"))
	if err != nil {
		return err
	}
	postReq.Header.Set("Content-Type", "text/plain")
	postResp, err := s.client.Do(postReq)
	if err != nil {
		return fmt.Errorf("request PIN on TV: %w", err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(postResp.Body, 4096))
	_ = postResp.Body.Close()
	if postResp.StatusCode < 200 || postResp.StatusCode >= 300 {
		return fmt.Errorf("TV refused to show PIN (%s)", postResp.Status)
	}
	return nil
}

func (s *SamsungEncryptedController) closePINPage(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, s.pairingBaseURL()+"/ws/apps/CloudPINPage/run", nil)
	if err != nil {
		return err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	return nil
}

// PairWithPIN runs the 3-step SPC pairing handshake with the PIN shown on the TV,
// persists the derived session, and verifies the socket.io control channel.
func (s *SamsungEncryptedController) PairWithPIN(ctx context.Context, pin string) error {
	pin = strings.TrimSpace(pin)
	if pin == "" {
		return errors.New("enter the PIN shown on your TV")
	}

	// Step 0: initialize pairing session.
	req0, err := http.NewRequestWithContext(ctx, http.MethodGet, s.pairingStepURL(0, "type=1"), nil)
	if err != nil {
		return err
	}
	resp0, err := s.client.Do(req0)
	if err != nil {
		return fmt.Errorf("pairing step 0 failed: %w", err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp0.Body, 8192))
	_ = resp0.Body.Close()
	if resp0.StatusCode < 200 || resp0.StatusCode >= 300 {
		return fmt.Errorf("pairing step 0 rejected (%s)", resp0.Status)
	}

	// Step 1: exchange ServerHello / ClientHello encrypted under SHA1(PIN)[:16].
	hello, err := smartcrypto.GenerateServerHello(s.cfg.UserID, pin)
	if err != nil {
		return fmt.Errorf("generate server hello: %w", err)
	}
	step1Body, err := json.Marshal(map[string]any{
		"auth_Data": map[string]string{
			"auth_type":            "SPC",
			"GeneratorServerHello": hello.Hex,
		},
	})
	if err != nil {
		return err
	}
	req1, err := http.NewRequestWithContext(ctx, http.MethodPost, s.pairingStepURL(1, ""), bytes.NewReader(step1Body))
	if err != nil {
		return err
	}
	req1.Header.Set("Content-Type", "application/json")
	resp1, err := s.client.Do(req1)
	if err != nil {
		return fmt.Errorf("pairing step 1 failed: %w", err)
	}
	raw1, err := io.ReadAll(io.LimitReader(resp1.Body, 32768))
	_ = resp1.Body.Close()
	if err != nil {
		return fmt.Errorf("read pairing step 1 reply: %w", err)
	}
	if resp1.StatusCode < 200 || resp1.StatusCode >= 300 {
		return fmt.Errorf("pairing step 1 rejected (%s)", resp1.Status)
	}

	auth1, err := parsePairingAuthData(raw1)
	if err != nil {
		return fmt.Errorf("%w: %v", smartcrypto.ErrWrongPIN, err)
	}
	clientHelloHex := stringField(auth1, "GeneratorClientHello")
	requestID := stringField(auth1, "request_id")
	if clientHelloHex == "" {
		return smartcrypto.ErrWrongPIN
	}
	if requestID == "" {
		requestID = "0"
	}

	clientHello, err := smartcrypto.ParseClientHello(clientHelloHex, hello.Hash, hello.AESKey, s.cfg.UserID)
	if err != nil {
		return err
	}

	// Step 2: mutual acknowledgment and session_id retrieval.
	serverAck := smartcrypto.GenerateServerAcknowledge(clientHello.SKPrime)
	step2Body, err := json.Marshal(map[string]any{
		"auth_Data": map[string]string{
			"auth_type":    "SPC",
			"request_id":   requestID,
			"ServerAckMsg": serverAck,
		},
	})
	if err != nil {
		return err
	}
	req2, err := http.NewRequestWithContext(ctx, http.MethodPost, s.pairingStepURL(2, ""), bytes.NewReader(step2Body))
	if err != nil {
		return err
	}
	req2.Header.Set("Content-Type", "application/json")
	resp2, err := s.client.Do(req2)
	if err != nil {
		return fmt.Errorf("pairing step 2 failed: %w", err)
	}
	raw2, err := io.ReadAll(io.LimitReader(resp2.Body, 32768))
	_ = resp2.Body.Close()
	if err != nil {
		return fmt.Errorf("read pairing step 2 reply: %w", err)
	}
	if resp2.StatusCode < 200 || resp2.StatusCode >= 300 {
		return fmt.Errorf("pairing step 2 rejected (%s)", resp2.Status)
	}
	if strings.Contains(strings.ToLower(string(raw2)), "secure-mode") {
		return errors.New("TV requested unsupported secure-mode pairing")
	}

	auth2, err := parsePairingAuthData(raw2)
	if err != nil {
		return fmt.Errorf("parse pairing step 2 reply: %w", err)
	}
	clientAck := stringField(auth2, "ClientAckMsg")
	sessionID := stringField(auth2, "session_id")
	if clientAck == "" || sessionID == "" {
		return errors.New("TV did not return a session ID")
	}
	if !smartcrypto.VerifyClientAcknowledge(clientAck, clientHello.SKPrime) {
		return smartcrypto.ErrInvalidAck
	}

	// Best-effort close of the on-screen PIN dialog.
	_ = s.closePINPage(ctx)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeConnLocked()
	s.sessionID = sessionID
	s.ctxKey = append([]byte(nil), clientHello.Ctx...)
	s.sessionExpired = false
	_ = s.persistSessionLocked()

	if err := s.connectSocketLocked(ctx); err != nil {
		return fmt.Errorf("paired, but control channel on port %d failed: %w", s.cfg.SocketPort, err)
	}
	return nil
}

// Pair verifies an existing saved session or reports ErrPINRequired if no PIN pairing exists.
func (s *SamsungEncryptedController) Pair(ctx context.Context) error {
	return s.Verify(ctx)
}

// Verify confirms that a saved session exists and that the TV's socket.io control channel accepts connections.
func (s *SamsungEncryptedController) Verify(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessionExpired {
		return ErrSessionExpired
	}
	if !s.hasSessionLocked() {
		return ErrPINRequired
	}
	s.closeConnLocked()
	return s.connectSocketLocked(ctx)
}

func (s *SamsungEncryptedController) connectSocketLocked(ctx context.Context) error {
	if s.conn != nil {
		return nil
	}
	if s.sessionExpired {
		return ErrSessionExpired
	}
	if !s.hasSessionLocked() {
		return ErrPINRequired
	}

	handshakeURL := fmt.Sprintf("http://%s/socket.io/1/?t=%d",
		net.JoinHostPort(s.cfg.Host, strconv.Itoa(s.cfg.SocketPort)),
		time.Now().UnixMilli(),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, handshakeURL, nil)
	if err != nil {
		return err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("TV is not reachable on port %d (%w)", s.cfg.SocketPort, err)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	if err != nil {
		return fmt.Errorf("read socket.io handshake: %w", err)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		s.sessionExpired = true
		s.clearSessionLocked()
		return ErrSessionExpired
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("socket.io handshake rejected (%s)", resp.Status)
	}

	sid := strings.TrimSpace(strings.SplitN(string(body), ":", 2)[0])
	if sid == "" {
		return errors.New("socket.io handshake returned empty session ID")
	}

	wsURL := fmt.Sprintf("ws://%s/socket.io/1/websocket/%s",
		net.JoinHostPort(s.cfg.Host, strconv.Itoa(s.cfg.SocketPort)),
		url.PathEscape(sid),
	)
	conn, _, err := s.dialer.DialContext(ctx, wsURL, nil)
	if err != nil {
		return fmt.Errorf("connect socket.io websocket: %w", err)
	}

	if err := s.writeText(ctx, conn, "1::/com.samsung.companion"); err != nil {
		_ = conn.Close()
		return fmt.Errorf("join samsung companion namespace: %w", err)
	}

	// Give the TV a brief settle window and catch any immediate rejection (socket.io 7:: error or close).
	_ = conn.SetReadDeadline(time.Now().Add(socketIOConnectSettle))
	for {
		_, msg, readErr := conn.ReadMessage()
		if readErr != nil {
			var ne net.Error
			if errors.As(readErr, &ne) && ne.Timeout() {
				break
			}
			_ = conn.Close()
			return fmt.Errorf("socket.io connection closed by TV: %w", readErr)
		}
		text := string(msg)
		if isSessionErrorFrame(text) {
			_ = conn.Close()
			s.sessionExpired = true
			s.clearSessionLocked()
			return ErrSessionExpired
		}
		if text == "2::" {
			_ = s.writeText(ctx, conn, "2::")
		}
		if strings.HasPrefix(text, "1::/com.samsung.companion") {
			break
		}
	}
	_ = conn.SetReadDeadline(time.Time{})

	s.conn = conn
	go s.readLoop(conn)
	return nil
}

func (s *SamsungEncryptedController) readLoop(conn *websocket.Conn) {
	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			s.mu.Lock()
			if s.conn == conn {
				s.closeConnLocked()
			}
			s.mu.Unlock()
			return
		}
		text := string(msg)
		switch {
		case text == "2::":
			_ = s.writeText(context.Background(), conn, "2::")
		case strings.HasPrefix(text, "0::"):
			s.mu.Lock()
			if s.conn == conn {
				s.closeConnLocked()
			}
			s.mu.Unlock()
			return
		case isSessionErrorFrame(text):
			s.mu.Lock()
			s.sessionExpired = true
			s.clearSessionLocked()
			s.mu.Unlock()
			return
		}
	}
}

func isSessionErrorFrame(msg string) bool {
	if strings.HasPrefix(msg, "7::") {
		return true
	}
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "session_expired") ||
		strings.Contains(lower, "session expired") ||
		strings.Contains(lower, "invalid session") ||
		strings.Contains(lower, "unauthorized")
}

func (s *SamsungEncryptedController) writeText(ctx context.Context, conn *websocket.Conn, payload string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	deadline := time.Now().Add(defaultWriteTimeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = conn.SetWriteDeadline(deadline)
	defer func() { _ = conn.SetWriteDeadline(time.Time{}) }()
	return conn.WriteMessage(websocket.TextMessage, []byte(payload))
}

func (s *SamsungEncryptedController) SendKey(ctx context.Context, key Key) error {
	if !ValidKey(key) {
		return fmt.Errorf("unsupported key: %q", key)
	}
	if key == KeyPower {
		return orsayPower(ctx, &s.power, func(ctx context.Context, code string) error {
			return s.sendCode(ctx, KeyPower, code)
		}, s.stillAlive)
	}
	return s.sendCode(ctx, key, OrsayKeyCode(key))
}

// LastPowerNote describes how the last Power press ended.
func (s *SamsungEncryptedController) LastPowerNote() string { return s.power.LastPowerNote() }

func (s *SamsungEncryptedController) stillAlive() bool {
	s.mu.Lock()
	open := s.conn != nil
	s.mu.Unlock()
	return open && tvStillAnswers(s.cfg.Host, s.cfg.SocketPort)
}

func (s *SamsungEncryptedController) sendCode(ctx context.Context, key Key, code string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.connectSocketLocked(ctx); err != nil {
		if key == KeyPower && s.cfg.MAC != "" {
			if wolErr := SendWakeOnLAN(s.cfg.MAC); wolErr == nil {
				return nil
			}
		}
		return orsayConnectError(key, err)
	}

	frame, err := smartcrypto.FormatKeyCommand(s.ctxKey, s.sessionID, s.cfg.AppID, code)
	if err != nil {
		return fmt.Errorf("encrypt key %s: %w", key, err)
	}

	if err := s.writeText(ctx, s.conn, frame); err != nil {
		// Reconnect once if the TV closed an idle socket.io connection.
		s.closeConnLocked()
		if connErr := s.connectSocketLocked(ctx); connErr != nil {
			return connErr
		}
		if retryErr := s.writeText(ctx, s.conn, frame); retryErr != nil {
			s.closeConnLocked()
			return fmt.Errorf("send encrypted key %s: %w", key, retryErr)
		}
	}
	return nil
}

// LaunchApp launches a DIAL app (YouTube, Netflix, ...).
func (s *SamsungEncryptedController) LaunchApp(ctx context.Context, app App, opts LaunchOptions) error {
	if app.DIAL == "" {
		return ErrAppLaunchUnsupported
	}
	return s.yt.LaunchApp(ctx, app.DIAL, opts)
}

// DIALAppURL returns the DIAL Application-URL used for YouTube, "" when not resolved yet.
func (s *SamsungEncryptedController) DIALAppURL() string { return s.yt.AppURL() }

// SetDIALAppURL records a DIAL Application-URL found at select/pair time.
func (s *SamsungEncryptedController) SetDIALAppURL(u string) { s.yt.SetAppURL(u) }

func (s *SamsungEncryptedController) closeConnLocked() {
	if s.conn != nil {
		_ = s.conn.Close()
		s.conn = nil
	}
}

func (s *SamsungEncryptedController) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeConnLocked()
	return nil
}

// parsePairingAuthData handles both {"auth_data":"{...}"} (stringified JSON, as returned by H/J TVs)
// and {"auth_data":{...}} / {"auth_Data":{...}}.
func parsePairingAuthData(raw []byte) (map[string]any, error) {
	var outer map[string]any
	if err := json.Unmarshal(raw, &outer); err != nil {
		return nil, err
	}
	var field any
	for _, k := range []string{"auth_data", "auth_Data"} {
		if v, ok := outer[k]; ok {
			field = v
			break
		}
	}
	if field == nil {
		return nil, errors.New("missing auth_data in TV reply")
	}
	switch v := field.(type) {
	case string:
		var inner map[string]any
		if err := json.Unmarshal([]byte(v), &inner); err != nil {
			return nil, fmt.Errorf("invalid auth_data JSON string: %w", err)
		}
		return inner, nil
	case map[string]any:
		return v, nil
	default:
		return nil, fmt.Errorf("unexpected auth_data type %T", field)
	}
}

func stringField(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case float64:
		return strconv.FormatInt(int64(x), 10)
	case json.Number:
		return x.String()
	default:
		return strings.TrimSpace(fmt.Sprint(x))
	}
}

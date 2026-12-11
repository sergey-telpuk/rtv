package tv

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

const (
	defaultLegacyPort    = 55000
	defaultLegacyApp     = "iphone..iapp.samsung"
	defaultLegacyKeyApp  = "iphone.iapp.samsung"
	defaultLegacyTimeout = 5 * time.Second
	legacyPairWait       = 45 * time.Second
	maxLegacyFrameBytes  = 4096
)

var (
	// ErrLegacyDenied is returned when the user chooses Deny on a legacy port 55000 TV (0x64 0x00 0x00 0x00).
	ErrLegacyDenied = errors.New("samsung legacy tv denied access")
	// ErrLegacyTimeout is returned when the legacy TV times out or cancels pairing (0x65 0x00 or deadline).
	ErrLegacyTimeout = errors.New("samsung legacy tv pairing timed out")
)

// SamsungLegacyConfig configures the legacy Samsung Smart TV TCP remote driver (port 55000, C/D/E/F/H Orsay series).
type SamsungLegacyConfig struct {
	Host       string
	Port       int
	AppName    string
	LocalIP    string
	MAC        string
	DIALAppURL string
	// ResolveDIAL finds the DIAL Application-URL on the first launch when DIALAppURL is empty.
	ResolveDIAL DIALResolver
	// OnDIALResolved is called when a launch learns a (new) DIAL Application-URL.
	OnDIALResolved func(appURL string)
	Timeout        time.Duration
	PairTimeout    time.Duration
}

// LegacyFrame is a single framed reply read from TCP port 55000.
type LegacyFrame struct {
	Header     byte   `json:"header"`
	App        string `json:"app"`
	Payload    []byte `json:"-"`
	RawHex     string `json:"rawHex"`
	PayloadHex string `json:"payloadHex"`
	Outcome    string `json:"outcome,omitempty"`
	Meaning    string `json:"meaning"`
}

// LegacyHandshake captures a port 55000 auth handshake for diagnostics.
type LegacyHandshake struct {
	Port    int           `json:"port"`
	Open    bool          `json:"open"`
	Outcome string        `json:"outcome"`
	Frames  []LegacyFrame `json:"frames,omitempty"`
	Error   string        `json:"error,omitempty"`
}

// SamsungLegacyController controls pre-Tizen Samsung Smart TVs (C/D/E/F/H Orsay) via TCP port 55000
// and launches YouTube via DIAL.
type SamsungLegacyController struct {
	cfg           SamsungLegacyConfig
	explicitLocal bool
	yt            *dialLauncher
	power         powerNote

	cancelMu   sync.Mutex
	cancelPair context.CancelFunc

	mu            sync.Mutex
	conn          net.Conn
	lastHandshake *LegacyHandshake
	lastPair      []RemoteAttempt
}

// NewSamsungLegacyController creates a legacy Samsung Smart TV controller.
func NewSamsungLegacyController(cfg SamsungLegacyConfig) (*SamsungLegacyController, error) {
	if strings.TrimSpace(cfg.Host) == "" {
		return nil, errors.New("samsung legacy tv host is required")
	}
	if cfg.Port == 0 {
		cfg.Port = defaultLegacyPort
	}
	if cfg.AppName == "" {
		cfg.AppName = defaultSamsungAppName
	}
	explicitLocal := strings.TrimSpace(cfg.LocalIP) != ""
	if !explicitLocal {
		cfg.LocalIP = "127.0.0.1"
	}
	if cfg.MAC == "" {
		cfg.MAC = "00-00-00-00-00-00"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultLegacyTimeout
	}
	if cfg.PairTimeout <= 0 {
		cfg.PairTimeout = legacyPairWait
	}
	return &SamsungLegacyController{
		cfg:           cfg,
		explicitLocal: explicitLocal,
		yt:            newDIALLauncher(cfg.Host, cfg.DIALAppURL, cfg.ResolveDIAL, cfg.OnDIALResolved),
	}, nil
}

func (l *SamsungLegacyController) Name() string {
	return fmt.Sprintf("samsung_legacy (%s:%d)", l.cfg.Host, l.cfg.Port)
}

// PairTrace returns the attempts recorded by the last Pair call.
func (l *SamsungLegacyController) PairTrace() []RemoteAttempt {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]RemoteAttempt, len(l.lastPair))
	copy(out, l.lastPair)
	return out
}

// LastHandshake returns a copy of the last port 55000 auth handshake.
func (l *SamsungLegacyController) LastHandshake() *LegacyHandshake {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lastHandshake == nil {
		return nil
	}
	cp := *l.lastHandshake
	cp.Frames = append([]LegacyFrame(nil), l.lastHandshake.Frames...)
	return &cp
}

func (l *SamsungLegacyController) localIPFor(conn net.Conn) string {
	if l.explicitLocal {
		return l.cfg.LocalIP
	}
	if ta, ok := conn.LocalAddr().(*net.TCPAddr); ok && ta.IP != nil && !ta.IP.IsUnspecified() {
		return ta.IP.String()
	}
	return l.cfg.LocalIP
}

func (l *SamsungLegacyController) dial(ctx context.Context) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: l.cfg.Timeout}
	addr := net.JoinHostPort(l.cfg.Host, fmt.Sprintf("%d", l.cfg.Port))
	return dialer.DialContext(ctx, "tcp", addr)
}

// Pair dials port 55000, sends the legacy auth packet, and reads replies until the TV answers
// allowed (0x64 0x00 0x01 0x00), denied (0x64 0x00 0x00 0x00), or timeout/cancelled (0x65 0x00).
// On 0x0A 0x00 (waiting for the user to press Allow on the TV) it keeps reading up to 45s.
func (l *SamsungLegacyController) Pair(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	l.cancelMu.Lock()
	l.cancelPair = cancel
	l.cancelMu.Unlock()

	l.mu.Lock()
	defer l.mu.Unlock()
	l.closeConnLocked()

	start := time.Now()
	addr := net.JoinHostPort(l.cfg.Host, fmt.Sprintf("%d", l.cfg.Port))
	conn, err := l.dial(ctx)
	if err != nil {
		hs := LegacyHandshake{Port: l.cfg.Port, Open: false, Outcome: OutcomeRefused, Error: err.Error()}
		l.lastHandshake = &hs
		att := RemoteAttempt{
			Endpoint:  "tcp:" + addr,
			Outcome:   classifyDialError(err, false),
			Detail:    err.Error(),
			ElapsedMS: time.Since(start).Milliseconds(),
		}
		l.lastPair = []RemoteAttempt{att}
		return &PairError{Kind: att.Outcome, Attempts: l.lastPair}
	}

	hs, err := l.authenticateConn(ctx, conn, l.cfg.PairTimeout, false)
	l.lastHandshake = &hs
	l.lastPair = []RemoteAttempt{handshakeToAttempt(addr, hs, time.Since(start))}
	if err != nil {
		_ = conn.Close()
		return err
	}
	l.conn = conn
	return nil
}

func (l *SamsungLegacyController) SendKey(ctx context.Context, key Key) error {
	if !ValidKey(key) {
		return fmt.Errorf("unsupported key: %q", key)
	}
	if key == KeyPower {
		return orsayPower(ctx, &l.power, func(ctx context.Context, code string) error {
			return l.sendCode(ctx, KeyPower, code)
		}, l.stillAlive)
	}
	return l.sendCode(ctx, key, OrsayKeyCode(key))
}

// LastPowerNote describes how the last Power press ended.
func (l *SamsungLegacyController) LastPowerNote() string { return l.power.LastPowerNote() }

func (l *SamsungLegacyController) stillAlive() bool {
	l.mu.Lock()
	open := l.conn != nil && l.connAliveLocked()
	l.mu.Unlock()
	return open && tvStillAnswers(l.cfg.Host, l.cfg.Port)
}

func (l *SamsungLegacyController) sendCode(ctx context.Context, key Key, code string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if err := l.ensureConnLocked(ctx); err != nil {
		return orsayConnectError(key, err)
	}
	if err := l.writeCodeLocked(ctx, code); err != nil {
		// Reconnect once if the TV closed the idle socket.
		l.closeConnLocked()
		if connErr := l.ensureConnLocked(ctx); connErr != nil {
			return connErr
		}
		if retryErr := l.writeCodeLocked(ctx, code); retryErr != nil {
			l.closeConnLocked()
			return retryErr
		}
	}
	return nil
}

func (l *SamsungLegacyController) ensureConnLocked(ctx context.Context) error {
	if l.conn != nil {
		if l.connAliveLocked() {
			return nil
		}
		l.closeConnLocked()
	}

	conn, err := l.dial(ctx)
	if err != nil {
		return fmt.Errorf("connect to legacy samsung tv at %s:%d: %w", l.cfg.Host, l.cfg.Port, err)
	}
	hs, err := l.authenticateConn(ctx, conn, l.cfg.Timeout, false)
	l.lastHandshake = &hs
	if err != nil {
		_ = conn.Close()
		return err
	}
	l.conn = conn
	return nil
}

// connAliveLocked drains any pending ACK bytes and checks for remote FIN/EOF so a key is not
// written into a half-closed socket after the TV drops an idle connection.
func (l *SamsungLegacyController) connAliveLocked() bool {
	buf := make([]byte, 256)
	for i := 0; i < 4; i++ {
		_ = l.conn.SetReadDeadline(time.Now().Add(2 * time.Millisecond))
		_, err := l.conn.Read(buf)
		if err == nil {
			continue
		}
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			_ = l.conn.SetReadDeadline(time.Time{})
			return true
		}
		return false
	}
	_ = l.conn.SetReadDeadline(time.Time{})
	return true
}

func (l *SamsungLegacyController) writeCodeLocked(ctx context.Context, code string) error {
	deadline := time.Now().Add(l.cfg.Timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = l.conn.SetWriteDeadline(deadline)
	defer func() { _ = l.conn.SetWriteDeadline(time.Time{}) }()
	if _, err := l.conn.Write(buildLegacyKeyCodePacket(code)); err != nil {
		return fmt.Errorf("write legacy key packet (%s): %w", code, err)
	}
	return nil
}

func (l *SamsungLegacyController) authenticateConn(ctx context.Context, conn net.Conn, wait time.Duration, stopOnWaiting bool) (LegacyHandshake, error) {
	hs := LegacyHandshake{Port: l.cfg.Port, Open: true}

	stopCancel := context.AfterFunc(ctx, func() {
		_ = conn.SetDeadline(time.Now())
	})
	defer stopCancel()

	writeDeadline := time.Now().Add(l.cfg.Timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(writeDeadline) {
		writeDeadline = d
	}
	_ = conn.SetWriteDeadline(writeDeadline)
	authPacket := buildLegacyAuthPacket(l.localIPFor(conn), l.cfg.MAC, l.cfg.AppName)
	if _, err := conn.Write(authPacket); err != nil {
		hs.Outcome = OutcomeError
		hs.Error = fmt.Sprintf("write legacy auth packet: %v", err)
		return hs, fmt.Errorf("write legacy auth packet: %w", err)
	}
	_ = conn.SetWriteDeadline(time.Time{})

	if wait <= 0 {
		wait = l.cfg.Timeout
	}
	readDeadline := time.Now().Add(wait)
	if d, ok := ctx.Deadline(); ok && d.Before(readDeadline) {
		readDeadline = d
	}
	_ = conn.SetReadDeadline(readDeadline)
	defer func() { _ = conn.SetReadDeadline(time.Time{}) }()

	sawWaiting := false
	for i := 0; i < 16; i++ {
		frame, err := readLegacyFrame(conn)
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() || ctx.Err() != nil {
				hs.Outcome = OutcomeTimeout
				hs.Error = err.Error()
				if sawWaiting {
					return hs, fmt.Errorf("%w: no Allow answer received before deadline", ErrLegacyTimeout)
				}
				return hs, fmt.Errorf("%w: %v", ErrLegacyTimeout, err)
			}
			hs.Outcome = OutcomeClosed
			hs.Error = err.Error()
			if sawWaiting {
				return hs, fmt.Errorf("%w: TV closed connection while waiting (%v)", ErrLegacyTimeout, err)
			}
			return hs, fmt.Errorf("read legacy auth reply: %w", err)
		}

		hs.Frames = append(hs.Frames, frame)
		switch frame.Outcome {
		case "allowed":
			hs.Outcome = "allowed"
			return hs, nil
		case "denied":
			hs.Outcome = "denied"
			hs.Error = ErrLegacyDenied.Error()
			return hs, ErrLegacyDenied
		case "timeout":
			hs.Outcome = "timeout"
			hs.Error = ErrLegacyTimeout.Error()
			return hs, ErrLegacyTimeout
		case "waiting":
			sawWaiting = true
			hs.Outcome = "waiting"
			if stopOnWaiting {
				return hs, nil
			}
		}
	}

	hs.Outcome = OutcomeError
	hs.Error = "unexpected legacy auth replies without verdict"
	return hs, errors.New(hs.Error)
}

// Verify checks that the legacy TV is reachable and explicitly replies "allowed" without waiting
// for an interactive 45s pairing window.
func (l *SamsungLegacyController) Verify(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.conn != nil && l.connAliveLocked() {
		return nil
	}
	l.closeConnLocked()
	conn, err := l.dial(ctx)
	if err != nil {
		return fmt.Errorf("connect to legacy samsung tv at %s:%d: %w", l.cfg.Host, l.cfg.Port, err)
	}
	hs, err := l.authenticateConn(ctx, conn, l.cfg.Timeout, true)
	l.lastHandshake = &hs
	if err != nil {
		_ = conn.Close()
		return err
	}
	if hs.Outcome != "allowed" {
		_ = conn.Close()
		return fmt.Errorf("legacy TV requires Allow approval on screen (state: %s)", hs.Outcome)
	}
	l.conn = conn
	return nil
}

// ProbeLegacyHandshake connects to port 55000, sends the auth packet, and captures the initial
// reply frame(s) and their interpretation without blocking for the full 45s pairing window.
func ProbeLegacyHandshake(ctx context.Context, cfg SamsungLegacyConfig) LegacyHandshake {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 3 * time.Second
	}
	ctrl, err := NewSamsungLegacyController(cfg)
	if err != nil {
		return LegacyHandshake{Port: defaultLegacyPort, Open: false, Outcome: OutcomeError, Error: err.Error()}
	}
	conn, err := ctrl.dial(ctx)
	if err != nil {
		return LegacyHandshake{Port: ctrl.cfg.Port, Open: false, Outcome: classifyDialError(err, false), Error: err.Error()}
	}
	defer func() { _ = conn.Close() }()
	hs, _ := ctrl.authenticateConn(ctx, conn, cfg.Timeout, true)
	return hs
}

// LaunchApp launches YouTube on legacy Samsung TVs via DIAL.
func (l *SamsungLegacyController) LaunchApp(ctx context.Context, app App, opts LaunchOptions) error {
	if app.DIAL == "" {
		return ErrAppLaunchUnsupported
	}
	return l.yt.LaunchApp(ctx, app.DIAL, opts)
}

// DIALAppURL returns the DIAL Application-URL used for YouTube, "" when not resolved yet.
func (l *SamsungLegacyController) DIALAppURL() string { return l.yt.AppURL() }

// SetDIALAppURL records a DIAL Application-URL found at select/pair time.
func (l *SamsungLegacyController) SetDIALAppURL(u string) { l.yt.SetAppURL(u) }

func (l *SamsungLegacyController) closeConnLocked() {
	if l.conn != nil {
		_ = l.conn.Close()
		l.conn = nil
	}
}

func (l *SamsungLegacyController) Close() error {
	l.cancelMu.Lock()
	if l.cancelPair != nil {
		l.cancelPair()
	}
	l.cancelMu.Unlock()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closeConnLocked()
	return nil
}

func buildLegacyAuthPacket(localIP, mac, remoteName string) []byte {
	var payload bytes.Buffer
	payload.Write([]byte{0x64, 0x00})
	writeLengthPrefixed(&payload, base64.StdEncoding.EncodeToString([]byte(localIP)))
	writeLengthPrefixed(&payload, base64.StdEncoding.EncodeToString([]byte(mac)))
	writeLengthPrefixed(&payload, base64.StdEncoding.EncodeToString([]byte(remoteName)))
	return wrapLegacyFrame(defaultLegacyApp, payload.Bytes())
}

func buildLegacyKeyPacket(key Key) []byte { return buildLegacyKeyCodePacket(OrsayKeyCode(key)) }

func buildLegacyKeyCodePacket(code string) []byte {
	var payload bytes.Buffer
	payload.Write([]byte{0x00, 0x00, 0x00})
	writeLengthPrefixed(&payload, base64.StdEncoding.EncodeToString([]byte(code)))
	return wrapLegacyFrame(defaultLegacyKeyApp, payload.Bytes())
}

func wrapLegacyFrame(appString string, payload []byte) []byte {
	var frame bytes.Buffer
	frame.WriteByte(0x00)
	writeLengthPrefixed(&frame, appString)
	_ = binary.Write(&frame, binary.LittleEndian, uint16(len(payload)))
	frame.Write(payload)
	return frame.Bytes()
}

func writeLengthPrefixed(buf *bytes.Buffer, s string) {
	_ = binary.Write(buf, binary.LittleEndian, uint16(len(s)))
	buf.WriteString(s)
}

func readLegacyFrame(r io.Reader) (LegacyFrame, error) {
	var hdr [3]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return LegacyFrame{}, err
	}
	appLen := int(binary.LittleEndian.Uint16(hdr[1:3]))
	if appLen > maxLegacyFrameBytes {
		return LegacyFrame{}, fmt.Errorf("legacy frame app string too large: %d", appLen)
	}
	appBytes := make([]byte, appLen)
	if _, err := io.ReadFull(r, appBytes); err != nil {
		return LegacyFrame{}, err
	}
	var pLenBuf [2]byte
	if _, err := io.ReadFull(r, pLenBuf[:]); err != nil {
		return LegacyFrame{}, err
	}
	payloadLen := int(binary.LittleEndian.Uint16(pLenBuf[:]))
	if payloadLen > maxLegacyFrameBytes {
		return LegacyFrame{}, fmt.Errorf("legacy frame payload too large: %d", payloadLen)
	}
	payload := make([]byte, payloadLen)
	if _, err := io.ReadFull(r, payload); err != nil {
		return LegacyFrame{}, err
	}

	raw := make([]byte, 0, 3+appLen+2+payloadLen)
	raw = append(raw, hdr[:]...)
	raw = append(raw, appBytes...)
	raw = append(raw, pLenBuf[:]...)
	raw = append(raw, payload...)

	outcome, meaning := interpretLegacyPayload(payload)
	return LegacyFrame{
		Header:     hdr[0],
		App:        string(appBytes),
		Payload:    payload,
		RawHex:     formatHexBytes(raw),
		PayloadHex: formatHexBytes(payload),
		Outcome:    outcome,
		Meaning:    meaning,
	}, nil
}

// interpretLegacyPayload decodes the Samsung port 55000 auth reply payload:
// 0x64 0x00 0x01 0x00 = allowed; 0x64 0x00 0x00 0x00 = denied;
// 0x0A 0x00 ... = waiting for Allow on TV; 0x65 0x00 = timeout/cancelled.
func interpretLegacyPayload(payload []byte) (outcome, meaning string) {
	switch {
	case len(payload) >= 4 && payload[0] == 0x64 && payload[1] == 0x00 && payload[2] == 0x01 && payload[3] == 0x00:
		return "allowed", "allowed (0x64 0x00 0x01 0x00)"
	case len(payload) >= 4 && payload[0] == 0x64 && payload[1] == 0x00 && payload[2] == 0x00 && payload[3] == 0x00:
		return "denied", "denied (0x64 0x00 0x00 0x00)"
	case len(payload) >= 2 && payload[0] == 0x0A && payload[1] == 0x00:
		return "waiting", "waiting for user to press Allow on TV (0x0A 0x00)"
	case len(payload) >= 2 && payload[0] == 0x65 && payload[1] == 0x00:
		return "timeout", "timeout/cancelled on TV (0x65 0x00)"
	default:
		return "", fmt.Sprintf("unrecognized payload (%d bytes)", len(payload))
	}
}

func formatHexBytes(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	var sb strings.Builder
	for i, v := range b {
		if i > 0 {
			sb.WriteByte(' ')
		}
		fmt.Fprintf(&sb, "%02x", v)
	}
	return sb.String()
}

func handshakeToAttempt(addr string, hs LegacyHandshake, elapsed time.Duration) RemoteAttempt {
	outcome := hs.Outcome
	switch outcome {
	case "allowed":
		outcome = OutcomeConnected
	case "denied":
		outcome = OutcomeUnauthorized
	case "timeout":
		outcome = OutcomeTimeout
	case "waiting":
		outcome = OutcomeSilent
	}
	var events []string
	for _, f := range hs.Frames {
		events = append(events, fmt.Sprintf("[%s] payload=%s (%s)", f.App, f.PayloadHex, f.Meaning))
	}
	return RemoteAttempt{
		Endpoint:  "tcp:" + addr,
		Outcome:   outcome,
		Detail:    hs.Error,
		Events:    events,
		ElapsedMS: elapsed.Milliseconds(),
	}
}

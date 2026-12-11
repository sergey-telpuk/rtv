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
	"time"
)

const (
	defaultLegacyPort    = 55000
	defaultLegacyApp     = "iphone..iapp.samsung"
	defaultLegacyTimeout = 5 * time.Second
	legacyPairWait       = 40 * time.Second
)

// SamsungLegacyConfig configures the legacy Samsung Smart TV TCP remote driver (port 55000, C/D/E/F series).
type SamsungLegacyConfig struct {
	Host    string
	Port    int
	AppName string
	LocalIP string
	MAC     string
	Timeout time.Duration
}

// SamsungLegacyController controls older pre-Tizen Samsung Smart TVs via TCP port 55000.
type SamsungLegacyController struct {
	cfg SamsungLegacyConfig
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
	if cfg.LocalIP == "" {
		cfg.LocalIP = "127.0.0.1"
	}
	if cfg.MAC == "" {
		cfg.MAC = "00-00-00-00-00-00"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultLegacyTimeout
	}
	return &SamsungLegacyController{cfg: cfg}, nil
}

func (l *SamsungLegacyController) Name() string {
	return fmt.Sprintf("samsung_legacy (%s:%d)", l.cfg.Host, l.cfg.Port)
}

func (l *SamsungLegacyController) SendKey(ctx context.Context, key Key) error {
	if !ValidKey(key) {
		return fmt.Errorf("unsupported key: %q", key)
	}

	dialer := &net.Dialer{Timeout: l.cfg.Timeout}
	addr := net.JoinHostPort(l.cfg.Host, fmt.Sprintf("%d", l.cfg.Port))
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("connect to legacy samsung tv at %s: %w", addr, err)
	}
	defer func() { _ = conn.Close() }()

	deadline := time.Now().Add(l.cfg.Timeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = conn.SetDeadline(deadline)

	authPacket := buildLegacyAuthPacket(l.cfg.LocalIP, l.cfg.MAC, l.cfg.AppName)
	if _, err := conn.Write(authPacket); err != nil {
		return fmt.Errorf("write legacy auth packet: %w", err)
	}

	keyPacket := buildLegacyKeyPacket(key)
	if _, err := conn.Write(keyPacket); err != nil {
		return fmt.Errorf("write legacy key packet: %w", err)
	}

	return nil
}

// Pair sends the remote's auth packet and waits for the TV's explicit "allowed" reply
// (0x64 0x00 0x01 0x00). The TV shows an "Allow" prompt the first time.
func (l *SamsungLegacyController) Pair(ctx context.Context) error {
	dialer := &net.Dialer{Timeout: l.cfg.Timeout}
	addr := net.JoinHostPort(l.cfg.Host, fmt.Sprintf("%d", l.cfg.Port))
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return &PairError{Kind: OutcomeRefused, Attempts: []RemoteAttempt{{Endpoint: "tcp:" + addr, Outcome: OutcomeRefused, Detail: err.Error()}}}
	}
	defer func() { _ = conn.Close() }()
	deadline := time.Now().Add(legacyPairWait)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)
	if _, err := conn.Write(buildLegacyAuthPacket(l.cfg.LocalIP, l.cfg.MAC, l.cfg.AppName)); err != nil {
		return fmt.Errorf("write legacy auth packet: %w", err)
	}
	for {
		payload, err := readLegacyFrame(conn)
		if err != nil {
			kind := OutcomeClosed
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				kind = OutcomeTimeout
			}
			return &PairError{Kind: kind, Attempts: []RemoteAttempt{{Endpoint: "tcp:" + addr, Outcome: kind, Detail: err.Error()}}}
		}
		switch {
		case bytes.Equal(payload, []byte{0x64, 0x00, 0x01, 0x00}):
			return nil
		case bytes.Equal(payload, []byte{0x64, 0x00, 0x00, 0x00}):
			return &PairError{Kind: OutcomeUnauthorized, Attempts: []RemoteAttempt{{Endpoint: "tcp:" + addr, Outcome: OutcomeUnauthorized}}}
		case len(payload) > 0 && payload[0] == 0x65:
			return &PairError{Kind: OutcomeTimeout, Attempts: []RemoteAttempt{{Endpoint: "tcp:" + addr, Outcome: OutcomeTimeout}}}
		}
	}
}

// Verify checks that the legacy TV is reachable and explicitly replies "allowed".
func (l *SamsungLegacyController) Verify(ctx context.Context) error {
	return l.Pair(ctx)
}

func readLegacyFrame(r io.Reader) ([]byte, error) {
	header := make([]byte, 3)
	if _, err := io.ReadFull(r, header); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(r, make([]byte, binary.LittleEndian.Uint16(header[1:]))); err != nil {
		return nil, err
	}
	size := make([]byte, 2)
	if _, err := io.ReadFull(r, size); err != nil {
		return nil, err
	}
	payload := make([]byte, binary.LittleEndian.Uint16(size))
	_, err := io.ReadFull(r, payload)
	return payload, err
}

// LaunchApp is not available on the legacy port 55000 protocol, which only carries key codes.
func (l *SamsungLegacyController) LaunchApp(ctx context.Context, app App, opts LaunchOptions) error {
	return fmt.Errorf("%w (samsung_legacy only sends key codes)", ErrAppLaunchUnsupported)
}

func (l *SamsungLegacyController) Close() error {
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

func buildLegacyKeyPacket(key Key) []byte {
	var payload bytes.Buffer
	payload.Write([]byte{0x00, 0x00, 0x00})
	writeLengthPrefixed(&payload, base64.StdEncoding.EncodeToString([]byte(key)))
	return wrapLegacyFrame(defaultLegacyApp, payload.Bytes())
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

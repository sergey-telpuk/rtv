package tv

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

const (
	defaultLegacyPort    = 55000
	defaultLegacyApp     = "iphone..iapp.samsung"
	defaultLegacyTimeout = 5 * time.Second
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

// Pair sends the remote's auth packet, which makes the TV ask for permission the first time.
// The legacy protocol has no reliable answer, so success only means the TV took the packet.
func (l *SamsungLegacyController) Pair(ctx context.Context) error {
	dialer := &net.Dialer{Timeout: l.cfg.Timeout}
	addr := net.JoinHostPort(l.cfg.Host, fmt.Sprintf("%d", l.cfg.Port))
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("connect to legacy samsung tv at %s: %w", addr, err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(l.cfg.Timeout))
	if _, err := conn.Write(buildLegacyAuthPacket(l.cfg.LocalIP, l.cfg.MAC, l.cfg.AppName)); err != nil {
		return fmt.Errorf("write legacy auth packet: %w", err)
	}
	return nil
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

package tv

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	defaultSamsungAppName  = "RTV Telegram Bot"
	defaultSamsungTLSPort  = 8002
	defaultSamsungWSPort   = 8001
	defaultHandshakeWait   = 15 * time.Second
	defaultWriteTimeout    = 5 * time.Second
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
}

// SamsungController controls a Samsung Smart TV over the Tizen WebSocket API (ports 8001/8002).
type SamsungController struct {
	cfg    SamsungConfig
	dialer *websocket.Dialer

	mu    sync.Mutex
	conn  *websocket.Conn
	token string
}

type samsungEvent struct {
	Event string `json:"event"`
	Data  struct {
		Token string `json:"token"`
	} `json:"data"`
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

	dialer := cfg.Dialer
	if dialer == nil {
		dialer = &websocket.Dialer{
			HandshakeTimeout: cfg.HandshakeTimeout,
			// Samsung Smart TVs serve a self-signed certificate on port 8002.
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		}
	}

	token := strings.TrimSpace(cfg.Token)
	if token == "" && cfg.TokenFile != "" {
		if data, err := os.ReadFile(cfg.TokenFile); err == nil {
			token = strings.TrimSpace(string(data))
		}
	}

	return &SamsungController{
		cfg:    cfg,
		dialer: dialer,
		token:  token,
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

func (s *SamsungController) endpointURL(token string) string {
	scheme := "ws"
	if s.cfg.UseTLS {
		scheme = "wss"
	}
	q := url.Values{}
	q.Set("name", base64.StdEncoding.EncodeToString([]byte(s.cfg.AppName)))
	if token != "" {
		q.Set("token", token)
	}
	return fmt.Sprintf("%s://%s:%d/api/v2/channels/samsung.remote.control?%s",
		scheme, s.cfg.Host, s.cfg.Port, q.Encode())
}

func (s *SamsungController) connectLocked(ctx context.Context) error {
	if s.conn != nil {
		return nil
	}

	endpoint := s.endpointURL(s.token)
	conn, _, err := s.dialer.DialContext(ctx, endpoint, nil)
	if err != nil {
		return fmt.Errorf("connect to samsung tv at %s:%d: %w", s.cfg.Host, s.cfg.Port, err)
	}

	deadline := time.Now().Add(s.cfg.HandshakeTimeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = conn.SetReadDeadline(deadline)

	_, payload, err := conn.ReadMessage()
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("read samsung tv handshake: %w", err)
	}
	_ = conn.SetReadDeadline(time.Time{})

	var evt samsungEvent
	if err := json.Unmarshal(payload, &evt); err != nil {
		_ = conn.Close()
		return fmt.Errorf("decode samsung tv handshake: %w", err)
	}

	switch evt.Event {
	case "ms.channel.connect":
		if evt.Data.Token != "" && evt.Data.Token != s.token {
			s.token = evt.Data.Token
			_ = s.persistToken(s.token)
		}
		s.conn = conn
		return nil
	case "ms.channel.unauthorized":
		_ = conn.Close()
		return errors.New("samsung tv rejected connection: approve the prompt on the TV screen")
	case "ms.channel.timeOut":
		_ = conn.Close()
		return errors.New("samsung tv pairing timed out: approve the prompt on the TV screen and try again")
	default:
		_ = conn.Close()
		return fmt.Errorf("unexpected samsung tv handshake event: %q", evt.Event)
	}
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
			DataOfCmd:    string(key),
			Option:       "false",
			TypeOfRemote: "SendRemoteKey",
		},
	}

	deadline := time.Now().Add(defaultWriteTimeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = s.conn.SetWriteDeadline(deadline)
	defer func() { _ = s.conn.SetWriteDeadline(time.Time{}) }()

	if err := s.conn.WriteJSON(cmd); err != nil {
		return fmt.Errorf("send key %s: %w", key, err)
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

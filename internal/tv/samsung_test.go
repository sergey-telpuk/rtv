package tv

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func hostPort(t *testing.T, serverURL string) (string, int) {
	t.Helper()
	raw := strings.TrimPrefix(serverURL, "http://")
	raw = strings.TrimPrefix(raw, "https://")
	h, pStr, err := net.SplitHostPort(raw)
	if err != nil {
		t.Fatalf("split host/port %q: %v", raw, err)
	}
	p, err := strconv.Atoi(pStr)
	if err != nil {
		t.Fatalf("parse port %q: %v", pStr, err)
	}
	return h, p
}

func TestSamsungControllerPairingAndSendKey(t *testing.T) {
	upgrader := websocket.Upgrader{}

	var (
		mu             sync.Mutex
		receivedTokens []string
		receivedKeys   []string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		receivedTokens = append(receivedTokens, r.URL.Query().Get("token"))
		mu.Unlock()

		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()

		handshake := map[string]any{
			"event": "ms.channel.connect",
			"data": map[string]any{
				"token": "paired-token-999",
			},
		}
		if err := conn.WriteJSON(handshake); err != nil {
			return
		}

		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var cmd samsungKeyCommand
			if err := json.Unmarshal(msg, &cmd); err == nil {
				mu.Lock()
				receivedKeys = append(receivedKeys, cmd.Params.DataOfCmd)
				mu.Unlock()
			}
		}
	}))
	defer srv.Close()

	host, port := hostPort(t, srv.URL)
	tokenFile := filepath.Join(t.TempDir(), "tv_token")

	ctrl, err := NewSamsungController(SamsungConfig{
		Host:             host,
		Port:             port,
		UseTLS:           false,
		AppName:          "TestBot",
		TokenFile:        tokenFile,
		HandshakeTimeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewSamsungController: %v", err)
	}
	defer func() { _ = ctrl.Close() }()

	if err := ctrl.SendKey(context.Background(), KeyVolUp); err != nil {
		t.Fatalf("SendKey KeyVolUp: %v", err)
	}
	if err := ctrl.SendKey(context.Background(), KeyMute); err != nil {
		t.Fatalf("SendKey KeyMute: %v", err)
	}

	// Wait briefly for server goroutine to process frames.
	time.Sleep(50 * time.Millisecond)

	if ctrl.Token() != "paired-token-999" {
		t.Errorf("expected token paired-token-999, got %q", ctrl.Token())
	}

	saved, err := os.ReadFile(tokenFile)
	if err != nil {
		t.Fatalf("read persisted token: %v", err)
	}
	if strings.TrimSpace(string(saved)) != "paired-token-999" {
		t.Errorf("expected persisted token paired-token-999, got %q", string(saved))
	}

	// New controller instance should load the saved token and pass it on connect.
	ctrl2, err := NewSamsungController(SamsungConfig{
		Host:             host,
		Port:             port,
		UseTLS:           false,
		TokenFile:        tokenFile,
		HandshakeTimeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewSamsungController 2: %v", err)
	}
	defer func() { _ = ctrl2.Close() }()

	if err := ctrl2.SendKey(context.Background(), KeyHome); err != nil {
		t.Fatalf("SendKey KeyHome: %v", err)
	}
	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	if len(receivedTokens) != 2 || receivedTokens[0] != "" || receivedTokens[1] != "paired-token-999" {
		t.Errorf("unexpected tokens sent: %v", receivedTokens)
	}
	if len(receivedKeys) != 3 || receivedKeys[0] != "KEY_VOLUP" || receivedKeys[1] != "KEY_MUTE" || receivedKeys[2] != "KEY_HOME" {
		t.Errorf("unexpected keys received: %v", receivedKeys)
	}
}

func TestSamsungControllerUnauthorized(t *testing.T) {
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_ = conn.WriteJSON(map[string]any{"event": "ms.channel.unauthorized"})
	}))
	defer srv.Close()

	host, port := hostPort(t, srv.URL)
	ctrl, err := NewSamsungController(SamsungConfig{
		Host:             host,
		Port:             port,
		UseTLS:           false,
		HandshakeTimeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewSamsungController: %v", err)
	}
	defer func() { _ = ctrl.Close() }()

	err = ctrl.SendKey(context.Background(), KeyPower)
	if err == nil || !strings.Contains(err.Error(), "rejected") {
		t.Fatalf("expected unauthorized error, got %v", err)
	}
}

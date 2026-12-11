package tv

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net"
	"testing"
	"time"
)

func TestSamsungLegacyControllerSendKey(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp: %v", err)
	}
	defer func() { _ = ln.Close() }()

	received := make(chan []byte, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		data, _ := io.ReadAll(conn)
		received <- data
	}()

	tcpAddr := ln.Addr().(*net.TCPAddr)
	ctrl, err := NewSamsungLegacyController(SamsungLegacyConfig{
		Host:    "127.0.0.1",
		Port:    tcpAddr.Port,
		AppName: "TestRemote",
		Timeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewSamsungLegacyController: %v", err)
	}

	if err := ctrl.SendKey(context.Background(), KeyVolDown); err != nil {
		t.Fatalf("SendKey: %v", err)
	}

	select {
	case data := <-received:
		encodedKey := base64.StdEncoding.EncodeToString([]byte(KeyVolDown))
		if !bytes.Contains(data, []byte(encodedKey)) {
			t.Errorf("expected packet to contain base64 key %q", encodedKey)
		}
		if !bytes.Contains(data, []byte(defaultLegacyApp)) {
			t.Errorf("expected packet to contain legacy app header %q", defaultLegacyApp)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for legacy TCP packet")
	}
}

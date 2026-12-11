package tv

import (
	"context"
	"testing"
)

func TestMockControllerStateTransitions(t *testing.T) {
	ctrl := NewMockController()
	ctx := context.Background()

	if err := ctrl.SendKey(ctx, KeyVolUp); err != nil {
		t.Fatalf("KeyVolUp failed: %v", err)
	}
	if err := ctrl.SendKey(ctx, KeyMute); err != nil {
		t.Fatalf("KeyMute failed: %v", err)
	}
	if err := ctrl.SendKey(ctx, KeyChUp); err != nil {
		t.Fatalf("KeyChUp failed: %v", err)
	}
	if err := ctrl.SendKey(ctx, KeySource); err != nil {
		t.Fatalf("KeySource failed: %v", err)
	}
	if err := ctrl.SendKey(ctx, KeyPower); err != nil {
		t.Fatalf("KeyPower failed: %v", err)
	}

	st := ctrl.State()
	if st.Volume != 21 {
		t.Errorf("expected volume 21, got %d", st.Volume)
	}
	if !st.Muted {
		t.Errorf("expected muted=true")
	}
	if st.Channel != 2 {
		t.Errorf("expected channel 2, got %d", st.Channel)
	}
	if st.Source != "HDMI 1" {
		t.Errorf("expected source HDMI 1, got %q", st.Source)
	}
	if st.PowerOn {
		t.Errorf("expected power off after toggle")
	}
	if len(st.History) != 5 {
		t.Errorf("expected 5 keys in history, got %d", len(st.History))
	}
}

func TestMockControllerInvalidKeyAndClosed(t *testing.T) {
	ctrl := NewMockController()
	if err := ctrl.SendKey(context.Background(), Key("KEY_UNKNOWN")); err == nil {
		t.Fatalf("expected error for unsupported key")
	}

	if err := ctrl.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if err := ctrl.SendKey(context.Background(), KeyVolUp); err == nil {
		t.Fatalf("expected error after Close")
	}
}

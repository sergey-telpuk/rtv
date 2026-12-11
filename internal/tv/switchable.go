package tv

import (
	"context"
	"errors"
	"sync"
)

// ErrNoTV is returned by a SwitchableController before a TV has been chosen.
var ErrNoTV = errors.New("no TV selected yet: choose your TV first")

// Pairer is implemented by drivers that can pair with the TV ahead of the first key press.
type Pairer interface {
	Pair(ctx context.Context) error
}

// SwitchableController forwards to a driver that can be replaced at runtime, so the Android app
// can pick another TV without restarting.
type SwitchableController struct {
	mu    sync.RWMutex
	inner Controller
}

// NewSwitchableController returns a controller with no TV; Set chooses one.
func NewSwitchableController() *SwitchableController {
	return &SwitchableController{}
}

// Set replaces the current driver and closes the previous one.
func (s *SwitchableController) Set(c Controller) {
	s.mu.Lock()
	old := s.inner
	s.inner = c
	s.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
}

func (s *SwitchableController) current() (Controller, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.inner == nil {
		return nil, ErrNoTV
	}
	return s.inner, nil
}

func (s *SwitchableController) Name() string {
	c, err := s.current()
	if err != nil {
		return "none"
	}
	return c.Name()
}

func (s *SwitchableController) SendKey(ctx context.Context, key Key) error {
	c, err := s.current()
	if err != nil {
		return err
	}
	return c.SendKey(ctx, key)
}

func (s *SwitchableController) LaunchApp(ctx context.Context, app App, opts LaunchOptions) error {
	c, err := s.current()
	if err != nil {
		return err
	}
	return LaunchApp(ctx, c, app, opts)
}

// Pair pairs with the current TV when its driver supports pairing.
func (s *SwitchableController) Pair(ctx context.Context) error {
	c, err := s.current()
	if err != nil {
		return err
	}
	if p, ok := c.(Pairer); ok {
		return p.Pair(ctx)
	}
	return nil
}

func (s *SwitchableController) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inner == nil {
		return nil
	}
	err := s.inner.Close()
	s.inner = nil
	return err
}

// PairTracer is implemented by drivers that keep the attempts of their last Pair call.
type PairTracer interface {
	PairTrace() []RemoteAttempt
}

// EncryptedTV stands in for a 2014–2015 TV that no driver can control.
type EncryptedTV struct{}

func (EncryptedTV) Name() string                       { return "samsung_encrypted" }
func (EncryptedTV) SendKey(context.Context, Key) error { return ErrEncryptedTV }
func (EncryptedTV) Pair(context.Context) error         { return ErrEncryptedTV }
func (EncryptedTV) Close() error                       { return nil }

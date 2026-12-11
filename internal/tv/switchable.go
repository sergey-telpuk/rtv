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

// Verifier is implemented by drivers that can verify reachability and an authorized session
// without triggering an interactive pairing flow when no credentials exist.
type Verifier interface {
	Verify(ctx context.Context) error
}

// PINPairer is implemented by drivers for 2014–2015 Samsung H/J TVs that pair via a 4-digit PIN.
type PINPairer interface {
	ShowPIN(ctx context.Context, force bool) error
	PairWithPIN(ctx context.Context, pin string) error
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

// LastPowerNote explains the last Power press of the current TV, "" when its driver gives none.
func (s *SwitchableController) LastPowerNote() string {
	c, err := s.current()
	if err != nil {
		return ""
	}
	if n, ok := c.(PowerNoter); ok {
		return n.LastPowerNote()
	}
	return ""
}

// SendText types text into the focused input field of the current TV.
func (s *SwitchableController) SendText(ctx context.Context, text string, commit bool) error {
	c, err := s.current()
	if err != nil {
		return err
	}
	return SendText(ctx, c, text, commit)
}

// Capabilities reports what the current TV driver can do.
func (s *SwitchableController) Capabilities() Capabilities {
	c, err := s.current()
	if err != nil {
		return Capabilities{Text: TextUnsupported}
	}
	return CapabilitiesOf(c)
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

// Verify checks reachability and an authorized session on the current TV.
func (s *SwitchableController) Verify(ctx context.Context) error {
	c, err := s.current()
	if err != nil {
		return err
	}
	if v, ok := c.(Verifier); ok {
		return v.Verify(ctx)
	}
	if p, ok := c.(Pairer); ok {
		return p.Pair(ctx)
	}
	return nil
}

// ShowPIN asks a PIN-paired TV to show its 4-digit pairing PIN on screen.
func (s *SwitchableController) ShowPIN(ctx context.Context, force bool) error {
	c, err := s.current()
	if err != nil {
		return err
	}
	if p, ok := c.(PINPairer); ok {
		return p.ShowPIN(ctx, force)
	}
	return errors.New("PIN pairing is not supported by the selected TV")
}

// PairWithPIN completes PIN pairing on a 2014–2015 encrypted Samsung TV.
func (s *SwitchableController) PairWithPIN(ctx context.Context, pin string) error {
	c, err := s.current()
	if err != nil {
		return err
	}
	if p, ok := c.(PINPairer); ok {
		return p.PairWithPIN(ctx, pin)
	}
	return errors.New("PIN pairing is not supported by the selected TV")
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

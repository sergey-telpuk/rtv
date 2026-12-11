package tv

import (
	"context"
	"errors"
	"net"
	"strconv"
	"sync"
	"time"
)

// ErrPowerOnUnavailable explains why Power cannot wake a pre-Tizen Samsung TV.
var ErrPowerOnUnavailable = errors.New("This TV can't be turned on over the network. The TV looks switched off: use its own remote to turn it on")

// OrsayKeyCode maps a logical remote key to the key name 2010–2015 Samsung TVs (legacy port 55000
// and the encrypted 8000 channel) understand; other keys keep their standard KEY_* name.
func OrsayKeyCode(key Key) string {
	switch key {
	case KeyPower:
		// These TVs cannot be powered on over the network; KEY_POWEROFF switches them off reliably.
		return "KEY_POWEROFF"
	case KeyHome:
		// H-series TVs open Smart Hub on KEY_CONTENTS.
		return "KEY_CONTENTS"
	default:
		return string(key)
	}
}

// orsayConnectError turns a failed connection into a plain message when the user pressed Power on a
// TV that is off: the key cannot reach it and the TV cannot be woken without Wake-on-LAN.
func orsayConnectError(key Key, err error) error {
	if key != KeyPower || errors.Is(err, ErrPINRequired) || errors.Is(err, ErrSessionExpired) {
		return err
	}
	return ErrPowerOnUnavailable
}

const (
	// powerRetryDelay is how long the TV gets to react to KEY_POWEROFF before KEY_POWER is tried.
	powerRetryDelay = 1500 * time.Millisecond
	powerProbeTime  = 800 * time.Millisecond
)

// PowerNoter is implemented by drivers that explain what their last Power press did.
type PowerNoter interface {
	LastPowerNote() string
}

// powerNote keeps the outcome of the last Power sequence for the UI.
type powerNote struct {
	mu   sync.Mutex
	text string
}

func (p *powerNote) set(text string) {
	p.mu.Lock()
	p.text = text
	p.mu.Unlock()
}

// LastPowerNote describes how the last Power press ended, without claiming the TV switched off.
func (p *powerNote) LastPowerNote() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.text
}

// tvStillAnswers reports whether the TV accepts a TCP connection on its remote port.
func tvStillAnswers(host string, port int) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), powerProbeTime)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// orsayPower sends KEY_POWEROFF and, if the TV still answers 1.5 s later, KEY_POWER. alive reports
// whether the connection and the TV's remote port still respond.
func orsayPower(ctx context.Context, note *powerNote, send func(ctx context.Context, code string) error, alive func() bool) error {
	note.set("")
	if err := send(ctx, "KEY_POWEROFF"); err != nil {
		return err
	}
	if err := sleepCtx(ctx, powerRetryDelay); err != nil {
		return err
	}
	if !alive() {
		note.set("Sent power-off. The TV stopped answering, so it is probably switching off.")
		return nil
	}
	if err := send(ctx, "KEY_POWER"); err != nil {
		note.set("Sent power-off. The TV closed the connection afterwards, so it is probably switching off.")
		return nil
	}
	if err := sleepCtx(ctx, powerRetryDelay); err != nil {
		note.set("Sent power-off and power, but could not wait for the TV's reaction.")
		return nil
	}
	if !alive() {
		note.set("Sent power-off, then power. The TV stopped answering, so it is probably switching off.")
		return nil
	}
	note.set("Sent power-off and power, but the TV still answers. It may ignore power commands from the phone: use its own remote.")
	return nil
}

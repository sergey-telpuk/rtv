// Package timer runs the viewing timer: after the chosen time it stops the video on the TV, leaves
// YouTube and (optionally) switches the TV off. The state lives in the data directory, so a restarted
// backend resumes it.
package timer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/sergey-telpuk/rtv/internal/tv"
)

const (
	fileName       = "timer.json"
	maxMinutes     = 12 * 60
	returnPresses  = 4
	keyGap         = 700 * time.Millisecond
	keyTimeout     = 10 * time.Second
	staleAfterUnit = 10
)

// Mode selects what happens when the time is up.
type Mode string

const (
	// ModeStop pauses the video, leaves YouTube and then powers off if enabled.
	ModeStop Mode = "stop"
	// ModeSleep only powers the TV off.
	ModeSleep Mode = "sleep"
)

// Sender delivers keys to the TV.
type Sender interface {
	SendKey(ctx context.Context, key tv.Key) error
}

// Result describes the last finished timer.
type Result struct {
	EndedAtMs int64    `json:"endedAtMs"`
	Mode      Mode     `json:"mode"`
	Steps     []string `json:"steps"`
	Error     string   `json:"error,omitempty"`
	PowerNote string   `json:"powerNote,omitempty"`
	// Expired is set when the timer ran out while the backend was not running.
	Expired bool `json:"expired,omitempty"`
}

// State is the timer as the UI and the Android service see it.
type State struct {
	Active bool `json:"active"`
	// EndsAtMs and WarnAtMs are Unix milliseconds; WarnAtMs is 0 when no warning is planned.
	EndsAtMs    int64   `json:"endsAtMs"`
	WarnAtMs    int64   `json:"warnAtMs"`
	StartedAtMs int64   `json:"startedAtMs,omitempty"`
	Minutes     float64 `json:"minutes"`
	Mode        Mode    `json:"mode"`
	// Warned is set once the one-minute warning moment has passed.
	Warned bool `json:"warned"`
	// Firing is set while the end sequence is being sent to the TV.
	Firing   bool    `json:"firing"`
	PowerOff bool    `json:"powerOff"`
	Title    string  `json:"title,omitempty"`
	NowMs    int64   `json:"nowMs"`
	Last     *Result `json:"last,omitempty"`
}

// Event is published when the timer changes.
type Event struct {
	// Kind is started, warning, extended, cancelled or end.
	Kind  string
	State State
}

// Options configures a Manager.
type Options struct {
	Dir    string
	Sender Sender
	Logger *slog.Logger
	Now    func() time.Time
	// Unit is the length of one "minute"; time.Minute unless a debug scale is set.
	Unit time.Duration
	// PowerNote reports how the last Power press went.
	PowerNote func() string
}

// Manager owns the timer.
type Manager struct {
	opt  Options
	path string

	mu     sync.Mutex
	st     State
	subs   map[chan Event]struct{}
	wake   chan struct{}
	logger *slog.Logger
}

// New loads a persisted timer from opt.Dir.
func New(opt Options) *Manager {
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.Unit <= 0 {
		opt.Unit = time.Minute
	}
	logger := opt.Logger
	if logger == nil {
		logger = slog.Default()
	}
	m := &Manager{opt: opt, path: filepath.Join(opt.Dir, fileName), subs: map[chan Event]struct{}{}, wake: make(chan struct{}, 1), logger: logger}
	m.load()
	return m
}

func (m *Manager) load() {
	data, err := os.ReadFile(m.path)
	if err != nil {
		return
	}
	var st State
	if json.Unmarshal(data, &st) != nil {
		return
	}
	m.st.Last = st.Last
	if !st.Active {
		return
	}
	now := m.opt.Now().UnixMilli()
	if now-st.EndsAtMs > int64(staleAfterUnit)*m.opt.Unit.Milliseconds() {
		m.st.Last = &Result{EndedAtMs: now, Mode: st.Mode, Expired: true, Steps: []string{}}
		m.saveLocked()
		return
	}
	st.Firing = false
	m.st = st
	m.st.Last = st.Last
	m.logger.Info("resumed timer", "ends_at_ms", st.EndsAtMs, "mode", st.Mode)
}

func (m *Manager) saveLocked() {
	st := m.st
	st.NowMs = 0
	data, err := json.Marshal(st)
	if err != nil {
		return
	}
	tmp := m.path + ".tmp"
	if os.WriteFile(tmp, data, 0o600) == nil {
		_ = os.Rename(tmp, m.path)
	}
}

func (m *Manager) snapshotLocked() State {
	st := m.st
	st.NowMs = m.opt.Now().UnixMilli()
	return st
}

// Snapshot returns the current state.
func (m *Manager) Snapshot() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snapshotLocked()
}

// Subscribe returns timer events; slow readers miss events.
func (m *Manager) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 8)
	m.mu.Lock()
	m.subs[ch] = struct{}{}
	m.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			m.mu.Lock()
			delete(m.subs, ch)
			m.mu.Unlock()
		})
	}
}

func (m *Manager) emitLocked(kind string) {
	ev := Event{Kind: kind, State: m.snapshotLocked()}
	for ch := range m.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (m *Manager) kick() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Start begins a timer, replacing a running one.
func (m *Manager) Start(minutes float64, mode Mode, powerOff bool, title string) (State, error) {
	if mode == "" {
		mode = ModeStop
	}
	if mode != ModeStop && mode != ModeSleep {
		return State{}, fmt.Errorf("unknown timer mode %q", mode)
	}
	if !(minutes > 0) || minutes > maxMinutes {
		return State{}, fmt.Errorf("timer must be between a moment and %d minutes", maxMinutes)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.st.Firing {
		return m.snapshotLocked(), errors.New("the timer is just stopping the TV")
	}
	now := m.opt.Now()
	span := time.Duration(minutes * float64(m.opt.Unit))
	end := now.Add(span)
	last := m.st.Last
	m.st = State{
		Active: true, EndsAtMs: end.UnixMilli(), StartedAtMs: now.UnixMilli(), Minutes: minutes, Mode: mode,
		PowerOff: powerOff || mode == ModeSleep, Title: title, Last: last,
	}
	m.planWarningLocked(now)
	m.saveLocked()
	m.emitLocked("started")
	m.kick()
	return m.snapshotLocked(), nil
}

// planWarningLocked schedules the warning one unit before the end, or marks it done for short timers.
func (m *Manager) planWarningLocked(now time.Time) {
	warn := time.UnixMilli(m.st.EndsAtMs).Add(-m.opt.Unit)
	if warn.After(now) {
		m.st.WarnAtMs = warn.UnixMilli()
		m.st.Warned = false
		return
	}
	m.st.WarnAtMs = 0
	m.st.Warned = true
}

// Cancel stops a pending timer.
func (m *Manager) Cancel() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.st.Active && !m.st.Firing {
		last := m.st.Last
		m.st = State{Last: last}
		m.saveLocked()
		m.emitLocked("cancelled")
		m.kick()
	}
	return m.snapshotLocked()
}

// Extend adds minutes to a pending timer.
func (m *Manager) Extend(minutes float64) (State, error) {
	if !(minutes > 0) || minutes > maxMinutes {
		return State{}, errors.New("invalid number of minutes")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.st.Active || m.st.Firing {
		return m.snapshotLocked(), errors.New("no timer is running")
	}
	m.st.EndsAtMs += int64(minutes * float64(m.opt.Unit.Milliseconds()))
	m.st.Minutes += minutes
	m.planWarningLocked(m.opt.Now())
	m.saveLocked()
	m.emitLocked("extended")
	m.kick()
	return m.snapshotLocked(), nil
}

// Tick processes anything overdue right away. It is idempotent: the Android alarm calls it after Doze.
func (m *Manager) Tick() State {
	m.process()
	return m.Snapshot()
}

func (m *Manager) process() {
	m.mu.Lock()
	if !m.st.Active || m.st.Firing {
		m.mu.Unlock()
		return
	}
	now := m.opt.Now().UnixMilli()
	if !m.st.Warned && m.st.WarnAtMs > 0 && now >= m.st.WarnAtMs {
		m.st.Warned = true
		m.saveLocked()
		m.emitLocked("warning")
	}
	if now < m.st.EndsAtMs {
		m.mu.Unlock()
		return
	}
	m.st.Firing = true
	m.st.Warned = true
	st := m.st
	m.emitLocked("firing")
	m.mu.Unlock()
	go m.fire(st)
}

// Run processes the timer until ctx ends.
func (m *Manager) Run(ctx context.Context) {
	for {
		m.process()
		m.mu.Lock()
		wait := time.Hour
		if m.st.Active && !m.st.Firing {
			next := m.st.EndsAtMs
			if !m.st.Warned && m.st.WarnAtMs > 0 && m.st.WarnAtMs < next {
				next = m.st.WarnAtMs
			}
			wait = time.Duration(next-m.opt.Now().UnixMilli()) * time.Millisecond
			if wait < 0 {
				wait = 0
			}
			if wait > time.Hour {
				wait = time.Hour
			}
		}
		m.mu.Unlock()
		t := time.NewTimer(wait + 5*time.Millisecond)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-m.wake:
			t.Stop()
		case <-t.C:
		}
	}
}

func (m *Manager) fire(st State) {
	res := Result{Mode: st.Mode, Steps: []string{}}
	var errs []error
	send := func(key tv.Key) {
		ctx, cancel := context.WithTimeout(context.Background(), keyTimeout)
		defer cancel()
		if err := m.opt.Sender.SendKey(ctx, key); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", key, err))
			res.Steps = append(res.Steps, string(key)+" failed")
			return
		}
		res.Steps = append(res.Steps, string(key))
	}
	if st.Mode == ModeStop {
		send(tv.KeyPause)
		time.Sleep(keyGap)
		send(tv.KeyExit)
		for i := 0; i < returnPresses; i++ {
			time.Sleep(keyGap)
			send(tv.KeyReturn)
		}
	}
	if st.PowerOff {
		if st.Mode == ModeStop {
			time.Sleep(keyGap)
		}
		send(tv.KeyPower)
		if m.opt.PowerNote != nil {
			res.PowerNote = m.opt.PowerNote()
		}
	}
	if len(errs) > 0 {
		res.Error = errors.Join(errs...).Error()
	}
	res.EndedAtMs = m.opt.Now().UnixMilli()
	m.logger.Info("timer finished", "mode", st.Mode, "steps", res.Steps, "error", res.Error)

	m.mu.Lock()
	m.st = State{Last: &res}
	m.saveLocked()
	m.emitLocked("end")
	m.mu.Unlock()
}

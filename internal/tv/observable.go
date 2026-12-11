package tv

import (
	"context"
	"sync"
	"time"
)

// KeyEvent describes a key that was successfully delivered to the TV.
type KeyEvent struct {
	Seq  uint64
	Key  Key
	Time time.Time
}

// StateReporter is implemented by controllers that can report the emulated TV state.
type StateReporter interface {
	State() MockState
}

// ObservableController wraps a Controller and notifies subscribers about every
// successfully sent key, so several frontends (bot, web UI) stay in sync.
type ObservableController struct {
	inner Controller

	mu     sync.Mutex
	seq    uint64
	subs   map[chan KeyEvent]struct{}
	sendMu sync.Mutex
}

// NewObservableController wraps inner with key event notifications.
func NewObservableController(inner Controller) *ObservableController {
	return &ObservableController{
		inner: inner,
		subs:  make(map[chan KeyEvent]struct{}),
	}
}

func (o *ObservableController) Name() string { return o.inner.Name() }

func (o *ObservableController) Close() error { return o.inner.Close() }

// SendKey forwards the key and publishes a KeyEvent on success.
func (o *ObservableController) SendKey(ctx context.Context, key Key) error {
	_, err := o.SendKeyEvent(ctx, key)
	return err
}

// SendKeyEvent forwards the key and returns the published event.
// Sends are serialized so the event sequence matches the order the TV saw them.
func (o *ObservableController) SendKeyEvent(ctx context.Context, key Key) (KeyEvent, error) {
	o.sendMu.Lock()
	defer o.sendMu.Unlock()

	if err := o.inner.SendKey(ctx, key); err != nil {
		return KeyEvent{}, err
	}

	o.mu.Lock()
	o.seq++
	ev := KeyEvent{Seq: o.seq, Key: key, Time: time.Now()}
	for ch := range o.subs {
		select {
		case ch <- ev:
		default:
		}
	}
	o.mu.Unlock()
	return ev, nil
}

// Seq returns the sequence number of the last published event.
func (o *ObservableController) Seq() uint64 {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.seq
}

// State returns the emulated TV state when the wrapped controller supports it.
func (o *ObservableController) State() (MockState, bool) {
	if r, ok := o.inner.(StateReporter); ok {
		return r.State(), true
	}
	return MockState{}, false
}

// Subscribe returns a channel of key events and a function to unsubscribe.
// Slow subscribers miss events rather than blocking senders.
func (o *ObservableController) Subscribe() (<-chan KeyEvent, func()) {
	ch := make(chan KeyEvent, 16)
	o.mu.Lock()
	o.subs[ch] = struct{}{}
	o.mu.Unlock()

	var once sync.Once
	return ch, func() {
		once.Do(func() {
			o.mu.Lock()
			delete(o.subs, ch)
			o.mu.Unlock()
		})
	}
}

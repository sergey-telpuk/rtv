package tv

import (
	"context"
	"sync"
	"time"
)

// KeyEvent describes a key or app launch that was successfully delivered to the TV.
// Exactly one of Key and App is set; Video is set for app launches that play a video.
type KeyEvent struct {
	Seq   uint64
	Key   Key
	App   string
	Video LaunchOptions
	// Note explains the outcome of a Power press (see PowerNoter); empty otherwise.
	Note string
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
	ev := KeyEvent{Key: key}
	if n, ok := o.inner.(PowerNoter); ok && key == KeyPower {
		ev.Note = n.LastPowerNote()
	}
	return o.publish(ev), nil
}

// LaunchApp launches app when the wrapped controller supports it.
func (o *ObservableController) LaunchApp(ctx context.Context, app App, opts LaunchOptions) error {
	_, err := o.LaunchAppEvent(ctx, app, opts)
	return err
}

// LaunchAppEvent launches app and returns the published event.
func (o *ObservableController) LaunchAppEvent(ctx context.Context, app App, opts LaunchOptions) (KeyEvent, error) {
	o.sendMu.Lock()
	defer o.sendMu.Unlock()

	if err := LaunchApp(ctx, o.inner, app, opts); err != nil {
		return KeyEvent{}, err
	}
	return o.publish(KeyEvent{App: app.Name, Video: opts}), nil
}

// SendText types text into the TV's focused input field. It does not publish an event: the text
// is not a key press the other frontends should mirror.
func (o *ObservableController) SendText(ctx context.Context, text string, commit bool) error {
	o.sendMu.Lock()
	defer o.sendMu.Unlock()
	return SendText(ctx, o.inner, text, commit)
}

// LastPowerNote explains the last Power press, "" when the driver gives none.
func (o *ObservableController) LastPowerNote() string {
	if n, ok := o.inner.(PowerNoter); ok {
		return n.LastPowerNote()
	}
	return ""
}

// Capabilities reports what the wrapped controller can do.
func (o *ObservableController) Capabilities() Capabilities { return CapabilitiesOf(o.inner) }

func (o *ObservableController) publish(ev KeyEvent) KeyEvent {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.seq++
	ev.Seq = o.seq
	ev.Time = time.Now()
	for ch := range o.subs {
		select {
		case ch <- ev:
		default:
		}
	}
	return ev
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

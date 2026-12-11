package tv

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
)

var mockSources = []string{"TV", "HDMI 1", "HDMI 2", "USB"}

// MockState holds a snapshot of the emulated TV state.
type MockState struct {
	PowerOn bool
	Volume  int
	Muted   bool
	Channel int
	Source  string
	// App is the name of the running app (e.g. "YouTube"), empty when watching a source.
	App string
	// VideoID and VideoTitle describe the video playing in the app, if any.
	VideoID    string
	VideoTitle string
	LastKey    Key
	History    []Key
	// Text is the last text typed into the emulated TV's input field.
	Text string
}

// MockController emulates a Samsung TV in memory for tests and local development.
type MockController struct {
	mu        sync.Mutex
	powerOn   bool
	volume    int
	muted     bool
	channel   int
	sourceIdx int
	lastKey   Key
	history   []Key
	digits    []byte
	app       string
	video     LaunchOptions
	text      string
	closed    bool
}

const maxChannelDigits = 3

// NewMockController creates a powered-on emulated TV with sensible defaults.
func NewMockController() *MockController {
	return &MockController{
		powerOn: true,
		volume:  20,
		channel: 1,
	}
}

func (m *MockController) Name() string {
	return "mock"
}

func (m *MockController) SendKey(ctx context.Context, key Key) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !ValidKey(key) {
		return fmt.Errorf("unsupported key: %q", key)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed {
		return fmt.Errorf("mock controller is closed")
	}

	m.lastKey = key
	m.history = append(m.history, key)

	if !m.powerOn && key != KeyPower {
		return nil
	}

	switch key {
	case KeyPower, KeyReturn, KeyHome, KeySource, KeyChUp, KeyChDown:
		m.closeAppLocked()
	}

	if digit, ok := DigitValue(key); ok {
		m.closeAppLocked()
		if len(m.digits) >= maxChannelDigits {
			m.digits = m.digits[:0]
		}
		m.digits = append(m.digits, byte('0'+digit))
		if n, err := strconv.Atoi(string(m.digits)); err == nil && n >= 1 {
			m.channel = n
		}
		return nil
	}
	m.digits = m.digits[:0]

	switch key {
	case KeyPower:
		m.powerOn = !m.powerOn
	case KeyVolUp:
		if m.volume < 100 {
			m.volume++
		}
		m.muted = false
	case KeyVolDown:
		if m.volume > 0 {
			m.volume--
		}
	case KeyMute:
		m.muted = !m.muted
	case KeyChUp:
		m.channel++
	case KeyChDown:
		if m.channel > 1 {
			m.channel--
		}
	case KeySource:
		m.sourceIdx = (m.sourceIdx + 1) % len(mockSources)
	}

	return nil
}

// State returns a copy of the current emulated TV state.
func (m *MockController) State() MockState {
	m.mu.Lock()
	defer m.mu.Unlock()

	hist := make([]Key, len(m.history))
	copy(hist, m.history)

	return MockState{
		PowerOn:    m.powerOn,
		Volume:     m.volume,
		Muted:      m.muted,
		Channel:    m.channel,
		Source:     mockSources[m.sourceIdx],
		App:        m.app,
		VideoID:    m.video.VideoID,
		VideoTitle: m.video.Title,
		LastKey:    m.lastKey,
		History:    hist,
		Text:       m.text,
	}
}

// SendText stores text as the content of the emulated TV's input field.
func (m *MockController) SendText(ctx context.Context, text string, commit bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return fmt.Errorf("mock controller is closed")
	}
	m.text = text
	return nil
}

// Capabilities reports a TV that can be switched on and accepts text.
func (m *MockController) Capabilities() Capabilities {
	return Capabilities{Text: TextSupported}
}

// LaunchApp opens app on the emulated TV. Back, Home, Source, channel keys and Power close it.
func (m *MockController) LaunchApp(ctx context.Context, app App, opts LaunchOptions) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return fmt.Errorf("mock controller is closed")
	}
	if !m.powerOn {
		return errors.New("TV is powered off")
	}
	m.digits = m.digits[:0]
	m.app = app.Name
	m.video = opts
	if m.video.VideoID != "" && m.video.Title == "" {
		m.video.Title = m.video.VideoID
	}
	return nil
}

func (m *MockController) closeAppLocked() {
	m.app = ""
	m.video = LaunchOptions{}
}

func (m *MockController) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	return nil
}

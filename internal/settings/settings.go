// Package settings persists the few choices of the Android remote app that the backend needs.
package settings

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

const fileName = "settings.json"

// Values are the persisted settings.
type Values struct {
	// SmartHubKey is the key the Smart Hub button sends: KEY_CONTENTS, KEY_SMARTHUB or KEY_W_LINK.
	SmartHubKey string `json:"smartHubKey"`
	// TimerPowerOff turns the TV off when the viewing timer ends.
	TimerPowerOff bool `json:"timerPowerOff"`
	// KeepAlive asks the Android app to keep checking the TV in the background.
	KeepAlive bool `json:"keepAlive"`
}

var smartHubKeys = map[string]bool{"KEY_CONTENTS": true, "KEY_SMARTHUB": true, "KEY_W_LINK": true}

// Store reads and writes Values in the data directory.
type Store struct {
	path string
	mu   sync.Mutex
	v    Values
}

// Open loads the settings from dir; a missing file gives the defaults.
func Open(dir string) *Store {
	s := &Store{path: filepath.Join(dir, fileName), v: Values{SmartHubKey: "KEY_CONTENTS", TimerPowerOff: true}}
	if data, err := os.ReadFile(s.path); err == nil {
		var loaded Values
		if json.Unmarshal(data, &loaded) == nil {
			if smartHubKeys[loaded.SmartHubKey] {
				s.v.SmartHubKey = loaded.SmartHubKey
			}
			s.v.KeepAlive = loaded.KeepAlive
			var raw map[string]json.RawMessage
			if json.Unmarshal(data, &raw) == nil {
				if _, ok := raw["timerPowerOff"]; ok {
					s.v.TimerPowerOff = loaded.TimerPowerOff
				}
			}
		}
	}
	return s
}

// Get returns the current values.
func (s *Store) Get() Values {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.v
}

// Patch holds the settings to change; nil fields stay as they are.
type Patch struct {
	SmartHubKey   *string `json:"smartHubKey"`
	TimerPowerOff *bool   `json:"timerPowerOff"`
	KeepAlive     *bool   `json:"keepAlive"`
}

// Update applies p and saves the result.
func (s *Store) Update(p Patch) (Values, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.v
	if p.SmartHubKey != nil {
		if !smartHubKeys[*p.SmartHubKey] {
			return s.v, errors.New("unsupported Smart Hub key")
		}
		next.SmartHubKey = *p.SmartHubKey
	}
	if p.TimerPowerOff != nil {
		next.TimerPowerOff = *p.TimerPowerOff
	}
	if p.KeepAlive != nil {
		next.KeepAlive = *p.KeepAlive
	}
	data, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return s.v, err
	}
	if err := os.WriteFile(s.path, data, 0o600); err != nil {
		return s.v, err
	}
	s.v = next
	return next, nil
}

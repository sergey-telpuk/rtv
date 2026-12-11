// Package remoteapp keeps the TV chosen in the Android remote app: discovery, selection,
// pairing and the saved choice.
package remoteapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/sergey-telpuk/rtv/internal/discovery"
	"github.com/sergey-telpuk/rtv/internal/tv"
)

const (
	// AppName is what the TV shows in its "Allow" prompt and device list.
	AppName = "RTV Remote"

	pairTimeout = 45 * time.Second
	configFile  = "tv.json"
	tokenFile   = "tv_token"
)

// TVInfo describes the selected TV.
type TVInfo struct {
	Configured bool              `json:"configured"`
	Paired     bool              `json:"paired"`
	Device     *discovery.Device `json:"tv,omitempty"`
}

// Manager owns the switchable controller and the saved TV.
type Manager struct {
	dir        string
	controller *tv.SwitchableController

	mu     sync.Mutex
	device *discovery.Device
}

// New loads the saved TV from dir, if any.
func New(dir string, controller *tv.SwitchableController) (*Manager, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	m := &Manager{dir: dir, controller: controller}
	data, err := os.ReadFile(filepath.Join(dir, configFile))
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	var d discovery.Device
	if err := json.Unmarshal(data, &d); err != nil {
		return m, nil
	}
	if err := m.use(d); err != nil {
		return nil, err
	}
	return m, nil
}

// Current returns the selected TV.
func (m *Manager) Current() TVInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.device == nil {
		return TVInfo{}
	}
	d := *m.device
	return TVInfo{Configured: true, Paired: m.paired(d), Device: &d}
}

func (m *Manager) paired(d discovery.Device) bool {
	if d.Driver == discovery.DriverSamsungLegacy {
		return true
	}
	data, err := os.ReadFile(filepath.Join(m.dir, tokenFile))
	return err == nil && len(data) > 0
}

// Discover lists the TVs on the network.
func (m *Manager) Discover(ctx context.Context) ([]discovery.Device, error) {
	return discovery.Discover(ctx)
}

// Select probes ip, makes it the current TV and saves the choice. Choosing another TV forgets
// the previous pairing token.
func (m *Manager) Select(ctx context.Context, ip string) (TVInfo, error) {
	d, err := discovery.Probe(ctx, ip)
	if err != nil {
		return TVInfo{}, err
	}
	m.mu.Lock()
	changed := m.device == nil || m.device.IP != d.IP
	m.mu.Unlock()
	if changed {
		_ = os.Remove(filepath.Join(m.dir, tokenFile))
	}
	if err := m.use(d); err != nil {
		return TVInfo{}, err
	}
	data, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return TVInfo{}, err
	}
	if err := os.WriteFile(filepath.Join(m.dir, configFile), data, 0o600); err != nil {
		return TVInfo{}, fmt.Errorf("save TV: %w", err)
	}
	return m.Current(), nil
}

// Pair asks the TV for permission and waits until the user answers on the TV.
func (m *Manager) Pair(ctx context.Context) (TVInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, pairTimeout)
	defer cancel()
	if err := m.controller.Pair(ctx); err != nil {
		return m.Current(), err
	}
	return m.Current(), nil
}

func (m *Manager) use(d discovery.Device) error {
	var (
		c   tv.Controller
		err error
	)
	switch d.Driver {
	case discovery.DriverSamsungLegacy:
		c, err = tv.NewSamsungLegacyController(tv.SamsungLegacyConfig{Host: d.IP, AppName: AppName})
	default:
		c, err = tv.NewSamsungController(tv.SamsungConfig{
			Host:             d.IP,
			UseTLS:           d.UseTLS,
			AppName:          AppName,
			TokenFile:        filepath.Join(m.dir, tokenFile),
			MAC:              d.MAC,
			HandshakeTimeout: pairTimeout,
		})
	}
	if err != nil {
		return err
	}
	m.controller.Set(c)
	m.mu.Lock()
	m.device = &d
	m.mu.Unlock()
	return nil
}

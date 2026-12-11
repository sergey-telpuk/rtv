// Package remoteapp keeps the TV chosen in the Android remote app: discovery, selection,
// pairing and the saved choice.
package remoteapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/sergey-telpuk/rtv/internal/diagnose"
	"github.com/sergey-telpuk/rtv/internal/discovery"
	"github.com/sergey-telpuk/rtv/internal/lan"
	"github.com/sergey-telpuk/rtv/internal/tv"
)

const (
	// AppName is what the TV shows in its "Allow" prompt and device list.
	AppName = "RTV Remote"

	// pairTimeout covers the TV's own ~30 s prompt on wss:8002 plus a try of ws:8001.
	pairTimeout = 80 * time.Second
	configFile  = "tv.json"
	tokenFile   = "tv_token"
	// pairedFile marks a TV that accepted the remote without handing out a token.
	pairedFile = "tv_paired"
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

	mu       sync.Mutex
	device   *discovery.Device
	driver   tv.Controller
	lastPair []tv.RemoteAttempt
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
	if data, err := os.ReadFile(filepath.Join(m.dir, tokenFile)); err == nil && len(data) > 0 {
		return true
	}
	_, err := os.Stat(filepath.Join(m.dir, pairedFile))
	return err == nil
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
		_ = os.Remove(filepath.Join(m.dir, pairedFile))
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
	m.mu.Lock()
	driver := m.driver
	m.mu.Unlock()
	err := m.controller.Pair(ctx)

	m.mu.Lock()
	switched := m.driver != driver
	if !switched {
		m.lastPair = nil
		if tracer, ok := driver.(tv.PairTracer); ok {
			m.lastPair = tracer.PairTrace()
		} else if pe := (*tv.PairError)(nil); errors.As(err, &pe) {
			m.lastPair = pe.Attempts
		}
	}
	m.mu.Unlock()
	if switched {
		return m.Current(), errors.New("A different TV was chosen while pairing.")
	}
	if err != nil {
		return m.Current(), err
	}
	m.rememberPairing(driver)
	return m.Current(), nil
}

// rememberPairing saves the channel that worked and marks the TV as paired.
func (m *Manager) rememberPairing(driver tv.Controller) {
	_ = os.WriteFile(filepath.Join(m.dir, pairedFile), nil, 0o600)
	sc, ok := driver.(*tv.SamsungController)
	if !ok {
		return
	}
	ep := sc.Endpoint()
	m.mu.Lock()
	var d discovery.Device
	changed := false
	if m.device != nil && m.device.UseTLS != ep.TLS {
		m.device.UseTLS = ep.TLS
		changed = true
	}
	if m.device != nil {
		d = *m.device
	}
	m.mu.Unlock()
	if changed {
		if data, err := json.MarshalIndent(d, "", "  "); err == nil {
			_ = os.WriteFile(filepath.Join(m.dir, configFile), data, 0o600)
		}
	}
}

// Diagnose reports what the TV at ip (default: the chosen TV) answers on its ports and remote channel.
func (m *Manager) Diagnose(ctx context.Context, ip string) (diagnose.Report, error) {
	m.mu.Lock()
	var saved *diagnose.Saved
	if m.device != nil && (ip == "" || ip == m.device.IP) {
		ip = m.device.IP
		saved = &diagnose.Saved{Name: m.device.Name, Driver: m.device.Driver, LastPair: m.lastPair}
		saved.Endpoint = "ws:8001"
		if m.device.UseTLS {
			saved.Endpoint = "wss:8002"
		}
	}
	m.mu.Unlock()
	if ip == "" {
		return diagnose.Report{}, tv.ErrNoTV
	}
	if saved != nil {
		saved.Paired = m.Current().Paired
	}
	return diagnose.Run(ctx, ip, saved), nil
}

func (m *Manager) use(d discovery.Device) error {
	var (
		c   tv.Controller
		err error
	)
	switch d.Driver {
	case discovery.DriverSamsungLegacy:
		cfg := tv.SamsungLegacyConfig{Host: d.IP, AppName: AppName}
		if local, lerr := lan.Address(net.JoinHostPort(d.IP, "55000")); lerr == nil {
			cfg.LocalIP = local.String()
		}
		c, err = tv.NewSamsungLegacyController(cfg)
	case discovery.DriverSamsungEncrypted:
		c = tv.EncryptedTV{}
	default:
		c, err = tv.NewSamsungController(tv.SamsungConfig{
			Host:             d.IP,
			UseTLS:           d.UseTLS,
			AppName:          AppName,
			TokenFile:        filepath.Join(m.dir, tokenFile),
			MAC:              d.MAC,
			HandshakeTimeout: pairTimeout,
			Fallback:         true,
		})
	}
	if err != nil {
		return err
	}
	m.controller.Set(c)
	m.mu.Lock()
	m.device = &d
	m.driver = c
	m.lastPair = nil
	m.mu.Unlock()
	return nil
}

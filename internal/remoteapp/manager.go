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
	// verifyTimeout bounds startup/recheck handshake verification.
	verifyTimeout = 8 * time.Second
	configFile    = "tv.json"
	tokenFile     = "tv_token"
	encryptedFile = "tv_encrypted.json"
	// pairedFile marks a TV that accepted the remote without handing out a token.
	pairedFile = "tv_paired"
)

// TVInfo describes the selected TV.
type TVInfo struct {
	Configured bool              `json:"configured"`
	Paired     bool              `json:"paired"`
	Connected  bool              `json:"connected"`
	NeedsPIN   bool              `json:"needsPin,omitempty"`
	LastError  string            `json:"lastError,omitempty"`
	Device     *discovery.Device `json:"tv,omitempty"`
}

// Manager owns the switchable controller and the saved TV.
type Manager struct {
	dir        string
	controller *tv.SwitchableController

	mu        sync.Mutex
	device    *discovery.Device
	driver    tv.Controller
	connected bool
	lastErr   string
	lastPair  []tv.RemoteAttempt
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

// Current returns the selected TV and its verified connection state.
// Paired and Connected are true only after a real handshake has succeeded in this session.
func (m *Manager) Current() TVInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.device == nil {
		return TVInfo{}
	}
	d := *m.device
	return TVInfo{
		Configured: true,
		Paired:     m.connected,
		Connected:  m.connected,
		NeedsPIN:   d.Driver == discovery.DriverSamsungEncrypted && !m.connected,
		LastError:  m.lastErr,
		Device:     &d,
	}
}

// MarkDisconnected clears the verified connected state after a command failure.
func (m *Manager) MarkDisconnected(err error) {
	m.mu.Lock()
	m.connected = false
	if err != nil {
		m.lastErr = err.Error()
	}
	m.mu.Unlock()
}

// Verify checks reachability and performs a real handshake with the saved TV.
func (m *Manager) Verify(ctx context.Context) TVInfo {
	m.mu.Lock()
	device := m.device
	driver := m.driver
	m.mu.Unlock()
	if device == nil || driver == nil {
		return TVInfo{}
	}
	vctx, cancel := context.WithTimeout(ctx, verifyTimeout)
	defer cancel()
	err := m.controller.Verify(vctx)
	m.mu.Lock()
	if m.driver == driver {
		if err == nil {
			m.connected = true
			m.lastErr = ""
		} else {
			m.connected = false
			m.lastErr = err.Error()
		}
	}
	m.mu.Unlock()
	if err == nil {
		m.resolveDIALInBackground()
	}
	return m.Current()
}

// Discover lists the TVs on the network.
func (m *Manager) Discover(ctx context.Context) ([]discovery.Device, error) {
	return discovery.Discover(ctx)
}

// Select probes ip (optionally forcing driver), makes it the current TV and saves the choice.
// Choosing another TV forgets previous pairing credentials.
func (m *Manager) Select(ctx context.Context, ip, driver string) (TVInfo, error) {
	d, err := discovery.ProbeDriver(ctx, ip, driver)
	if err != nil {
		return TVInfo{}, err
	}
	m.mu.Lock()
	changedIP := m.device == nil || m.device.IP != d.IP
	m.mu.Unlock()
	if changedIP {
		_ = os.Remove(filepath.Join(m.dir, tokenFile))
		_ = os.Remove(filepath.Join(m.dir, pairedFile))
		_ = os.Remove(filepath.Join(m.dir, encryptedFile))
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
		if err == nil {
			m.connected = true
			m.lastErr = ""
		} else {
			m.connected = false
			m.lastErr = err.Error()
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
	m.resolveDIALInBackground()
	return m.Current(), nil
}

// StartPIN asks a 2014–2015 encrypted Samsung TV to display its 4-digit PIN on screen.
func (m *Manager) StartPIN(ctx context.Context, force bool) (TVInfo, error) {
	m.mu.Lock()
	driver := m.driver
	m.mu.Unlock()
	if driver == nil {
		return TVInfo{}, tv.ErrNoTV
	}
	if err := m.controller.ShowPIN(ctx, force); err != nil {
		m.MarkDisconnected(err)
		return m.Current(), err
	}
	return m.Current(), nil
}

// SubmitPIN completes 4-digit PIN pairing and verifies the encrypted socket.io connection.
func (m *Manager) SubmitPIN(ctx context.Context, pin string) (TVInfo, error) {
	m.mu.Lock()
	driver := m.driver
	m.mu.Unlock()
	if driver == nil {
		return TVInfo{}, tv.ErrNoTV
	}
	err := m.controller.PairWithPIN(ctx, pin)
	m.mu.Lock()
	switched := m.driver != driver
	if !switched {
		if err == nil {
			m.connected = true
			m.lastErr = ""
		} else {
			m.connected = false
			m.lastErr = err.Error()
		}
	}
	m.mu.Unlock()
	if switched {
		return m.Current(), errors.New("A different TV was chosen while pairing.")
	}
	if err != nil {
		return m.Current(), err
	}
	_ = os.WriteFile(filepath.Join(m.dir, pairedFile), nil, 0o600)
	m.resolveDIALInBackground()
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

func (m *Manager) dialResolver(ip string) tv.DIALResolver {
	return func(ctx context.Context) string { return discovery.ResolveDIALURL(ctx, ip) }
}

// dialSaver persists a DIAL Application-URL learned after selection into tv.json.
func (m *Manager) dialSaver(ip string) func(string) {
	return func(appURL string) {
		m.mu.Lock()
		if m.device == nil || m.device.IP != ip || m.device.DIALURL == appURL {
			m.mu.Unlock()
			return
		}
		m.device.DIALURL = appURL
		d := *m.device
		m.mu.Unlock()
		if data, err := json.MarshalIndent(d, "", "  "); err == nil {
			_ = os.WriteFile(filepath.Join(m.dir, configFile), data, 0o600)
		}
	}
}

// resolveDIALInBackground fills in a missing DIAL Application-URL once the TV is paired, so
// YouTube works even for TVs saved by an older version.
func (m *Manager) resolveDIALInBackground() {
	m.mu.Lock()
	driver := m.driver
	empty := m.device != nil && m.device.DIALURL == ""
	ip := ""
	if m.device != nil {
		ip = m.device.IP
	}
	m.mu.Unlock()
	if !empty {
		return
	}
	setter, ok := driver.(interface{ SetDIALAppURL(string) })
	if !ok {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if u := discovery.ResolveDIALURL(ctx, ip); u != "" {
			setter.SetDIALAppURL(u)
		}
	}()
}

// Diagnose reports what the TV at ip (default: the chosen TV) answers on its ports and remote channel.
func (m *Manager) Diagnose(ctx context.Context, ip string) (diagnose.Report, error) {
	m.mu.Lock()
	var saved *diagnose.Saved
	if m.device != nil && (ip == "" || ip == m.device.IP) {
		ip = m.device.IP
		saved = &diagnose.Saved{
			Name:       m.device.Name,
			Driver:     m.device.Driver,
			DIALAppURL: m.device.DIALURL,
			LastPair:   m.lastPair,
		}
		switch m.device.Driver {
		case discovery.DriverSamsungEncrypted:
			saved.Endpoint = "http:8080 + sio:8000"
		case discovery.DriverSamsungLegacy:
			saved.Endpoint = "tcp:55000"
			if lc, ok := m.driver.(*tv.SamsungLegacyController); ok {
				saved.LastLegacyHandshake = lc.LastHandshake()
			}
		default:
			saved.Endpoint = "ws:8001"
			if m.device.UseTLS {
				saved.Endpoint = "wss:8002"
			}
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
		cfg := tv.SamsungLegacyConfig{
			Host:        d.IP,
			AppName:     AppName,
			DIALAppURL:  d.DIALURL,
			PairTimeout: 45 * time.Second,

			ResolveDIAL:    m.dialResolver(d.IP),
			OnDIALResolved: m.dialSaver(d.IP),
		}
		if local, lerr := lan.Address(net.JoinHostPort(d.IP, "55000")); lerr == nil {
			cfg.LocalIP = local.String()
		}
		c, err = tv.NewSamsungLegacyController(cfg)
	case discovery.DriverSamsungEncrypted:
		c, err = tv.NewSamsungEncryptedController(tv.SamsungEncryptedConfig{
			Host:        d.IP,
			SessionFile: filepath.Join(m.dir, encryptedFile),
			MAC:         d.MAC,
			DIALURL:     d.DIALURL,

			ResolveDIAL:    m.dialResolver(d.IP),
			OnDIALResolved: m.dialSaver(d.IP),
		})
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
	m.connected = false
	m.lastErr = ""
	m.lastPair = nil
	m.mu.Unlock()
	return nil
}

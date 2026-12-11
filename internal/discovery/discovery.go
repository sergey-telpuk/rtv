// Package discovery finds Samsung TVs on the local network with SSDP and a scan of the /24 subnet.
package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sergey-telpuk/rtv/internal/lan"
)

const (
	// DriverSamsung is a Tizen TV (2016+) controlled over WebSocket.
	DriverSamsung = "samsung"
	// DriverSamsungLegacy is a 2010–2015 TV controlled over TCP port 55000.
	DriverSamsungLegacy = "samsung_legacy"

	tizenPort  = 8001
	tizenTLS   = 8002
	legacyPort = 55000

	ssdpAddr        = "239.255.255.250:1900"
	ssdpWait        = 2500 * time.Millisecond
	scanDialTimeout = 600 * time.Millisecond
	scanWorkers     = 96
	infoTimeout     = 3 * time.Second
)

// Device is a TV found on the network.
type Device struct {
	IP     string `json:"ip"`
	Name   string `json:"name"`
	Model  string `json:"model,omitempty"`
	Driver string `json:"driver"`
	// UseTLS selects wss://:8002, which 2018+ models require for the remote channel.
	UseTLS bool   `json:"useTLS"`
	MAC    string `json:"mac,omitempty"`
}

// Discover returns the Samsung TVs that answer SSDP or have a remote control port open in the
// local /24 network, sorted by IP.
func Discover(ctx context.Context) ([]Device, error) {
	local, err := lan.Address("")
	if err != nil {
		return nil, fmt.Errorf("no Wi-Fi connection: %w", err)
	}

	candidates := make(map[string]struct{})
	var mu sync.Mutex
	add := func(ip string) {
		mu.Lock()
		candidates[ip] = struct{}{}
		mu.Unlock()
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for _, ip := range ssdpSearch(ctx) {
			add(ip)
		}
	}()
	go func() {
		defer wg.Done()
		for _, ip := range scanSubnet(ctx, local) {
			add(ip)
		}
	}()
	wg.Wait()

	var (
		devices []Device
		dmu     sync.Mutex
		pwg     sync.WaitGroup
	)
	for ip := range candidates {
		if ip == local.String() {
			continue
		}
		pwg.Add(1)
		go func(ip string) {
			defer pwg.Done()
			if d, err := Probe(ctx, ip); err == nil {
				dmu.Lock()
				devices = append(devices, d)
				dmu.Unlock()
			}
		}(ip)
	}
	pwg.Wait()

	sort.Slice(devices, func(i, j int) bool {
		a, b := net.ParseIP(devices[i].IP).To4(), net.ParseIP(devices[j].IP).To4()
		if a == nil || b == nil {
			return devices[i].IP < devices[j].IP
		}
		return string(a) < string(b)
	})
	return devices, ctx.Err()
}

// Probe checks whether ip is a Samsung TV and how to control it.
func Probe(ctx context.Context, ip string) (Device, error) {
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed == nil {
		return Device{}, fmt.Errorf("%q is not an IP address", ip)
	}
	ip = parsed.String()

	info, err := tizenInfo(ctx, ip)
	if err == nil {
		d := Device{IP: ip, Name: info.name(), Model: info.Device.ModelName, Driver: DriverSamsung, MAC: info.Device.WifiMac}
		if strings.EqualFold(info.Device.TokenAuthSupport, "true") && portOpen(ctx, ip, tizenTLS) {
			d.UseTLS = true
		}
		if d.Name == "" {
			d.Name = "Samsung TV"
		}
		return d, nil
	}
	if portOpen(ctx, ip, legacyPort) {
		return Device{IP: ip, Name: "Samsung TV (2010–2015)", Driver: DriverSamsungLegacy}, nil
	}
	return Device{}, fmt.Errorf("no Samsung TV answers at %s", ip)
}

type tizenInfoResponse struct {
	Name   string `json:"name"`
	Device struct {
		Name             string `json:"name"`
		ModelName        string `json:"modelName"`
		TokenAuthSupport string `json:"TokenAuthSupport"`
		WifiMac          string `json:"wifiMac"`
	} `json:"device"`
}

func (r tizenInfoResponse) name() string {
	name := r.Device.Name
	if name == "" {
		name = r.Name
	}
	return strings.TrimSpace(strings.TrimPrefix(name, "[TV]"))
}

func tizenInfo(ctx context.Context, ip string) (tizenInfoResponse, error) {
	var info tizenInfoResponse
	ctx, cancel := context.WithTimeout(ctx, infoTimeout)
	defer cancel()
	url := fmt.Sprintf("http://%s/api/v2/", net.JoinHostPort(ip, fmt.Sprint(tizenPort)))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return info, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return info, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return info, fmt.Errorf("unexpected status %s", resp.Status)
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return info, err
	}
	if info.Device.Name == "" && info.Name == "" && info.Device.ModelName == "" {
		return info, errors.New("not a Samsung TV")
	}
	return info, nil
}

func portOpen(ctx context.Context, ip string, port int) bool {
	d := net.Dialer{Timeout: scanDialTimeout}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ip, fmt.Sprint(port)))
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// scanSubnet returns the hosts of local's /24 network with a Tizen or legacy remote port open.
func scanSubnet(ctx context.Context, local net.IP) []string {
	v4 := local.To4()
	if v4 == nil {
		return nil
	}
	jobs := make(chan string)
	var (
		mu    sync.Mutex
		found []string
		wg    sync.WaitGroup
	)
	for i := 0; i < scanWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ip := range jobs {
				if portOpen(ctx, ip, tizenPort) || portOpen(ctx, ip, legacyPort) {
					mu.Lock()
					found = append(found, ip)
					mu.Unlock()
				}
			}
		}()
	}
	for host := 1; host <= 254; host++ {
		if byte(host) == v4[3] {
			continue
		}
		select {
		case jobs <- net.IPv4(v4[0], v4[1], v4[2], byte(host)).String():
		case <-ctx.Done():
		}
	}
	close(jobs)
	wg.Wait()
	return found
}

// ssdpSearch multicasts an M-SEARCH for Samsung remote control receivers and collects the
// addresses that answer.
func ssdpSearch(ctx context.Context) []string {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		return nil
	}
	defer func() { _ = conn.Close() }()
	dst, err := net.ResolveUDPAddr("udp4", ssdpAddr)
	if err != nil {
		return nil
	}
	for _, st := range []string{"urn:samsung.com:device:RemoteControlReceiver:1", "urn:dial-multiscreen-org:service:dial:1"} {
		msg := "M-SEARCH * HTTP/1.1\r\nHOST: " + ssdpAddr + "\r\nMAN: \"ssdp:discover\"\r\nMX: 2\r\nST: " + st + "\r\n\r\n"
		_, _ = conn.WriteToUDP([]byte(msg), dst)
	}

	deadline := time.Now().Add(ssdpWait)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetReadDeadline(deadline)
	seen := make(map[string]struct{})
	var out []string
	buf := make([]byte, 2048)
	for {
		n, addr, err := conn.ReadFromUDP(buf)
		if err != nil {
			return out
		}
		resp := strings.ToLower(string(buf[:n]))
		if !strings.Contains(resp, "samsung") && !strings.Contains(resp, "dial") {
			continue
		}
		ip := addr.IP.String()
		if _, ok := seen[ip]; !ok {
			seen[ip] = struct{}{}
			out = append(out, ip)
		}
	}
}

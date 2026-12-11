// Package discovery finds Samsung TVs on the local network with SSDP and a scan of the /24 subnet.
package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sergey-telpuk/rtv/internal/lan"
	"github.com/sergey-telpuk/rtv/internal/tv"
)

const (
	// DriverSamsung is a Tizen TV (2016+) controlled over WebSocket.
	DriverSamsung = "samsung"
	// DriverSamsungLegacy is a 2010–2013 TV controlled over TCP port 55000.
	DriverSamsungLegacy = "samsung_legacy"
	// DriverSamsungEncrypted is a 2014–2015 (H/J) TV that needs encrypted PIN pairing, which is
	// not supported; it is listed so the app can say so.
	DriverSamsungEncrypted = "samsung_encrypted"

	tizenPort  = 8001
	tizenTLS   = 8002
	legacyPort = 55000

	probeDialTimeout = 2 * time.Second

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
	// Year is the model year read from the model name, 0 when unknown.
	Year int `json:"year,omitempty"`
	// Power is the PowerState the TV reports ("on" or "standby").
	Power string `json:"power,omitempty"`
	// Note explains a TV the app cannot control.
	Note string `json:"note,omitempty"`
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
	if parsed.To4() == nil {
		return Device{}, fmt.Errorf("%q is an IPv6 address: use the TV's IPv4 address, like 192.168.1.20", ip)
	}
	ip = parsed.String()

	info, secure, err := tizenInfo(ctx, ip)
	if err == nil {
		d := Device{
			IP: ip, Name: info.name(), Model: info.Device.ModelName, Driver: DriverSamsung,
			MAC: info.Device.WifiMac, Year: ModelYear(info.Device.ModelName, info.Device.Model), Power: info.Device.PowerState,
		}
		// 2018+ models only accept the secure channel; a slow answer from port 8002 must not
		// demote them to the plain one, which they silently ignore.
		d.UseTLS = secure || strings.EqualFold(info.Device.TokenAuthSupport, "true") || portOpenWithin(ctx, ip, tizenTLS, probeDialTimeout)
		if d.Name == "" {
			d.Name = "Samsung TV"
		}
		return d, nil
	}
	if portOpenWithin(ctx, ip, legacyPort, probeDialTimeout) {
		return Device{IP: ip, Name: "Samsung TV (2010–2013)", Driver: DriverSamsungLegacy}, nil
	}
	if looksEncrypted(ctx, ip) {
		return Device{
			IP: ip, Name: "Samsung TV (2014–2015)", Driver: DriverSamsungEncrypted, Year: 2014,
			Note: "2014–2015 (H/J series) TVs use encrypted PIN pairing, which RTV Remote does not support.",
		}, nil
	}
	return Device{}, fmt.Errorf("No Samsung TV answers at %s (remote-control ports 8001, 8002 and 55000 are closed or blocked)", ip)
}

// looksEncrypted reports whether ip has the ports of a 2014–2015 Samsung TV (8080 plus one of
// 8000, 7676 and 9197) but no /api/v2/.
func looksEncrypted(ctx context.Context, ip string) bool {
	if !portOpenWithin(ctx, ip, 8080, probeDialTimeout) {
		return false
	}
	for _, p := range []int{8000, 7676, 9197} {
		if portOpenWithin(ctx, ip, p, probeDialTimeout) {
			return true
		}
	}
	return false
}

// ModelYear returns the model year of a TV from its modelName (UE55KU6000: K = 2016,
// QE55Q60RAUXRU: R = 2019) or, failing that, from the REST "model" code that starts with the
// year ("19_MUSELLIM_UHD"). It returns 0 when neither says. The letters C and D were used in
// 2010–2011 and again in 2023–2024; they are read as the recent years.
func ModelYear(modelName, code string) int {
	if y := yearFromName(modelName); y != 0 {
		return y
	}
	if len(code) > 3 && code[2] == '_' && code[0] >= '0' && code[0] <= '9' && code[1] >= '0' && code[1] <= '9' {
		return 2000 + int(code[0]-'0')*10 + int(code[1]-'0')
	}
	return 0
}

func yearFromName(model string) int {
	m := strings.ToUpper(strings.TrimSpace(model))
	m = strings.TrimPrefix(m, "UE")
	for _, p := range []string{"UN", "UA", "QE", "QN", "QA", "XA"} {
		m = strings.TrimPrefix(m, p)
	}
	i := 0
	for i < len(m) && m[i] >= '0' && m[i] <= '9' {
		i++
	}
	if i < 2 || i > 3 || i >= len(m) {
		return 0
	}
	rest := m[i:]
	letter := byte(0)
	switch {
	case modelSeries.MatchString(rest):
		letter = modelSeries.FindStringSubmatch(rest)[1][0]
	case modelPlain.MatchString(rest):
		letter = rest[0]
	}
	return modelYears[letter]
}

var (
	modelSeries = regexp.MustCompile(`^(?:Q[A-Z]?|LS)\d{1,2}([A-Z])`)
	modelPlain  = regexp.MustCompile(`^[A-Z]{1,2}\d`)
	modelYears  = map[byte]int{'E': 2012, 'F': 2013, 'H': 2014, 'J': 2015, 'K': 2016, 'M': 2017, 'N': 2018, 'R': 2019, 'T': 2020, 'A': 2021, 'B': 2022, 'C': 2023, 'D': 2024}
)

type tizenInfoResponse struct {
	Name   string `json:"name"`
	Device struct {
		Name             string `json:"name"`
		ModelName        string `json:"modelName"`
		Model            string `json:"model"`
		TokenAuthSupport string `json:"TokenAuthSupport"`
		WifiMac          string `json:"wifiMac"`
		PowerState       string `json:"PowerState"`
	} `json:"device"`
}

func (r tizenInfoResponse) name() string {
	name := r.Device.Name
	if name == "" {
		name = r.Name
	}
	return strings.TrimSpace(strings.TrimPrefix(name, "[TV]"))
}

// RESTInfoURLs are the places a Tizen TV serves its /api/v2/ description.
func RESTInfoURLs(ip string) []string {
	return []string{
		fmt.Sprintf("http://%s/api/v2/", net.JoinHostPort(ip, fmt.Sprint(tizenPort))),
		fmt.Sprintf("https://%s/api/v2/", net.JoinHostPort(ip, fmt.Sprint(tizenTLS))),
	}
}

// RESTClient returns an HTTP client that accepts the TV's self-signed certificate.
func RESTClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: &http.Transport{TLSClientConfig: tv.TLSClientConfig(), DisableKeepAlives: true},
	}
}

// tizenInfo reads /api/v2/ from port 8001, then from 8002 (some firmware serves it only there).
// secure reports that the answer came from 8002.
func tizenInfo(ctx context.Context, ip string) (info tizenInfoResponse, secure bool, err error) {
	for i, u := range RESTInfoURLs(ip) {
		info, err = fetchTizenInfo(ctx, RESTClient(infoTimeout), u)
		if err == nil {
			return info, i == 1, nil
		}
	}
	return info, false, err
}

func fetchTizenInfo(ctx context.Context, client *http.Client, url string) (tizenInfoResponse, error) {
	var info tizenInfoResponse
	ctx, cancel := context.WithTimeout(ctx, infoTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return info, err
	}
	resp, err := client.Do(req)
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
	return portOpenWithin(ctx, ip, port, scanDialTimeout)
}

func portOpenWithin(ctx context.Context, ip string, port int, timeout time.Duration) bool {
	d := net.Dialer{Timeout: timeout}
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
				if portOpen(ctx, ip, tizenPort) || portOpen(ctx, ip, tizenTLS) || portOpen(ctx, ip, legacyPort) {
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

// Package discovery finds Samsung TVs on the local network with SSDP and a scan of the /24 subnet.
package discovery

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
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
	// DriverSamsungLegacy is a 2010–2015 pre-Tizen/Orsay TV controlled over TCP port 55000.
	DriverSamsungLegacy = "samsung_legacy"
	// DriverSamsungEncrypted is a 2014–2015 (H/J) TV controlled via HTTP PIN pairing (8080) and encrypted socket.io (8000).
	DriverSamsungEncrypted = "samsung_encrypted"

	tizenPort            = 8001
	tizenTLS             = 8002
	encryptedSocketPort  = 8000
	encryptedPairingPort = 8080
	legacyPort           = 55000

	probeDialTimeout = 2 * time.Second
	upnpDialTimeout  = 600 * time.Millisecond
	upnpHTTPTimeout  = 2 * time.Second
	maxXMLBytes      = 64 << 10

	ssdpAddr        = "239.255.255.250:1900"
	ssdpWait        = 2500 * time.Millisecond
	scanDialTimeout = 600 * time.Millisecond
	scanWorkers     = 96
	infoTimeout     = 3 * time.Second
)

// UPnPInfo holds fields parsed from a TV's UPnP device description XML.
type UPnPInfo struct {
	URL          string `json:"url,omitempty"`
	FriendlyName string `json:"friendlyName,omitempty"`
	ModelName    string `json:"modelName,omitempty"`
	ModelNumber  string `json:"modelNumber,omitempty"`
	Manufacturer string `json:"manufacturer,omitempty"`
}

// DIALInfo describes the TV's DIAL Application-URL and YouTube app probe result.
type DIALInfo struct {
	DescriptionURL    string `json:"descriptionUrl,omitempty"`
	ApplicationURL    string `json:"applicationUrl,omitempty"`
	YouTubeURL        string `json:"youtubeUrl,omitempty"`
	YouTubeStatus     string `json:"youtubeStatus,omitempty"`
	YouTubeStatusCode int    `json:"youtubeStatusCode,omitempty"`
	YouTubeState      string `json:"youtubeState,omitempty"`
	YouTubeError      string `json:"youtubeError,omitempty"`
}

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
	// DIALURL is the DIAL Application-URL discovered via UPnP, if available.
	DIALURL string `json:"dialURL,omitempty"`
	// Note explains a TV the app cannot control.
	Note string `json:"note,omitempty"`
}

var (
	ssdpCacheMu sync.RWMutex
	ssdpCache   = map[string][]string{}
)

// CachedSSDPLocations returns any SSDP LOCATION URLs recently observed for ip.
func CachedSSDPLocations(ip string) []string {
	ssdpCacheMu.RLock()
	defer ssdpCacheMu.RUnlock()
	locs := ssdpCache[ip]
	if len(locs) == 0 {
		return nil
	}
	out := make([]string, len(locs))
	copy(out, locs)
	return out
}

func rememberSSDPLocations(ip string, locs []string) {
	if len(locs) == 0 {
		return
	}
	ssdpCacheMu.Lock()
	defer ssdpCacheMu.Unlock()
	merged := append([]string(nil), ssdpCache[ip]...)
	for _, u := range locs {
		if !containsString(merged, u) {
			merged = append(merged, u)
		}
	}
	ssdpCache[ip] = merged
}

// Discover returns the Samsung TVs that answer SSDP or have a remote control port open in the
// local /24 network, sorted by IP.
func Discover(ctx context.Context) ([]Device, error) {
	local, err := lan.Address("")
	if err != nil {
		return nil, fmt.Errorf("no Wi-Fi connection: %w", err)
	}

	candidates := make(map[string]struct{})
	ssdpLocs := make(map[string][]string)
	var mu sync.Mutex
	add := func(ip string, locs []string) {
		mu.Lock()
		candidates[ip] = struct{}{}
		for _, u := range locs {
			if !containsString(ssdpLocs[ip], u) {
				ssdpLocs[ip] = append(ssdpLocs[ip], u)
			}
		}
		mu.Unlock()
		rememberSSDPLocations(ip, locs)
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for ip, locs := range ssdpSearch(ctx) {
			add(ip, locs)
		}
	}()
	go func() {
		defer wg.Done()
		for _, ip := range scanSubnet(ctx, local) {
			add(ip, nil)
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
		go func(ip string, locs []string) {
			defer pwg.Done()
			if d, err := probeWithLocations(ctx, ip, locs); err == nil {
				dmu.Lock()
				devices = append(devices, d)
				dmu.Unlock()
			}
		}(ip, ssdpLocs[ip])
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
	return probeWithLocations(ctx, ip, nil)
}

func probeWithLocations(ctx context.Context, ip string, locs []string) (Device, error) {
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed == nil {
		return Device{}, fmt.Errorf("%q is not an IP address", ip)
	}
	if parsed.To4() == nil {
		return Device{}, fmt.Errorf("%q is an IPv6 address: use the TV's IPv4 address, like 192.168.1.20", ip)
	}
	ip = parsed.String()

	// Prefer 2014–2015 H/J encrypted PIN pairing when port 8000 and 8080 pairing endpoints respond.
	// Checked before /api/v2/ and legacy 55000 because some J-series TVs also answer /api/v2/ or 55000.
	if isEncryptedTV(ctx, ip) {
		return encryptedDevice(ctx, ip, locs), nil
	}
	info, secure, err := tizenInfo(ctx, ip)
	if err == nil {
		year := ModelYear(info.Device.ModelName, info.Device.Model)
		d := Device{
			IP: ip, Name: info.name(), Model: info.Device.ModelName, Driver: DriverSamsung,
			MAC: info.Device.WifiMac, Year: year, Power: info.Device.PowerState,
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
		return legacyDevice(ctx, ip, locs), nil
	}
	return Device{}, fmt.Errorf("No Samsung TV answers at %s (remote-control ports 8001, 8002, 8080/8000 and 55000 are closed or blocked)", ip)
}

func legacyDevice(ctx context.Context, ip string, locs []string) Device {
	upnp, dial := ProbeUPnPAndDIAL(ctx, ip, locs)
	model := strings.TrimSpace(upnp.ModelName)
	if model == "" {
		model = strings.TrimSpace(upnp.ModelNumber)
	}
	name := strings.TrimSpace(upnp.FriendlyName)
	if name == "" {
		name = model
	}
	if name == "" {
		name = "Samsung TV (2010–2015)"
	}
	return Device{
		IP:      ip,
		Name:    name,
		Model:   model,
		Driver:  DriverSamsungLegacy,
		Year:    ModelYear(model, ""),
		DIALURL: dial.ApplicationURL,
	}
}

func encryptedDevice(ctx context.Context, ip string, locs []string) Device {
	upnp, dial := ProbeUPnPAndDIAL(ctx, ip, locs)
	model := strings.TrimSpace(upnp.ModelName)
	if model == "" {
		model = strings.TrimSpace(upnp.ModelNumber)
	}
	name := strings.TrimSpace(upnp.FriendlyName)
	if name == "" {
		name = model
	}
	if name == "" {
		name = "Samsung TV (2014–2015 PIN)"
	}
	year := ModelYear(model, "")
	if year == 0 {
		year = 2014
	}
	return Device{
		IP:      ip,
		Name:    name,
		Model:   model,
		Driver:  DriverSamsungEncrypted,
		Year:    year,
		DIALURL: dial.ApplicationURL,
	}
}

// ProbeDriver probes ip forcing a specific driver (e.g. DriverSamsungLegacy as fallback).
func ProbeDriver(ctx context.Context, ip, driver string) (Device, error) {
	if driver == "" {
		return Probe(ctx, ip)
	}
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed == nil {
		return Device{}, fmt.Errorf("%q is not an IP address", ip)
	}
	if parsed.To4() == nil {
		return Device{}, fmt.Errorf("%q is an IPv6 address: use the TV's IPv4 address, like 192.168.1.20", ip)
	}
	ip = parsed.String()
	switch driver {
	case DriverSamsungLegacy:
		if !portOpenWithin(ctx, ip, legacyPort, probeDialTimeout) {
			return Device{}, fmt.Errorf("Legacy remote port %d is not open at %s", legacyPort, ip)
		}
		return legacyDevice(ctx, ip, nil), nil
	case DriverSamsungEncrypted:
		if !isEncryptedTV(ctx, ip) {
			return Device{}, fmt.Errorf("Encrypted PIN pairing ports (8080/8000) did not answer at %s", ip)
		}
		return encryptedDevice(ctx, ip, nil), nil
	default:
		return Probe(ctx, ip)
	}
}

// ProbeUPnPAndDIAL fetches UPnP device description XML (friendlyName, modelName, modelNumber,
// manufacturer) and the DIAL Application-URL header from SSDP LOCATIONs or well-known legacy ports.
func ProbeUPnPAndDIAL(ctx context.Context, ip string, extraLocations []string) (UPnPInfo, DIALInfo) {
	var (
		upnp UPnPInfo
		dial DIALInfo
	)

	var urls []string
	addURL := func(u string) {
		u = strings.TrimSpace(u)
		if u != "" && !containsString(urls, u) {
			urls = append(urls, u)
		}
	}
	for _, u := range extraLocations {
		addURL(u)
	}
	for _, u := range CachedSSDPLocations(ip) {
		addURL(u)
	}

	// Probe which description ports are open in parallel before issuing HTTP requests.
	knownPorts := []struct {
		port  int
		paths []string
	}{
		{7676, []string{"/smp_2_", "/smp_4_", "/smp_6_", "/smp_7_", "/smp_8_", "/smp_10_", "/smp_14_", "/smp_15_", "/rcr/", "/rcr/RemoteControlReceiver.xml", "/dial/dd.xml", "/"}},
		{52235, []string{"/dmr/SamsungMRDesc.xml", "/MainTVServer2/MainTVServer2.xml", "/rcr/RemoteControlReceiver.xml", "/dial/dd.xml", "/"}},
		{8080, []string{"/dd.xml", "/dial/dd.xml", "/ws/app/dial/dd.xml", "/description.xml", "/"}},
		{80, []string{"/dd.xml", "/dial/dd.xml"}},
	}
	open := make([]bool, len(knownPorts))
	var wg sync.WaitGroup
	for i, kp := range knownPorts {
		wg.Add(1)
		go func(i, port int) {
			defer wg.Done()
			open[i] = portOpenWithin(ctx, ip, port, upnpDialTimeout)
		}(i, kp.port)
	}
	wg.Wait()

	for i, kp := range knownPorts {
		if !open[i] {
			continue
		}
		base := fmt.Sprintf("http://%s", net.JoinHostPort(ip, fmt.Sprint(kp.port)))
		for _, p := range kp.paths {
			addURL(base + p)
		}
	}

	client := &http.Client{Timeout: upnpHTTPTimeout}
	for _, u := range urls {
		if ctx.Err() != nil {
			break
		}
		if upnp.FriendlyName != "" && upnp.ModelName != "" && upnp.Manufacturer != "" && dial.ApplicationURL != "" {
			break
		}
		gotUPnP, appURL := fetchDescriptionURL(ctx, client, u)
		if appURL != "" && dial.ApplicationURL == "" {
			dial.ApplicationURL = appURL
			dial.DescriptionURL = u
		}
		if gotUPnP.FriendlyName != "" || gotUPnP.ModelName != "" || gotUPnP.ModelNumber != "" || gotUPnP.Manufacturer != "" {
			if upnp.URL == "" {
				upnp.URL = u
			}
			if upnp.FriendlyName == "" {
				upnp.FriendlyName = gotUPnP.FriendlyName
			}
			if upnp.ModelName == "" {
				upnp.ModelName = gotUPnP.ModelName
			}
			if upnp.ModelNumber == "" {
				upnp.ModelNumber = gotUPnP.ModelNumber
			}
			if upnp.Manufacturer == "" {
				upnp.Manufacturer = gotUPnP.Manufacturer
			}
		}
	}
	return upnp, dial
}

func fetchDescriptionURL(ctx context.Context, client *http.Client, rawURL string) (UPnPInfo, string) {
	reqCtx, cancel := context.WithTimeout(ctx, upnpHTTPTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return UPnPInfo{}, ""
	}
	resp, err := client.Do(req)
	if err != nil {
		return UPnPInfo{}, ""
	}
	defer func() { _ = resp.Body.Close() }()

	appURL := resolveApplicationURL(rawURL, resp.Header.Get("Application-URL"))
	if resp.StatusCode != http.StatusOK {
		return UPnPInfo{}, appURL
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxXMLBytes))
	if err != nil || len(body) == 0 {
		return UPnPInfo{}, appURL
	}
	return parseUPnPXML(body), appURL
}

func resolveApplicationURL(baseURL, appURL string) string {
	appURL = strings.TrimSpace(appURL)
	if appURL == "" {
		return ""
	}
	parsed, err := url.Parse(appURL)
	if err != nil {
		return appURL
	}
	if parsed.IsAbs() {
		return parsed.String()
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		return appURL
	}
	return base.ResolveReference(parsed).String()
}

type upnpRootXML struct {
	Device struct {
		FriendlyName string `xml:"friendlyName"`
		ModelName    string `xml:"modelName"`
		ModelNumber  string `xml:"modelNumber"`
		Manufacturer string `xml:"manufacturer"`
	} `xml:"device"`
}

func parseUPnPXML(data []byte) UPnPInfo {
	var root upnpRootXML
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	if err := dec.Decode(&root); err != nil {
		return UPnPInfo{}
	}
	return UPnPInfo{
		FriendlyName: strings.TrimSpace(root.Device.FriendlyName),
		ModelName:    strings.TrimSpace(root.Device.ModelName),
		ModelNumber:  strings.TrimSpace(root.Device.ModelNumber),
		Manufacturer: strings.TrimSpace(root.Device.Manufacturer),
	}
}

type dialServiceXML struct {
	Name  string `xml:"name"`
	State string `xml:"state"`
}

// ResolveDIALURL looks up the DIAL Application-URL of the TV at ip via UPnP/SSDP, "" when none is advertised.
func ResolveDIALURL(ctx context.Context, ip string) string {
	_, dial := ProbeUPnPAndDIAL(ctx, ip, nil)
	return dial.ApplicationURL
}

// CheckDIALYouTube issues GET <Application-URL>/YouTube, then the well-known fallback addresses,
// and returns the first 2xx answer (or else the first answer) with its DIAL state for diagnostics.
func CheckDIALYouTube(ctx context.Context, ip, appURL string) DIALInfo {
	info := DIALInfo{ApplicationURL: strings.TrimSpace(appURL)}
	candidates := tv.DIALYouTubeEndpoints(ip, info.ApplicationURL)

	client := &http.Client{Timeout: upnpHTTPTimeout}
	var lastErr string
	found := false
	for _, u := range candidates {
		reqCtx, cancel := context.WithTimeout(ctx, upnpHTTPTimeout)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u, nil)
		if err != nil {
			cancel()
			lastErr = err.Error()
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			cancel()
			lastErr = err.Error()
			if !found && info.YouTubeURL == "" {
				info.YouTubeError = err.Error()
				info.YouTubeURL = u
			}
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
		_ = resp.Body.Close()
		cancel()

		if found && resp.StatusCode != http.StatusOK {
			continue
		}
		info.YouTubeURL = u
		info.YouTubeStatus = resp.Status
		info.YouTubeStatusCode = resp.StatusCode
		info.YouTubeError = ""
		info.YouTubeState = ""
		found = true
		if resp.StatusCode == http.StatusOK && len(body) > 0 {
			var svc dialServiceXML
			dec := xml.NewDecoder(bytes.NewReader(body))
			dec.Strict = false
			if dec.Decode(&svc) == nil {
				info.YouTubeState = strings.TrimSpace(svc.State)
			}
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return info
		}
	}
	if !found {
		info.YouTubeError = lastErr
	}
	return info
}

// isEncryptedTV reports whether ip responds on the 2014–2015 Samsung H/J pairing endpoints
// (HTTP 8080 /ws/apps/CloudPINPage or /ws/pairing) and has socket.io port 8000 open.
func isEncryptedTV(ctx context.Context, ip string) bool {
	if !portOpenWithin(ctx, ip, encryptedSocketPort, probeDialTimeout) || !portOpenWithin(ctx, ip, encryptedPairingPort, probeDialTimeout) {
		return false
	}
	probeCtx, cancel := context.WithTimeout(ctx, infoTimeout)
	defer cancel()
	client := &http.Client{Timeout: infoTimeout}
	for _, path := range []string{"/ws/apps/CloudPINPage", "/ws/pairing?step=0&app_id=12345&device_id=rtv-probe&type=1"} {
		u := fmt.Sprintf("http://%s%s", net.JoinHostPort(ip, fmt.Sprint(encryptedPairingPort)), path)
		req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, u, nil)
		if err != nil {
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		_ = resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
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
				if portOpen(ctx, ip, tizenPort) || portOpen(ctx, ip, tizenTLS) || portOpen(ctx, ip, encryptedSocketPort) || portOpen(ctx, ip, legacyPort) {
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

// ssdpSearch multicasts M-SEARCH for Samsung RemoteControlReceiver and DIAL and returns
// the discovered TV IP addresses mapped to their SSDP LOCATION URLs.
func ssdpSearch(ctx context.Context) map[string][]string {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		return nil
	}
	defer func() { _ = conn.Close() }()
	dst, err := net.ResolveUDPAddr("udp4", ssdpAddr)
	if err != nil {
		return nil
	}
	targets := []string{
		"urn:samsung.com:device:RemoteControlReceiver:1",
		"urn:dial-multiscreen-org:service:dial:1",
		"urn:samsung.com:device:MainTVServer2:1",
	}
	for _, st := range targets {
		msg := "M-SEARCH * HTTP/1.1\r\nHOST: " + ssdpAddr + "\r\nMAN: \"ssdp:discover\"\r\nMX: 2\r\nST: " + st + "\r\n\r\n"
		_, _ = conn.WriteToUDP([]byte(msg), dst)
	}

	deadline := time.Now().Add(ssdpWait)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetReadDeadline(deadline)
	out := make(map[string][]string)
	buf := make([]byte, 2048)
	for {
		n, addr, err := conn.ReadFromUDP(buf)
		if err != nil {
			return out
		}
		raw := string(buf[:n])
		lower := strings.ToLower(raw)
		if !strings.Contains(lower, "samsung") && !strings.Contains(lower, "dial") {
			continue
		}
		ip := addr.IP.String()
		if _, exists := out[ip]; !exists {
			out[ip] = nil
		}
		if loc := parseSSDPHeader(raw, "location"); loc != "" {
			if !containsString(out[ip], loc) {
				out[ip] = append(out[ip], loc)
			}
		}
	}
}

func parseSSDPHeader(raw, name string) string {
	for _, line := range strings.Split(raw, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(k), name) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func containsString(slice []string, item string) bool {
	for _, s := range slice {
		if s == item {
			return true
		}
	}
	return false
}

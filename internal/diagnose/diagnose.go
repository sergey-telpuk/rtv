// Package diagnose collects what a user can send in one screenshot when the TV does not pair:
// which ports answer, what the TV's REST API says and how its remote channel reacts.
package diagnose

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/sergey-telpuk/rtv/internal/discovery"
	"github.com/sergey-telpuk/rtv/internal/lan"
	"github.com/sergey-telpuk/rtv/internal/tv"
	"github.com/sergey-telpuk/rtv/internal/version"
)

const (
	portTimeout  = 2 * time.Second
	restTimeout  = 3 * time.Second
	wsWindow     = 6 * time.Second
	maxRESTBytes = 2500
	appName      = "RTV Remote"
)

// diagPorts: 8001 ws/REST (2016+), 8002 wss (2018+), 55000 legacy (2010-2015 Orsay),
// 7676/52235 UPnP, 8080/80 DIAL or encrypted (2014-2015), 8000 encrypted, 9197 DLNA.
var diagPorts = []int{8001, 8002, 55000, 7676, 52235, 8080, 8000, 9197, 80}

// Saved describes what the app knows about the TV before diagnosing.
type Saved struct {
	Name                string
	Driver              string
	Endpoint            string
	Paired              bool
	DIALAppURL          string
	// LastPair is the trace of the last pairing attempt in this app run.
	LastPair            []tv.RemoteAttempt
	LastLegacyHandshake *tv.LegacyHandshake
}

// Report is the result: Text is the screenshot-friendly page, Hints the plain-language verdict.
type Report struct {
	Text   string              `json:"text"`
	Hints  []string            `json:"hints"`
	Legacy *tv.LegacyHandshake `json:"legacy,omitempty"`
	UPnP   *discovery.UPnPInfo `json:"upnp,omitempty"`
	DIAL   *discovery.DIALInfo `json:"dial,omitempty"`
}

type portResult struct {
	Port    int
	Open    bool
	Latency time.Duration
	Err     string
}

type restResult struct {
	URL    string
	Status int
	Err    string
	Body   []byte
	Info   map[string]any
}

// Run diagnoses the TV at ip. Probing the remote channel makes a TV that has not seen
// "RTV Remote" before show its Allow prompt, which is itself a useful observation.
func Run(ctx context.Context, ip string, saved *Saved) Report {
	ip = strings.TrimSpace(ip)
	var b strings.Builder
	var hints []string
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	phone := "unknown"
	if p, err := lan.Address(net.JoinHostPort(ip, "8001")); err == nil {
		phone = p.String()
	}
	line("RTV Remote diagnostics")
	line("app v%s, %s/%s, %s", version.Version, runtime.GOOS, runtime.GOARCH, runtime.Version())
	line("time  %s", time.Now().UTC().Format("2006-01-02 15:04:05 UTC"))
	line("phone %s", phone)
	line("TV    %s", ip)
	if saved != nil && saved.Name != "" {
		paired := "no"
		if saved.Paired {
			paired = "yes"
		}
		line("saved %s, driver %s, channel %s, paired %s", saved.Name, saved.Driver, saved.Endpoint, paired)
	}
	if parsed := net.ParseIP(ip); parsed == nil || parsed.To4() == nil {
		hints = append(hints, "The TV address must be an IPv4 address like 192.168.1.20.")
	} else if phone != "unknown" && !sameSubnet24(parsed, phone) {
		hints = append(hints, fmt.Sprintf("The phone (%s) and the TV (%s) are on different subnets: connect both to the same Wi-Fi, not a guest network.", phone, ip))
	}

	var (
		ports []portResult
		rests []restResult
		upnp  discovery.UPnPInfo
		dial  discovery.DIALInfo
		wg    sync.WaitGroup
	)
	wg.Add(3)
	go func() { defer wg.Done(); ports = checkPorts(ctx, ip) }()
	go func() { defer wg.Done(); rests = fetchREST(ctx, ip) }()
	go func() { defer wg.Done(); upnp, dial = discovery.ProbeUPnPAndDIAL(ctx, ip, nil) }()
	wg.Wait()

	if dial.ApplicationURL == "" && saved != nil && saved.DIALAppURL != "" {
		dial.ApplicationURL = saved.DIALAppURL
	}
	ytDial := discovery.CheckDIALYouTube(ctx, ip, dial.ApplicationURL)
	dial.YouTubeURL = ytDial.YouTubeURL
	dial.YouTubeStatus = ytDial.YouTubeStatus
	dial.YouTubeStatusCode = ytDial.YouTubeStatusCode
	dial.YouTubeState = ytDial.YouTubeState
	dial.YouTubeError = ytDial.YouTubeError

	line("")
	line("PORTS")
	open := map[int]bool{}
	var openText []string
	closed := map[string][]string{}
	var closedOrder []string
	for _, p := range ports {
		if p.Open {
			open[p.Port] = true
			openText = append(openText, fmt.Sprintf("%d (%d ms)", p.Port, p.Latency.Milliseconds()))
			continue
		}
		if _, ok := closed[p.Err]; !ok {
			closedOrder = append(closedOrder, p.Err)
		}
		closed[p.Err] = append(closed[p.Err], fmt.Sprint(p.Port))
	}
	if len(openText) == 0 {
		openText = []string{"none"}
	}
	line("  open: %s", strings.Join(openText, ", "))
	for _, e := range closedOrder {
		line("  closed (%s): %s", e, strings.Join(closed[e], ", "))
	}

	line("")
	line("REST /api/v2/")
	var info map[string]any
	for _, r := range rests {
		if r.Err != "" {
			line("  %s -> %s", restLabel(r.URL), r.Err)
			continue
		}
		line("  %s -> HTTP %d", restLabel(r.URL), r.Status)
		if info == nil && r.Info != nil {
			info = r.Info
		}
	}
	power, raw := "", ""
	if info != nil {
		dev, _ := info["device"].(map[string]any)
		get := func(m map[string]any, k string) string {
			if v, ok := m[k]; ok && v != nil {
				return fmt.Sprint(v)
			}
			return "-"
		}
		model := get(dev, "modelName")
		power = get(dev, "PowerState")
		line("  modelName %s (%s)", model, yearText(model, get(dev, "model")))
		line("  model %s | type %s", get(dev, "model"), get(dev, "type"))
		line("  name %s", get(dev, "name"))
		line("  OS %s | FrameTV %s | TokenAuth %s", get(dev, "OS"), get(dev, "FrameTVSupport"), get(dev, "TokenAuthSupport"))
		line("  power %s | net %s | country %s", power, get(dev, "networkType"), get(dev, "countryCode"))
		if power == "-" {
			power = ""
		}
		for _, r := range rests {
			if r.Info != nil {
				raw = prettyTruncate(r.Body)
				break
			}
		}
	} else {
		line("  no answer: not a 2016+ Samsung TV, or its network control is off")
	}

	line("")
	line("REMOTE CHANNEL (new remote, no token; the TV may show Allow now)")
	var wsTraces []tv.RemoteAttempt
	for _, ep := range []tv.Endpoint{tv.EndpointTLS, tv.EndpointPlain} {
		if !open[ep.Port] {
			wsTraces = append(wsTraces, tv.RemoteAttempt{Endpoint: ep.String(), Outcome: tv.OutcomeRefused, Detail: "port closed, not tried"})
			continue
		}
		wsTraces = append(wsTraces, tv.ProbeRemote(ctx, ip, ep, appName, wsWindow))
	}
	for _, a := range wsTraces {
		writeAttempt(&b, a)
	}

	line("")
	line("ENCRYPTED PIN PAIRING (8080 /ws/pairing & 8000 socket.io)")
	enc8080OK, enc8000OK := probeEncryptedDiag(ctx, ip, open, line)

	var legacyHS *tv.LegacyHandshake
	if open[55000] {
		line("")
		line("LEGACY PORT 55000 HANDSHAKE")
		cfg := tv.SamsungLegacyConfig{Host: ip, AppName: appName, Timeout: 3 * time.Second}
		if phone != "unknown" {
			cfg.LocalIP = phone
		}
		hs := tv.ProbeLegacyHandshake(ctx, cfg)
		legacyHS = &hs
		writeLegacyHandshake(&b, "probe", hs)
		if saved != nil && saved.LastLegacyHandshake != nil && len(saved.LastLegacyHandshake.Frames) > 0 {
			writeLegacyHandshake(&b, "last pair", *saved.LastLegacyHandshake)
		}
	}

	line("")
	line("UPnP DESCRIPTION")
	if upnp.URL != "" || upnp.FriendlyName != "" || upnp.ModelName != "" || upnp.ModelNumber != "" || upnp.Manufacturer != "" {
		if upnp.URL != "" {
			line("  url          %s", upnp.URL)
		}
		line("  friendlyName %s", orDash(upnp.FriendlyName))
		line("  modelName    %s", orDash(upnp.ModelName))
		line("  modelNumber  %s", orDash(upnp.ModelNumber))
		line("  manufacturer %s", orDash(upnp.Manufacturer))
	} else {
		line("  no UPnP description XML found on ports 7676/52235/8080/80")
	}

	line("")
	line("DIAL (YOUTUBE)")
	if dial.DescriptionURL != "" {
		line("  description     %s", dial.DescriptionURL)
	}
	line("  Application-URL %s", orDash(dial.ApplicationURL))
	if saved != nil {
		line("  saved dialURL   %s", orDash(saved.DIALAppURL))
	}
	if dial.YouTubeURL != "" {
		if dial.YouTubeError != "" {
			line("  GET %s -> %s", dial.YouTubeURL, dial.YouTubeError)
		} else if dial.YouTubeState != "" {
			line("  GET %s -> HTTP %s (state: %s)", dial.YouTubeURL, dial.YouTubeStatus, dial.YouTubeState)
		} else {
			line("  GET %s -> HTTP %s", dial.YouTubeURL, dial.YouTubeStatus)
		}
	}

	if saved != nil && len(saved.LastPair) > 0 {
		line("")
		line("LAST PAIRING ATTEMPT")
		for _, a := range saved.LastPair {
			writeAttempt(&b, a)
		}
	}

	hints = append(hints, verdict(ip, open, info, power, wsTraces, legacyHS, saved, enc8080OK, enc8000OK)...)
	line("")
	line("WHAT THIS MEANS")
	for _, h := range hints {
		for i, l := range wrap(h, 48) {
			if i == 0 {
				line("  - %s", l)
			} else {
				line("    %s", l)
			}
		}
	}
	if raw != "" {
		line("")
		line("RAW /api/v2/ JSON")
		for _, l := range strings.Split(raw, "\n") {
			line("  %s", l)
		}
	}
	return Report{Text: b.String(), Hints: hints, Legacy: legacyHS, UPnP: &upnp, DIAL: &dial}
}

func writeLegacyHandshake(b *strings.Builder, label string, hs tv.LegacyHandshake) {
	fmt.Fprintf(b, "  %s tcp:%d -> %s\n", label, hs.Port, strings.ToUpper(orDash(hs.Outcome)))
	if hs.Error != "" && hs.Outcome != "denied" && hs.Outcome != "timeout" {
		fmt.Fprintf(b, "    error: %s\n", hs.Error)
	}
	for i, f := range hs.Frames {
		fmt.Fprintf(b, "    frame %d [%s]: %s\n", i+1, f.App, f.Meaning)
		fmt.Fprintf(b, "      payload: %s\n", f.PayloadHex)
		fmt.Fprintf(b, "      raw:     %s\n", f.RawHex)
	}
	if len(hs.Frames) == 0 {
		b.WriteString("    frames: (none)\n")
	}
}

func writeAttempt(b *strings.Builder, a tv.RemoteAttempt) {
	token := "no token"
	if a.UsedToken {
		token = "saved token"
	}
	fmt.Fprintf(b, "  %s (%s) -> %s", a.Endpoint, token, strings.ToUpper(a.Outcome))
	if a.HTTPStatus != 0 {
		fmt.Fprintf(b, ", HTTP %d", a.HTTPStatus)
	}
	if a.ElapsedMS > 0 {
		fmt.Fprintf(b, ", %d ms", a.ElapsedMS)
	}
	b.WriteString("\n")
	if a.Detail != "" && a.Outcome != tv.OutcomeUnauthorized && a.Outcome != tv.OutcomeTimeout {
		fmt.Fprintf(b, "    %s\n", a.Detail)
	}
	if a.Nudged {
		b.WriteString("    sent a harmless query after 4 s of silence\n")
	}
	for _, e := range a.Events {
		fmt.Fprintf(b, "    TV said: %s\n", truncate(e, 200))
	}
	if len(a.Events) == 0 && a.HTTPStatus == 101 {
		b.WriteString("    TV said: (nothing)\n")
	}
}

func verdict(ip string, open map[int]bool, info map[string]any, power string, ws []tv.RemoteAttempt, legacy *tv.LegacyHandshake, saved *Saved, enc8080OK, enc8000OK bool) []string {
	var h []string
	anyOpen := len(open) > 0
	if !anyOpen {
		h = append(h, "No TV port answers. The TV is off or in deep standby, on another network, or blocks the phone (guest Wi-Fi, client isolation). Turn the TV fully on and check the IP.")
	}
	if power != "" && !strings.EqualFold(power, "on") {
		h = append(h, fmt.Sprintf("The TV reports PowerState %q: some models do not show the Allow prompt in standby. Turn the picture on first.", power))
	}
	if enc8080OK && enc8000OK {
		h = append(h, "2014-2015 (H/J series) encrypted PIN pairing endpoints (8080 /ws/pairing and 8000 socket.io) responded. Select the TV and enter the 4-digit PIN shown on screen.")
	} else if info == nil && open[55000] {
		switch {
		case legacy != nil && legacy.Outcome == "denied":
			h = append(h, "Port 55000 denied access: unblock RTV Remote in Menu > Network > AllShare Settings (or Multimedia > Device Connection Manager) and try again.")
		case legacy != nil && legacy.Outcome == "waiting":
			h = append(h, "Port 55000 is open (2010-2015 Orsay legacy TV) and waiting for approval: press Allow on the TV screen.")
		case legacy != nil && legacy.Outcome == "allowed":
			h = append(h, "Port 55000 is open (2010-2015 Orsay legacy TV) and accepted RTV Remote. Keys use port 55000 and YouTube uses DIAL.")
		default:
			h = append(h, "Port 55000 is open (2010-2015 Orsay legacy TV). It is controlled over port 55000 and shows an Allow prompt the first time.")
		}
	} else if info == nil && open[8080] && (open[8000] || open[7676] || open[9197]) {
		h = append(h, "Looks like a 2014-2015 (H/J series) TV: try PIN pairing (ports 8080/8000), or tap Try legacy mode (port 55000) if PIN pairing fails.")
	}
	if info != nil {
		dev, _ := info["device"].(map[string]any)
		model := fmt.Sprint(dev["modelName"])
		if y := discovery.ModelYear(model, fmt.Sprint(dev["model"])); y == 2014 || y == 2015 {
			h = append(h, fmt.Sprintf("Model %s is from %d (H/J series): uses encrypted PIN pairing on ports 8080/8000.", model, y))
		}
		if fmt.Sprint(dev["TokenAuthSupport"]) == "true" && !open[8002] {
			h = append(h, "The TV needs the secure port 8002 (token auth) but it is closed. Turn the TV fully on; if it stays closed, check IP Remote / Power On with Mobile in network settings.")
		}
	}
	groups := map[string][]tv.RemoteAttempt{}
	var order []string
	for _, a := range ws {
		if _, ok := groups[a.Outcome]; !ok {
			order = append(order, a.Outcome)
		}
		groups[a.Outcome] = append(groups[a.Outcome], a)
	}
	for _, outcome := range order {
		as := groups[outcome]
		names := make([]string, len(as))
		for i, a := range as {
			names[i] = a.Endpoint
		}
		who := strings.Join(names, " and ")
		switch outcome {
		case tv.OutcomeUnauthorized:
			h = append(h, who+" answered UNAUTHORIZED without asking: set Settings > General > External Device Manager > Device Connection Manager > Access Notification to First time only, and remove RTV Remote from Device List (or set it to Allow).")
		case tv.OutcomeTLS:
			h = append(h, fmt.Sprintf("%s failed during the TLS handshake (%s). Send this screenshot.", who, as[0].Detail))
		case tv.OutcomeConnected:
			h = append(h, who+" accepted the new remote at once (no prompt needed).")
		case tv.OutcomeSilent:
			h = append(h, who+" accepted the connection and stayed silent, which is what a TV does while its Allow prompt is on screen. Look at the TV; if there is no prompt, Access Notification is Off or RTV Remote is Denied in the Device List.")
		case tv.OutcomeTimeout:
			h = append(h, who+" showed its Allow prompt and gave up waiting. Choose Allow with the TV's own remote within 30 seconds.")
		case tv.OutcomeRejected:
			h = append(h, fmt.Sprintf("%s rejected the WebSocket upgrade (HTTP %d).", who, as[0].HTTPStatus))
		case tv.OutcomeClosed, tv.OutcomeError:
			h = append(h, fmt.Sprintf("%s: %s", who, as[0].Detail))
		}
	}
	if saved != nil && len(saved.LastPair) > 0 {
		last := saved.LastPair[len(saved.LastPair)-1]
		h = append(h, fmt.Sprintf("Last pairing ended with %s on %s.", strings.ToUpper(last.Outcome), last.Endpoint))
	}
	if len(h) == 0 {
		h = append(h, "Nothing obviously wrong. Send this screenshot together with the TV model and year.")
	}
	return h
}

func probeEncryptedDiag(ctx context.Context, ip string, open map[int]bool, line func(string, ...any)) (ok8080 bool, ok8000 bool) {
	if !open[8080] && !open[8000] {
		line("  (skipped: ports 8080 and 8000 are closed)")
		return false, false
	}
	client := &http.Client{Timeout: restTimeout}
	doGet := func(label, rawURL string) (int, string, error) {
		rctx, cancel := context.WithTimeout(ctx, restTimeout)
		defer cancel()
		req, err := http.NewRequestWithContext(rctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return 0, "", err
		}
		resp, err := client.Do(req)
		if err != nil {
			line("  %-24s err: %s", label, shortErr(err))
			return 0, "", err
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		snippet := strings.TrimSpace(strings.ReplaceAll(string(body), "\n", " "))
		if len(snippet) > 80 {
			snippet = snippet[:80] + "…"
		}
		if snippet != "" {
			line("  %-24s HTTP %d  %s", label, resp.StatusCode, snippet)
		} else {
			line("  %-24s HTTP %d", label, resp.StatusCode)
		}
		return resp.StatusCode, string(body), nil
	}
	if open[8080] {
		if code, _, err := doGet("8080 /ws/apps/CloudPIN", fmt.Sprintf("http://%s:8080/ws/apps/CloudPINPage", ip)); err == nil && code >= 200 && code < 300 {
			ok8080 = true
		}
		if code, _, err := doGet("8080 /ws/pairing?step=0", fmt.Sprintf("http://%s:8080/ws/pairing?step=0&app_id=12345&device_id=rtv-diag&type=1", ip)); err == nil && code >= 200 && code < 300 {
			ok8080 = true
		}
	} else {
		line("  8080 /ws/pairing         closed")
	}
	if open[8000] {
		if code, body, err := doGet("8000 /socket.io/1/", fmt.Sprintf("http://%s:8000/socket.io/1/?t=%d", ip, time.Now().UnixMilli())); err == nil && code >= 200 && code < 300 && strings.Contains(body, ":") {
			ok8000 = true
		}
	} else {
		line("  8000 /socket.io/1/       closed")
	}
	return ok8080, ok8000
}

func checkPorts(ctx context.Context, ip string) []portResult {
	out := make([]portResult, len(diagPorts))
	var wg sync.WaitGroup
	for i, p := range diagPorts {
		wg.Add(1)
		go func(i int, port int) {
			defer wg.Done()
			res := portResult{Port: port}
			start := time.Now()
			d := net.Dialer{Timeout: portTimeout}
			conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ip, fmt.Sprint(port)))
			if err != nil {
				res.Err = shortErr(err)
			} else {
				_ = conn.Close()
				res.Open = true
				res.Latency = time.Since(start)
			}
			out[i] = res
		}(i, p)
	}
	wg.Wait()
	return out
}

func fetchREST(ctx context.Context, ip string) []restResult {
	urls := discovery.RESTInfoURLs(ip)
	out := make([]restResult, len(urls))
	var wg sync.WaitGroup
	for i, u := range urls {
		wg.Add(1)
		go func(i int, u string) {
			defer wg.Done()
			res := restResult{URL: u}
			rctx, cancel := context.WithTimeout(ctx, restTimeout)
			defer cancel()
			req, err := http.NewRequestWithContext(rctx, http.MethodGet, u, nil)
			if err == nil {
				var resp *http.Response
				resp, err = discovery.RESTClient(restTimeout).Do(req)
				if err == nil {
					defer func() { _ = resp.Body.Close() }()
					res.Status = resp.StatusCode
					res.Body, _ = io.ReadAll(io.LimitReader(resp.Body, 64<<10))
					var m map[string]any
					if json.Unmarshal(res.Body, &m) == nil {
						res.Info = m
					}
				}
			}
			if err != nil {
				res.Err = shortErr(err)
			}
			out[i] = res
		}(i, u)
	}
	wg.Wait()
	return out
}

func prettyTruncate(raw []byte) string {
	var buf bytes.Buffer
	if err := json.Indent(&buf, []byte(tv.MaskToken(string(raw))), "", "  "); err != nil {
		return truncate(string(raw), maxRESTBytes)
	}
	return truncate(buf.String(), maxRESTBytes)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "\n…(truncated)"
}

var errPrefixRe = regexp.MustCompile(`^(?:\w+ "[^"]*": )?(?:dial tcp [^ ]+: )?(?:connect: )?`)

func shortErr(err error) string {
	return errPrefixRe.ReplaceAllString(tv.MaskToken(err.Error()), "")
}

func yearText(model, code string) string {
	if y := discovery.ModelYear(model, code); y != 0 {
		return fmt.Sprintf("year %d", y)
	}
	return "year unknown"
}

func restLabel(url string) string {
	switch {
	case strings.HasPrefix(url, "https://"):
		return "https:8002"
	default:
		return "http:8001"
	}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func sameSubnet24(tvIP net.IP, phone string) bool {
	p := net.ParseIP(phone).To4()
	t := tvIP.To4()
	return p != nil && t != nil && bytes.Equal(p[:3], t[:3])
}

func wrap(s string, width int) []string {
	var lines []string
	cur := ""
	for _, w := range strings.Fields(s) {
		if cur != "" && len(cur)+1+len(w) > width {
			lines = append(lines, cur)
			cur = w
			continue
		}
		if cur != "" {
			cur += " "
		}
		cur += w
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

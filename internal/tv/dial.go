package tv

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	dialRequestTimeout = 6 * time.Second
	dialConnectTimeout = 3 * time.Second
	dialResolveTimeout = 6 * time.Second
	dialRetryResolve   = time.Minute
)

// DIALResolver looks up the DIAL Application-URL of a TV (UPnP/SSDP), or returns "" when unknown.
type DIALResolver func(ctx context.Context) string

// DIALYouTubeEndpoints lists the YouTube DIAL URLs to try for host, best first: the Application-URL
// advertised by the TV, then the well-known Samsung locations.
func DIALYouTubeEndpoints(host, appURL string) []string {
	return DIALEndpoints(host, appURL, "YouTube")
}

// DIALEndpoints lists the DIAL URLs of the app called name for host, best first.
func DIALEndpoints(host, appURL, name string) []string {
	var out []string
	add := func(u string) {
		for _, existing := range out {
			if existing == u {
				return
			}
		}
		out = append(out, u)
	}
	if base := strings.TrimRight(strings.TrimSpace(appURL), "/"); base != "" {
		add(base + "/" + name)
	}
	add(fmt.Sprintf("http://%s/ws/apps/%s", net.JoinHostPort(host, "8080"), name))
	add(fmt.Sprintf("http://%s/ws/app/%s", net.JoinHostPort(host, "80"), name))
	add(fmt.Sprintf("http://%s/ws/app/%s", net.JoinHostPort(host, "7676"), name))
	return out
}

// dialLauncher starts YouTube through DIAL for the legacy and encrypted Samsung drivers.
type dialLauncher struct {
	host       string
	resolve    DIALResolver
	onResolved func(appURL string)
	client     *http.Client

	mu          sync.Mutex
	appURL      string
	lastResolve time.Time
}

func newDIALLauncher(host, appURL string, resolve DIALResolver, onResolved func(string)) *dialLauncher {
	return &dialLauncher{
		host:       host,
		appURL:     strings.TrimSpace(appURL),
		resolve:    resolve,
		onResolved: onResolved,
		client: &http.Client{
			Timeout: dialRequestTimeout,
			Transport: &http.Transport{
				DialContext:       (&net.Dialer{Timeout: dialConnectTimeout}).DialContext,
				DisableKeepAlives: true,
			},
		},
	}
}

// AppURL returns the DIAL Application-URL currently used, "" when none is known yet.
func (d *dialLauncher) AppURL() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.appURL
}

// SetAppURL records an Application-URL found outside a launch (select/pair time).
func (d *dialLauncher) SetAppURL(u string) {
	u = strings.TrimSpace(u)
	if u == "" {
		return
	}
	d.mu.Lock()
	changed := d.appURL != u
	d.appURL = u
	d.mu.Unlock()
	if changed && d.onResolved != nil {
		d.onResolved(u)
	}
}

// ensureAppURL resolves the Application-URL lazily; TVs paired by older versions have none saved.
func (d *dialLauncher) ensureAppURL(ctx context.Context) string {
	d.mu.Lock()
	if d.appURL != "" || d.resolve == nil || time.Since(d.lastResolve) < dialRetryResolve {
		u := d.appURL
		d.mu.Unlock()
		return u
	}
	d.lastResolve = time.Now()
	d.mu.Unlock()

	rctx, cancel := context.WithTimeout(ctx, dialResolveTimeout)
	defer cancel()
	if u := strings.TrimSpace(d.resolve(rctx)); u != "" {
		d.SetAppURL(u)
		return u
	}
	return ""
}

// LaunchYouTube POSTs to the DIAL YouTube endpoint: an empty body opens the app, "v=<id>" plays a video.
// Fallback addresses are only tried after a clean refusal (HTTP error or no connection), never after a
// timeout, so one tap cannot start YouTube twice.
func (d *dialLauncher) LaunchYouTube(ctx context.Context, opts LaunchOptions) error {
	return d.LaunchApp(ctx, "YouTube", opts)
}

// LaunchApp POSTs to the DIAL endpoint of the app called name (see LaunchYouTube).
func (d *dialLauncher) LaunchApp(ctx context.Context, name string, opts LaunchOptions) error {
	appURL := d.ensureAppURL(ctx)
	endpoints := DIALEndpoints(d.host, appURL, name)
	var failures, silent []string
	silentReason := ""

	for i, endpoint := range endpoints {
		var body io.Reader
		if opts.VideoID != "" {
			body = strings.NewReader("v=" + opts.VideoID)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, body)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", endpoint, err))
			continue
		}
		if opts.VideoID != "" {
			req.Header.Set("Content-Type", "text/plain; charset=utf-8")
		}
		resp, err := d.client.Do(req)
		if err != nil {
			if !isConnectError(err) {
				failures = append(failures, fmt.Sprintf("no answer from %s (%s)", endpoint, shortNetError(err)))
				break
			}
			silent = append(silent, endpointHost(endpoint))
			silentReason = shortNetError(err)
			continue
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			if name == "YouTube" && (i > 0 || appURL == "") {
				d.SetAppURL(strings.TrimSuffix(endpoint, name))
			}
			return nil
		}
		failures = append(failures, fmt.Sprintf("HTTP %d at %s", resp.StatusCode, endpoint))
	}
	if len(silent) > 0 {
		failures = append(failures, fmt.Sprintf("no answer from %s (%s)", strings.Join(silent, ", "), silentReason))
	}
	return fmt.Errorf("DIAL launch failed: %s", strings.Join(failures, "; "))
}

func endpointHost(endpoint string) string {
	if u, err := url.Parse(endpoint); err == nil && u.Host != "" {
		return u.Host
	}
	return endpoint
}

func isConnectError(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

func shortNetError(err error) string {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "timed out"
	}
	msg := err.Error()
	if i := strings.LastIndex(msg, ": "); i >= 0 {
		msg = msg[i+2:]
	}
	return msg
}

// DIALCatalogEntry is a Smart Hub app the remote knows how to look for over DIAL.
type DIALCatalogEntry struct {
	Label string
	// Names are the DIAL application names tried in order; TVs differ in what they call an app.
	Names []string
}

// DIALCatalog lists apps probed by FindDIALApps. Only the ones the TV answers for are shown.
var DIALCatalog = []DIALCatalogEntry{
	{Label: "Netflix", Names: []string{"Netflix"}},
	{Label: "Prime Video", Names: []string{"AmazonInstantVideo", "PrimeVideo", "Amazon"}},
	{Label: "Browser", Names: []string{"Browser", "Internet"}},
	{Label: "Disney+", Names: []string{"DisneyPlus", "Disney"}},
	{Label: "Spotify", Names: []string{"Spotify"}},
	{Label: "Hulu", Names: []string{"Hulu"}},
	{Label: "Plex", Names: []string{"Plex"}},
	{Label: "Twitch", Names: []string{"Twitch"}},
}

// DIALAppInfo is a DIAL app that answered a probe.
type DIALAppInfo struct {
	Slug  string `json:"slug"`
	Label string `json:"label"`
	Name  string `json:"name"`
	State string `json:"state,omitempty"`
}

// FindDIALApps asks the TV about every catalog app (GET <Application-URL>/<Name>) and returns the ones
// that answer with HTTP 200.
func FindDIALApps(ctx context.Context, host, appURL string) []DIALAppInfo {
	client := &http.Client{
		Timeout:   dialRequestTimeout,
		Transport: &http.Transport{DialContext: (&net.Dialer{Timeout: dialConnectTimeout}).DialContext, DisableKeepAlives: true},
	}
	found := make([]*DIALAppInfo, len(DIALCatalog))
	var wg sync.WaitGroup
	for i, entry := range DIALCatalog {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, name := range entry.Names {
				for _, endpoint := range DIALEndpoints(host, appURL, name) {
					if ctx.Err() != nil {
						return
					}
					state, ok := probeDIALApp(ctx, client, endpoint)
					if ok {
						found[i] = &DIALAppInfo{Slug: "dial/" + name, Label: entry.Label, Name: name, State: state}
						return
					}
				}
			}
		}()
	}
	wg.Wait()
	out := []DIALAppInfo{}
	for _, f := range found {
		if f != nil {
			out = append(out, *f)
		}
	}
	return out
}

var dialServicePattern = regexp.MustCompile(`<service[\s>]`)

func probeDIALApp(ctx context.Context, client *http.Client, endpoint string) (string, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", false
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", false
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	text := string(body)
	// Some TVs answer every path on their UPnP port with their device description: only a DIAL service
	// document counts.
	if !dialServicePattern.MatchString(text) {
		return "", false
	}
	state := ""
	if i := strings.Index(text, "<state>"); i >= 0 {
		if j := strings.Index(text[i:], "</state>"); j > 0 {
			state = strings.TrimSpace(text[i+len("<state>") : i+j])
		}
	}
	return state, true
}

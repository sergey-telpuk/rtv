// Package dlna pushes a photo or video from the phone to a TV's UPnP MediaRenderer (AVTransport),
// serving the file from a small HTTP server that exposes one directory only.
package dlna

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	avTransportType = "urn:schemas-upnp-org:service:AVTransport:1"
	soapTimeout     = 8 * time.Second
	maxXML          = 1 << 20
)

// Renderer is a TV's AVTransport endpoint.
type Renderer struct {
	Name       string `json:"name"`
	ControlURL string `json:"controlUrl"`
}

type descService struct {
	ServiceType string `xml:"serviceType"`
	ControlURL  string `xml:"controlURL"`
}

type descDevice struct {
	FriendlyName string        `xml:"friendlyName"`
	Services     []descService `xml:"serviceList>service"`
	Devices      []descDevice  `xml:"deviceList>device"`
}

type descRoot struct {
	URLBase string     `xml:"URLBase"`
	Device  descDevice `xml:"device"`
}

func findAVTransport(d descDevice) (descService, string, bool) {
	for _, s := range d.Services {
		if strings.EqualFold(strings.TrimSpace(s.ServiceType), avTransportType) {
			return s, d.FriendlyName, true
		}
	}
	for _, sub := range d.Devices {
		if s, n, ok := findAVTransport(sub); ok {
			if n == "" {
				n = d.FriendlyName
			}
			return s, n, true
		}
	}
	return descService{}, "", false
}

// ParseDescription extracts the AVTransport control URL from a UPnP device description fetched from descURL.
func ParseDescription(descURL string, data []byte) (Renderer, error) {
	var root descRoot
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	if err := dec.Decode(&root); err != nil {
		return Renderer{}, fmt.Errorf("parse UPnP description: %w", err)
	}
	svc, name, ok := findAVTransport(root.Device)
	if !ok || strings.TrimSpace(svc.ControlURL) == "" {
		return Renderer{}, errors.New("no AVTransport service in the description")
	}
	base, err := url.Parse(descURL)
	if err != nil {
		return Renderer{}, err
	}
	if b := strings.TrimSpace(root.URLBase); b != "" {
		if bu, err := url.Parse(b); err == nil && bu.IsAbs() {
			base = bu
		}
	}
	ref, err := url.Parse(strings.TrimSpace(svc.ControlURL))
	if err != nil {
		return Renderer{}, err
	}
	return Renderer{Name: strings.TrimSpace(name), ControlURL: base.ResolveReference(ref).String()}, nil
}

// wellKnownDescriptions are the places where 2010–2015 Samsung TVs publish their MediaRenderer description.
func wellKnownDescriptions(ip string) []string {
	var out []string
	for _, p := range []struct {
		port int
		path string
	}{
		{52235, "/dmr/SamsungMRDesc.xml"},
		{7676, "/smp_7_"}, {7676, "/smp_4_"}, {7676, "/smp_15_"}, {7676, "/smp_2_"},
		{9197, "/dmr"}, {55000, "/dmr"},
	} {
		out = append(out, fmt.Sprintf("http://%s%s", net.JoinHostPort(ip, fmt.Sprint(p.port)), p.path))
	}
	return out
}

// Find looks for the MediaRenderer of the TV at ip. extra holds description URLs learned from SSDP.
func Find(ctx context.Context, ip string, extra []string) (Renderer, error) {
	seen := map[string]bool{}
	var urls []string
	for _, u := range append(append([]string{}, extra...), wellKnownDescriptions(ip)...) {
		if !seen[u] {
			seen[u] = true
			urls = append(urls, u)
		}
	}
	client := &http.Client{Timeout: 3 * time.Second}
	var lastErr error
	for _, u := range urls {
		if ctx.Err() != nil {
			break
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, maxXML))
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			continue
		}
		r, err := ParseDescription(u, data)
		if err != nil {
			lastErr = err
			continue
		}
		return r, nil
	}
	if lastErr != nil && !errors.Is(lastErr, context.Canceled) {
		return Renderer{}, fmt.Errorf("the TV did not answer as a media player (DLNA): %v", lastErr)
	}
	return Renderer{}, errors.New("the TV did not answer as a media player (DLNA). Check that it is on and on this Wi-Fi")
}

// Media describes the file being sent.
type Media struct {
	URL   string
	Title string
	MIME  string
	// Class is the UPnP class, e.g. object.item.videoItem.
	Class string
}

// DIDL builds the DIDL-Lite metadata with the protocolInfo a TV expects for the file.
func (m Media) DIDL() string {
	proto := fmt.Sprintf("http-get:*:%s:DLNA.ORG_OP=01;DLNA.ORG_CI=0;DLNA.ORG_FLAGS=01700000000000000000000000000000", m.MIME)
	return `<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" xmlns:dc="http://purl.org/dc/elements/1.1/" ` +
		`xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" xmlns:sec="http://www.sec.co.kr/">` +
		`<item id="0" parentID="-1" restricted="1"><dc:title>` + xmlEscape(m.Title) + `</dc:title>` +
		`<upnp:class>` + m.Class + `</upnp:class>` +
		`<res protocolInfo="` + xmlEscape(proto) + `">` + xmlEscape(m.URL) + `</res></item></DIDL-Lite>`
}

var xmlReplacer = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")

func xmlEscape(s string) string { return xmlReplacer.Replace(s) }

// Soap sends AVTransport actions to a renderer.
type Soap struct {
	ControlURL string
	Client     *http.Client
}

func (s *Soap) call(ctx context.Context, action string, args [][2]string) (string, error) {
	var body strings.Builder
	body.WriteString(`<?xml version="1.0" encoding="utf-8"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body>`)
	fmt.Fprintf(&body, `<u:%s xmlns:u="%s"><InstanceID>0</InstanceID>`, action, avTransportType)
	for _, a := range args {
		fmt.Fprintf(&body, "<%s>%s</%s>", a[0], xmlEscape(a[1]), a[0])
	}
	fmt.Fprintf(&body, `</u:%s></s:Body></s:Envelope>`, action)

	ctx, cancel := context.WithTimeout(ctx, soapTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.ControlURL, strings.NewReader(body.String()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPAction", fmt.Sprintf(`"%s#%s"`, avTransportType, action))
	client := s.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("%s: %w", action, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, maxXML))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("%s: the TV answered %s%s", action, resp.Status, upnpErrorText(data))
	}
	return string(data), nil
}

func upnpErrorText(data []byte) string {
	text := string(data)
	code := between(text, "<errorCode>", "</errorCode>")
	desc := between(text, "<errorDescription>", "</errorDescription>")
	switch {
	case code != "" && desc != "":
		return fmt.Sprintf(" (UPnP error %s: %s)", code, desc)
	case code != "":
		return fmt.Sprintf(" (UPnP error %s)", code)
	}
	return ""
}

func between(s, a, b string) string {
	i := strings.Index(s, a)
	if i < 0 {
		return ""
	}
	rest := s[i+len(a):]
	j := strings.Index(rest, b)
	if j < 0 {
		return ""
	}
	return strings.TrimSpace(html.UnescapeString(rest[:j]))
}

// SetURI loads the media into the renderer.
func (s *Soap) SetURI(ctx context.Context, m Media) error {
	_, err := s.call(ctx, "SetAVTransportURI", [][2]string{{"CurrentURI", m.URL}, {"CurrentURIMetaData", m.DIDL()}})
	return err
}

// Play starts playback.
func (s *Soap) Play(ctx context.Context) error {
	_, err := s.call(ctx, "Play", [][2]string{{"Speed", "1"}})
	return err
}

// Pause pauses playback.
func (s *Soap) Pause(ctx context.Context) error { _, err := s.call(ctx, "Pause", nil); return err }

// Stop stops playback.
func (s *Soap) Stop(ctx context.Context) error { _, err := s.call(ctx, "Stop", nil); return err }

// Seek jumps to an absolute position in seconds.
func (s *Soap) Seek(ctx context.Context, seconds int) error {
	if seconds < 0 {
		seconds = 0
	}
	t := fmt.Sprintf("%02d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
	_, err := s.call(ctx, "Seek", [][2]string{{"Unit", "REL_TIME"}, {"Target", t}})
	return err
}

// Position is what the renderer reports about playback.
type Position struct {
	State       string `json:"state"`
	PositionSec int    `json:"positionSec"`
	DurationSec int    `json:"durationSec"`
}

// Status asks for the transport state and position; unknown fields stay zero.
func (s *Soap) Status(ctx context.Context) Position {
	var p Position
	if out, err := s.call(ctx, "GetTransportInfo", nil); err == nil {
		p.State = between(out, "<CurrentTransportState>", "</CurrentTransportState>")
	}
	if out, err := s.call(ctx, "GetPositionInfo", nil); err == nil {
		p.PositionSec = parseClock(between(out, "<RelTime>", "</RelTime>"))
		p.DurationSec = parseClock(between(out, "<TrackDuration>", "</TrackDuration>"))
	}
	return p
}

func parseClock(s string) int {
	var h, m int
	var sec float64
	if _, err := fmt.Sscanf(strings.TrimSpace(s), "%d:%d:%f", &h, &m, &sec); err != nil {
		return 0
	}
	return h*3600 + m*60 + int(sec)
}

package tv

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
)

// Outcomes of one connection attempt to the TV's remote channel.
const (
	OutcomeConnected    = "connected"
	OutcomeUnauthorized = "unauthorized"
	OutcomeTimeout      = "timeout"
	OutcomeSilent       = "silent"
	OutcomeTLS          = "tls"
	OutcomeRefused      = "refused"
	OutcomeUnreachable  = "unreachable"
	OutcomeRejected     = "rejected"
	OutcomeClosed       = "closed"
	OutcomeError        = "error"
)

const (
	tcpDialTimeout = 6 * time.Second
	nudgeAfter     = 4 * time.Second
)

// Endpoint is one of the TV's remote-control sockets: ws://:8001 or wss://:8002.
type Endpoint struct {
	TLS  bool `json:"tls"`
	Port int  `json:"port"`
}

// Scheme is "wss" or "ws".
func (e Endpoint) Scheme() string {
	if e.TLS {
		return "wss"
	}
	return "ws"
}

func (e Endpoint) String() string { return fmt.Sprintf("%s:%d", e.Scheme(), e.Port) }

var (
	// EndpointTLS is the secure remote channel that 2018+ models require.
	EndpointTLS = Endpoint{TLS: true, Port: defaultSamsungTLSPort}
	// EndpointPlain is the unencrypted remote channel of 2016–2017 models.
	EndpointPlain = Endpoint{Port: defaultSamsungWSPort}
)

// RemoteAttempt is the verbatim record of one connection attempt: what the TV said and why it ended.
type RemoteAttempt struct {
	Endpoint   string   `json:"endpoint"`
	UsedToken  bool     `json:"usedToken"`
	Outcome    string   `json:"outcome"`
	Detail     string   `json:"detail,omitempty"`
	HTTPStatus int      `json:"httpStatus,omitempty"`
	Events     []string `json:"events,omitempty"`
	Nudged     bool     `json:"nudged,omitempty"`
	ElapsedMS  int64    `json:"elapsedMs"`
}

// TLSClientConfig accepts the TV's self-signed certificate and every cipher suite the TV might
// offer. Since Go 1.22 the defaults drop RSA key exchange, which older Samsung firmware still
// relies on, so the handshake would fail with "handshake failure".
func TLSClientConfig() *tls.Config {
	var suites []uint16
	for _, s := range tls.CipherSuites() {
		suites = append(suites, s.ID)
	}
	for _, s := range tls.InsecureCipherSuites() {
		suites = append(suites, s.ID)
	}
	return &tls.Config{
		InsecureSkipVerify: true, //nolint:gosec // the TV's certificate is self-signed
		MinVersion:         tls.VersionTLS10,
		CipherSuites:       suites,
	}
}

var (
	tokenJSONRe  = regexp.MustCompile(`("token"\s*:\s*")([^"]*)(")`)
	tokenQueryRe = regexp.MustCompile(`(token=)([^&\s"]+)`)
)

// MaskToken hides pairing tokens in text that is shown to the user.
func MaskToken(s string) string {
	mask := func(tok string) string {
		if len(tok) <= 6 {
			return "***"
		}
		return tok[:2] + "…" + tok[len(tok)-2:]
	}
	s = tokenJSONRe.ReplaceAllStringFunc(s, func(m string) string {
		p := tokenJSONRe.FindStringSubmatch(m)
		return p[1] + mask(p[2]) + p[3]
	})
	return tokenQueryRe.ReplaceAllStringFunc(s, func(m string) string {
		p := tokenQueryRe.FindStringSubmatch(m)
		return p[1] + mask(p[2])
	})
}

func remoteURL(host string, ep Endpoint, name, token string) string {
	q := url.Values{}
	q.Set("name", base64.StdEncoding.EncodeToString([]byte(name)))
	if token != "" {
		q.Set("token", token)
	}
	return fmt.Sprintf("%s://%s/api/v2/channels/samsung.remote.control?%s",
		ep.Scheme(), net.JoinHostPort(host, fmt.Sprint(ep.Port)), q.Encode())
}

type remoteEvent struct {
	Event string `json:"event"`
	Data  struct {
		Token   string `json:"token"`
		Message string `json:"message"`
	} `json:"data"`
}

// remoteSession is a connection attempt: dialRemote either returns a connected socket (with the
// token the TV handed out) or a failed attempt.
type remoteSession struct {
	conn    *websocket.Conn
	token   string
	attempt RemoteAttempt
}

// dialRemote connects to ep and reads the TV's messages until it decides: ms.channel.connect
// (accepted), ms.channel.unauthorized, ms.channel.timeOut or ms.error. The TV sends nothing
// while its "Allow" prompt is on screen, so a silent TV is waited for up to wait. When nudge is
// set and the TV stays silent, one harmless query is sent because some firmware only raises the
// prompt once the client speaks. Other events are recorded and skipped.
func dialRemote(ctx context.Context, dialer *websocket.Dialer, host string, ep Endpoint, name, token string, wait time.Duration, nudge bool) remoteSession {
	start := time.Now()
	att := RemoteAttempt{Endpoint: ep.String(), UsedToken: token != ""}
	finish := func(outcome, detail string) remoteSession {
		att.Outcome = outcome
		att.Detail = detail
		att.ElapsedMS = time.Since(start).Milliseconds()
		return remoteSession{attempt: att}
	}

	if dialer == nil {
		dialer = &websocket.Dialer{
			HandshakeTimeout: wait,
			NetDialContext:   (&net.Dialer{Timeout: tcpDialTimeout}).DialContext,
			TLSClientConfig:  TLSClientConfig(),
		}
	}
	deadline := start.Add(wait)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	dialCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	conn, resp, err := dialer.DialContext(dialCtx, remoteURL(host, ep, name, token), nil)
	if err != nil {
		if resp != nil {
			att.HTTPStatus = resp.StatusCode
			_ = resp.Body.Close()
			return finish(OutcomeRejected, fmt.Sprintf("HTTP %s to the WebSocket upgrade", resp.Status))
		}
		outcome := classifyDialError(err, ep.TLS)
		return finish(outcome, MaskToken(err.Error()))
	}
	if resp != nil {
		att.HTTPStatus = resp.StatusCode
	}

	// A gorilla connection is unusable after a read timeout, so reads run in a goroutine and the
	// loop below waits on them together with the nudge and the deadline.
	type frame struct {
		payload []byte
		err     error
	}
	next := make(chan struct{}, 1)
	frames := make(chan frame, 1)
	go func() {
		for range next {
			_, payload, err := conn.ReadMessage()
			frames <- frame{payload, err}
			if err != nil {
				return
			}
		}
	}()
	defer close(next)
	next <- struct{}{}

	var nudgeC <-chan time.Time
	if nudge {
		nudgeTimer := time.NewTimer(nudgeAfter)
		defer nudgeTimer.Stop()
		nudgeC = nudgeTimer.C
	}
	deadlineTimer := time.NewTimer(time.Until(deadline))
	defer deadlineTimer.Stop()

	for {
		select {
		case <-nudgeC:
			nudgeC = nil
			att.Nudged = true
			_ = conn.SetWriteDeadline(time.Now().Add(defaultWriteTimeout))
			_ = conn.WriteJSON(map[string]any{
				"method": "ms.channel.emit",
				"params": map[string]any{"event": "ed.installedApp.get", "to": "host"},
			})
			_ = conn.SetWriteDeadline(time.Time{})
		case <-deadlineTimer.C:
			_ = conn.Close()
			return finish(OutcomeSilent, "the TV accepted the connection but sent nothing")
		case <-ctx.Done():
			_ = conn.Close()
			return finish(OutcomeSilent, "the TV accepted the connection but sent nothing")
		case f := <-frames:
			if f.err != nil {
				_ = conn.Close()
				return finish(OutcomeClosed, "the TV closed the connection: "+MaskToken(f.err.Error()))
			}
			att.Events = append(att.Events, MaskToken(string(f.payload)))
			var evt remoteEvent
			if json.Unmarshal(f.payload, &evt) == nil {
				switch evt.Event {
				case "ms.channel.connect":
					att.Outcome = OutcomeConnected
					att.ElapsedMS = time.Since(start).Milliseconds()
					return remoteSession{conn: conn, token: evt.Data.Token, attempt: att}
				case "ms.channel.unauthorized":
					_ = conn.Close()
					return finish(OutcomeUnauthorized, "the TV refused the connection")
				case "ms.channel.timeOut":
					_ = conn.Close()
					return finish(OutcomeTimeout, "the TV gave up waiting for an answer to its prompt")
				case "ms.error":
					_ = conn.Close()
					return finish(OutcomeError, "the TV reported an error: "+evt.Data.Message)
				}
			}
			next <- struct{}{}
		}
	}
}

func classifyDialError(err error, tlsEndpoint bool) string {
	text := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, syscall.ECONNREFUSED) || strings.Contains(text, "connection refused"):
		return OutcomeRefused
	case tlsEndpoint && (strings.Contains(text, "tls:") || strings.Contains(text, "x509") ||
		strings.Contains(text, "handshake failure") || strings.Contains(text, "protocol version") ||
		strings.Contains(text, "does not look like a tls") || strings.Contains(text, "eof")):
		return OutcomeTLS
	case errors.Is(err, context.DeadlineExceeded), strings.Contains(text, "timeout"), strings.Contains(text, "no route"),
		strings.Contains(text, "unreachable"), strings.Contains(text, "deadline"):
		return OutcomeUnreachable
	}
	return OutcomeError
}

// ProbeRemote opens the remote channel at ep without a token and records the TV's first messages
// for diagnostics. A TV that raises its "Allow" prompt stays silent, so the window is short.
func ProbeRemote(ctx context.Context, host string, ep Endpoint, name string, window time.Duration) RemoteAttempt {
	s := dialRemote(ctx, nil, host, ep, name, "", window, false)
	if s.conn != nil {
		_ = s.conn.Close()
	}
	return s.attempt
}

func (e Endpoint) other() Endpoint {
	if e.TLS {
		return EndpointPlain
	}
	return EndpointTLS
}

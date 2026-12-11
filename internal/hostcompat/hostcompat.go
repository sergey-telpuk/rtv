// Package hostcompat lets the static linux binaries run on Android (Termux or inside the Android
// app). Android has no /etc/resolv.conf or /etc/ssl, so DNS and TLS roots are taken from the
// environment, Termux or the Android system.
package hostcompat

import (
	"bufio"
	"context"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var fallbackNameservers = []string{"1.1.1.1:53", "8.8.8.8:53"}

// Configure sets up CA certificates and DNS when the host lacks the usual Linux files.
func Configure(logger *slog.Logger) {
	configureCACerts(logger)
	configureDNS(logger)
}

func configureCACerts(logger *slog.Logger) {
	if os.Getenv("SSL_CERT_FILE") != "" || os.Getenv("SSL_CERT_DIR") != "" {
		return
	}
	for _, f := range []string{"/etc/ssl/certs/ca-certificates.crt", "/etc/pki/tls/certs/ca-bundle.crt", "/etc/ssl/cert.pem"} {
		if fileExists(f) {
			return
		}
	}
	if prefix := os.Getenv("PREFIX"); prefix != "" {
		if f := filepath.Join(prefix, "etc", "tls", "cert.pem"); fileExists(f) {
			_ = os.Setenv("SSL_CERT_FILE", f)
			logger.Info("using Termux CA certificates", "file", f)
			return
		}
	}
	if dir := "/system/etc/security/cacerts"; fileExists(dir) {
		_ = os.Setenv("SSL_CERT_DIR", dir)
		logger.Info("using Android system CA certificates", "dir", dir)
	}
}

// configureDNS prefers RTV_DNS (comma-separated IPs, passed by the Android app from the active
// network), then /etc/resolv.conf, then Termux's resolv.conf, then public resolvers.
func configureDNS(logger *slog.Logger) {
	servers := parseServers(os.Getenv("RTV_DNS"))
	if len(servers) == 0 {
		if len(nameservers("/etc/resolv.conf")) > 0 {
			return
		}
		if prefix := os.Getenv("PREFIX"); prefix != "" {
			servers = nameservers(filepath.Join(prefix, "etc", "resolv.conf"))
		}
	}
	if len(servers) == 0 {
		servers = fallbackNameservers
	} else {
		servers = append(servers, fallbackNameservers...)
	}
	logger.Info("using DNS servers", "servers", servers)
	net.DefaultResolver = &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			d := net.Dialer{Timeout: 3 * time.Second}
			var lastErr error
			for _, s := range servers {
				conn, err := d.DialContext(ctx, network, s)
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			return nil, lastErr
		},
	}
}

func parseServers(list string) []string {
	var out []string
	for _, s := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' }) {
		if ip := net.ParseIP(strings.Trim(s, "[]")); ip != nil {
			out = append(out, net.JoinHostPort(ip.String(), "53"))
		}
	}
	return out
}

func nameservers(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 && fields[0] == "nameserver" {
			if ip := net.ParseIP(fields[1]); ip != nil {
				out = append(out, net.JoinHostPort(ip.String(), "53"))
			}
		}
	}
	return out
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

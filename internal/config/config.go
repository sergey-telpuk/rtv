package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
)

const (
	DriverSamsung       = "samsung"
	DriverSamsungLegacy = "samsung_legacy"
	DriverMock          = "mock"

	// DemoWebAppURL is the GitHub Pages copy of the UI. It runs a built-in demo TV and cannot reach a
	// server on the home network (an https page may not call a plain-http LAN address), so it is not a default.
	DemoWebAppURL     = "https://sergey-telpuk.github.io/rtv/"
	DefaultCORSOrigin = "https://sergey-telpuk.github.io"
)

// Config holds application configuration loaded from environment variables.
type Config struct {
	TelegramToken string
	// TelegramAPIURL overrides https://api.telegram.org (e.g. a local Bot API server).
	TelegramAPIURL string
	TVDriver       string
	TVIP           string
	TVPort         int
	TVUseTLS       bool
	TVAppName      string
	TVToken        string
	TVTokenFile    string
	TVMAC          string
	AllowedUserIDs map[int64]struct{}
	WebPort        int
	WebAppURL      string
	// WebURL is the base URL of the built-in web remote that /web links to; empty means
	// "detect the phone's LAN address". WebLinkEnabled is false when WEB_URL=off.
	WebURL         string
	WebLinkEnabled bool
	PublicAPIURL   string
	WebCORSOrigins []string
	WebDevMode     bool
	YouTubeAPIKey  string
}

// LoadFromEnv loads configuration from the process environment.
func LoadFromEnv() (*Config, error) {
	return Load(os.Getenv)
}

// Load parses and validates configuration using the supplied lookup function.
func Load(getenv func(string) string) (*Config, error) {
	token := strings.TrimSpace(getenv("TELEGRAM_TOKEN"))
	if token == "" {
		return nil, errors.New("TELEGRAM_TOKEN is required")
	}

	driver := strings.ToLower(strings.TrimSpace(getenv("TV_DRIVER")))
	if driver == "" {
		driver = DriverSamsung
	}
	switch driver {
	case DriverSamsung, DriverSamsungLegacy, DriverMock:
	default:
		return nil, fmt.Errorf("unsupported TV_DRIVER %q (supported: %s, %s, %s)",
			driver, DriverSamsung, DriverSamsungLegacy, DriverMock)
	}

	tvIP := strings.TrimSpace(getenv("TV_IP"))
	if (driver == DriverSamsung || driver == DriverSamsungLegacy) && tvIP == "" {
		return nil, fmt.Errorf("TV_IP is required when TV_DRIVER=%s", driver)
	}

	useTLS := true
	if rawTLS := strings.TrimSpace(getenv("TV_USE_TLS")); rawTLS != "" {
		parsed, err := strconv.ParseBool(rawTLS)
		if err != nil {
			return nil, fmt.Errorf("invalid TV_USE_TLS %q: %w", rawTLS, err)
		}
		useTLS = parsed
	}

	var port int
	if rawPort := strings.TrimSpace(getenv("TV_PORT")); rawPort != "" {
		parsed, err := strconv.Atoi(rawPort)
		if err != nil || parsed <= 0 || parsed > 65535 {
			return nil, fmt.Errorf("invalid TV_PORT %q: must be 1..65535", rawPort)
		}
		port = parsed
	} else {
		switch driver {
		case DriverSamsung:
			if useTLS {
				port = 8002
			} else {
				port = 8001
			}
		case DriverSamsungLegacy:
			port = 55000
		}
	}

	appName := strings.TrimSpace(getenv("TV_APP_NAME"))
	if appName == "" {
		appName = "RTV Telegram Bot"
	}

	tokenFile := strings.TrimSpace(getenv("TV_TOKEN_FILE"))
	if tokenFile == "" {
		tokenFile = ".tv_token"
	}

	allowedUsers, err := parseAllowedUserIDs(getenv("ALLOWED_USER_IDS"))
	if err != nil {
		return nil, err
	}

	webPort := 8080
	if rawPort := strings.TrimSpace(getenv("WEB_PORT")); rawPort != "" {
		parsed, err := strconv.Atoi(rawPort)
		if err != nil || parsed <= 0 || parsed > 65535 {
			return nil, fmt.Errorf("invalid WEB_PORT %q: must be 1..65535", rawPort)
		}
		webPort = parsed
	}

	webAppURL := strings.TrimSpace(getenv("WEBAPP_URL"))
	switch strings.ToLower(webAppURL) {
	case "", "off", "none", "false", "disabled":
		webAppURL = ""
	default:
		if !isHTTPSURL(webAppURL) {
			return nil, fmt.Errorf("invalid WEBAPP_URL %q: Telegram Mini Apps require an absolute https:// URL", webAppURL)
		}
	}

	publicAPIURL := strings.TrimRight(strings.TrimSpace(getenv("PUBLIC_API_URL")), "/")
	if publicAPIURL != "" && !isHTTPSURL(publicAPIURL) {
		return nil, fmt.Errorf("invalid PUBLIC_API_URL %q: must be an absolute https:// URL reachable from the Mini App", publicAPIURL)
	}

	webURL := strings.TrimRight(strings.TrimSpace(getenv("WEB_URL")), "/")
	webLinkEnabled := true
	switch strings.ToLower(webURL) {
	case "off", "none", "false", "disabled":
		webURL, webLinkEnabled = "", false
	case "":
	default:
		if u, err := url.Parse(webURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, fmt.Errorf("invalid WEB_URL %q: must be an absolute http(s):// URL such as http://192.168.1.50:8080", webURL)
		}
	}

	corsOrigins := []string{DefaultCORSOrigin}
	if raw := strings.TrimSpace(getenv("WEB_CORS_ORIGINS")); raw != "" {
		corsOrigins = corsOrigins[:0]
		for _, part := range strings.Split(raw, ",") {
			if part = strings.TrimRight(strings.TrimSpace(part), "/"); part != "" {
				corsOrigins = append(corsOrigins, part)
			}
		}
	}

	webDevMode := false
	if raw := strings.TrimSpace(getenv("WEB_DEV_MODE")); raw != "" {
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid WEB_DEV_MODE %q: %w", raw, err)
		}
		webDevMode = parsed
	}

	telegramAPIURL := strings.TrimRight(strings.TrimSpace(getenv("TELEGRAM_API_URL")), "/")
	if telegramAPIURL != "" {
		if u, err := url.Parse(telegramAPIURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, fmt.Errorf("invalid TELEGRAM_API_URL %q", telegramAPIURL)
		}
	}

	return &Config{
		TelegramToken:  token,
		TelegramAPIURL: telegramAPIURL,
		TVDriver:       driver,
		TVIP:           tvIP,
		TVPort:         port,
		TVUseTLS:       useTLS,
		TVAppName:      appName,
		TVToken:        strings.TrimSpace(getenv("TV_TOKEN")),
		TVTokenFile:    tokenFile,
		TVMAC:          strings.TrimSpace(getenv("TV_MAC")),
		AllowedUserIDs: allowedUsers,
		WebPort:        webPort,
		WebAppURL:      webAppURL,
		WebURL:         webURL,
		WebLinkEnabled: webLinkEnabled,
		PublicAPIURL:   publicAPIURL,
		WebCORSOrigins: corsOrigins,
		WebDevMode:     webDevMode,
		YouTubeAPIKey:  strings.TrimSpace(getenv("YOUTUBE_API_KEY")),
	}, nil
}

// WebAppLaunchURL returns the Mini App URL for the bot button, pointing the UI
// at PUBLIC_API_URL via the "api" query parameter when it is configured.
func (c *Config) WebAppLaunchURL() string {
	if c.WebAppURL == "" || c.PublicAPIURL == "" {
		return c.WebAppURL
	}
	u, err := url.Parse(c.WebAppURL)
	if err != nil {
		return c.WebAppURL
	}
	q := u.Query()
	q.Set("api", c.PublicAPIURL)
	u.RawQuery = q.Encode()
	return u.String()
}

func isHTTPSURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host != ""
}

func parseAllowedUserIDs(raw string) (map[int64]struct{}, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("ALLOWED_USER_IDS is required (comma-separated Telegram user IDs)")
	}

	result := make(map[int64]struct{})
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("invalid user ID %q in ALLOWED_USER_IDS", part)
		}
		result[id] = struct{}{}
	}
	if len(result) == 0 {
		return nil, errors.New("ALLOWED_USER_IDS must contain at least one valid Telegram user ID")
	}
	return result, nil
}

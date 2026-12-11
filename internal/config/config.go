package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

const (
	DriverSamsung       = "samsung"
	DriverSamsungLegacy = "samsung_legacy"
	DriverMock          = "mock"
)

// Config holds application configuration loaded from environment variables.
type Config struct {
	TelegramToken  string
	TVDriver       string
	TVIP           string
	TVPort         int
	TVUseTLS       bool
	TVAppName      string
	TVToken        string
	TVTokenFile    string
	TVMAC          string
	AllowedUserIDs map[int64]struct{}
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

	return &Config{
		TelegramToken:  token,
		TVDriver:       driver,
		TVIP:           tvIP,
		TVPort:         port,
		TVUseTLS:       useTLS,
		TVAppName:      appName,
		TVToken:        strings.TrimSpace(getenv("TV_TOKEN")),
		TVTokenFile:    tokenFile,
		TVMAC:          strings.TrimSpace(getenv("TV_MAC")),
		AllowedUserIDs: allowedUsers,
	}, nil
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

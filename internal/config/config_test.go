package config

import "testing"

func mapEnv(m map[string]string) func(string) string {
	return func(k string) string {
		return m[k]
	}
}

func TestLoadSamsungDefault(t *testing.T) {
	cfg, err := Load(mapEnv(map[string]string{
		"TELEGRAM_TOKEN":   "123:abc",
		"TV_IP":            "192.168.1.42",
		"ALLOWED_USER_IDS": "111, 222",
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.TVDriver != DriverSamsung {
		t.Errorf("expected driver %q, got %q", DriverSamsung, cfg.TVDriver)
	}
	if !cfg.TVUseTLS || cfg.TVPort != 8002 {
		t.Errorf("expected TLS=true port=8002, got TLS=%v port=%d", cfg.TVUseTLS, cfg.TVPort)
	}
	if len(cfg.AllowedUserIDs) != 2 {
		t.Errorf("expected 2 allowed users, got %d", len(cfg.AllowedUserIDs))
	}
	if _, ok := cfg.AllowedUserIDs[111]; !ok {
		t.Errorf("expected user 111 to be allowed")
	}
	if _, ok := cfg.AllowedUserIDs[222]; !ok {
		t.Errorf("expected user 222 to be allowed")
	}
}

func TestLoadSamsungNoTLS(t *testing.T) {
	cfg, err := Load(mapEnv(map[string]string{
		"TELEGRAM_TOKEN":   "123:abc",
		"TV_IP":            "192.168.1.42",
		"TV_USE_TLS":       "false",
		"ALLOWED_USER_IDS": "111",
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.TVUseTLS || cfg.TVPort != 8001 {
		t.Errorf("expected TLS=false port=8001, got TLS=%v port=%d", cfg.TVUseTLS, cfg.TVPort)
	}
}

func TestLoadMockDriverDoesNotRequireTVIP(t *testing.T) {
	cfg, err := Load(mapEnv(map[string]string{
		"TELEGRAM_TOKEN":   "123:abc",
		"TV_DRIVER":        "mock",
		"ALLOWED_USER_IDS": "42",
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.TVDriver != DriverMock {
		t.Errorf("expected mock driver, got %q", cfg.TVDriver)
	}
}

func TestLoadLegacyDriverDefaultsPort55000(t *testing.T) {
	cfg, err := Load(mapEnv(map[string]string{
		"TELEGRAM_TOKEN":   "123:abc",
		"TV_DRIVER":        "samsung_legacy",
		"TV_IP":            "192.168.1.50",
		"ALLOWED_USER_IDS": "42",
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.TVPort != 55000 {
		t.Errorf("expected port 55000, got %d", cfg.TVPort)
	}
}

func TestLoadValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
	}{
		{
			name: "missing telegram token",
			env:  map[string]string{"TV_IP": "192.168.1.10", "ALLOWED_USER_IDS": "1"},
		},
		{
			name: "missing tv ip for samsung",
			env:  map[string]string{"TELEGRAM_TOKEN": "t", "ALLOWED_USER_IDS": "1"},
		},
		{
			name: "missing allowed user ids",
			env:  map[string]string{"TELEGRAM_TOKEN": "t", "TV_IP": "192.168.1.10"},
		},
		{
			name: "invalid allowed user id",
			env:  map[string]string{"TELEGRAM_TOKEN": "t", "TV_DRIVER": "mock", "ALLOWED_USER_IDS": "abc"},
		},
		{
			name: "unsupported driver",
			env:  map[string]string{"TELEGRAM_TOKEN": "t", "TV_DRIVER": "lg", "ALLOWED_USER_IDS": "1"},
		},
		{
			name: "invalid port",
			env:  map[string]string{"TELEGRAM_TOKEN": "t", "TV_DRIVER": "mock", "TV_PORT": "99999", "ALLOWED_USER_IDS": "1"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Load(mapEnv(tc.env)); err == nil {
				t.Errorf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

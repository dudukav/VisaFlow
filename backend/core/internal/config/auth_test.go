package config

import "testing"

func TestLocalAuthFixtureConfig(t *testing.T) {
	tests := []struct {
		name        string
		environment string
		flag        string
		address     string
		enabled     bool
		invalid     bool
	}{
		{name: "disabled by default", address: ":8080"},
		{name: "local without opt-in", environment: "local", address: "127.0.0.1:8080"},
		{name: "local loopback", environment: "local", flag: "true", address: "127.0.0.1:8080", enabled: true},
		{name: "local IPv6 loopback", environment: "local", flag: "true", address: "[::1]:8080", enabled: true},
		{name: "nonlocal opt-in", environment: "production", flag: "true", address: "127.0.0.1:8080", invalid: true},
		{name: "local public bind", environment: "local", flag: "true", address: ":8080", invalid: true},
		{name: "invalid boolean", environment: "local", flag: "maybe", address: "127.0.0.1:8080", invalid: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("APP_ENV", tt.environment)
			t.Setenv("AUTH_DEV_FIXTURE", tt.flag)
			cfg, err := loadAuthConfig(tt.address)
			if (err != nil) != tt.invalid || cfg.LocalFixture != tt.enabled {
				t.Fatalf("local fixture enabled = %t, error = %v; want enabled = %t, invalid = %t", cfg.LocalFixture, err, tt.enabled, tt.invalid)
			}
		})
	}
}

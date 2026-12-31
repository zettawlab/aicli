// Package config holds CLI configuration: API endpoint, IdP endpoints, and
// the local credentials path.
package config

import (
	"os"
	"path/filepath"
)

// Config carries the runtime endpoints for the CLI. Values are overridable
// via environment variables for local development.
type Config struct {
	// APIBaseURL is the Console API root (no trailing slash).
	APIBaseURL string
	// ProxyURL is the AI proxy endpoint the CLI checks for availability.
	ProxyURL string
	// ConsoleURL is the web console, where packages are bought.
	ConsoleURL string
	// Issuer is the OIDC issuer URL of the zettaw IdP (Logto).
	Issuer string
	// ClientID is the public CLI OAuth client id (device-code flow).
	ClientID string
	// Audience is the API resource indicator requested on token exchange.
	Audience string
	// Scopes requested at the device authorization endpoint.
	Scopes []string
	// CredentialsPath is where the CLI persists tokens between runs.
	CredentialsPath string
	// SettingsPath is where the CLI persists user preferences.
	SettingsPath string
}

const (
	defaultAPIBaseURL = "https://api.zettaw.ai"
	defaultProxyURL   = "https://cortex.zettaw.ai"
	defaultConsoleURL = "https://console.zettaw.ai"
	defaultIssuer     = "https://auth.zettaw.com/oidc"
	defaultClientID   = "47zprs756q91mge2fm0t8"
	defaultAudience   = "https://api.zettaw.ai"
)

// Load builds the Config from defaults and environment overrides
// (ZETTAW_API_URL, ZETTAW_PROXY_URL, ZETTAW_CONSOLE_URL, ZETTAW_ISSUER,
// ZETTAW_CLIENT_ID, ZETTAW_AUDIENCE).
func Load() Config {
	cfg := Config{
		APIBaseURL: envOr("ZETTAW_API_URL", defaultAPIBaseURL),
		ProxyURL:   envOr("ZETTAW_PROXY_URL", defaultProxyURL),
		ConsoleURL: envOr("ZETTAW_CONSOLE_URL", defaultConsoleURL),
		Issuer:     envOr("ZETTAW_ISSUER", defaultIssuer),
		ClientID:   envOr("ZETTAW_CLIENT_ID", defaultClientID),
		Audience:   envOr("ZETTAW_AUDIENCE", defaultAudience),
		Scopes:     []string{"openid", "offline_access", "profile", "email"},
	}
	if dir, err := os.UserConfigDir(); err == nil {
		cfg.CredentialsPath = filepath.Join(dir, "zettaw", "credentials.json")
		cfg.SettingsPath = filepath.Join(dir, "zettaw", "settings.json")
	} else {
		cfg.CredentialsPath = filepath.Join(os.TempDir(), "zettaw-credentials.json")
		cfg.SettingsPath = filepath.Join(os.TempDir(), "zettaw-settings.json")
	}
	return cfg
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

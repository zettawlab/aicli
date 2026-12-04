package auth

import (
	"path/filepath"
	"regexp"
	"testing"

	"github.com/zettawlab/aicli/internal/config"
)

func TestDeviceKeyName(t *testing.T) {
	c := &Client{cfg: config.Config{CredentialsPath: filepath.Join(t.TempDir(), "credentials.json")}}
	name := c.DeviceKeyName()
	if !regexp.MustCompile(`^cli@[a-z0-9._-]+#[0-9a-f]{8}$`).MatchString(name) {
		t.Fatalf("unexpected device key name %q", name)
	}
	if len(name) > 128 {
		t.Fatalf("name exceeds API limit: %d", len(name))
	}
	if c.DeviceID() != c.DeviceID() {
		t.Fatal("device id not stable")
	}
	t.Log(name)
}

func TestFallbackDeviceIDPersists(t *testing.T) {
	c := &Client{cfg: config.Config{CredentialsPath: filepath.Join(t.TempDir(), "credentials.json")}}
	a, b := c.fallbackDeviceID(), c.fallbackDeviceID()
	if a != b || len(a) != 8 {
		t.Fatalf("fallback id not persisted: %q vs %q", a, b)
	}
}

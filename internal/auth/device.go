// device.go gives each machine running the CLI exactly one API key. The key
// is created automatically after login, stored next to the login tokens, and
// handed to agents (claude) launched from the CLI. Keys are named
// "cli@<hostname>#<deviceid>"; the device id suffix is what identifies this
// machine's key, so a renamed host or a wiped config dir still finds (and
// replaces) its old key instead of leaving an orphan behind.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const (
	// deviceKeyLifetime is the expiry requested for a new device key.
	deviceKeyLifetime = 90 * 24 * time.Hour
	// deviceKeyRenewBefore rotates the key once it is this close to expiry.
	deviceKeyRenewBefore = 7 * 24 * time.Hour
	// deviceKeyPrefix starts every device key name.
	deviceKeyPrefix = "cli@"
)

// DeviceKey is this machine's API key as stored locally. Key is the raw
// secret; the server only ever returns it once, at creation.
type DeviceKey struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Key       string    `json:"key"`
	ExpiresAt time.Time `json:"expires_at"`
}

// DeviceKey returns the stored device key, or nil when none is stored.
func (c *Client) DeviceKey() *DeviceKey {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.toks == nil || c.toks.DeviceKey == nil || c.toks.DeviceKey.Key == "" {
		return nil
	}
	dk := *c.toks.DeviceKey
	return &dk
}

// DeviceID returns this machine's stable short id: the first 8 hex chars of
// SHA-256 over the OS machine id, so the raw hardware id never leaves the
// machine. Without an OS machine id it falls back to a random id persisted
// in the config dir.
func (c *Client) DeviceID() string {
	if raw := osMachineID(); raw != "" {
		sum := sha256.Sum256([]byte("zettaw-cli:" + raw))
		return hex.EncodeToString(sum[:])[:8]
	}
	return c.fallbackDeviceID()
}

// DeviceKeyName is the key name for this machine: cli@<hostname>#<deviceid>.
func (c *Client) DeviceKeyName() string {
	return deviceKeyPrefix + hostLabel() + "#" + c.DeviceID()
}

// EnsureDeviceKey returns a usable device key, creating or rotating it when
// needed. A stored key is kept while it is still active on the server and
// not close to expiry; a network failure while checking keeps the stored key
// too, so agents still launch offline.
func (c *Client) EnsureDeviceKey(ctx context.Context) (*DeviceKey, error) {
	if dk := c.DeviceKey(); dk != nil && time.Until(dk.ExpiresAt) > deviceKeyRenewBefore {
		k, err := c.GetKey(ctx, dk.ID)
		switch {
		case err == nil && k.Status == KeyActive:
			return dk, nil
		case err == nil, errors.Is(err, ErrKeyNotFound):
			// deleted, revoked, or expired server-side: replace it below
		default:
			// unreachable or unauthorized: trust the stored key for now
			return dk, nil
		}
	}
	return c.rotateDeviceKey(ctx)
}

// rotateDeviceKey deletes every key belonging to this device and creates a
// fresh one, persisting it with the login tokens.
func (c *Client) rotateDeviceKey(ctx context.Context) (*DeviceKey, error) {
	suffix := "#" + c.DeviceID()
	keys, err := c.FetchKeys(ctx)
	if err != nil {
		return nil, fmt.Errorf("auth: device key: %w", err)
	}
	for _, k := range keys {
		if strings.HasPrefix(k.Name, deviceKeyPrefix) && strings.HasSuffix(k.Name, suffix) {
			if err := c.DeleteKey(ctx, k.ID); err != nil {
				return nil, fmt.Errorf("auth: device key: removing old key: %w", err)
			}
		}
	}
	created, err := c.CreateKey(ctx, CreateKey{
		Name:      c.DeviceKeyName(),
		ExpiresAt: time.Now().Add(deviceKeyLifetime).UTC().Truncate(time.Second),
	})
	if err != nil {
		return nil, fmt.Errorf("auth: device key: %w", err)
	}
	dk := &DeviceKey{
		ID:        created.ID,
		Name:      created.Name,
		Key:       created.Key,
		ExpiresAt: created.ExpiresAt,
	}
	c.mu.Lock()
	if c.toks != nil {
		c.toks.DeviceKey = dk
	}
	c.mu.Unlock()
	if err := c.Save(); err != nil {
		return dk, fmt.Errorf("auth: device key created but not saved: %w", err)
	}
	return dk, nil
}

// RevokeDeviceKey deletes this device's key on the server (best-effort) and
// forgets it locally.
func (c *Client) RevokeDeviceKey(ctx context.Context) error {
	dk := c.DeviceKey()
	if dk == nil {
		return nil
	}
	err := c.DeleteKey(ctx, dk.ID)
	c.mu.Lock()
	if c.toks != nil {
		c.toks.DeviceKey = nil
	}
	c.mu.Unlock()
	return err
}

// hostLabel is the hostname as shown in key names: lowercased, ".local"
// dropped, limited to safe characters and 48 chars.
func hostLabel() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "unknown"
	}
	h = strings.ToLower(strings.TrimSuffix(h, ".local"))
	h = regexp.MustCompile(`[^a-z0-9._-]+`).ReplaceAllString(h, "-")
	if len(h) > 48 {
		h = h[:48]
	}
	if h == "" {
		return "unknown"
	}
	return h
}

// osMachineID reads the OS-provided machine id, or "" when unavailable.
func osMachineID() string {
	switch runtime.GOOS {
	case "darwin":
		out, err := exec.Command("ioreg", "-rd1", "-c", "IOPlatformExpertDevice").Output()
		if err != nil {
			return ""
		}
		m := regexp.MustCompile(`"IOPlatformUUID"\s*=\s*"([^"]+)"`).FindSubmatch(out)
		if m == nil {
			return ""
		}
		return string(m[1])
	case "windows":
		out, err := exec.Command("reg", "query",
			`HKLM\SOFTWARE\Microsoft\Cryptography`, "/v", "MachineGuid").Output()
		if err != nil {
			return ""
		}
		f := strings.Fields(string(out))
		if len(f) == 0 {
			return ""
		}
		return f[len(f)-1]
	default:
		for _, p := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
			if b, err := os.ReadFile(p); err == nil {
				if id := strings.TrimSpace(string(b)); id != "" {
					return id
				}
			}
		}
		return ""
	}
}

// fallbackDeviceID reads or creates a random id in the config dir.
func (c *Client) fallbackDeviceID() string {
	path := filepath.Join(filepath.Dir(c.cfg.CredentialsPath), "device-id")
	if b, err := os.ReadFile(path); err == nil {
		if id := strings.TrimSpace(string(b)); len(id) == 8 {
			return id
		}
	}
	buf := make([]byte, 4)
	_, _ = rand.Read(buf)
	id := hex.EncodeToString(buf)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
		_ = os.WriteFile(path, []byte(id+"\n"), 0o600)
	}
	return id
}

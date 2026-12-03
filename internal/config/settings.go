// settings.go persists CLI-local preferences (like the chosen model) in a
// JSON file next to credentials.json, with the same perms discipline.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Settings holds user preferences persisted between runs.
type Settings struct {
	// Model is the chosen model id (as passed to the proxy); empty means "default" (the most
	// powerful model in the catalog).
	Model string `json:"model,omitempty"`
}

// LoadSettings reads settings from path; missing file yields zero settings.
func LoadSettings(path string) (Settings, error) {
	var s Settings
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return s, fmt.Errorf("config: reading settings: %w", err)
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return s, fmt.Errorf("config: parsing settings: %w", err)
	}
	return s, nil
}

// SaveSettings writes settings to path with 0600 perms.
func SaveSettings(path string, s Settings) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("config: creating config dir: %w", err)
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("config: writing settings: %w", err)
	}
	return nil
}

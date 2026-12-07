// Package config loads and stores user settings.
package config

import (
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"

	"KMGo/internal/core"
	"KMGo/internal/datadir"
)

const DefaultPort = 24801

type Config struct {
	Mode       string            `json:"mode"` // "server" or "client"
	Name       string            `json:"name"`
	Port       int               `json:"port"`
	Password   string            `json:"password"`
	ServerAddr string            `json:"serverAddr"`
	Neighbors  map[string]string `json:"neighbors"` // edge -> client name
	// Server side switches for clipboard sharing.
	SyncText  bool `json:"syncText"`
	SyncFiles bool `json:"syncFiles"`
	// CloseToTray keeps the program running in the tray when the window is
	// closed.
	CloseToTray bool `json:"closeToTray"`
	// Hotkeys maps an action ("lock", "local") to a combination such
	// as "Ctrl+Alt+L"; "" disables the action.
	Hotkeys map[string]string `json:"hotkeys"`
	// Language of the window, the tray menu and the log ("zh", "en", ...);
	// "" follows the system.
	Language string `json:"language"`
}

func path() (string, error) { return datadir.Path("config.json"), nil }

// migrate moves the settings of earlier versions, which lived in the user's
// profile, into the data folder.
func migrate() {
	p, _ := path()
	if _, err := os.Stat(p); err == nil {
		return
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return
	}
	old := filepath.Join(dir, "LanLink", "config.json") // name before the rename
	data, err := os.ReadFile(old)
	if err != nil {
		return
	}
	if os.MkdirAll(filepath.Dir(p), 0o700) != nil || os.WriteFile(p, data, 0o600) != nil {
		return
	}
	os.Remove(old)
	os.Remove(filepath.Dir(old)) // only succeeds when nothing else is left in it
}

func randomPassword() string {
	const alphabet = "abcdefghjkmnpqrstuvwxyz23456789" // no look-alikes
	b := make([]byte, 8)
	rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}

func (c *Config) normalize() {
	if c.Mode != "client" {
		c.Mode = "server"
	}
	if c.Name == "" {
		c.Name, _ = os.Hostname()
	}
	if c.Port <= 0 || c.Port > 65535 {
		c.Port = DefaultPort
	}
	if c.Neighbors == nil {
		c.Neighbors = map[string]string{}
	}
	if c.Hotkeys == nil {
		c.Hotkeys = map[string]string{}
	}
	defaults := core.DefaultHotkeys()
	for name, combo := range defaults {
		if _, ok := c.Hotkeys[name]; !ok {
			c.Hotkeys[name] = combo
		}
	}
	for name := range c.Hotkeys { // actions that no longer exist
		if _, ok := defaults[name]; !ok {
			delete(c.Hotkeys, name)
		}
	}
}

// Load returns the stored config, or defaults (with a fresh random pairing
// password) when none exists yet.
func Load() Config {
	migrate()
	c := Config{SyncText: true, SyncFiles: true, CloseToTray: true} // on unless the file says otherwise
	if p, err := path(); err == nil {
		if data, err := os.ReadFile(p); err == nil {
			json.Unmarshal(data, &c)
		}
	}
	if c.Password == "" && c.Mode == "" {
		c.Password = randomPassword()
	}
	c.normalize()
	return c
}

// Language returns the stored language without touching anything else:
// every role of the program reads it at startup, some as SYSTEM.
func Language() string {
	p, _ := path()
	data, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	var c struct {
		Language string `json:"language"`
	}
	json.Unmarshal(data, &c)
	return c.Language
}

// Normalized returns c with empty or invalid fields replaced by defaults,
// exactly as Save stores it.
func Normalized(c Config) Config {
	c.normalize()
	return c
}

func Save(c Config) error {
	c.normalize()
	p, err := path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o600)
}

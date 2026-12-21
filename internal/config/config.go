// Package config loads and persists modharbor settings.
//
// Config lives at $XDG_CONFIG_HOME/modharbor/config.json (or the --config
// path). Secrets such as API keys are stored with 0600 permissions.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Config is the persisted configuration document.
type Config struct {
	// MinecraftDir overrides auto-detection of the .minecraft directory.
	MinecraftDir string `json:"minecraftDir,omitempty"`

	// DefaultInstance is used when no instance is given on the command line.
	DefaultInstance string `json:"defaultInstance,omitempty"`

	// InstanceRoots are extra folders to search for instances: a launcher's
	// instances folder (a portable MultiMC or Prism install, say) or a single
	// instance folder. Installed launchers are found without it.
	InstanceRoots []string `json:"instanceRoots,omitempty"`

	// CacheDir holds the content-addressed blob cache.
	CacheDir string `json:"cacheDir,omitempty"`

	// DisableJarCache turns off the content-addressed jar cache under the
	// data directory: every install downloads afresh and nothing is kept.
	DisableJarCache bool `json:"disableJarCache,omitempty"`

	// Modrinth holds Modrinth API settings.
	Modrinth ProviderConfig `json:"modrinth"`

	// CurseForge holds CurseForge API settings.
	CurseForge ProviderConfig `json:"curseForge"`

	// Update holds update-checking behaviour.
	Update UpdateConfig `json:"update"`

	// Display holds output preferences.
	Display DisplayConfig `json:"display"`

	// Notify holds update-notification outputs for `watch`.
	Notify NotifyConfig `json:"notify"`
}

// NotifyConfig configures where `watch` reports new updates besides the
// terminal.
type NotifyConfig struct {
	// Webhook receives a POST whenever the set of available updates changes.
	// It can embed a secret (Discord webhook URLs do), which is one more reason
	// the config file is written 0600.
	Webhook string `json:"webhook,omitempty"`
	// WebhookFormat is "auto", "discord", "ntfy" or "json".
	WebhookFormat string `json:"webhookFormat,omitempty"`
}

// ProviderConfig configures one upstream API.
type ProviderConfig struct {
	// Enabled toggles the provider.
	Enabled bool `json:"enabled"`
	// APIKey is the secret token, stored separately with restricted perms.
	APIKey string `json:"apiKey,omitempty"`
	// BaseURL overrides the API root (used for testing and mirrors).
	BaseURL string `json:"baseUrl,omitempty"`
}

// UpdateConfig controls update selection.
type UpdateConfig struct {
	// Channel is "release", "beta" or "alpha".
	Channel string `json:"channel,omitempty"`
	// IncludeSnapshots allows -snapshot Minecraft and loader versions.
	IncludeSnapshots bool `json:"includeSnapshots"`
	// Concurrency caps parallel API requests and downloads.
	Concurrency int `json:"concurrency,omitempty"`
	// HardDelete removes old jars instead of moving them to the backup dir.
	HardDelete bool `json:"hardDelete"`
	// VerifyDownloads re-hashes every download before installing.
	VerifyDownloads bool `json:"verifyDownloads"`
	// AutoBackup keeps a restorable snapshot before each change.
	AutoBackup bool `json:"autoBackup"`
}

// DisplayConfig controls terminal output.
type DisplayConfig struct {
	// NoColour disables ANSI colour.
	NoColour bool `json:"noColour"`
	// ForceColour enables ANSI colour even when piped.
	ForceColour bool `json:"forceColour"`
	// JSON emits machine-readable output for the given commands.
	JSON bool `json:"json"`
}

// Default returns a Config populated with sensible defaults.
func Default() *Config {
	return &Config{
		Modrinth: ProviderConfig{
			Enabled: true,
			BaseURL: "https://api.modrinth.com/v2",
		},
		CurseForge: ProviderConfig{
			Enabled: true,
			BaseURL: "https://api.curseforge.com/v1",
		},
		Update: UpdateConfig{
			Channel:         "release",
			Concurrency:     6,
			VerifyDownloads: true,
			AutoBackup:      true,
		},
	}
}

// Merge fills zero-valued fields of c with defaults.
func (c *Config) Merge(def *Config) {
	if c.MinecraftDir == "" {
		c.MinecraftDir = def.MinecraftDir
	}
	if c.DefaultInstance == "" {
		c.DefaultInstance = def.DefaultInstance
	}
	if c.CacheDir == "" {
		c.CacheDir = def.CacheDir
	}
	if c.Update.Channel == "" {
		c.Update.Channel = def.Update.Channel
	}
	if c.Update.Concurrency <= 0 {
		c.Update.Concurrency = def.Update.Concurrency
	}
	if c.Modrinth.BaseURL == "" {
		c.Modrinth.BaseURL = def.Modrinth.BaseURL
	}
	if c.CurseForge.BaseURL == "" {
		c.CurseForge.BaseURL = def.CurseForge.BaseURL
	}
}

// Paths resolves all filesystem locations used by modharbor.
type Paths struct {
	ConfigDir  string
	ConfigFile string
	DataDir    string
	CacheDir   string
	StateFile  string
	// JarCacheDir holds the content-addressed jar cache. It sits under the
	// data directory, which is usually on the same filesystem as the game,
	// so installs can hard-link from it.
	JarCacheDir string
}

// DefaultPaths derives XDG paths for the current platform.
func DefaultPaths() (Paths, error) {
	var p Paths
	home, _ := os.UserHomeDir()

	// An explicit XDG_* variable wins on every platform, not only on Linux.
	// os.UserConfigDir and os.UserCacheDir ignore XDG on macOS and Windows,
	// which made a user's (or a test's) explicit choice silently fall through
	// to ~/Library or %AppData%.
	switch {
	case os.Getenv("XDG_CONFIG_HOME") != "":
		p.ConfigDir = filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "modharbor")
	default:
		if dir, err := os.UserConfigDir(); err == nil {
			p.ConfigDir = filepath.Join(dir, "modharbor")
		} else {
			p.ConfigDir = filepath.Join(home, ".config", "modharbor")
		}
	}
	p.ConfigFile = filepath.Join(p.ConfigDir, "config.json")

	switch {
	case os.Getenv("XDG_CACHE_HOME") != "":
		p.CacheDir = filepath.Join(os.Getenv("XDG_CACHE_HOME"), "modharbor")
	default:
		if dir, err := os.UserCacheDir(); err == nil {
			p.CacheDir = filepath.Join(dir, "modharbor")
		} else {
			p.CacheDir = filepath.Join(home, ".cache", "modharbor")
		}
	}

	if dir := os.Getenv("XDG_DATA_HOME"); dir != "" {
		p.DataDir = filepath.Join(dir, "modharbor")
	} else if runtime.GOOS == "windows" {
		p.DataDir = filepath.Join(home, "AppData", "Local", "modharbor")
	} else {
		p.DataDir = filepath.Join(home, ".local", "share", "modharbor")
	}
	p.StateFile = filepath.Join(p.DataDir, "state.json")
	p.JarCacheDir = filepath.Join(p.DataDir, "jars")

	return p, nil
}

// Load reads the config file, creating it with defaults when absent.
func Load(path string) (*Config, Paths, error) {
	paths, err := DefaultPaths()
	if err != nil {
		return nil, paths, err
	}
	if path != "" {
		paths.ConfigFile = path
	}

	cfg := Default()
	if data, err := os.ReadFile(paths.ConfigFile); err == nil {
		if err := json.Unmarshal(data, cfg); err != nil {
			return nil, paths, fmt.Errorf("parsing %s: %w", paths.ConfigFile, err)
		}
		cfg.Merge(Default())
	} else if !os.IsNotExist(err) {
		return nil, paths, err
	}

	if cfg.CacheDir == "" {
		cfg.CacheDir = paths.CacheDir
	}
	return cfg, paths, nil
}

// Save writes the config file with 0600 permissions (it may hold API keys).
func Save(paths Paths, cfg *Config) error {
	// The directory to create is the parent of the file, which is not ConfigDir
	// when --config points elsewhere.
	if err := os.MkdirAll(filepath.Dir(paths.ConfigFile), 0o755); err != nil {
		return err
	}
	// os.WriteFile applies its perm only when it creates the file, so a config
	// that already exists keeps whatever mode it had — 0644 for one restored
	// from a backup, or written by an older build — and the API key would then
	// be world-readable. Tighten first, so the file is never briefly readable
	// while the key is being written into it.
	if _, err := os.Stat(paths.ConfigFile); err == nil {
		if err := os.Chmod(paths.ConfigFile, 0o600); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(paths.ConfigFile, data, 0o600)
}

// DefaultMinecraftDir auto-detects the user's Minecraft installation.
//
// It probes, in order: $MODHARBOR_MINECRAFT_DIR, %APPDATA%\.minecraft (the
// official launcher and TLauncher on Windows), then launcher defaults under the
// home directory, returning the first that has a versions/ directory.
func DefaultMinecraftDir() string {
	if v := os.Getenv("MODHARBOR_MINECRAFT_DIR"); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	var candidates []string
	// Windows: the official launcher and TLauncher both keep the game in
	// %APPDATA%\.minecraft. Without this the search fell through to
	// C:\Users\<you>\.minecraft, which does not exist, and found nothing.
	if appData := os.Getenv("APPDATA"); appData != "" {
		candidates = append(candidates, filepath.Join(appData, ".minecraft"))
	}
	candidates = append(candidates,
		filepath.Join(home, ".minecraft"),
		filepath.Join(home, ".local", "share", "minecraft"),
		filepath.Join(home, "Library", "Application Support", "minecraft"),
		filepath.Join(home, "curseforge", "minecraft", "Install"),
		filepath.Join(home, "Documents", "Curseforge", "minecraft", "Install"),
		filepath.Join(home, ".multimc", "instances"),
		filepath.Join(home, "Documents", "MultiMC", "instances"),
		filepath.Join(home, "Games", "itch", "minecraft"),
	)
	for _, c := range candidates {
		if isMinecraftDir(c) {
			return c
		}
	}
	return candidates[0]
}

func isMinecraftDir(p string) bool {
	fi, err := os.Stat(filepath.Join(p, "versions"))
	return err == nil && fi.IsDir()
}

// MinecraftDir returns the resolved Minecraft directory for cfg.
func (c *Config) MinecraftDirectory() string {
	if c.MinecraftDir != "" {
		return c.MinecraftDir
	}
	return DefaultMinecraftDir()
}

// NormalizeChannel canonicalises a version channel string.
func NormalizeChannel(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "alpha", "a", "experimental":
		return "alpha"
	case "beta", "b", "snapshot", "pre":
		return "beta"
	case "release", "r", "stable", "":
		return "release"
	default:
		return strings.ToLower(strings.TrimSpace(s))
	}
}

// Package config loads yuntun-lite hub settings from the environment.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Version is stamped at build time with -ldflags "-X .../internal/config.Version=...".
var Version = "0.1.0-dev"

// Config holds every knob the hub needs. Defaults are safe for a single-host install.
type Config struct {
	Addr        string
	DataDir     string
	AppsDir     string
	CatalogDir  string
	WebDir      string
	DBPath      string
	Host        string
	Secure      bool
	PairingCode string
	// PublicBase is the externally reachable hub origin used for app URLs.
	PublicBase string
}

// Load reads YUNTUN_* variables, applies defaults, and creates the data dirs.
func Load() (*Config, error) {
	c := &Config{
		Addr:       env("YUNTUN_ADDR", "127.0.0.1:8096"),
		DataDir:    env("YUNTUN_DATA_DIR", "./data"),
		AppsDir:    env("YUNTUN_APPS_DIR", "./apps"),
		CatalogDir: env("YUNTUN_CATALOG_DIR", "./catalog/apps"),
		WebDir:     env("YUNTUN_WEB_DIR", "./web/dist"),
		PublicBase: strings.TrimRight(env("YUNTUN_PUBLIC_BASE", "http://127.0.0.1:8096"), "/"),
	}

	host, err := os.Hostname()
	if err != nil {
		return nil, fmt.Errorf("hostname: %w", err)
	}
	c.Host = host
	c.PairingCode = strings.ToUpper(strings.TrimSpace(os.Getenv("YUNTUN_PAIRING_CODE")))
	// Behind `tailscale serve` the session cookie must survive the TLS terminator.
	c.Secure = env("YUNTUN_COOKIE_SECURE", "0") == "1"

	for _, dir := range []string{c.DataDir, c.AppsDir} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("mkdir %s: %w", dir, err)
		}
	}
	c.DBPath = filepath.Join(c.DataDir, "yuntun.db")

	if fi, err := os.Stat(c.CatalogDir); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("catalog dir %s: not a directory", c.CatalogDir)
	}

	if !strings.Contains(c.Addr, ":") {
		return nil, errors.New("YUNTUN_ADDR must be host:port")
	}
	return c, nil
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

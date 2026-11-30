// Package config loads yuntun-lite hub settings from the environment.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Executor selects how apps are installed and removed.
const (
	ExecutorAuto   = "auto"
	ExecutorDocker = "docker"
	ExecutorCasaOS = "casaos"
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
	// Executor is auto, docker or casaos. auto picks casaos when its runtime
	// files exist and falls back to docker.
	Executor string
	// CasaOS runtime files grant the loopback API URL and its internal secret.
	CasaOSURLFile    string
	CasaOSSecretFile string
	// PublicOrigin is the externally reachable hub origin (scheme and
	// host[:port]), used for framing, CORS and app URLs. Empty means the origin
	// is derived from each request.
	PublicOrigin string
	// ProxyBase is the first port below the per-app proxy listeners.
	ProxyBase int
	// HubPort is the parsed port of Addr.
	HubPort int
}

// Load reads YUNTUN_* variables, applies defaults, and creates the data dirs.
func Load() (*Config, error) {
	c := &Config{
		Addr:             env("YUNTUN_ADDR", "127.0.0.1:8096"),
		DataDir:          env("YUNTUN_DATA_DIR", "./data"),
		AppsDir:          env("YUNTUN_APPS_DIR", "./apps"),
		CatalogDir:       env("YUNTUN_CATALOG_DIR", "./catalog/apps"),
		WebDir:           env("YUNTUN_WEB_DIR", "./web/dist"),
		Executor:         strings.ToLower(strings.TrimSpace(env("YUNTUN_EXECUTOR", ExecutorAuto))),
		CasaOSURLFile:    env("YUNTUN_CASAOS_URL_FILE", "/var/run/casaos/app-management.url"),
		CasaOSSecretFile: env("YUNTUN_CASAOS_SECRET_FILE", "/var/run/casaos/internal.secret"),
	}
	switch c.Executor {
	case ExecutorAuto, ExecutorDocker, ExecutorCasaOS:
	default:
		return nil, fmt.Errorf("YUNTUN_EXECUTOR %q: want auto, docker or casaos", c.Executor)
	}
	if raw := strings.TrimSpace(os.Getenv("YUNTUN_PUBLIC_BASE")); raw != "" {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, fmt.Errorf("YUNTUN_PUBLIC_BASE %q: want http(s)://host[:port]", raw)
		}
		c.PublicOrigin = u.Scheme + "://" + u.Host
	}

	if raw := os.Getenv("YUNTUN_PROXY_BASE"); raw != "" {
		base, err := strconv.Atoi(raw)
		// The manager listens on base+1..base+49, so base must leave room.
		if err != nil || base < 1024 || base > 65486 {
			return nil, fmt.Errorf("YUNTUN_PROXY_BASE %q: want 1024-65486", raw)
		}
		c.ProxyBase = base
	} else {
		c.ProxyBase = 9450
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

	_, portStr, err := net.SplitHostPort(c.Addr)
	if err != nil {
		return nil, errors.New("YUNTUN_ADDR must be host:port")
	}
	hubPort, err := strconv.Atoi(portStr)
	if err != nil || hubPort < 1 || hubPort > 65535 {
		return nil, errors.New("YUNTUN_ADDR must be host:port")
	}
	c.HubPort = hubPort
	return c, nil
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

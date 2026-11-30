package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func loadWithBase(t *testing.T, base string) (*Config, error) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("YUNTUN_ADDR", "127.0.0.1:8096")
	t.Setenv("YUNTUN_DATA_DIR", filepath.Join(dir, "data"))
	t.Setenv("YUNTUN_APPS_DIR", filepath.Join(dir, "apps"))
	t.Setenv("YUNTUN_CATALOG_DIR", "../../catalog/apps")
	t.Setenv("YUNTUN_PROXY_BASE", base)
	return Load()
}

func TestExecutorDefaultsToAuto(t *testing.T) {
	t.Setenv("YUNTUN_EXECUTOR", "")
	cfg, err := loadWithBase(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Executor != ExecutorAuto {
		t.Fatalf("executor %q", cfg.Executor)
	}
	if cfg.CasaOSURLFile != "/var/run/casaos/app-management.url" || cfg.CasaOSSecretFile != "/var/run/casaos/internal.secret" {
		t.Fatalf("casaos files %q, %q", cfg.CasaOSURLFile, cfg.CasaOSSecretFile)
	}
}

func TestExecutorAcceptsKnownValues(t *testing.T) {
	for _, want := range []string{ExecutorAuto, ExecutorDocker, ExecutorCasaOS} {
		t.Setenv("YUNTUN_EXECUTOR", strings.ToUpper(want))
		cfg, err := loadWithBase(t, "")
		if err != nil {
			t.Fatalf("%s: %v", want, err)
		}
		if cfg.Executor != want {
			t.Fatalf("executor %q, want %q", cfg.Executor, want)
		}
	}
}

func TestExecutorRejectsUnknown(t *testing.T) {
	t.Setenv("YUNTUN_EXECUTOR", "podman")
	if _, err := loadWithBase(t, ""); err == nil {
		t.Fatal("unknown executor accepted")
	}
}

func TestProxyBaseAllowsSlotRange(t *testing.T) {
	for base, want := range map[string]int{
		"9450":  9450,
		"9451":  9451,
		"9499":  9499,
		"65486": 65486,
	} {
		cfg, err := loadWithBase(t, base)
		if err != nil {
			t.Fatalf("%s rejected: %v", base, err)
		}
		if cfg.ProxyBase != want {
			t.Fatalf("%s parsed as %d", base, cfg.ProxyBase)
		}
	}
}

func TestProxyBaseRejectsOutOfRange(t *testing.T) {
	for _, base := range []string{"1023", "65487", "abc"} {
		if _, err := loadWithBase(t, base); err == nil {
			t.Fatalf("%s accepted", base)
		}
	}
}

func TestProxyBaseDefaults(t *testing.T) {
	cfg, err := loadWithBase(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ProxyBase != 9450 {
		t.Fatalf("default base %d", cfg.ProxyBase)
	}
}

func loadWithPublic(t *testing.T, base string) (*Config, error) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("YUNTUN_ADDR", "127.0.0.1:8096")
	t.Setenv("YUNTUN_DATA_DIR", filepath.Join(dir, "data"))
	t.Setenv("YUNTUN_APPS_DIR", filepath.Join(dir, "apps"))
	t.Setenv("YUNTUN_CATALOG_DIR", "../../catalog/apps")
	t.Setenv("YUNTUN_PUBLIC_BASE", base)
	return Load()
}

func TestPublicBaseParsesToOrigin(t *testing.T) {
	cfg, err := loadWithPublic(t, " https://box.example.ts.net:9443/app/ ")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PublicOrigin != "https://box.example.ts.net:9443" {
		t.Fatalf("origin %q", cfg.PublicOrigin)
	}
}

func TestPublicBaseEmptyDerivesLater(t *testing.T) {
	cfg, err := loadWithPublic(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PublicOrigin != "" {
		t.Fatalf("origin %q", cfg.PublicOrigin)
	}
}

func TestPublicBaseRejectsInvalid(t *testing.T) {
	for _, base := range []string{"box.example.ts.net:9443", "ftp://box.example.ts.net", "https://", "https://box:bad"} {
		if _, err := loadWithPublic(t, base); err == nil {
			t.Fatalf("%q accepted", base)
		}
	}
}

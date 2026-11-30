// Package executor installs, removes and inspects catalog apps. Docker drives
// compose directly; CasaOS hands the compose file to ReCasaOS AppManagement.
package executor

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"github.com/geraldpeng6/yuntun-lite/internal/config"
)

// Executor is the install backend the hub runs apps on.
type Executor interface {
	Name() string
	Install(ctx context.Context, id, compose string) error
	Remove(ctx context.Context, id string, purge bool) error
	Status(ctx context.Context, id string) (string, error)
}

// Build resolves the configured executor. auto uses CasaOS only when both
// runtime files exist, and otherwise keeps Docker.
func Build(cfg *config.Config, log *slog.Logger) (Executor, error) {
	if log == nil {
		log = slog.Default()
	}
	switch cfg.Executor {
	case "", config.ExecutorDocker:
		log.Info("executor", "name", "docker")
		return NewDocker(cfg.AppsDir), nil
	case config.ExecutorCasaOS:
		if err := checkCasaOS(cfg.CasaOSURLFile, cfg.CasaOSSecretFile); err != nil {
			return nil, fmt.Errorf("YUNTUN_EXECUTOR=casaos: %w", err)
		}
		log.Info("executor", "name", "casaos")
		return NewCasaOS(cfg.CasaOSURLFile, cfg.CasaOSSecretFile), nil
	case config.ExecutorAuto:
		if err := checkCasaOS(cfg.CasaOSURLFile, cfg.CasaOSSecretFile); err == nil {
			log.Info("executor", "name", "casaos", "reason", "runtime files present")
			return NewCasaOS(cfg.CasaOSURLFile, cfg.CasaOSSecretFile), nil
		} else {
			log.Info("executor", "name", "docker", "reason", err.Error())
		}
		return NewDocker(cfg.AppsDir), nil
	default:
		return nil, fmt.Errorf("unknown executor %q", cfg.Executor)
	}
}

func checkCasaOS(urlFile, secretFile string) error {
	for _, path := range []string{urlFile, secretFile} {
		if path == "" {
			return fmt.Errorf("casaos runtime file path is empty")
		}
		fi, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("casaos runtime file %s: %w", path, err)
		}
		if fi.IsDir() {
			return fmt.Errorf("casaos runtime file %s: is a directory", path)
		}
	}
	return nil
}

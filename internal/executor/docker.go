package executor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Docker runs compose on the host through the docker CLI.
type Docker struct {
	appsDir string
	run     runFunc
}

type runFunc func(ctx context.Context, dir, bin string, args ...string) (string, error)

// NewDocker returns a Docker executor that keeps app compose files under appsDir.
func NewDocker(appsDir string) *Docker {
	return &Docker{appsDir: appsDir, run: runCommand}
}

// Name implements Executor.
func (*Docker) Name() string { return "docker" }

// Install writes the rendered compose file and brings the stack up.
func (d *Docker) Install(ctx context.Context, id, compose string) error {
	dir := filepath.Join(d.appsDir, id)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("create app dir: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte(compose), 0o640); err != nil {
		return fmt.Errorf("write compose file: %w", err)
	}
	out, err := d.run(ctx, dir, "docker", "compose", "up", "-d", "--build")
	if err != nil {
		return fmt.Errorf("docker compose up: %w: %s", err, strings.TrimSpace(out))
	}
	return nil
}

// Remove brings the stack down and sweeps containers still carrying the app
// label. A missing compose file is not an error.
func (d *Docker) Remove(ctx context.Context, id string, purge bool) error {
	var errs []error
	composeFile := filepath.Join(d.appsDir, id, "compose.yaml")
	if _, err := os.Stat(composeFile); err == nil {
		args := []string{"compose", "-f", composeFile, "-p", "yuntun-" + id, "down"}
		if purge {
			args = append(args, "-v")
		}
		if out, err := d.run(ctx, d.appsDir, "docker", args...); err != nil {
			errs = append(errs, fmt.Errorf("docker compose down: %w: %s", err, strings.TrimSpace(out)))
		}
	}
	out, err := d.run(ctx, d.appsDir, "docker", "ps", "-aq", "--filter", "label=yuntun.app="+id)
	if err != nil {
		errs = append(errs, fmt.Errorf("label lookup: %w", err))
	} else if ids := strings.Fields(out); len(ids) > 0 {
		rm := append([]string{"rm", "-f"}, ids...)
		if purge {
			rm = append(rm, "-v")
		}
		if out, err := d.run(ctx, d.appsDir, "docker", rm...); err != nil {
			errs = append(errs, fmt.Errorf("label remove: %w: %s", err, strings.TrimSpace(out)))
		}
	}
	_ = os.Remove(composeFile)
	return errors.Join(errs...)
}

// Status reports the state of the app's labelled containers. No containers is
// not an error; the caller keeps the stored status.
func (d *Docker) Status(ctx context.Context, id string) (string, error) {
	out, err := d.run(ctx, d.appsDir, "docker", "ps", "-a", "--filter", "label=yuntun.app="+id, "--format", "{{.State}}")
	if err != nil {
		return "", fmt.Errorf("docker ps: %w: %s", err, strings.TrimSpace(out))
	}
	states := strings.Fields(out)
	if len(states) == 0 {
		return "", nil
	}
	for _, state := range states {
		if mapStatus(state) == "running" {
			return "running", nil
		}
	}
	return "error", nil
}

// mapStatus maps a container or CasaOS app state onto the hub's two states.
func mapStatus(state string) string {
	switch strings.ToLower(state) {
	case "running", "created", "restarting", "paused":
		return "running"
	default:
		return "error"
	}
}

func runCommand(ctx context.Context, dir, bin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

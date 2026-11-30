// Command hub serves the launcher, the app proxy and the chat API.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/geraldpeng6/yuntun-lite/internal/agent"
	"github.com/geraldpeng6/yuntun-lite/internal/auth"
	"github.com/geraldpeng6/yuntun-lite/internal/config"
	"github.com/geraldpeng6/yuntun-lite/internal/executor"
	"github.com/geraldpeng6/yuntun-lite/internal/httpapi"
	"github.com/geraldpeng6/yuntun-lite/internal/proxy"
	"github.com/geraldpeng6/yuntun-lite/internal/store"
)

func main() {
	if err := run(); err != nil {
		slog.Error("hub exited", "err", err)
		os.Exit(1)
	}
}

func run() error {
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(log)

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer st.Close()

	// An unpaired hub needs a code: prefer the one install.sh generated, else mint.
	if hash, err := st.Meta("pairing_hash"); err == nil && hash == "" {
		if cfg.PairingCode != "" {
			if err := auth.AdoptCode(st, cfg.PairingCode); err != nil {
				return err
			}
			log.Info("pairing code from env", "code", cfg.PairingCode)
		} else {
			c, err := auth.RotateCode(st)
			if err != nil {
				return err
			}
			log.Info("pairing code", "code", c)
		}
	}

	pm := proxy.NewManager(st, cfg.ProxyBase, cfg.HubPort, cfg.PublicOrigin, func(r *http.Request) (string, bool) {
		sid, err := auth.Authenticate(st, r)
		return sid, err == nil
	})
	defer pm.Close()
	// Listeners do not survive a restart: rebind every installed app so its
	// established URL works again, whether or not the container is up yet.
	if apps, err := st.ListApps(); err != nil {
		log.Warn("app proxy restore", "err", err)
	} else {
		for _, a := range apps {
			if a.Port <= 0 {
				continue
			}
			port, err := pm.EnsureOn(a.ID, a.Port, a.ProxyPort)
			if err != nil {
				log.Warn("app proxy", "app", a.ID, "err", err)
				continue
			}
			if port != a.ProxyPort {
				if err := st.SetAppProxyPort(a.ID, port); err != nil {
					log.Warn("app proxy port", "app", a.ID, "err", err)
				}
			}
		}
	}

	var version bool
	flag.BoolVar(&version, "version", false, "print version and exit")
	flag.Parse()
	if version {
		os.Stdout.WriteString(config.Version + "\n")
		return nil
	}
	provider, err := agent.BuildProvider(os.Getenv("YUNTUN_AGENT_PROVIDER"))
	if err != nil {
		return err
	}
	mgr := agent.NewManager(st, agent.NewHub(), provider, filepath.Join(cfg.DataDir, "ws"))
	if err := mgr.Recover(); err != nil {
		return err
	}
	mgr.Start()
	defer mgr.Close()
	exec, err := executor.Build(cfg, log)
	if err != nil {
		return err
	}
	log.Info("agent ready", "provider", provider.Name())

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           httpapi.New(cfg, st, mgr, pm, exec, log),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		// WebSockets and agent streams outlive any fixed write deadline.
		WriteTimeout: 0,
		IdleTimeout:  120 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		log.Info("hub listening", "addr", cfg.Addr, "version", config.Version)
		errCh <- srv.ListenAndServe()
	}()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		log.Info("shutting down")
		return srv.Shutdown(shutdownCtx)
	}
	return nil
}

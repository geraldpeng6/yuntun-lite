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
	"syscall"
	"time"

	"github.com/geraldpeng6/yuntun-lite/internal/agent"
	"github.com/geraldpeng6/yuntun-lite/internal/auth"
	"github.com/geraldpeng6/yuntun-lite/internal/config"
	"github.com/geraldpeng6/yuntun-lite/internal/httpapi"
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

	var version bool
	flag.BoolVar(&version, "version", false, "print version and exit")
	flag.Parse()
	if version {
		os.Stdout.WriteString(config.Version + "\n")
		return nil
	}

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           httpapi.New(cfg, st, agent.NewHub(), log),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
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

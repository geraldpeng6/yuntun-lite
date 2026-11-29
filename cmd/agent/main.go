// Command agent is an out-of-process worker for hubs that do not run the
// manager themselves. It shares the hub's SQLite file and appends events; the
// hub streams them.
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/geraldpeng6/yuntun-lite/internal/agent"
	"github.com/geraldpeng6/yuntun-lite/internal/config"
	"github.com/geraldpeng6/yuntun-lite/internal/store"
)

func main() {
	var wsRoot string
	flag.StringVar(&wsRoot, "workdir", "", "root directory for thread workspaces (default <data>/ws)")
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	cfg, err := config.Load()
	if err != nil {
		log.Error("config", "err", err)
		os.Exit(1)
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		log.Error("store", "err", err)
		os.Exit(1)
	}
	defer st.Close()
	if wsRoot == "" {
		wsRoot = filepath.Join(cfg.DataDir, "ws")
	}

	provider, err := agent.BuildProvider(os.Getenv("YUNTUN_AGENT_PROVIDER"))
	if err != nil {
		log.Error("provider", "err", err)
		os.Exit(1)
	}
	if _, ok := provider.(*agent.Echo); ok {
		provider, _ = agent.BuildProvider("codex")
	}

	mgr := agent.NewManager(st, agent.NewHub(), provider, wsRoot)
	if err := mgr.Recover(); err != nil {
		log.Error("recover", "err", err)
		os.Exit(1)
	}
	mgr.Start()
	defer mgr.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	log.Info("agent worker started", "db", cfg.DBPath, "provider", provider.Name())

	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		threads, err := st.RunningThreads()
		if err != nil {
			log.Error("poll", "err", err)
			continue
		}
		for _, t := range threads {
			queued, err := mgr.EnqueueIfIdle(t.ID)
			if err != nil && !strings.Contains(err.Error(), "closed") {
				log.Error("enqueue", "thread", t.ID, "err", err)
			}
			if queued {
				log.Info("turn queued", "thread", t.ID)
			}
		}
	}
}

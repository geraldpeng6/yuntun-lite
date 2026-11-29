// Command agent is the worker that turns running chat threads into provider runs.
// It shares the hub's SQLite file and appends events; the hub streams them.
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/geraldpeng6/yuntun-lite/internal/agent"
	"github.com/geraldpeng6/yuntun-lite/internal/config"
	"github.com/geraldpeng6/yuntun-lite/internal/store"
)

func main() {
	var workdir string
	flag.StringVar(&workdir, "workdir", "", "working directory handed to the provider")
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

	runner := &agent.Runner{Store: st, Provider: &agent.Codex{Workdir: workdir}, Hub: agent.NewHub()}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var (
		mu      sync.Mutex
		active  = map[string]context.CancelFunc{}
		tick    = time.NewTicker(500 * time.Millisecond)
		waiting sync.WaitGroup
	)
	defer tick.Stop()
	log.Info("agent worker started", "db", cfg.DBPath)

	for {
		select {
		case <-ctx.Done():
			mu.Lock()
			for _, cancel := range active {
				cancel()
			}
			mu.Unlock()
			waiting.Wait()
			return
		case <-tick.C:
		}

		threads, err := st.RunningThreads()
		if err != nil {
			log.Error("poll", "err", err)
			continue
		}
		for _, t := range threads {
			mu.Lock()
			if _, busy := active[t.ID]; busy || ctx.Err() != nil {
				mu.Unlock()
				continue
			}
			runCtx, cancel := context.WithCancel(ctx)
			active[t.ID] = cancel
			mu.Unlock()

			waiting.Add(1)
			go func(id string) {
				defer waiting.Done()
				start := time.Now()
				err := runner.Run(runCtx, id)
				mu.Lock()
				delete(active, id)
				mu.Unlock()
				cancel()

				status := "done"
				if err != nil {
					status = "error"
					log.Warn("turn failed", "thread", id, "err", err)
				}
				if ctxErr := st.SetThreadStatus(id, status); ctxErr != nil {
					log.Error("status", "thread", id, "err", ctxErr)
				}
				log.Info("turn finished", "thread", id, "status", status, "dur", time.Since(start).Round(time.Second))
			}(t.ID)
		}
	}
}

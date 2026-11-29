// Package agent holds the provider abstraction, the codex adapter and the
// in-process event hub that wakes chat subscribers.
package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/geraldpeng6/yuntun-lite/internal/store"
)

// Event types on the chat wire.
const (
	TypeText     = "text"
	TypeTool     = "tool"
	TypeQuestion = "question"
	TypeDiff     = "diff"
	TypeDone     = "done"
	TypeError    = "error"
)

// Emit receives one event of a running turn.
type Emit func(typ string, data map[string]any) error

// Provider runs one prompt and streams events through emit.
type Provider interface {
	Name() string
	Run(ctx context.Context, prompt string, emit Emit) error
}

// Hub fans out "new events exist" wakeups per thread.
type Hub struct {
	mu   sync.Mutex
	subs map[string]map[chan struct{}]struct{}
}

// NewHub builds an empty hub.
func NewHub() *Hub { return &Hub{subs: map[string]map[chan struct{}]struct{}{}} }

// Subscribe registers a wakeup channel for a thread.
func (h *Hub) Subscribe(threadID string) (chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	h.mu.Lock()
	if h.subs[threadID] == nil {
		h.subs[threadID] = map[chan struct{}]struct{}{}
	}
	h.subs[threadID][ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs[threadID], ch)
		h.mu.Unlock()
	}
}

// Publish wakes every subscriber of a thread.
func (h *Hub) Publish(threadID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs[threadID] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Runner appends events for a thread while a provider works.
type Runner struct {
	Store    *store.Store
	Provider Provider
	Hub      *Hub
}

// Run answers the newest user message of a thread and closes the turn.
func (r *Runner) Run(ctx context.Context, threadID string) error {
	text, err := r.Store.LastUserText(threadID)
	if err != nil {
		return fmt.Errorf("last user text: %w", err)
	}
	emit := func(typ string, data map[string]any) error {
		if _, err := r.Store.AppendEvent(threadID, typ, data); err != nil {
			return err
		}
		if r.Hub != nil {
			r.Hub.Publish(threadID)
		}
		return nil
	}

	err = r.Provider.Run(ctx, text, emit)
	switch {
	case err == nil:
		return emit(TypeDone, map[string]any{"status": "ok"})
	case errors.Is(err, context.Canceled):
		return emit(TypeDone, map[string]any{"status": "cancelled"})
	default:
		_ = emit(TypeError, map[string]any{"message": err.Error()})
		return err
	}
}

// Codex is a Provider backed by the local `codex exec --json` CLI.
type Codex struct {
	// Bin defaults to "codex".
	Bin string
	// Workdir is the repo the agent works in.
	Workdir string
}

// Name implements Provider.
func (c *Codex) Name() string { return "codex" }

// Run implements Provider.
func (c *Codex) Run(ctx context.Context, prompt string, emit Emit) error {
	bin := c.Bin
	if bin == "" {
		bin = "codex"
	}
	cmd := exec.CommandContext(ctx, bin, "exec", "--json", "--skip-git-repo-check", "-")
	if c.Workdir != "" {
		cmd.Dir = c.Workdir
	}
	cmd.Stdin = strings.NewReader(prompt)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go drainStderr(stderr)

	scanErr := parseStream(stdout, emit)
	waitErr := cmd.Wait()
	if scanErr != nil {
		return scanErr
	}
	if waitErr != nil && ctx.Err() == nil {
		return waitErr
	}
	return ctx.Err()
}

func drainStderr(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		// kept for debugging; the adapter reports through events instead
		_ = sc.Text()
	}
}

type streamLine struct {
	Type    string          `json:"type"`
	Message string          `json:"message"`
	Item    *streamItem     `json:"item"`
	Error   json.RawMessage `json:"error"`
}

type streamItem struct {
	Type    string `json:"type"`
	Text    string `json:"text"`
	Command string `json:"command"`
	Name    string `json:"name"`
	Status  string `json:"status"`
}

func parseStream(r io.Reader, emit Emit) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 8<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] != '{' {
			continue
		}
		var ev streamLine
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		typ := ""
		var data map[string]any
		if it := ev.Item; it != nil {
			switch it.Type {
			case "agent_message":
				if strings.TrimSpace(it.Text) == "" {
					continue
				}
				typ, data = TypeText, map[string]any{"role": "assistant", "text": it.Text}
			case "command_execution":
				if it.Command == "" {
					continue
				}
				typ, data = TypeTool, map[string]any{"name": "shell", "input": it.Command, "status": it.Status}
			case "file_change":
				typ, data = TypeDiff, map[string]any{"summary": it.Text}
			}
		}
		if typ == "" && ev.Type == "error" {
			typ, data = TypeError, map[string]any{"message": string(ev.Error)}
		}
		if typ == "" {
			continue
		}
		data["at"] = time.Now().Unix()
		if err := emit(typ, data); err != nil {
			return err
		}
	}
	return sc.Err()
}

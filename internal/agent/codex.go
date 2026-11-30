package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Codex is a Provider backed by the local `codex exec --json` CLI.
type Codex struct {
	// Bin defaults to $YUNTUN_CODEX_BIN or "codex".
	Bin string
}

// Name implements Provider.
func (c *Codex) Name() string { return "codex" }

// Run implements Provider. The provider's process group is killed on cancel.
func (c *Codex) Run(ctx context.Context, ws, prompt string, emit func(Event)) error {
	bin := c.Bin
	if bin == "" {
		bin = os.Getenv("YUNTUN_CODEX_BIN")
	}
	if bin == "" {
		bin = "codex"
	}
	args := []string{"exec", "--json", "--skip-git-repo-check"}
	if ws != "" {
		args = append(args, "--cd", ws)
	}
	args = append(args, "--", prompt)

	cmd := exec.CommandContext(ctx, bin, args...)
	if ws != "" {
		cmd.Dir = ws
	}
	if runtimeIsUnix {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error {
			if cmd.Process == nil {
				return nil
			}
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	}
	cmd.WaitDelay = 5 * time.Second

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

	var tail stderrTail
	tail.drain(stderr)

	parseErr := parseStream(stdout, emit)
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if parseErr != nil {
		return parseErr
	}
	if waitErr != nil {
		msg := waitErr.Error()
		if s := tail.String(); s != "" {
			msg += ": " + s
		}
		return errors.New(msg)
	}
	return nil
}

const runtimeIsUnix = true

// stderrTail keeps the newest stderr lines for the failure message.
type stderrTail struct {
	mu    sync.Mutex
	lines []string
}

func (t *stderrTail) drain(r io.Reader) {
	go func() {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			t.mu.Lock()
			t.lines = append(t.lines, line)
			if len(t.lines) > 20 {
				t.lines = t.lines[len(t.lines)-20:]
			}
			t.mu.Unlock()
		}
	}()
}

func (t *stderrTail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.Join(t.lines, "\n")
}

// streamLine is one codex JSONL record. Unknown fields and record types are
// ignored, so a newer CLI never breaks the adapter.
type streamLine struct {
	Type    string          `json:"type"`
	Message string          `json:"message"`
	Msg     *streamMsg      `json:"msg"`
	Item    *streamItem     `json:"item"`
	Error   json.RawMessage `json:"error"`
}

type streamMsg struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

type streamItem struct {
	ID       string         `json:"id"`
	Type     string         `json:"type"`
	Text     string         `json:"text"`
	Message  string         `json:"message"`
	Command  string         `json:"command"`
	Status   string         `json:"status"`
	ExitCode *int           `json:"exit_code"`
	Changes  []streamChange `json:"changes"`
}

type streamChange struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
}

// parseStream maps codex records to chat events. Assistant deltas stream
// straight through; a completed message only adds the not-yet-seen suffix.
func parseStream(r io.Reader, emit func(Event)) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 8<<20)
	partial := map[string]*strings.Builder{}
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] != '{' {
			continue
		}
		var ev streamLine
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		typ := ev.Type
		if typ == "" && ev.Msg != nil {
			typ = ev.Msg.Type
			ev.Message = ev.Msg.Message
		}
		itemType := ""
		if ev.Item != nil {
			itemType = ev.Item.Type
		}

		switch {
		case typ == "item.started" || typ == "item.updated" || typ == "item.completed":
			switch itemType {
			case "agent_message":
				text := ev.Item.Text
				if text == "" {
					text = ev.Item.Message
				}
				if text == "" {
					continue
				}
				b := partial[ev.Item.ID]
				switch typ {
				case "item.completed":
					delete(partial, ev.Item.ID)
					if b != nil {
						seen := b.String()
						if strings.HasPrefix(text, seen) {
							if rest := text[len(seen):]; rest != "" {
								emit(Event{Type: TypeText, Data: map[string]any{"role": "assistant", "text": rest}})
							}
							continue
						}
					}
					emit(Event{Type: TypeText, Data: map[string]any{"role": "assistant", "text": text}})
				default:
					if b == nil {
						b = &strings.Builder{}
						partial[ev.Item.ID] = b
					}
					b.WriteString(text)
					emit(Event{Type: TypeText, Data: map[string]any{"role": "assistant", "text": text}})
				}
			case "command_execution":
				if ev.Item.Command == "" {
					continue
				}
				status := ev.Item.Status
				if status == "" {
					status = "in_progress"
				}
				if typ == "item.completed" {
					if status == "in_progress" {
						status = "completed"
					}
					if ev.Item.ExitCode != nil && *ev.Item.ExitCode != 0 {
						status = "failed"
					}
				}
				emit(Event{Type: TypeTool, Data: map[string]any{"name": "shell", "input": ev.Item.Command, "status": status}})
			case "file_change":
				if typ != "item.completed" || len(ev.Item.Changes) == 0 {
					continue
				}
				paths := make([]string, 0, len(ev.Item.Changes))
				for _, change := range ev.Item.Changes {
					if change.Path != "" {
						paths = append(paths, change.Path)
					}
				}
				summary := "file change"
				if len(paths) > 0 {
					summary = "changed " + strings.Join(paths, ", ")
				}
				data := map[string]any{"summary": summary}
				if ev.Item.Text != "" {
					data["patch"] = ev.Item.Text
				}
				emit(Event{Type: TypeDiff, Data: data})
			}
		case typ == "agent_message_delta":
			text := ev.Message
			if ev.Item != nil && ev.Item.Text != "" {
				text = ev.Item.Text
			}
			if text == "" {
				continue
			}
			emit(Event{Type: TypeText, Data: map[string]any{"role": "assistant", "text": text}})
		case typ == "agent_message":
			if ev.Message == "" {
				continue
			}
			emit(Event{Type: TypeText, Data: map[string]any{"role": "assistant", "text": ev.Message}})
		case typ == "turn.completed" || typ == "task_complete":
			emit(Event{Type: TypeDone, Data: map[string]any{"status": "ok"}})
		case typ == "turn.failed":
			msg := ev.Message
			if ev.Item != nil && ev.Item.Text != "" {
				msg = ev.Item.Text
			}
			if msg == "" {
				msg = "turn failed"
			}
			emit(Event{Type: TypeError, Data: map[string]any{"message": msg}})
		case typ == "error" || typ == "stream_error":
			msg := rawError(ev.Error)
			if msg == "" {
				msg = ev.Message
			}
			if msg == "" {
				continue
			}
			emit(Event{Type: TypeError, Data: map[string]any{"message": msg}})
		}
	}
	return sc.Err()
}

// rawError accepts both `"error":"text"` and `"error":{"message":"text"}`.
func rawError(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var obj struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		return obj.Message
	}
	return strings.TrimSpace(string(raw))
}

// BuildProvider resolves a provider name; unknown names are an error.
func BuildProvider(name string) (Provider, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "echo":
		return &Echo{}, nil
	case "codex":
		return &Codex{}, nil
	case "openai", "ollama":
		return NewOpenAI()
	default:
		return nil, fmt.Errorf("unknown agent provider %q", name)
	}
}

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/geraldpeng6/yuntun-lite/internal/store"
)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// seed creates a thread with one user message and returns the event seq.
func seed(t *testing.T, st *store.Store, id string) int64 {
	t.Helper()
	if _, err := st.CreateThread(id, "T"); err != nil {
		t.Fatal(err)
	}
	ev, err := st.AppendEvent(id, TypeText, map[string]any{"role": "user", "text": "hi"})
	if err != nil {
		t.Fatal(err)
	}
	return ev.Seq
}

type fakeProvider struct {
	name string
	run  func(ctx context.Context, ws, prompt string, emit func(Event)) error
}

func (f *fakeProvider) Name() string { return f.name }

func (f *fakeProvider) Run(ctx context.Context, ws, prompt string, emit func(Event)) error {
	return f.run(ctx, ws, prompt, emit)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func threadStatus(t *testing.T, st *store.Store, id string) string {
	t.Helper()
	th, err := st.GetThread(id)
	if err != nil {
		t.Fatal(err)
	}
	return th.Status
}

func TestTurnPersistsAndBroadcastsInOrder(t *testing.T) {
	st := openStore(t)
	userSeq := seed(t, st, "t1")

	var gotWS, gotPrompt string
	p := &fakeProvider{name: "fake", run: func(ctx context.Context, ws, prompt string, emit func(Event)) error {
		gotWS, gotPrompt = ws, prompt
		emit(Event{Type: TypeText, Data: map[string]any{"role": "assistant", "text": "hello"}})
		emit(Event{Type: TypeTool, Data: map[string]any{"name": "shell", "input": "go test ./...", "status": "in_progress"}})
		emit(Event{Type: TypeTool, Data: map[string]any{"name": "shell", "input": "go test ./...", "status": "completed"}})
		emit(Event{Type: TypeDiff, Data: map[string]any{"summary": "changed a.go"}})
		emit(Event{Type: TypeDone, Data: map[string]any{"status": "ok"}})
		return nil
	}}

	wsRoot := t.TempDir()
	mgr := NewManager(st, NewHub(), p, wsRoot)
	mgr.Start()
	defer mgr.Close()

	sub := mgr.Hub.Subscribe("t1")
	defer mgr.Hub.Unsubscribe("t1", sub)

	if err := mgr.Enqueue("t1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "turn done", func() bool { return threadStatus(t, st, "t1") == "done" })

	// Events landed in order, once, with their payloads intact.
	events, err := st.EventsSince("t1", userSeq, 100)
	if err != nil {
		t.Fatal(err)
	}
	wantTypes := []string{TypeText, TypeTool, TypeTool, TypeDiff, TypeDone}
	if len(events) != len(wantTypes) {
		t.Fatalf("got %d events: %+v", len(events), events)
	}
	for i, want := range wantTypes {
		if events[i].Type != want {
			t.Fatalf("event %d type = %q, want %q", i, events[i].Type, want)
		}
	}
	var text struct {
		Role string `json:"role"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(events[0].Data, &text); err != nil || text.Role != "assistant" || text.Text != "hello" {
		t.Fatalf("text payload: %s (%v)", events[0].Data, err)
	}

	// Workspace path and rules file are in place for the provider.
	if gotWS != filepath.Join(wsRoot, "t1") {
		t.Fatalf("ws = %q", gotWS)
	}
	if gotPrompt != "hi" {
		t.Fatalf("prompt = %q", gotPrompt)
	}
	if _, err := os.Stat(filepath.Join(gotWS, "AGENTS.md")); err != nil {
		t.Fatalf("AGENTS.md: %v", err)
	}

	// Subscribers saw the same events, ascending, without duplicates.
	var seen []store.Event
	for len(seen) < len(events) {
		select {
		case ev := <-sub.C:
			seen = append(seen, ev)
		case <-time.After(5 * time.Second):
			t.Fatalf("subscriber got %d of %d events", len(seen), len(events))
		}
	}
	for i, ev := range seen {
		if ev.Seq != events[i].Seq || ev.Type != events[i].Type {
			t.Fatalf("broadcast %d = %d/%s, want %d/%s", i, ev.Seq, ev.Type, events[i].Seq, events[i].Type)
		}
	}
	if sub.Dropped() {
		t.Fatal("subscriber reported a drop without overflow")
	}
}

func TestCancelKillsRunningTurn(t *testing.T) {
	st := openStore(t)
	userSeq := seed(t, st, "t1")

	started := make(chan struct{})
	var runErr error
	p := &fakeProvider{name: "fake", run: func(ctx context.Context, ws, prompt string, emit func(Event)) error {
		close(started)
		<-ctx.Done()
		runErr = ctx.Err()
		return ctx.Err()
	}}
	mgr := NewManager(st, NewHub(), p, t.TempDir())
	mgr.Start()
	defer mgr.Close()

	if err := mgr.Enqueue("t1"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("provider never started")
	}
	if !mgr.Cancel("t1") {
		t.Fatal("cancel reported no active run")
	}
	waitFor(t, "cancelled status", func() bool { return threadStatus(t, st, "t1") == "cancelled" })
	if !errors.Is(runErr, context.Canceled) {
		t.Fatalf("provider error = %v", runErr)
	}
	events, err := st.EventsSince("t1", userSeq, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Type != TypeDone {
		t.Fatalf("events = %+v", events)
	}
	var done struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(events[0].Data, &done); err != nil || done.Status != "cancelled" {
		t.Fatalf("done payload = %s (%v)", events[0].Data, err)
	}
	if mgr.Cancel("t1") {
		t.Fatal("second cancel reported a run")
	}

}
func TestCancelQueuedTurnSkipsRun(t *testing.T) {
	st := openStore(t)
	seed(t, st, "busy")
	seed(t, st, "t1")

	release := make(chan struct{})
	started := make(chan struct{})
	var runs int
	p := &fakeProvider{name: "fake", run: func(ctx context.Context, ws, prompt string, emit func(Event)) error {
		runs++
		if runs == 1 {
			close(started)
			<-release
		}
		return nil
	}}
	mgr := NewManager(st, NewHub(), p, t.TempDir())
	mgr.Workers = 1
	mgr.Start()
	defer mgr.Close()

	if err := mgr.Enqueue("busy"); err != nil {
		t.Fatal(err)
	}
	<-started
	if err := mgr.Enqueue("t1"); err != nil {
		t.Fatal(err)
	}
	// t1 is only queued: cancel reports no run but clears its pending turn.
	if mgr.Cancel("t1") {
		t.Fatal("cancel reported a run for a queued turn")
	}
	close(release)
	time.Sleep(200 * time.Millisecond)
	if runs != 1 {
		t.Fatalf("provider ran %d times, want 1", runs)
	}
}
func TestRecoverMarksInterrupted(t *testing.T) {
	st := openStore(t)
	seed(t, st, "t1")
	if err := st.SetThreadStatus("t1", "running"); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(st, NewHub(), &fakeProvider{name: "fake"}, t.TempDir())
	if err := mgr.Recover(); err != nil {
		t.Fatal(err)
	}
	if got := threadStatus(t, st, "t1"); got != "idle" {
		t.Fatalf("status = %q", got)
	}
	events, err := st.EventsSince("t1", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	last := events[len(events)-1]
	if last.Type != TypeError || !strings.Contains(string(last.Data), "interrupted") {
		t.Fatalf("last event = %+v %s", last, last.Data)
	}
}

func TestQueueFull(t *testing.T) {
	st := openStore(t)
	seed(t, st, "t1")
	seed(t, st, "t2")
	seed(t, st, "t3")

	release := make(chan struct{})
	started := make(chan struct{})
	var once sync.Once
	p := &fakeProvider{name: "fake", run: func(ctx context.Context, ws, prompt string, emit func(Event)) error {
		once.Do(func() { close(started) })
		<-release
		return nil
	}}
	mgr := NewManager(st, NewHub(), p, t.TempDir())
	mgr.Workers = 1
	mgr.QueueSize = 1
	mgr.Start()
	defer mgr.Close()

	if err := mgr.Enqueue("t1"); err != nil {
		t.Fatal(err)
	}
	<-started
	if err := mgr.Enqueue("t2"); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Enqueue("t3"); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("third enqueue = %v", err)
	}
	if ok, err := mgr.EnqueueIfIdle("t4"); err == nil && ok {
		// t4 has no thread row, but enqueue itself does not need one.
		_ = ok
	}
	close(release)
}

func TestParseStreamTolerantAndDeltaAware(t *testing.T) {
	in := strings.Join([]string{
		`{"type":"thread.started","thread_id":"x","unknown":{"a":1}}`,
		`{"type":"item.completed","item":{"id":"i0","type":"reasoning","text":"thinking"}}`,
		`{"type":"item.started","item":{"id":"i1","type":"command_execution","command":"ls","status":"in_progress","future":true}}`,
		`{"type":"item.completed","item":{"id":"i1","type":"command_execution","command":"ls","exit_code":0,"status":"completed"}}`,
		`{"type":"item.completed","item":{"id":"i2","type":"file_change","changes":[{"path":"a.go","kind":"update"}]}}`,
		`not json at all`,
		`{"type":"item.updated","item":{"id":"i3","type":"agent_message","text":"Hel"}}`,
		`{"type":"item.completed","item":{"id":"i3","type":"agent_message","text":"Hello"}}`,
		`{"type":"turn.completed","usage":{"input_tokens":3}}`,
		`{"type":"mystery.future"}`,
	}, "\n")

	var got []Event
	if err := parseStream(strings.NewReader(in), func(ev Event) { got = append(got, ev) }); err != nil {
		t.Fatal(err)
	}
	var types []string
	for _, ev := range got {
		types = append(types, ev.Type)
	}
	want := []string{TypeTool, TypeTool, TypeDiff, TypeText, TypeText, TypeDone}
	if strings.Join(types, ",") != strings.Join(want, ",") {
		t.Fatalf("types = %v, want %v", types, want)
	}
	if got[3].Data["text"] != "Hel" || got[4].Data["text"] != "lo" {
		t.Fatalf("delta text = %q %q", got[3].Data["text"], got[4].Data["text"])
	}
	if got[1].Data["status"] != "completed" {
		t.Fatalf("tool status = %v", got[1].Data["status"])
	}
	if !strings.Contains(got[2].Data["summary"].(string), "a.go") {
		t.Fatalf("diff summary = %v", got[2].Data["summary"])
	}
}

func TestParseStreamErrorShapes(t *testing.T) {
	in := strings.Join([]string{
		`{"type":"error","error":"boom"}`,
		`{"type":"error","error":{"message":"bang"}}`,
		`{"type":"turn.failed","message":"nope"}`,
	}, "\n")
	var got []Event
	if err := parseStream(strings.NewReader(in), func(ev Event) { got = append(got, ev) }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d events", len(got))
	}
	for i, want := range []string{"boom", "bang", "nope"} {
		if got[i].Type != TypeError || got[i].Data["message"] != want {
			t.Fatalf("event %d = %+v", i, got[i])
		}
	}
}

func TestBuildProvider(t *testing.T) {
	p, err := BuildProvider("")
	if err != nil || p.Name() != "echo" {
		t.Fatalf("default: %v %v", p, err)
	}
	if p, err := BuildProvider("codex"); err != nil || p.Name() != "codex" {
		t.Fatalf("codex: %v %v", p, err)
	}
	t.Setenv("YUNTUN_MODEL_NAME", "m1")
	if p, err := BuildProvider("openai"); err != nil || p.Name() != "openai" {
		t.Fatalf("openai: %v %v", p, err)
	}
	if p, err := BuildProvider("ollama"); err != nil || p.Name() != "openai" {
		t.Fatalf("ollama alias: %v %v", p, err)
	}
	t.Setenv("YUNTUN_MODEL_BASE_URL", "://bad")
	if _, err := BuildProvider("openai"); err == nil {
		t.Fatal("invalid base URL accepted")
	}
	if _, err := BuildProvider("nope"); err == nil {
		t.Fatal("unknown provider accepted")
	}
}

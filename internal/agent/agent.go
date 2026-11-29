// Package agent runs chat turns: providers stream events, the manager queues
// one turn per thread with a small worker pool, and the hub fans events out to
// live WebSocket subscribers.
package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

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

// Defaults for the worker pool.
const (
	DefaultWorkers   = 2
	DefaultQueueSize = 64
)

// ErrQueueFull is returned when no queue slot is free.
var ErrQueueFull = errors.New("agent queue is full")

// ErrClosed is returned after Close.
var ErrClosed = errors.New("agent manager is closed")

// Event is one event a provider emits during a turn.
type Event struct {
	Type string
	Data map[string]any
}

// Provider runs one prompt inside a workspace and streams events through emit.
type Provider interface {
	Name() string
	Run(ctx context.Context, ws, prompt string, emit func(Event)) error
}

// Hub fans persisted events out to live subscribers, keyed by thread.
type Hub struct {
	mu   sync.Mutex
	subs map[string]map[*Subscriber]struct{}
}

// Subscriber is one live event stream of a thread. When C overflows the hub
// drops events and marks the subscriber, so the reader can resync from SQLite.
type Subscriber struct {
	C chan store.Event

	dropped atomicBool
}

type atomicBool struct {
	mu sync.Mutex
	v  bool
}

func (b *atomicBool) set()       { b.mu.Lock(); b.v = true; b.mu.Unlock() }
func (b *atomicBool) take() bool { b.mu.Lock(); defer b.mu.Unlock(); v := b.v; b.v = false; return v }

// NewHub builds an empty hub.
func NewHub() *Hub { return &Hub{subs: map[string]map[*Subscriber]struct{}{}} }

// Subscribe registers a subscriber for a thread. Cap the stream at 256 events
// so a slow consumer can fall behind without blocking the worker.
func (h *Hub) Subscribe(threadID string) *Subscriber {
	s := &Subscriber{C: make(chan store.Event, 256)}
	h.mu.Lock()
	if h.subs[threadID] == nil {
		h.subs[threadID] = map[*Subscriber]struct{}{}
	}
	h.subs[threadID][s] = struct{}{}
	h.mu.Unlock()
	return s
}

// Unsubscribe removes a subscriber.
func (h *Hub) Unsubscribe(threadID string, s *Subscriber) {
	h.mu.Lock()
	delete(h.subs[threadID], s)
	if len(h.subs[threadID]) == 0 {
		delete(h.subs, threadID)
	}
	h.mu.Unlock()
}

// Publish delivers a persisted event to every subscriber of its thread.
func (h *Hub) Publish(ev store.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs[ev.ThreadID] {
		select {
		case s.C <- ev:
		default:
			s.dropped.set()
		}
	}
}

// Dropped reports and clears the overflow flag of a subscriber.
func (s *Subscriber) Dropped() bool { return s.dropped.take() }

// Manager owns the turn queue and its worker pool.
type Manager struct {
	Store    *store.Store
	Provider Provider
	Hub      *Hub
	// Workers is the global concurrency, defaulting to DefaultWorkers.
	Workers int
	// QueueSize bounds pending turns, defaulting to DefaultQueueSize.
	QueueSize int
	// WsRoot is the directory holding one workspace per thread.
	WsRoot string

	queue chan job
	stop  chan struct{}

	mu       sync.Mutex
	started  bool
	closed   bool
	queueSet bool
	pending  map[string]int
	inflight map[string]context.CancelFunc

	wg        sync.WaitGroup
	closeOnce sync.Once
}

type job struct {
	threadID string
}

// NewManager builds a manager; call Start to run the workers.
func NewManager(st *store.Store, hub *Hub, p Provider, wsRoot string) *Manager {
	if hub == nil {
		hub = NewHub()
	}
	return &Manager{
		Store:     st,
		Provider:  p,
		Hub:       hub,
		Workers:   DefaultWorkers,
		QueueSize: DefaultQueueSize,
		WsRoot:    wsRoot,
		stop:      make(chan struct{}),
		pending:   map[string]int{},
		inflight:  map[string]context.CancelFunc{},
	}
}

// Start launches the worker pool. It is idempotent.
func (m *Manager) Start() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.started || m.closed {
		return
	}
	m.started = true
	m.prepareLocked()
	for range m.workerCount() {
		m.wg.Add(1)
		go m.worker()
	}
}

func (m *Manager) prepareLocked() {
	if m.queueSet {
		return
	}
	size := m.QueueSize
	if size <= 0 {
		size = DefaultQueueSize
	}
	m.queue = make(chan job, size)
	m.queueSet = true
}

func (m *Manager) workerCount() int {
	if m.Workers > 0 {
		return m.Workers
	}
	return DefaultWorkers
}

// Enqueue schedules a turn. A message that arrives while the thread has a
// queued turn only raises the pending count; a message that arrives during a
// run is picked up as one more turn when the run ends.
func (m *Manager) Enqueue(threadID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return ErrClosed
	}
	m.prepare()
	return m.scheduleLocked(threadID)
}

func (m *Manager) EnqueueIfIdle(threadID string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return false, ErrClosed
	}
	if m.inflight[threadID] != nil || m.pending[threadID] > 0 {
		return false, nil
	}
	m.prepareLocked()
	return true, m.scheduleLocked(threadID)
}

func (m *Manager) prepare() { m.prepareLocked() }

func (m *Manager) scheduleLocked(threadID string) error {
	if n, ok := m.pending[threadID]; ok {
		m.pending[threadID] = n + 1
		return nil
	}
	if m.inflight[threadID] != nil {
		m.pending[threadID] = 1
		return nil
	}
	select {
	case m.queue <- job{threadID: threadID}:
		m.pending[threadID] = 1
		return nil
	default:
		return ErrQueueFull
	}
}

// Cancel kills the running turn of a thread and drops its queued turns. It
// reports whether a run was active; when false the queued turn (if any) will
// find no pending work and unwind.
func (m *Manager) Cancel(threadID string) bool {
	m.mu.Lock()
	cancel := m.inflight[threadID]
	delete(m.pending, threadID)
	m.mu.Unlock()
	if cancel == nil {
		return false
	}
	cancel()
	return true
}

// Busy reports whether a turn is running for the thread.
func (m *Manager) Busy(threadID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.inflight[threadID] != nil
}

// Recover closes out threads left running by a previous process: it appends an
// `error` event and parks them idle. Threads already running here are skipped.
func (m *Manager) Recover() error {
	threads, err := m.Store.RunningThreads()
	if err != nil {
		return err
	}
	for _, t := range threads {
		if m.Busy(t.ID) {
			continue
		}
		if err := m.append(t.ID, Event{Type: TypeError, Data: map[string]any{"message": "interrupted"}}); err != nil {
			return err
		}
		if err := m.Store.SetThreadStatus(t.ID, "idle"); err != nil {
			return err
		}
	}
	return nil
}

// Close stops accepting turns, cancels running ones and waits for the workers.
func (m *Manager) Close() {
	m.closeOnce.Do(func() {
		m.mu.Lock()
		m.closed = true
		for _, cancel := range m.inflight {
			cancel()
		}
		m.mu.Unlock()
		close(m.stop)
		m.wg.Wait()
	})
}

func (m *Manager) worker() {
	defer m.wg.Done()
	for {
		select {
		case <-m.stop:
			return
		case j := <-m.queue:
			m.run(j)
		}
	}
}

func (m *Manager) run(j job) {
	m.mu.Lock()
	n := m.pending[j.threadID]
	if n == 0 {
		m.mu.Unlock()
		return
	}
	if n == 1 {
		delete(m.pending, j.threadID)
	} else {
		m.pending[j.threadID] = n - 1
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.inflight[j.threadID] = cancel
	m.mu.Unlock()

	m.turn(ctx, j.threadID)
	cancel()

	m.mu.Lock()
	delete(m.inflight, j.threadID)
	more := m.pending[j.threadID] > 0 && !m.closed
	m.mu.Unlock()
	if more {
		m.push(j)
	}
}

// push hands a job back to the queue without blocking a worker.
func (m *Manager) push(j job) {
	select {
	case m.queue <- j:
		return
	default:
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		select {
		case m.queue <- j:
		case <-m.stop:
		}
	}()
}

func (m *Manager) turn(ctx context.Context, threadID string) {
	var done, failed bool
	emit := func(ev Event) {
		switch ev.Type {
		case TypeDone:
			done = true
		case TypeError:
			failed = true
		}
		if err := m.append(threadID, ev); err != nil {
			slog.Warn("append event", "thread", threadID, "type", ev.Type, "err", err)
		}
	}

	prompt, err := m.Store.LastUserText(threadID)
	if err != nil {
		if !failed {
			emit(Event{Type: TypeError, Data: map[string]any{"message": fmt.Sprintf("read prompt: %v", err)}})
		}
		_ = m.Store.SetThreadStatus(threadID, "error")
		return
	}
	ws, err := m.workspace(threadID)
	if err != nil {
		if !failed {
			emit(Event{Type: TypeError, Data: map[string]any{"message": fmt.Sprintf("workspace: %v", err)}})
		}
		_ = m.Store.SetThreadStatus(threadID, "error")
		return
	}

	err = m.Provider.Run(ctx, ws, prompt, emit)
	switch {
	case ctx.Err() != nil || errors.Is(err, context.Canceled):
		if !done {
			emit(Event{Type: TypeDone, Data: map[string]any{"status": "cancelled"}})
		}
		_ = m.Store.SetThreadStatus(threadID, "cancelled")
	case err != nil:
		if !failed {
			emit(Event{Type: TypeError, Data: map[string]any{"message": err.Error()}})
		}
		_ = m.Store.SetThreadStatus(threadID, "error")
	default:
		if !done {
			emit(Event{Type: TypeDone, Data: map[string]any{"status": "ok"}})
		}
		_ = m.Store.SetThreadStatus(threadID, "done")
	}
}

// append persists an event, then broadcasts it to live subscribers.
func (m *Manager) append(threadID string, ev Event) error {
	data := ev.Data
	if data == nil {
		data = map[string]any{}
	}
	rec, err := m.Store.AppendEvent(threadID, ev.Type, data)
	if err != nil {
		return err
	}
	m.Hub.Publish(*rec)
	return nil
}

const agentsMD = `# Workspace rules

This folder is the working directory of one chat thread; treat it as the root.

- Create and edit files here, with paths relative to this folder.
- Do not write outside this folder unless asked.
- Keep changes minimal and explain them when the turn ends.
`

// workspace returns the thread workspace, creating it and its AGENTS.md.
func (m *Manager) workspace(threadID string) (string, error) {
	root := m.WsRoot
	if root == "" {
		root = filepath.Join(os.TempDir(), "yuntun-ws")
	}
	dir := filepath.Join(root, threadID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	agents := filepath.Join(dir, "AGENTS.md")
	if _, err := os.Stat(agents); errors.Is(err, fs.ErrNotExist) {
		if err := os.WriteFile(agents, []byte(agentsMD), 0o644); err != nil {
			return "", err
		}
	}
	return dir, nil
}

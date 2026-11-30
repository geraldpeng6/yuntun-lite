package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func open(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestMetaRoundTrip(t *testing.T) {
	st := open(t)
	if v, err := st.Meta("k"); err != nil || v != "" {
		t.Fatalf("unset meta: %q %v", v, err)
	}
	if err := st.SetMeta("k", "v1"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetMeta("k", "v2"); err != nil {
		t.Fatal(err)
	}
	if v, _ := st.Meta("k"); v != "v2" {
		t.Fatalf("got %q", v)
	}
}

func TestSessions(t *testing.T) {
	st := open(t)
	if paired, _ := st.Paired(); paired {
		t.Fatal("fresh store reports paired")
	}
	if err := st.CreateSession("s1", "admin"); err != nil {
		t.Fatal(err)
	}
	if ok, err := st.TouchSession("s1"); err != nil || !ok {
		t.Fatalf("touch: %v %v", ok, err)
	}
	if ok, _ := st.TouchSession("missing"); ok {
		t.Fatal("missing session reported present")
	}
	if paired, _ := st.Paired(); !paired {
		t.Fatal("session not counted")
	}
	if err := st.DeleteSessions(); err != nil {
		t.Fatal(err)
	}
	if paired, _ := st.Paired(); paired {
		t.Fatal("sessions survived delete")
	}
}

func TestTicketExpiry(t *testing.T) {
	st := open(t)
	if err := st.CreateTicket("h1", "app", time.Minute); err != nil {
		t.Fatal(err)
	}
	if app, err := st.ConsumeTicket("h1"); err != nil || app != "app" {
		t.Fatalf("consume: %q %v", app, err)
	}

	if err := st.CreateTicket("h2", "app", -time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ConsumeTicket("h2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired ticket accepted: %v", err)
	}
}

func TestAppRoundTrip(t *testing.T) {
	st := open(t)
	app := &App{ID: "demo", Name: "Demo", Port: 9100, Status: "running",
		Fields: map[string]string{"k": "v"}, Perms: []string{"network"}}
	if err := st.SaveApp(app); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetApp("demo")
	if err != nil || got.Fields["k"] != "v" || got.Perms[0] != "network" {
		t.Fatalf("round trip: %+v %v", got, err)
	}
	list, err := st.ListApps()
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %v %v", list, err)
	}
	ports, err := st.UsedPorts()
	if err != nil || !ports[9100] {
		t.Fatalf("ports: %v %v", ports, err)
	}
	if err := st.DeleteApp("demo"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetApp("demo"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("still there: %v", err)
	}
}

func TestEventsOrderedAndCursored(t *testing.T) {
	st := open(t)
	if _, err := st.CreateThread("t1", "T"); err != nil {
		t.Fatal(err)
	}
	first, err := st.AppendEvent("t1", "text", map[string]any{"role": "user", "text": "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendEvent("t1", "text", map[string]any{"role": "assistant", "text": "hello"}); err != nil {
		t.Fatal(err)
	}

	all, err := st.EventsSince("t1", 0, 10)
	if err != nil || len(all) != 2 {
		t.Fatalf("events: %v %v", all, err)
	}
	rest, err := st.EventsSince("t1", first.Seq, 10)
	if err != nil || len(rest) != 1 || rest[0].Data == nil {
		t.Fatalf("cursor: %v %v", rest, err)
	}
	if rest[0].Seq <= first.Seq {
		t.Fatal("cursor did not advance")
	}

	if text, err := st.LastUserText("t1"); err != nil || text != "hi" {
		t.Fatalf("last user text: %q %v", text, err)
	}
	if _, err := st.EventsSince("other", 0, 10); err != nil {
		t.Fatal(err)
	}
}

func TestRunningThreads(t *testing.T) {
	st := open(t)
	if _, err := st.CreateThread("a", "A"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateThread("b", "B"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetThreadStatus("a", "running"); err != nil {
		t.Fatal(err)
	}
	rs, err := st.RunningThreads()
	if err != nil || len(rs) != 1 || rs[0].ID != "a" {
		t.Fatalf("running: %v %v", rs, err)
	}
}

func TestAppProxyPort(t *testing.T) {
	st := open(t)
	app := &App{ID: "demo", Name: "Demo", Port: 9100, Status: "running"}
	if err := st.SaveApp(app); err != nil {
		t.Fatal(err)
	}
	if err := st.SetAppProxyPort("demo", 9451); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetApp("demo")
	if err != nil || got.ProxyPort != 9451 {
		t.Fatalf("proxy port: %+v %v", got, err)
	}
	list, err := st.ListApps()
	if err != nil || len(list) != 1 || list[0].ProxyPort != 9451 {
		t.Fatalf("list: %+v %v", list, err)
	}
}

func TestOpenMigratesLegacyAppsTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE apps (
  id TEXT PRIMARY KEY, name TEXT NOT NULL, summary TEXT NOT NULL DEFAULT '',
  version TEXT NOT NULL DEFAULT '', port INTEGER NOT NULL, status TEXT NOT NULL,
  fields TEXT NOT NULL DEFAULT '{}', perms TEXT NOT NULL DEFAULT '[]', created_at INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO apps(id, name, port, status, created_at) VALUES('old', 'Old', 9410, 'running', 1)`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	got, err := st.GetApp("old")
	if err != nil || got.ProxyPort != 0 {
		t.Fatalf("legacy row: %+v %v", got, err)
	}
	if err := st.SetAppProxyPort("old", 9462); err != nil {
		t.Fatal(err)
	}
	if again, err := st.GetApp("old"); err != nil || again.ProxyPort != 9462 {
		t.Fatalf("migrated column: %+v %v", again, err)
	}
}

func TestConsumeTicketConcurrent(t *testing.T) {
	st := open(t)
	if err := st.CreateTicket("h", "app", time.Minute); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var won, wrong atomic.Int32
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			app, err := st.ConsumeTicket("h")
			if err != nil {
				return
			}
			if app != "app" {
				wrong.Add(1)
			}
			won.Add(1)
		}()
	}
	wg.Wait()
	if won.Load() != 1 || wrong.Load() != 0 {
		t.Fatalf("ticket claimed %d times (%d wrong)", won.Load(), wrong.Load())
	}
	if _, err := st.ConsumeTicket("h"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("burnt ticket still present: %v", err)
	}
}

func TestEffectiveFieldsRoundTrip(t *testing.T) {
	st := open(t)
	app := &App{ID: "demo", Name: "Demo", Port: 9100, Status: "running",
		Fields: map[string]string{"generated": "secret-value"}}
	if err := st.SaveApp(app); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetApp("demo")
	if err != nil || got.Fields["generated"] != "secret-value" {
		t.Fatalf("effective field lost: %+v %v", got, err)
	}
	var raw string
	if err := st.db.QueryRow(`SELECT fields_json FROM apps WHERE id = 'demo'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(raw, "secret-value") {
		t.Fatalf("fields_json not written: %q", raw)
	}
}

func TestSetAppStatus(t *testing.T) {
	st := open(t)
	if err := st.SaveApp(&App{ID: "demo", Name: "Demo", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetAppStatus("demo", "error"); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetApp("demo")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "error" {
		t.Fatalf("status = %q", got.Status)
	}
}

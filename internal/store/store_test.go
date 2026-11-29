package store

import (
	"errors"
	"path/filepath"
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

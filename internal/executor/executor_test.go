package executor

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/geraldpeng6/yuntun-lite/internal/config"
)

const testCompose = "name: yuntun-demo\nservices:\n  web:\n    image: example/demo:1\n"

func discardLog() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func casaosFor(t *testing.T, srv *httptest.Server) *CasaOS {
	t.Helper()
	dir := t.TempDir()
	urlFile := filepath.Join(dir, "app-management.url")
	secretFile := filepath.Join(dir, "internal.secret")
	if err := os.WriteFile(urlFile, []byte(srv.URL+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secretFile, []byte("  s3cret \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := NewCasaOS(urlFile, secretFile)
	c.poll = 5 * time.Millisecond
	c.timeout = 2 * time.Second
	c.retryBase = time.Millisecond
	return c
}

func TestCasaOSInstallAsync(t *testing.T) {
	var mu sync.Mutex
	posts, gets := 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			mu.Lock()
			posts++
			mu.Unlock()
			if got := r.URL.Query().Get("check_port_conflict"); got != "false" {
				t.Errorf("check_port_conflict = %q", got)
			}
			if got := r.Header.Get("Content-Type"); got != "application/yaml" {
				t.Errorf("content-type = %q", got)
			}
			if got := r.Header.Get("Authorization"); got != "Internal s3cret" {
				t.Errorf("authorization = %q", got)
			}
			body, _ := io.ReadAll(r.Body)
			if string(body) != testCompose {
				t.Errorf("body = %q", body)
			}
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			if r.URL.Path != "/v2/app_management/compose/yuntun-demo" {
				t.Errorf("path = %q", r.URL.Path)
			}
			mu.Lock()
			gets++
			n := gets
			mu.Unlock()
			if n == 1 {
				io.WriteString(w, `{"data":{"status":"starting"}}`)
				return
			}
			io.WriteString(w, `{"data":{"status":"running(1)"}}`)
		default:
			t.Errorf("method %s", r.Method)
		}
	}))
	t.Cleanup(srv.Close)

	c := casaosFor(t, srv)
	if err := c.Install(context.Background(), "demo", testCompose); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if posts != 1 {
		t.Fatalf("posts = %d", posts)
	}
	if gets < 2 {
		t.Fatalf("gets = %d, want at least 2", gets)
	}
}

func TestCasaOSInstallRetriesBusy(t *testing.T) {
	var mu sync.Mutex
	posts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			io.WriteString(w, `{"data":{"status":"running(1)"}}`)
			return
		}
		mu.Lock()
		posts++
		n := posts
		mu.Unlock()
		if n <= 2 {
			w.WriteHeader(http.StatusConflict)
			io.WriteString(w, `{"message":"busy"}`)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	c := casaosFor(t, srv)
	if err := c.Install(context.Background(), "demo", testCompose); err != nil {
		t.Fatal(err)
	}
	if posts != 3 {
		t.Fatalf("posts = %d, want 3", posts)
	}
}

func TestCasaOSInstallStopsOnExited(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusOK)
			return
		}
		io.WriteString(w, `{"data":{"status":"exited"}}`)
	}))
	t.Cleanup(srv.Close)

	c := casaosFor(t, srv)
	err := c.Install(context.Background(), "demo", testCompose)
	if err == nil || !strings.Contains(err.Error(), "exited") {
		t.Fatalf("err = %v", err)
	}
}

func TestCasaOSInstallTimesOut(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusOK)
			return
		}
		io.WriteString(w, `{"data":{"status":"created"}}`)
	}))
	t.Cleanup(srv.Close)

	c := casaosFor(t, srv)
	c.timeout = 60 * time.Millisecond
	err := c.Install(context.Background(), "demo", testCompose)
	if err == nil || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("err = %v", err)
	}
}

func TestCasaOSStatusMap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		state := strings.TrimPrefix(r.URL.Path, "/v2/app_management/compose/yuntun-")
		if state == "missing" {
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"message":"gone"}`)
			return
		}
		io.WriteString(w, `{"data":{"status":"`+state+`"}}`)
	}))
	t.Cleanup(srv.Close)

	c := casaosFor(t, srv)
	for state, want := range map[string]string{
		"running":    "running",
		"running(1)": "running",
		"created":    "running",
		"exited":     "error",
		"exited(0)":  "error",
		"dead":       "error",
		"stopped":    "error",
	} {
		got, err := c.Status(context.Background(), state)
		if err != nil {
			t.Fatalf("%s: %v", state, err)
		}
		if got != want {
			t.Fatalf("%s mapped to %q, want %q", state, got, want)
		}
	}
	if _, err := c.Status(context.Background(), "missing"); err == nil {
		t.Fatal("404 status did not error")
	}
}

func TestCasaOSRemove(t *testing.T) {
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"message":"gone"}`)
			return
		}
		if r.URL.Path != "/v2/app_management/compose/yuntun-demo" {
			t.Errorf("path %q", r.URL.Path)
		}
		queries = append(queries, r.URL.Query().Get("delete_config_folder"))
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	c := casaosFor(t, srv)
	if err := c.Remove(context.Background(), "demo", true); err != nil {
		t.Fatal(err)
	}
	if err := c.Remove(context.Background(), "demo", false); err != nil {
		t.Fatal(err)
	}
	if len(queries) != 2 || queries[0] != "true" || queries[1] != "false" {
		t.Fatalf("queries = %v", queries)
	}
}

func TestCasaOSRemoveRetriesWhileInstalling(t *testing.T) {
	deletes := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"message":"gone"}`)
			return
		}
		deletes++
		if deletes == 1 {
			w.WriteHeader(http.StatusConflict)
			io.WriteString(w, `{"message":"`+"`demo` is busy: install in progress"+`"}`)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	c := casaosFor(t, srv)
	if err := c.Remove(context.Background(), "demo", true); err != nil {
		t.Fatal(err)
	}
	if deletes != 2 {
		t.Fatalf("deletes = %d, want 2", deletes)
	}
}

func TestCasaOSRemoveMissingIsOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, `{"message":"not found"}`)
	}))
	t.Cleanup(srv.Close)

	c := casaosFor(t, srv)
	if err := c.Remove(context.Background(), "demo", true); err != nil {
		t.Fatal(err)
	}
}

func TestCasaOSRejectsNonLoopbackURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	t.Cleanup(srv.Close)
	c := casaosFor(t, srv)
	if err := os.WriteFile(c.urlFile, []byte("http://example.com:8080\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Status(context.Background(), "demo"); err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Fatalf("err = %v", err)
	}
}

func TestCasaOSReportsMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"message":"bad compose"}`)
	}))
	t.Cleanup(srv.Close)

	c := casaosFor(t, srv)
	err := c.Install(context.Background(), "demo", testCompose)
	if err == nil || !strings.Contains(err.Error(), "bad compose") {
		t.Fatalf("err = %v", err)
	}
}

func TestBuildAuto(t *testing.T) {
	dir := t.TempDir()
	urlFile := filepath.Join(dir, "url")
	secretFile := filepath.Join(dir, "secret")
	cfg := &config.Config{Executor: config.ExecutorAuto, AppsDir: t.TempDir(), CasaOSURLFile: urlFile, CasaOSSecretFile: secretFile}

	if err := os.WriteFile(urlFile, []byte("http://127.0.0.1:1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secretFile, []byte("s"), 0o600); err != nil {
		t.Fatal(err)
	}
	ex, err := Build(cfg, discardLog())
	if err != nil {
		t.Fatal(err)
	}
	if ex.Name() != "casaos" {
		t.Fatalf("auto with files picked %q", ex.Name())
	}

	if err := os.Remove(secretFile); err != nil {
		t.Fatal(err)
	}
	ex, err = Build(cfg, discardLog())
	if err != nil {
		t.Fatal(err)
	}
	if ex.Name() != "docker" {
		t.Fatalf("auto without secret picked %q", ex.Name())
	}

	if err := os.Remove(urlFile); err != nil {
		t.Fatal(err)
	}
	ex, err = Build(cfg, discardLog())
	if err != nil {
		t.Fatal(err)
	}
	if ex.Name() != "docker" {
		t.Fatalf("auto without files picked %q", ex.Name())
	}
}

func TestBuildExplicit(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{Executor: config.ExecutorDocker, AppsDir: dir}
	ex, err := Build(cfg, discardLog())
	if err != nil {
		t.Fatal(err)
	}
	if ex.Name() != "docker" {
		t.Fatalf("docker picked %q", ex.Name())
	}

	cfg.Executor = config.ExecutorCasaOS
	cfg.CasaOSURLFile = filepath.Join(dir, "missing-url")
	cfg.CasaOSSecretFile = filepath.Join(dir, "missing-secret")
	if _, err := Build(cfg, discardLog()); err == nil {
		t.Fatal("explicit casaos without files did not fail")
	}

	cfg.Executor = "podman"
	if _, err := Build(cfg, discardLog()); err == nil {
		t.Fatal("unknown executor did not fail")
	}
}

type call struct {
	dir  string
	args []string
}

func TestDockerInstallWritesCompose(t *testing.T) {
	apps := t.TempDir()
	d := NewDocker(apps)
	var calls []call
	d.run = func(_ context.Context, dir, bin string, args ...string) (string, error) {
		calls = append(calls, call{dir, append([]string{bin}, args...)})
		return "", nil
	}
	if err := d.Install(context.Background(), "demo", testCompose); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(apps, "demo", "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != testCompose {
		t.Fatalf("compose = %q", got)
	}
	if len(calls) != 1 || strings.Join(calls[0].args, " ") != "docker compose up -d --build" {
		t.Fatalf("calls = %+v", calls)
	}
	if calls[0].dir != filepath.Join(apps, "demo") {
		t.Fatalf("dir = %q", calls[0].dir)
	}
}

func TestDockerRemovePurges(t *testing.T) {
	apps := t.TempDir()
	if err := os.MkdirAll(filepath.Join(apps, "demo"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(apps, "demo", "compose.yaml"), []byte(testCompose), 0o640); err != nil {
		t.Fatal(err)
	}
	d := NewDocker(apps)
	var got []string
	d.run = func(_ context.Context, _, _ string, args ...string) (string, error) {
		got = append(got, strings.Join(args, " "))
		if args[0] == "ps" {
			return "abc\n", nil
		}
		return "", nil
	}
	if err := d.Remove(context.Background(), "demo", true); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"compose -f " + filepath.Join(apps, "demo", "compose.yaml") + " -p yuntun-demo down -v",
		"ps -aq --filter label=yuntun.app=demo",
		"rm -f abc -v",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if _, err := os.Stat(filepath.Join(apps, "demo", "compose.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("compose file left: %v", err)
	}
}

func TestDockerStatus(t *testing.T) {
	d := NewDocker(t.TempDir())
	state := "running\n"
	d.run = func(_ context.Context, _, _ string, _ ...string) (string, error) { return state, nil }

	got, err := d.Status(context.Background(), "demo")
	if err != nil || got != "running" {
		t.Fatalf("running: %q, %v", got, err)
	}
	state = "exited\n"
	if got, err = d.Status(context.Background(), "demo"); err != nil || got != "error" {
		t.Fatalf("exited: %q, %v", got, err)
	}
	state = ""
	if got, err = d.Status(context.Background(), "demo"); err != nil || got != "" {
		t.Fatalf("empty: %q, %v", got, err)
	}
	d.run = func(_ context.Context, _, _ string, _ ...string) (string, error) { return "boom", errors.New("exit 1") }
	if _, err := d.Status(context.Background(), "demo"); err == nil {
		t.Fatal("docker ps failure ignored")
	}
}

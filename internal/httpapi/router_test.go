package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/geraldpeng6/yuntun-lite/internal/config"
	"github.com/geraldpeng6/yuntun-lite/internal/executor"
	"github.com/geraldpeng6/yuntun-lite/internal/proxy"
	"github.com/geraldpeng6/yuntun-lite/internal/store"
)

func testServer(t *testing.T) *Server {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "router.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return &Server{cfg: &config.Config{}, st: st, exec: executor.NewDocker(t.TempDir())}
}

func csrfStatus(t *testing.T, s *Server, method, target string, headers map[string]string) int {
	t.Helper()
	h := s.csrf(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequest(method, target, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func TestCSRFRejectsForeignOrigin(t *testing.T) {
	s := testServer(t)
	hub := "http://hub.test:8096/api/apps/demo/install"

	if got := csrfStatus(t, s, http.MethodPost, hub, nil); got != http.StatusForbidden {
		t.Fatalf("no origin: %d", got)
	}
	if got := csrfStatus(t, s, http.MethodPost, hub, map[string]string{"Origin": "http://evil.test"}); got != http.StatusForbidden {
		t.Fatalf("foreign origin: %d", got)
	}
	if got := csrfStatus(t, s, http.MethodPost, hub, map[string]string{"Origin": "http://hub.test"}); got != http.StatusNoContent {
		t.Fatalf("same origin: %d", got)
	}
	// Tailscale serves the hub on another port; only the host must agree.
	if got := csrfStatus(t, s, http.MethodPost, hub, map[string]string{"Origin": "https://hub.test:9443"}); got != http.StatusNoContent {
		t.Fatalf("same host, other port: %d", got)
	}
	if got := csrfStatus(t, s, http.MethodPost, hub, map[string]string{"Referer": "http://hub.test:8096/store"}); got != http.StatusNoContent {
		t.Fatalf("same-site referer: %d", got)
	}
	if got := csrfStatus(t, s, http.MethodPost, hub, map[string]string{"Referer": "http://evil.test/x"}); got != http.StatusForbidden {
		t.Fatalf("foreign referer: %d", got)
	}
}

func TestCSRFExemptsReadsAndNonAPI(t *testing.T) {
	s := testServer(t)
	if got := csrfStatus(t, s, http.MethodGet, "http://hub.test:8096/api/apps", nil); got != http.StatusNoContent {
		t.Fatalf("GET: %d", got)
	}
	if got := csrfStatus(t, s, http.MethodHead, "http://hub.test:8096/api/apps", nil); got != http.StatusNoContent {
		t.Fatalf("HEAD: %d", got)
	}
	if got := csrfStatus(t, s, http.MethodOptions, "http://hub.test:8096/api/apps", nil); got != http.StatusNoContent {
		t.Fatalf("OPTIONS: %d", got)
	}
	if got := csrfStatus(t, s, http.MethodPost, "http://hub.test:8096/app/demo", nil); got != http.StatusNoContent {
		t.Fatalf("non-API POST: %d", got)
	}
}

func TestCSRFAcceptsProxyHosts(t *testing.T) {
	s := testServer(t)
	s.cfg.PublicOrigin = "https://box.example.ts.net:9443"
	hub := "http://127.0.0.1:8096/api/pair"

	if got := csrfStatus(t, s, http.MethodPost, hub, map[string]string{
		"Origin": "https://box.example.ts.net:9443", "X-Forwarded-Host": "box.example.ts.net:9443",
	}); got != http.StatusNoContent {
		t.Fatalf("tailnet origin: %d", got)
	}
	if got := csrfStatus(t, s, http.MethodPost, hub, map[string]string{
		"Origin": "https://box.example.ts.net:9443",
	}); got != http.StatusNoContent {
		t.Fatalf("public base origin: %d", got)
	}
	if got := csrfStatus(t, s, http.MethodPost, hub, map[string]string{
		"Origin": "https://other.ts.net:9443", "X-Forwarded-Host": "elsewhere.ts.net",
	}); got != http.StatusForbidden {
		t.Fatalf("foreign tailnet origin: %d", got)
	}
}

func TestPairBodyLimit(t *testing.T) {
	s := testServer(t)
	big := `{"code":"AAAA-AAAA","name":"` + strings.Repeat("x", 2048) + `"}`
	rec := httptest.NewRecorder()
	s.pair(rec, httptest.NewRequest(http.MethodPost, "/api/pair", strings.NewReader(big)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("oversized pair body: %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	s.pair(rec, httptest.NewRequest(http.MethodPost, "/api/pair", strings.NewReader(`{"code":"AAAA-AAAA"}`)))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("well-sized pair body rejected early: %d", rec.Code)
	}
}

// holdPorts binds every port in the range on loopback and returns the blocked
// set, which also records ports the host already holds.
func holdPorts(t *testing.T, from, to int) map[int]bool {
	t.Helper()
	busy := map[int]bool{}
	for p := from; p <= to; p++ {
		l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p))
		if err != nil {
			busy[p] = true // already taken by the host
			continue
		}
		busy[p] = true
		t.Cleanup(func() { l.Close() })
	}
	return busy
}

// nextFreePort returns the first usable app port above the first block.
func nextFreePort(busy map[int]bool) int {
	for p := appPortFirst; p <= 65535; p++ {
		if p >= proxyPortMin && p <= proxyPortMax {
			continue
		}
		if !busy[p] {
			return p
		}
	}
	return 0
}

func TestAllocPortSkipsBusyPorts(t *testing.T) {
	cases := []struct {
		name      string
		from, to  int
		preferred int
	}{
		{"preferred port held", 9100, 9100, 9100},
		{"preferred block held", 9100, 9150, 9100},
		{"first block held", 9100, 9200, 0},
		{"proxy range skipped", 9100, 9450, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := testServer(t)
			s.portBase = appPortFirst
			busy := holdPorts(t, tc.from, tc.to)
			want := nextFreePort(busy)
			if want == 0 {
				t.Fatal("no free port in range")
			}
			got, err := s.allocPort(tc.preferred)
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Fatalf("allocPort(%d) = %d, want %d", tc.preferred, got, want)
			}
			if got >= proxyPortMin && got <= proxyPortMax {
				t.Fatalf("allocPort returned proxy port %d", got)
			}
		})
	}
}

func TestAllocPortSkipsDBUsedPort(t *testing.T) {
	s := testServer(t)
	s.portBase = appPortFirst
	if err := s.st.SaveApp(&store.App{ID: "taken", Name: "Taken", Port: 9300, Status: "running"}); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:9300")
	if err != nil {
		t.Skipf("9300 already busy: %v", err)
	}
	l.Close()
	got, err := s.allocPort(9300)
	if err != nil {
		t.Fatal(err)
	}
	if got == 9300 {
		t.Fatal("allocPort returned the DB-claimed port 9300")
	}
	l, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", got))
	if err != nil {
		t.Fatalf("allocPort returned unbindable %d: %v", got, err)
	}
	l.Close()
}

// freeProxyBase returns a base port whose whole slot range lies below 65535.
func freeProxyBase(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	base := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	if base+proxy.SlotCount > 65535 {
		t.Skip("ephemeral base too high for the proxy slot range")
	}
	return base
}

// A hub restart drops every listener. A ticket for a row that outlived the
// restart must rebuild the listener on the app's established port.
func TestTicketRestartsDeadListener(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "alive")
	}))
	t.Cleanup(upstream.Close)
	u, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	up, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}

	s := testServer(t)
	s.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	base := freeProxyBase(t)
	before := proxy.NewManager(s.st, base, 8096, "", nil)
	port, err := before.Ensure("demo", up)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.st.SaveApp(&store.App{ID: "demo", Name: "Demo", Port: up, ProxyPort: port}); err != nil {
		t.Fatal(err)
	}
	// The restart: a fresh manager knows nothing about the saved listener.
	before.Close()
	s.pm = proxy.NewManager(s.st, base, 8096, "", nil)
	t.Cleanup(s.pm.Close)

	req := httptest.NewRequest(http.MethodPost, "/api/apps/demo/ticket", nil)
	req.Host = "127.0.0.1"
	req.SetPathValue("id", "demo")
	rec := httptest.NewRecorder()
	s.appTicket(rec, req, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("ticket = %d: %s", rec.Code, rec.Body)
	}
	var body struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	target, err := url.Parse(body.URL)
	if err != nil {
		t.Fatal(err)
	}
	if target.Port() != strconv.Itoa(port) {
		t.Fatalf("ticket points at port %s, want restored %d", target.Port(), port)
	}
	if got, err := s.st.GetApp("demo"); err != nil || got.ProxyPort != port {
		t.Fatalf("proxy port not persisted: %+v, %v", got, err)
	}

	// The rebuilt listener must answer: burning the ticket redirects.
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Get(body.URL)
	if err != nil {
		t.Fatalf("ticket url refused: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("burned ticket = %d, want 302", resp.StatusCode)
	}
}

type fakeExecutor struct {
	mu        sync.Mutex
	installed []string
	removed   []bool
	status    string
}

func (f *fakeExecutor) Name() string { return "fake" }

func (f *fakeExecutor) Install(_ context.Context, id, compose string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.installed = append(f.installed, compose)
	return nil
}

func (f *fakeExecutor) Remove(_ context.Context, id string, purge bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = append(f.removed, purge)
	return nil
}

func (f *fakeExecutor) Status(context.Context, string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status, nil
}

const testManifest = `id: demo
name: Demo
description: Demo app.
category: dev
web: {service: web, port: 8000, path: /}
health: {service: web, path: /health}
compose:
  services:
    web: {image: example/demo:1, networks: [app]}
  networks: {app: {}}
`

func TestInstallDeleteUseExecutor(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "catalog", "apps", "demo"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "catalog", "apps", "demo", "app.yaml"), []byte(testManifest), 0o640); err != nil {
		t.Fatal(err)
	}
	s := testServer(t)
	s.cfg.CatalogDir = filepath.Join(dir, "catalog", "apps")
	s.cfg.AppsDir = filepath.Join(dir, "apps")
	s.cfg.DataDir = filepath.Join(dir, "data")
	fake := &fakeExecutor{status: "running"}
	s.exec = fake
	s.pm = proxy.NewManager(s.st, freeProxyBase(t), 8096, "", nil)
	t.Cleanup(s.pm.Close)

	req := httptest.NewRequest(http.MethodPost, "/api/apps/demo/install", strings.NewReader(`{}`))
	req.SetPathValue("id", "demo")
	rec := httptest.NewRecorder()
	s.installApp(rec, req, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("install = %d: %s", rec.Code, rec.Body)
	}
	fake.mu.Lock()
	if len(fake.installed) != 1 || !strings.Contains(fake.installed[0], "name: yuntun-demo") {
		t.Fatalf("installed = %q", fake.installed)
	}
	fake.mu.Unlock()
	app, err := s.st.GetApp("demo")
	if err != nil || app.Status != "running" {
		t.Fatalf("app = %+v, %v", app, err)
	}

	// Reads take the executor's status and persist a change.
	fake.mu.Lock()
	fake.status = "error"
	fake.mu.Unlock()
	req = httptest.NewRequest(http.MethodGet, "/api/apps/demo", nil)
	req.SetPathValue("id", "demo")
	rec = httptest.NewRecorder()
	s.getApp(rec, req, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"error"`) {
		t.Fatalf("get = %d: %s", rec.Code, rec.Body)
	}
	if app, _ = s.st.GetApp("demo"); app.Status != "error" {
		t.Fatalf("stored status = %q", app.Status)
	}
	fake.mu.Lock()
	fake.status = "running"
	fake.mu.Unlock()
	s.listApps(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/apps", nil), "")
	if app, _ = s.st.GetApp("demo"); app.Status != "running" {
		t.Fatalf("status did not recover: %q", app.Status)
	}

	req = httptest.NewRequest(http.MethodDelete, "/api/apps/demo?purge=1", nil)
	req.SetPathValue("id", "demo")
	rec = httptest.NewRecorder()
	s.deleteApp(rec, req, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete = %d: %s", rec.Code, rec.Body)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.removed) != 1 || !fake.removed[0] {
		t.Fatalf("removed = %v", fake.removed)
	}
	if _, err := s.st.GetApp("demo"); err == nil {
		t.Fatal("row survived delete")
	}
}

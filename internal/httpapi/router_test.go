package httpapi

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geraldpeng6/yuntun-lite/internal/config"
	"github.com/geraldpeng6/yuntun-lite/internal/store"
)

func testServer(t *testing.T) *Server {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "router.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return &Server{cfg: &config.Config{}, st: st}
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

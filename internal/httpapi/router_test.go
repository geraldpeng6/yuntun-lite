package httpapi

import (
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
	s.cfg.PublicBase = "https://box.example.ts.net:9443"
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

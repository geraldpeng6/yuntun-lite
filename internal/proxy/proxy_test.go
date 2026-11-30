package proxy

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/geraldpeng6/yuntun-lite/internal/auth"
	"github.com/geraldpeng6/yuntun-lite/internal/store"
)

func freeBase(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	base := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	if base+SlotCount > 65535 {
		t.Skip("ephemeral base too high")
	}
	return base
}

func testStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "proxy.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

type testProxy struct {
	m    *Manager
	port int
	base int
}

func newTestProxy(t *testing.T, upstream int, session func(*http.Request) (string, bool)) *testProxy {
	t.Helper()
	if session == nil {
		session = func(*http.Request) (string, bool) { return "", false }
	}
	base := freeBase(t)
	m := NewManager(testStore(t), base, 8096, "", session)
	m.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	t.Cleanup(m.Close)
	port, err := m.Ensure("demo", upstream)
	if err != nil {
		t.Fatal(err)
	}
	return &testProxy{m: m, port: port, base: base}
}

func upstreamPort(t *testing.T, h http.Handler) int {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	return port
}

func client() *http.Client {
	return &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       5 * time.Second,
	}
}

func get(t *testing.T, raw string, mutate func(*http.Request)) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	if mutate != nil {
		mutate(req)
	}
	resp, err := client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func body(t *testing.T, resp *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSessionPass(t *testing.T) {
	up := upstreamPort(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Upstream-Path", r.URL.Path)
		io.WriteString(w, "hello")
	}))
	p := newTestProxy(t, up, func(*http.Request) (string, bool) { return "sid", true })

	resp := get(t, "http://127.0.0.1:"+strconv.Itoa(p.port)+"/some/path", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if got := body(t, resp); got != "hello" {
		t.Fatalf("body %q", got)
	}
	if got := resp.Header.Get("X-Upstream-Path"); got != "/some/path" {
		t.Fatalf("path %q", got)
	}
}

func TestNoCredentialRedirectsToHub(t *testing.T) {
	up := upstreamPort(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	p := newTestProxy(t, up, nil)

	resp := get(t, "http://127.0.0.1:"+strconv.Itoa(p.port)+"/", nil)
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "http://127.0.0.1:8096/?app=demo" {
		t.Fatalf("location %q", loc)
	}
}

func TestTicketBurnsIntoRedirectCookie(t *testing.T) {
	st := testStore(t)
	up := upstreamPort(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "ok")
	}))
	p := newTestProxy(t, up, nil)
	p.m.Store = st
	tok, err := auth.IssueTicket(st, "demo")
	if err != nil {
		t.Fatal(err)
	}
	origin := "http://127.0.0.1:" + strconv.Itoa(p.port)
	raw := origin + "/?ticket=" + tok

	first := get(t, raw, nil)
	if first.StatusCode != http.StatusFound {
		t.Fatalf("ticket hit not redirected: %d", first.StatusCode)
	}
	// A relative Location keeps the redirect on the app's own origin.
	if loc := first.Header.Get("Location"); loc != "/" {
		t.Fatalf("redirect keeps the ticket or is wrong: %q", loc)
	}
	rawCookie := first.Header.Get("Set-Cookie")
	if !strings.HasPrefix(rawCookie, TicketCookie+"demo=") || !strings.Contains(rawCookie, "HttpOnly") ||
		!strings.Contains(rawCookie, "Path=/") || !strings.Contains(rawCookie, "SameSite=Lax") {
		t.Fatalf("cookie %q", rawCookie)
	}
	var cookie *http.Cookie
	for _, c := range first.Cookies() {
		if c.Name == TicketCookie+"demo" {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("no ticket cookie set")
	}
	if cookie.Value == tok || len(cookie.Value) != 64 {
		t.Fatalf("cookie holds the ticket, not its signature: %q", cookie.Value)
	}

	// The signature alone passes, even while the URL still carries the burnt
	// ticket (a stale bookmark).
	for _, target := range []string{origin + "/", raw} {
		resp := get(t, target, func(r *http.Request) { r.AddCookie(cookie) })
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s with cookie: %d", target, resp.StatusCode)
		}
	}

	// Without the cookie the burnt ticket is refused and bounced to the hub.
	replay := get(t, raw, nil)
	if replay.StatusCode != http.StatusFound {
		t.Fatalf("burnt ticket accepted: %d", replay.StatusCode)
	}
	if loc := replay.Header.Get("Location"); loc != "http://127.0.0.1:8096/?app=demo" {
		t.Fatalf("burnt ticket bounced to %q", loc)
	}
}

func TestForgedTicketCookieRejected(t *testing.T) {
	up := upstreamPort(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	p := newTestProxy(t, up, nil)
	resp := get(t, "http://127.0.0.1:"+strconv.Itoa(p.port)+"/", func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: TicketCookie + "demo", Value: strings.Repeat("0", 64)})
	})
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("forged cookie accepted: %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Set-Cookie"); got != "" {
		t.Fatalf("forged cookie refreshed: %q", got)
	}
}

func TestBounceUsesPublicBase(t *testing.T) {
	up := upstreamPort(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	base := freeBase(t)
	m := NewManager(testStore(t), base, 8096, "https://box.example.ts.net:9443/", nil)
	m.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	t.Cleanup(m.Close)
	port, err := m.Ensure("demo", up)
	if err != nil {
		t.Fatal(err)
	}
	resp := get(t, "http://127.0.0.1:"+strconv.Itoa(port)+"/", nil)
	if loc := resp.Header.Get("Location"); loc != "https://box.example.ts.net:9443/?app=demo" {
		t.Fatalf("location %q", loc)
	}
}

func TestTicketForOtherAppRejected(t *testing.T) {
	st := testStore(t)
	up := upstreamPort(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	p := newTestProxy(t, up, nil)
	p.m.Store = st
	tok, err := auth.IssueTicket(st, "other")
	if err != nil {
		t.Fatal(err)
	}
	resp := get(t, "http://127.0.0.1:"+strconv.Itoa(p.port)+"/?ticket="+tok, nil)
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("foreign ticket accepted: %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Set-Cookie"); got != "" {
		t.Fatalf("foreign ticket left a cookie: %q", got)
	}
}

func TestResponseFraming(t *testing.T) {
	up := upstreamPort(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
		w.Header().Set("Location", "http://127.0.0.1:1/next")
		w.WriteHeader(http.StatusFound)
	}))
	p := newTestProxy(t, up, func(*http.Request) (string, bool) { return "sid", true })

	resp := get(t, "http://127.0.0.1:"+strconv.Itoa(p.port)+"/", func(r *http.Request) {
		r.Header.Set("Referer", "http://hub.test:8096/index.html")
		r.Host = "127.0.0.1:" + strconv.Itoa(p.port)
	})
	if got := resp.Header.Get("X-Frame-Options"); got != "" {
		t.Fatalf("X-Frame-Options %q", got)
	}
	csp := resp.Header.Get("Content-Security-Policy")
	if strings.Count(csp, "frame-ancestors") != 1 {
		t.Fatalf("frame-ancestors not replaced: %q", csp)
	}
	if !strings.Contains(csp, "frame-ancestors http://127.0.0.1:8096") {
		t.Fatalf("csp %q", csp)
	}
	if strings.Contains(csp, "'none'") {
		t.Fatalf("upstream frame-ancestors kept: %q", csp)
	}
	if !strings.Contains(csp, "default-src 'self'") {
		t.Fatalf("upstream policy dropped: %q", csp)
	}
	if loc := resp.Header.Get("Location"); loc != "http://127.0.0.1:"+strconv.Itoa(p.port)+"/next" {
		t.Fatalf("location %q", loc)
	}
}

func TestBadGateway(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	p := newTestProxy(t, dead, func(*http.Request) (string, bool) { return "sid", true })

	resp := get(t, "http://127.0.0.1:"+strconv.Itoa(p.port)+"/", nil)
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func newPublicProxy(t *testing.T, upstream int, publicOrigin string) *testProxy {
	t.Helper()
	base := freeBase(t)
	m := NewManager(testStore(t), base, 8096, publicOrigin, func(*http.Request) (string, bool) { return "sid", true })
	m.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	t.Cleanup(m.Close)
	port, err := m.Ensure("demo", upstream)
	if err != nil {
		t.Fatal(err)
	}
	return &testProxy{m: m, port: port, base: base}
}

func TestFrameAncestorsUsesPublicOrigin(t *testing.T) {
	up := upstreamPort(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	p := newPublicProxy(t, up, "https://box.example.ts.net:9443")

	resp := get(t, "http://127.0.0.1:"+strconv.Itoa(p.port)+"/", func(r *http.Request) {
		r.Host = "127.0.0.1:8096"
	})
	if got := resp.Header.Get("Content-Security-Policy"); got != "frame-ancestors https://box.example.ts.net:9443" {
		t.Fatalf("csp %q", got)
	}
}

func TestCORSAcceptsPublicOrigin(t *testing.T) {
	up := upstreamPort(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	p := newPublicProxy(t, up, "https://box.example.ts.net:9443")
	origin := "https://box.example.ts.net:9443"

	resp := get(t, "http://127.0.0.1:"+strconv.Itoa(p.port)+"/", func(r *http.Request) {
		r.Header.Set("Origin", origin)
	})
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != origin {
		t.Fatalf("allow-origin %q", got)
	}
	if got := resp.Header.Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Fatalf("allow-credentials %q", got)
	}
}

func TestEnsureIsStableAndPortReused(t *testing.T) {
	up := upstreamPort(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	m := NewManager(testStore(t), freeBase(t), 8096, "", nil)
	m.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	t.Cleanup(m.Close)
	first, err := m.Ensure("demo", up)
	if err != nil {
		t.Fatal(err)
	}
	again, err := m.Ensure("demo", up)
	if err != nil || again != first {
		t.Fatalf("ensure moved the port: %d %v", again, err)
	}
	m.Remove("demo")
	reused, err := m.Ensure("demo", up)
	if err != nil {
		t.Fatal(err)
	}
	if reused != first {
		t.Fatalf("port not reused: want %d got %d", first, reused)
	}
}

// A listener rebuilt after a hub restart must come back on the app's saved
// port, not on the first free slot.
func TestEnsureOnRestoresPreferredPort(t *testing.T) {
	up := upstreamPort(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	base := freeBase(t)
	m := NewManager(testStore(t), base, 8096, "", nil)
	m.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	t.Cleanup(m.Close)
	want := base + 5
	port, err := m.EnsureOn("demo", up, want)
	if err != nil {
		t.Fatal(err)
	}
	if port != want {
		t.Fatalf("EnsureOn(%d) = %d", want, port)
	}
	// A busy preferred port falls back into the scan instead of failing.
	if _, err := m.EnsureOn("other", up, want); err != nil {
		t.Fatal(err)
	}
	if again, err := m.EnsureOn("other", up, base+1); err != nil || again != base+1 {
		t.Fatalf("busy preferred port = %d %v", again, err)
	}
}

func TestWebSocketUpgrade(t *testing.T) {
	up := upstreamPort(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		_, data, err := c.Read(r.Context())
		if err != nil {
			return
		}
		_ = c.Write(r.Context(), websocket.MessageText, data)
	}))
	p := newTestProxy(t, up, func(*http.Request) (string, bool) { return "sid", true })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws://127.0.0.1:"+strconv.Itoa(p.port)+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if err := c.Write(ctx, websocket.MessageText, []byte("ping")); err != nil {
		t.Fatal(err)
	}
	_, data, err := c.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "ping" {
		t.Fatalf("echo %q", data)
	}
}

func TestCORS(t *testing.T) {
	up := upstreamPort(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// An upstream wildcard must not replace the credentials-safe origin.
		w.Header().Set("Access-Control-Allow-Origin", "*")
		io.WriteString(w, "ok")
	}))
	p := newTestProxy(t, up, func(*http.Request) (string, bool) { return "sid", true })
	raw := "http://127.0.0.1:" + strconv.Itoa(p.port) + "/"
	hub := "http://127.0.0.1:8096"

	allowed := get(t, raw, func(r *http.Request) { r.Header.Set("Origin", hub) })
	if got := allowed.Header.Get("Access-Control-Allow-Origin"); got != hub {
		t.Fatalf("allow-origin %q", got)
	}
	if got := allowed.Header.Values("Access-Control-Allow-Origin"); len(got) != 1 {
		t.Fatalf("allow-origin repeated: %q", got)
	}
	if got := allowed.Header.Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Fatalf("allow-credentials %q", got)
	}
	if got := allowed.Header.Values("Vary"); !strings.Contains(strings.Join(got, ","), "Origin") {
		t.Fatalf("vary %q", got)
	}

	denied := get(t, raw, func(r *http.Request) { r.Header.Set("Origin", "http://evil.test:8096") })
	if got := denied.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("foreign origin allowed: %q", got)
	}
}

func TestCORSPreflightSkipsAuth(t *testing.T) {
	up := upstreamPort(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	p := newTestProxy(t, up, nil) // no session: preflight must still pass
	raw := "http://127.0.0.1:" + strconv.Itoa(p.port) + "/probe"
	hub := "http://127.0.0.1:8096"

	preflight := func(origin string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(http.MethodOptions, raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", "GET")
		resp, err := client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}

	resp := preflight(hub)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != hub {
		t.Fatalf("allow-origin %q", got)
	}
	if got := resp.Header.Get("Access-Control-Allow-Methods"); !strings.Contains(got, "GET") {
		t.Fatalf("allow-methods %q", got)
	}
	if got := resp.Header.Get("Access-Control-Allow-Headers"); got != "Content-Type" {
		t.Fatalf("allow-headers %q", got)
	}

	foreign := preflight("http://evil.test:8096")
	if foreign.StatusCode != http.StatusNoContent {
		t.Fatalf("foreign preflight status %d", foreign.StatusCode)
	}
	if got := foreign.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("foreign preflight allowed: %q", got)
	}
}

// Package proxy gives every installed app its own loopback listener so the app
// is reachable at the hub's host but on its own port. Each listener stays behind
// the hub session (or a one-time ticket), passes WebSockets through and lets the
// launcher frame the app.
package proxy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/geraldpeng6/yuntun-lite/internal/auth"
	"github.com/geraldpeng6/yuntun-lite/internal/store"
)

// TicketCookie prefixes the per-app ticket cookie.
const TicketCookie = "tk_"

// SlotCount is how many listeners fit above Base.
const SlotCount = 49

// Manager owns the per-app listeners. Base is the first port below the slots
// (9450 -> 9451..9499); HubPort is the hub's own port, used to tell the launcher
// origin apart from the app origin. LauncherOrigin is the browser-visible hub
// origin, used for framing, CORS and unauthorized bounces; empty means derive
// it from the request.
type Manager struct {
	Base           int
	HubPort        int
	LauncherOrigin string
	// Session resolves a validated hub session id, if the request carries one.
	Session   func(*http.Request) (string, bool)
	Store     *store.Store
	Log       *slog.Logger
	transport *http.Transport
	mu        sync.Mutex
	apps      map[string]*appProxy
}

type appProxy struct {
	m        *Manager
	id       string
	port     int
	ln       net.Listener
	upstream atomic.Int64
	server   *http.Server
	rp       *httputil.ReverseProxy
}

// NewManager builds a manager and returns it.
func NewManager(st *store.Store, base, hubPort int, launcherOrigin string, session func(*http.Request) (string, bool)) *Manager {
	if session == nil {
		session = func(*http.Request) (string, bool) { return "", false }
	}
	m := &Manager{
		Base:           base,
		HubPort:        hubPort,
		LauncherOrigin: strings.TrimRight(launcherOrigin, "/"),
		Session:        session,
		Store:          st,
		Log:            slog.Default(),
		apps:           map[string]*appProxy{},
		transport: &http.Transport{
			DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			MaxIdleConnsPerHost:   16,
			IdleConnTimeout:       90 * time.Second,
			ResponseHeaderTimeout: 120 * time.Second,
		},
	}
	return m
}

// Ensure starts the listener of an app once and points it at upstream. The
// returned port is stable while the listener lives.
func (m *Manager) Ensure(id string, upstream int) (int, error) {
	return m.EnsureOn(id, upstream, 0)
}

// EnsureOn is Ensure with a preferred port, so a listener rebuilt after a hub
// restart keeps the app's established URL. A busy preferred port is skipped.
func (m *Manager) EnsureOn(id string, upstream, preferred int) (int, error) {
	if id == "" {
		return 0, errors.New("empty app id")
	}
	if upstream <= 0 || upstream > 65535 {
		return 0, fmt.Errorf("bad upstream port %d", upstream)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.apps[id]; p != nil {
		p.upstream.Store(int64(upstream))
		return p.port, nil
	}
	if preferred > 0 {
		if port, err := m.start(id, preferred, upstream); err == nil {
			return port, nil
		}
	}
	for port := m.Base + 1; port <= m.Base+SlotCount; port++ {
		if port == preferred {
			continue
		}
		if port, err := m.start(id, port, upstream); err == nil {
			return port, nil
		}
	}
	return 0, fmt.Errorf("no free proxy port in %d-%d", m.Base+1, m.Base+SlotCount)
}

// start binds port, registers the proxy and serves it. The caller holds m.mu.
func (m *Manager) start(id string, port, upstream int) (int, error) {
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return 0, err
	}
	p := m.appProxy(id, port, upstream)
	p.ln = ln
	m.apps[id] = p
	go func() {
		if err := p.server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			m.Log.Error("proxy listener", "app", id, "port", port, "err", err)
		}
	}()
	return port, nil
}

func (m *Manager) appProxy(id string, port, upstream int) *appProxy {
	p := &appProxy{m: m, id: id, port: port}
	p.upstream.Store(int64(upstream))
	p.rp = &httputil.ReverseProxy{
		Transport: m.transport,
		Rewrite: func(pr *httputil.ProxyRequest) {
			host := net.JoinHostPort("127.0.0.1", strconv.FormatInt(p.upstream.Load(), 10))
			pr.Out.URL.Scheme = "http"
			pr.Out.URL.Host = host
			pr.SetXForwarded()
			pr.Out.Host = host
		},
		ModifyResponse: p.modifyResponse,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return
			}
			http.Error(w, "app unreachable", http.StatusBadGateway)
		},
		FlushInterval: 100 * time.Millisecond,
	}
	p.server = &http.Server{
		Handler:           p.handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		// WebSockets and streaming bodies outlive any fixed write deadline.
		WriteTimeout: 0,
		IdleTimeout:  120 * time.Second,
	}
	return p
}

// Remove stops an app's listener and frees its slot.
func (m *Manager) Remove(id string) {
	m.mu.Lock()
	p := m.apps[id]
	delete(m.apps, id)
	m.mu.Unlock()
	if p == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := p.server.Shutdown(ctx); err != nil {
		_ = p.server.Close()
	}
	_ = p.ln.Close()
}

// Close stops every listener.
func (m *Manager) Close() {
	m.mu.Lock()
	all := make([]*appProxy, 0, len(m.apps))
	for _, p := range m.apps {
		all = append(all, p)
	}
	m.apps = map[string]*appProxy{}
	m.mu.Unlock()
	for _, p := range all {
		_ = p.server.Close()
		_ = p.ln.Close()
	}
	m.transport.CloseIdleConnections()
}

func (p *appProxy) handler() http.Handler {
	return p.m.accessLog(p.id, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setCORS(w.Header(), r, p.m)
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "GET,HEAD,OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		switch p.authorize(w, r) {
		case authDenied:
			p.unauthorized(w, r)
			return
		case authDone:
			return
		}
		p.rp.ServeHTTP(w, r)
	}))
}

type authResult int

const (
	authPass authResult = iota
	authDenied
	// authDone means authorize already wrote the response.
	authDone
)

// authorize passes a request that carries a valid ticket cookie or hub
// session. A fresh ticket is burned into a cookie and answered with a redirect
// to the same URL without it, so the ticket never stays in the address bar and
// a reload still works. The cookie is checked before the ticket, so a URL whose
// ticket was already used does not fail once the cookie exists.
func (p *appProxy) authorize(w http.ResponseWriter, r *http.Request) authResult {
	if c, err := r.Cookie(TicketCookie + p.id); err == nil && auth.CheckTicketCookie(p.m.Store, p.id, c.Value) {
		return authPass
	}
	if tok := r.URL.Query().Get("ticket"); tok != "" {
		appID, err := auth.ConsumeTicket(p.m.Store, tok)
		if err == nil && appID == p.id {
			value, err := auth.TicketCookieValue(p.m.Store, p.id)
			if err != nil {
				return authDenied
			}
			http.SetCookie(w, &http.Cookie{
				Name:     TicketCookie + p.id,
				Value:    value,
				Path:     "/",
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
				Secure:   scheme(r) == "https",
				MaxAge:   3600,
			})
			http.Redirect(w, r, withoutTicket(r.URL), http.StatusFound)
			return authDone
		}
	}
	if _, ok := p.m.Session(r); ok {
		return authPass
	}
	return authDenied
}

// withoutTicket drops the ticket parameter and keeps the rest of the URL.
func withoutTicket(u *url.URL) string {
	c := *u
	q := c.Query()
	q.Del("ticket")
	c.RawQuery = q.Encode()
	return c.RequestURI()
}

// unauthorized bounces a browser back to the launcher; a bare client gets 401.
func (p *appProxy) unauthorized(w http.ResponseWriter, r *http.Request) {
	origin := p.m.launcherOrigin(r)
	if origin == "" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	http.Redirect(w, r, origin+"/?app="+url.QueryEscape(p.id), http.StatusFound)
}

// modifyResponse keeps cookies, redirects and framing usable behind the proxy.
func (p *appProxy) modifyResponse(resp *http.Response) error {
	resp.Header.Del("X-Frame-Options")
	// The handler already set these on the response writer; copying the
	// upstream's values would append a second, identical header.
	resp.Header.Del("Access-Control-Allow-Origin")
	resp.Header.Del("Access-Control-Allow-Credentials")
	ancestor := "frame-ancestors *"
	if origin := p.m.launcherOrigin(resp.Request); origin != "" {
		ancestor = "frame-ancestors " + origin
	}
	if existing := resp.Header.Get("Content-Security-Policy"); existing != "" {
		policies := strings.Split(existing, ",")
		for i := range policies {
			policies[i] = replaceFrameAncestors(policies[i], ancestor)
		}
		resp.Header.Set("Content-Security-Policy", strings.Join(policies, ", "))
	} else {
		resp.Header.Set("Content-Security-Policy", ancestor)
	}

	if loc := resp.Header.Get("Location"); loc != "" {
		if u, err := url.Parse(loc); err == nil && u.Host != "" && stripPort(u.Host) == "127.0.0.1" {
			u.Scheme = scheme(resp.Request)
			u.Host = forwardedHost(resp.Request)
			resp.Header.Set("Location", u.String())
		}
	}

	// Upstream cookies are scoped to the loopback host; retarget them at the
	// browser-visible origin and drop flags a plain-HTTP hop cannot honour.
	secure := scheme(resp.Request) == "https"
	for i, raw := range resp.Header["Set-Cookie"] {
		c, err := http.ParseSetCookie(raw)
		if err != nil {
			continue
		}
		c.Domain = ""
		if !secure {
			c.Secure = false
		}
		if c.SameSite == http.SameSiteDefaultMode {
			c.SameSite = http.SameSiteLaxMode
		}
		if s := c.String(); s != "" {
			resp.Header["Set-Cookie"][i] = s
		}
	}
	return nil
}

// replaceFrameAncestors swaps a policy's frame-ancestors directive for ours and
// appends ours when the policy has none.
func replaceFrameAncestors(policy, ancestor string) string {
	parts := strings.Split(policy, ";")
	out := parts[:0]
	replaced := false
	for _, part := range parts {
		if f := strings.Fields(part); len(f) > 0 && strings.EqualFold(f[0], "frame-ancestors") {
			if !replaced {
				out = append(out, " "+ancestor)
				replaced = true
			}
			continue
		}
		out = append(out, part)
	}
	if !replaced {
		out = append(out, " "+ancestor)
	}
	return strings.Join(out, ";")
}

// setCORS makes a response readable by the launcher when the request comes
// from the hub origin (another port is another origin).
func setCORS(h http.Header, r *http.Request, m *Manager) {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return
	}
	h.Add("Vary", "Origin")
	if !sameOrigin(origin, m.launcherOrigin(r)) && !sameOrigin(origin, m.hubOrigin(r)) {
		h.Del("Access-Control-Allow-Origin")
		h.Del("Access-Control-Allow-Credentials")
		return
	}
	h.Set("Access-Control-Allow-Origin", origin)
	h.Set("Access-Control-Allow-Credentials", "true")
}

func sameOrigin(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ua, err := url.Parse(a)
	if err != nil {
		return false
	}
	ub, err := url.Parse(b)
	if err != nil {
		return false
	}
	return strings.EqualFold(ua.Scheme, ub.Scheme) && strings.EqualFold(ua.Host, ub.Host)
}

// launcherOrigin is the configured public origin, else the one derived from
// the request.
func (m *Manager) launcherOrigin(r *http.Request) string {
	if m.LauncherOrigin != "" {
		return m.LauncherOrigin
	}
	return m.hubOrigin(r)
}

// hubOrigin is the launcher origin: the referer when it shares the app's host,
// else the request host with the hub port.
func (m *Manager) hubOrigin(r *http.Request) string {
	visible := forwardedHost(r)
	if ref := r.Referer(); ref != "" {
		if u, err := url.Parse(ref); err == nil && u.Host != "" &&
			(u.Scheme == "http" || u.Scheme == "https") &&
			stripPort(u.Host) == stripPort(visible) {
			return u.Scheme + "://" + u.Host
		}
	}
	host := stripPort(visible)
	if host == "" {
		return ""
	}
	if m.HubPort <= 0 {
		return scheme(r) + "://" + visible
	}
	return scheme(r) + "://" + net.JoinHostPort(host, strconv.Itoa(m.HubPort))
}

func scheme(r *http.Request) string {
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		return "https"
	}
	return "http"
}

// forwardedHost is the host the browser used.
func forwardedHost(r *http.Request) string {
	if h := r.Header.Get("X-Forwarded-Host"); h != "" {
		return h
	}
	return r.Host
}

func stripPort(hostport string) string {
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		return host
	}
	return strings.Trim(strings.TrimPrefix(hostport, "["), "]")
}

func (m *Manager) accessLog(id string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		m.Log.Info("proxy", "app", id, "method", r.Method, "path", r.URL.RequestURI(),
			"status", sw.status, "dur", time.Since(start).Round(time.Millisecond))
	})
}

// statusWriter records the status for the access log and lets the reverse proxy
// reach Hijack/Flush through Unwrap.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

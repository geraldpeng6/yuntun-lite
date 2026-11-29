// Package proxy exposes installed apps under /app/<id>/ behind the hub session
// (or a one-time ticket) and confines them to a frame of the launcher.
package proxy

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"

	"github.com/geraldpeng6/yuntun-lite/internal/auth"
	"github.com/geraldpeng6/yuntun-lite/internal/store"
)

// TicketCookie prefixes the per-app ticket cookie.
const TicketCookie = "tk_"

// Handler proxies /app/<id>/... to the app's loopback port.
type Handler struct {
	store *store.Store
	// Ports resolves an app id to its loopback port.
	Ports func(id string) (int, bool)
}

// New builds a handler.
func New(st *store.Store, ports func(string) (int, bool)) *Handler {
	return &Handler{store: st, Ports: ports}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/app/")
	id, tail, _ := strings.Cut(rest, "/")
	if id == "" {
		http.NotFound(w, r)
		return
	}
	if !h.authorized(w, r, id) {
		// Bounce to the launcher with a return hint instead of a bare 401.
		http.Redirect(w, r, "/?app="+url.QueryEscape(id), http.StatusFound)
		return
	}
	port, ok := h.Ports(id)
	if !ok {
		http.Error(w, "app not installed", http.StatusNotFound)
		return
	}

	target := &url.URL{Scheme: "http", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(port))}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.URL.Path = "/" + tail
			if pr.In.URL.RawQuery != "" && pr.Out.URL.RawQuery == "" {
				pr.Out.URL.RawQuery = pr.In.URL.RawQuery
			}
			pr.SetXForwarded()
			pr.Out.Host = target.Host
		},
		ModifyResponse: h.rewriteResponse(id),
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return
			}
			http.Error(w, "app unreachable: "+err.Error(), http.StatusBadGateway)
		},
	}
	rp.ServeHTTP(w, r)
}

func (h *Handler) authorized(w http.ResponseWriter, r *http.Request, id string) bool {
	if tok := r.URL.Query().Get("ticket"); tok != "" {
		appID, err := auth.ConsumeTicket(h.store, tok)
		if err != nil {
			return false
		}
		http.SetCookie(w, &http.Cookie{
			Name:     TicketCookie + id,
			Value:    tok,
			Path:     "/app/" + id + "/",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   3600,
		})
		return appID == id
	}
	if c, err := r.Cookie(TicketCookie + id); err == nil && c.Value != "" {
		return true
	}
	_, err := auth.Authenticate(h.store, r)
	return err == nil
}

// rewriteResponse keeps cookies, redirects and framing sane behind /app/<id>/.
func (h *Handler) rewriteResponse(id string) func(*http.Response) error {
	prefix := "/app/" + id
	return func(resp *http.Response) error {
		resp.Header.Del("X-Frame-Options")
		resp.Header.Set("Content-Security-Policy",
			"frame-ancestors 'self'; base-uri 'self'")

		if loc := resp.Header.Get("Location"); loc != "" &&
			!strings.HasPrefix(loc, "http://") && !strings.HasPrefix(loc, "https://") {
			resp.Header.Set("Location", prefix+"/"+strings.TrimPrefix(loc, "/"))
		}
		for _, c := range resp.Cookies() {
			if c.Path == "" || c.Path == "/" {
				c.Path = prefix + "/"
			}
			if c.SameSite == http.SameSiteDefaultMode {
				c.SameSite = http.SameSiteLaxMode
			}
		}
		return nil
	}
}

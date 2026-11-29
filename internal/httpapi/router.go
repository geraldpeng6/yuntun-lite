// Package httpapi wires the hub HTTP surface.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/geraldpeng6/yuntun-lite/internal/agent"
	"github.com/geraldpeng6/yuntun-lite/internal/auth"
	"github.com/geraldpeng6/yuntun-lite/internal/catalog"
	"github.com/geraldpeng6/yuntun-lite/internal/config"
	"github.com/geraldpeng6/yuntun-lite/internal/proxy"
	"github.com/geraldpeng6/yuntun-lite/internal/store"
)

// Server carries the dependencies of every handler.
type Server struct {
	cfg *config.Config
	st  *store.Store
	hub *agent.Hub
	log *slog.Logger
	// portBase is where dynamically allocated app ports start.
	portBase int
}

// New builds the router.
func New(cfg *config.Config, st *store.Store, hub *agent.Hub, log *slog.Logger) http.Handler {
	s := &Server{cfg: cfg, st: st, hub: hub, log: log, portBase: 9100}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/status", s.status)
	mux.HandleFunc("GET /api/pairing", s.pairing)
	mux.HandleFunc("POST /api/pair", s.pair)

	mux.Handle("GET /api/apps", s.auth(s.listApps))
	mux.Handle("GET /api/apps/{id}", s.auth(s.getApp))
	mux.Handle("POST /api/apps/{id}/install", s.auth(s.installApp))
	mux.Handle("DELETE /api/apps/{id}", s.auth(s.deleteApp))
	mux.Handle("POST /api/apps/{id}/ticket", s.auth(s.appTicket))

	mux.Handle("GET /api/chat/threads", s.auth(s.listThreads))
	mux.Handle("POST /api/chat/threads", s.auth(s.createThread))
	mux.Handle("GET /api/chat/threads/{id}", s.auth(s.getThread))
	mux.Handle("POST /api/chat/threads/{id}/messages", s.auth(s.postMessage))
	mux.Handle("POST /api/chat/threads/{id}/cancel", s.auth(s.cancelThread))
	mux.HandleFunc("GET /api/chat/threads/{id}/events", s.events)

	mux.Handle("/app/", proxy.New(st, func(id string) (int, bool) {
		a, err := st.GetApp(id)
		if err != nil {
			return 0, false
		}
		return a.Port, true
	}))

	mux.Handle("/", s.web())
	return logRequests(log, mux)
}

func logRequests(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		if strings.HasPrefix(r.URL.Path, "/api/") {
			log.Debug("request", "method", r.Method, "path", r.URL.Path, "dur", time.Since(start))
		}
	})
}

type authedFn func(http.ResponseWriter, *http.Request, string)

func (s *Server) auth(fn authedFn) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sid, err := auth.Authenticate(s.st, r)
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "unpaired")
			return
		}
		fn(w, r, sid)
	})
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	paired, err := s.st.Paired()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version":  config.Version,
		"paired":   paired,
		"hostname": s.cfg.Host,
	})
}

func (s *Server) pairing(w http.ResponseWriter, r *http.Request) {
	if paired, err := s.st.Paired(); err == nil && paired {
		writeJSON(w, http.StatusOK, map[string]any{"code": "", "paired": true})
		return
	}
	code, err := auth.Code(s.st)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"code": code})
}

func (s *Server) pair(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code string `json:"code"`
		Name string `json:"name"`
	}
	if err := decode(w, r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ok, err := auth.VerifyCode(s.st, body.Code)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		writeErr(w, http.StatusForbidden, "wrong code")
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = "admin"
	}
	tok, _, err := auth.NewToken()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.st.CreateSession(tok, name); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	auth.SetCookie(w, tok, s.cfg.Secure)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) catalogSpecs() ([]catalog.Spec, error) { return catalog.Load(s.cfg.CatalogDir) }

func (s *Server) listApps(w http.ResponseWriter, r *http.Request, _ string) {
	installed, err := s.st.ListApps()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	byID := map[string]store.App{}
	for _, a := range installed {
		byID[a.ID] = a
	}
	specs, err := s.catalogSpecs()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]map[string]any, 0, len(specs))
	for i := range specs {
		sp := &specs[i]
		item := s.specView(sp)
		if a, ok := byID[sp.ID]; ok {
			item["installed"] = true
			item["status"] = a.Status
			item["port"] = a.Port
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": out})
}

func (s *Server) getApp(w http.ResponseWriter, r *http.Request, _ string) {
	spec, err := catalog.Find(s.cfg.CatalogDir, r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "unknown app")
		return
	}
	resp := s.specView(spec)
	if a, err := s.st.GetApp(spec.ID); err == nil {
		resp["installed"] = true
		resp["status"] = a.Status
		resp["app"] = a
	}
	writeJSON(w, http.StatusOK, resp)
}

// specView is the catalog card the launcher renders.
func (s *Server) specView(spec *catalog.Spec) map[string]any {
	return map[string]any{
		"id": spec.ID, "name": spec.Name, "summary": spec.Description, "description": spec.Description,
		"category": spec.Category, "icon": spec.Icon, "web": spec.Web,
		"version": spec.Version(), "perms": spec.Permissions, "fields": spec.Fields, "installed": false,
	}
}

func (s *Server) installApp(w http.ResponseWriter, r *http.Request, _ string) {
	id := r.PathValue("id")
	spec, err := catalog.Find(s.cfg.CatalogDir, id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "unknown app")
		return
	}
	var body struct {
		Fields      map[string]string `json:"fields"`
		Permissions []string          `json:"permissions"`
		Perms       []string          `json:"perms"` // legacy name
	}
	if err := decode(w, r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	perms := body.Permissions
	if len(perms) == 0 {
		perms = body.Perms
	}
	for _, p := range perms {
		if !spec.HasPerm(p) {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("app does not declare permission %q", p))
			return
		}
	}
	port, err := s.allocPort(spec.Web.Port)
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	dataDir := filepath.Join(s.cfg.DataDir, "appdata")
	appURL := s.cfg.PublicBase + "/app/" + id + spec.Web.Path
	compose, err := spec.RenderCompose(port, body.Fields, dataDir, appURL)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	appDir := filepath.Join(s.cfg.AppsDir, id)
	if err := os.MkdirAll(appDir, 0o750); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := os.MkdirAll(filepath.Join(dataDir, id), 0o750); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := os.WriteFile(filepath.Join(appDir, "compose.yaml"), []byte(compose), 0o640); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	status := "running"
	if out, err := composeUp(r.Context(), appDir); err != nil {
		status = "error"
		s.log.Error("install failed", "app", id, "err", err, "out", out)
	}
	if err := s.st.SaveApp(&store.App{
		ID: id, Name: spec.Name, Summary: spec.Description, Version: spec.Version(),
		Port: port, Status: status, Fields: body.Fields, Perms: perms,
	}); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	code := http.StatusOK
	if status == "error" {
		code = http.StatusBadGateway
	}
	writeJSON(w, code, map[string]any{
		"ok": status == "running", "status": status, "port": port,
		"url": appURL,
	})
}

func (s *Server) deleteApp(w http.ResponseWriter, r *http.Request, _ string) {
	id := r.PathValue("id")
	if _, err := s.st.GetApp(id); err != nil {
		writeErr(w, http.StatusNotFound, "not installed")
		return
	}
	purge := r.URL.Query().Get("purge") == "1"
	appDir := filepath.Join(s.cfg.AppsDir, id)
	composeFile := filepath.Join(appDir, "compose.yaml")
	if _, err := os.Stat(composeFile); err == nil {
		args := []string{"compose", "-f", composeFile, "-p", "yuntun-" + id, "down"}
		if purge {
			args = append(args, "-v")
		}
		if out, err := run(r.Context(), s.cfg.AppsDir, "docker", args...); err != nil {
			s.log.Warn("compose down", "app", id, "err", err, "out", out)
		}
	}
	// Containers are labelled at render time; remove any the compose project no
	// longer tracks.
	out, err := run(r.Context(), s.cfg.AppsDir, "docker", "ps", "-aq", "--filter", "label=yuntun.app="+id)
	if err != nil {
		s.log.Warn("label lookup", "app", id, "err", err, "out", out)
	} else if ids := strings.Fields(out); len(ids) > 0 {
		rm := append([]string{"rm", "-f"}, ids...)
		if purge {
			rm = append(rm, "-v")
		}
		if out, err := run(r.Context(), s.cfg.AppsDir, "docker", rm...); err != nil {
			s.log.Warn("label remove", "app", id, "err", err, "out", out)
		}
	}
	_ = os.Remove(filepath.Join(appDir, "compose.yaml"))
	if purge {
		_ = os.RemoveAll(filepath.Join(s.cfg.DataDir, "appdata", id))
		_ = os.RemoveAll(appDir)
	} else {
		_ = os.Remove(appDir)
	}
	if err := s.st.DeleteApp(id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) appTicket(w http.ResponseWriter, r *http.Request, _ string) {
	id := r.PathValue("id")
	if _, err := s.st.GetApp(id); err != nil {
		writeErr(w, http.StatusNotFound, "not installed")
		return
	}
	tok, err := auth.IssueTicket(s.st, id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"url": "/app/" + id + "/?ticket=" + tok})
}

func (s *Server) listThreads(w http.ResponseWriter, r *http.Request, _ string) {
	threads, err := s.st.ListThreads()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"threads": threads})
}

func (s *Server) createThread(w http.ResponseWriter, r *http.Request, _ string) {
	var body struct {
		Title string `json:"title"`
	}
	_ = decode(w, r, &body)
	title := strings.TrimSpace(body.Title)
	if title == "" {
		title = "New chat"
	}
	id := fmt.Sprintf("t_%d", time.Now().UnixNano())
	t, err := s.st.CreateThread(id, title)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, t)
}

func (s *Server) getThread(w http.ResponseWriter, r *http.Request, _ string) {
	id := r.PathValue("id")
	t, err := s.st.GetThread(id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "no such thread")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	events, err := s.st.EventsSince(id, 0, 1000)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"thread": t, "events": events})
}

func (s *Server) postMessage(w http.ResponseWriter, r *http.Request, _ string) {
	id := r.PathValue("id")
	if _, err := s.st.GetThread(id); err != nil {
		writeErr(w, http.StatusNotFound, "no such thread")
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if err := decode(w, r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(body.Text) == "" {
		writeErr(w, http.StatusBadRequest, "text is required")
		return
	}
	ev, err := s.st.AppendEvent(id, agent.TypeText, map[string]any{"role": "user", "text": body.Text})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.st.SetThreadStatus(id, "running"); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.hub.Publish(id)
	writeJSON(w, http.StatusAccepted, ev)
}

func (s *Server) cancelThread(w http.ResponseWriter, r *http.Request, _ string) {
	id := r.PathValue("id")
	if _, err := s.st.GetThread(id); err != nil {
		writeErr(w, http.StatusNotFound, "no such thread")
		return
	}
	if err := s.st.SetThreadStatus(id, "cancelled"); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// events streams events over WebSocket, resuming after ?since=N.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	if _, err := auth.Authenticate(s.st, r); err != nil {
		writeErr(w, http.StatusUnauthorized, "unpaired")
		return
	}
	id := r.PathValue("id")
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)

	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: []string{"*"}})
	if err != nil {
		return
	}
	defer c.CloseNow()
	ctx := c.CloseRead(r.Context())

	wake, stop := s.hub.Subscribe(id)
	defer stop()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()

	for {
		batch, err := s.st.EventsSince(id, since, 200)
		if err != nil {
			c.Close(websocket.StatusInternalError, err.Error())
			return
		}
		for _, e := range batch {
			raw, err := json.Marshal(map[string]any{"seq": e.Seq, "type": e.Type, "at": e.At, "data": e.Data})
			if err != nil {
				continue
			}
			if err := c.Write(ctx, websocket.MessageText, raw); err != nil {
				return
			}
			since = e.Seq
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-tick.C:
		}
	}
}

func (s *Server) web() http.Handler {
	dir := s.cfg.WebDir
	fs := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(w, r)
			return
		}
		p := filepath.Join(dir, filepath.Clean(r.URL.Path))
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			fs.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			fs.ServeHTTP(w, r)
			return
		}
		// SPA fallback
		index := filepath.Join(dir, "index.html")
		if _, err := os.Stat(index); err != nil {
			http.Error(w, "web assets missing: run `make web`", http.StatusServiceUnavailable)
			return
		}
		http.ServeFile(w, r, index)
	})
}

// allocPort picks the preferred port or the next free one above portBase.
func (s *Server) allocPort(preferred int) (int, error) {
	used, err := s.st.UsedPorts()
	if err != nil {
		return 0, err
	}
	if !used[preferred] {
		return preferred, nil
	}
	for p := s.portBase; p < s.portBase+400; p++ {
		if !used[p] {
			return p, nil
		}
	}
	return 0, errors.New("no free app port")
}

func composeUp(ctx context.Context, dir string) (string, error) {
	return run(ctx, dir, "docker", "compose", "up", "-d", "--build")
}

func run(ctx context.Context, dir, bin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func decode(w http.ResponseWriter, r *http.Request, v any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": msg})
}

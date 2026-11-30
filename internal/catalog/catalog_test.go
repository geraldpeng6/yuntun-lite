package catalog

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite golden files")

func valid() Spec {
	return Spec{
		ID: "demo", Name: "Demo", Description: "Demo app.", Category: "dev",
		Web:         Web{Service: "web", Port: 8000, Path: "/"},
		Permissions: []Perm{{Name: "net.egress"}},
		Fields:      []Field{{Key: "api_key", Label: "Key", Secret: true}},
		Health:      Health{Service: "web", Path: "/health"},
		Compose: Compose{
			Services: map[string]Service{
				"web": {
					Image:    "example/demo:1.2.3",
					Networks: []string{"app"},
					Extra: map[string]any{
						"environment": map[string]any{"API_KEY": "{{field.api_key}}"},
					},
				},
			},
			Networks: map[string]any{"app": map[string]any{}},
		},
	}
}

func allPerms() []string {
	return []string{"net.egress", "storage.share", "docker.socket", "devices.gpu"}
}

func TestLoadSeeds(t *testing.T) {
	specs, err := Load("../../catalog/apps")
	if err != nil {
		t.Fatal(err)
	}
	if len(specs) != 5 {
		t.Fatalf("got %d catalog entries, want 5", len(specs))
	}
	for i := range specs {
		s := &specs[i]
		if s.Web.Service == "" || s.Compose.Services[s.Web.Service].Image == "" {
			t.Errorf("%s: web service not resolved", s.ID)
		}
		values := map[string]string{}
		granted := []string{}
		for _, f := range s.Fields {
			if f.Required {
				values[f.Key] = "x"
			}
		}
		for _, p := range s.Permissions {
			granted = append(granted, p.Name)
		}
		out, err := s.RenderCompose(9300+i, values, "/data", "https://box.example.ts.net/app/"+s.ID+"/", granted)
		if err != nil {
			t.Errorf("%s: render: %v", s.ID, err)
			continue
		}
		if n := strings.Count(out, "127.0.0.1:"); n != 1 {
			t.Errorf("%s: want one host port, got %d\n%s", s.ID, n, out)
		}
		if strings.Contains(out, "{{") {
			t.Errorf("%s: unresolved placeholder\n%s", s.ID, out)
		}
	}
}

func TestLoadRejectsIDMismatch(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "demo")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	raw := `id: other
name: Demo
description: Demo app.
category: dev
web: {service: web, port: 8000, path: /}
permissions: [net.egress]
health: {service: web, path: /health}
compose:
  services:
    web: {image: "example/demo:1.2.3", networks: [app]}
  networks:
    app: {}
`
	if err := os.WriteFile(filepath.Join(dir, "app.yaml"), []byte(raw), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root); err == nil || !strings.Contains(err.Error(), "must match directory") {
		t.Fatalf("want id mismatch error, got %v", err)
	}
}

func TestValidateAccepts(t *testing.T) {
	s := valid()
	if err := s.Validate(); err != nil {
		t.Fatalf("valid spec rejected: %v", err)
	}
}

func TestValidateRejects(t *testing.T) {
	cases := map[string]func(*Spec){
		"bad id":                      func(s *Spec) { s.ID = "Demo_Bad" },
		"missing name":                func(s *Spec) { s.Name = " " },
		"missing description":         func(s *Spec) { s.Description = "" },
		"missing category":            func(s *Spec) { s.Category = "" },
		"missing web service":         func(s *Spec) { s.Web.Service = "" },
		"web service not in stack":    func(s *Spec) { s.Web.Service = "api" },
		"port too low":                func(s *Spec) { s.Web.Port = 0 },
		"port too high":               func(s *Spec) { s.Web.Port = 70000 },
		"web path relative":           func(s *Spec) { s.Web.Path = "app" },
		"missing health service":      func(s *Spec) { s.Health.Service = "" },
		"health service not in stack": func(s *Spec) { s.Health.Service = "api" },
		"health path relative":        func(s *Spec) { s.Health.Path = "health" },
		"unknown permission":          func(s *Spec) { s.Permissions = []Perm{{Name: "files"}} },
		"duplicate permission":        func(s *Spec) { s.Permissions = append(s.Permissions, Perm{Name: "net.egress"}) },
		"bad field key":               func(s *Spec) { s.Fields[0].Key = "1key" },
		"duplicate field":             func(s *Spec) { s.Fields = append(s.Fields, Field{Key: "api_key", Label: "Key"}) },
		"field without label":         func(s *Spec) { s.Fields[0].Label = "" },
		"service without image":       func(s *Spec) { s.Compose.Services["web"] = Service{Networks: []string{"app"}} },
		"unpinned image":              func(s *Spec) { s.Compose.Services["web"] = Service{Image: "example/demo", Networks: []string{"app"}} },
		"service without network":     func(s *Spec) { s.Compose.Services["web"] = Service{Image: "example/demo:1.2.3"} },
		"undeclared network": func(s *Spec) {
			s.Compose.Services["web"] = Service{Image: "example/demo:1.2.3", Networks: []string{"other"}}
		},
		"authored ports": func(s *Spec) {
			s.Compose.Services["web"] = Service{Image: "example/demo:1.2.3", Networks: []string{"app"}, Ports: []string{"9000:8000"}}
		},
		"missing app network": func(s *Spec) { s.Compose.Networks = map[string]any{} },
		"unknown placeholder": func(s *Spec) {
			s.Compose.Services["web"].Extra["environment"] = map[string]any{"X": "{{bogus}}"}
		},
		"undeclared field placeholder": func(s *Spec) {
			s.Compose.Services["web"].Extra["environment"] = map[string]any{"X": "{{field.nope}}"}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			s := valid()
			mutate(&s)
			if err := s.Validate(); err == nil {
				t.Fatalf("expected %s to fail validation", name)
			}
		})
	}
}

// CasaOS takes the compose project name as its app id; it must be top-level.
func TestRenderIncludesProjectName(t *testing.T) {
	s := valid()
	out, err := s.RenderCompose(9410, nil, "/srv/yuntun-lite/data/appdata", "https://box.example.ts.net/app/demo/", []string{"net.egress"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "\nname: yuntun-demo\n") {
		t.Fatalf("project name missing:\n%s", out)
	}
	if strings.Index(out, "name: yuntun-demo") > strings.Index(out, "services:") {
		t.Fatalf("project name must precede services:\n%s", out)
	}
}

func TestRenderImmichGolden(t *testing.T) {
	spec, err := Find("../../catalog/apps", "immich")
	if err != nil {
		t.Fatal(err)
	}
	out, err := spec.RenderCompose(9410, nil, "/srv/yuntun-lite/data/appdata", "https://box.example.ts.net/app/immich/", allPerms())
	if err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join("testdata", "immich.golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, []byte(out), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (run go test -run Golden -update)", err)
	}
	if out != string(want) {
		t.Fatalf("render differs from golden\n--- got ---\n%s\n--- want ---\n%s", out, want)
	}

	if n := strings.Count(out, "127.0.0.1:"); n != 1 {
		t.Fatalf("want exactly one host port, got %d\n%s", n, out)
	}
	if !strings.Contains(out, "127.0.0.1:9410:2283") {
		t.Fatalf("host port missing or wrong\n%s", out)
	}
	serverAt := strings.Index(out, "\n  server:")
	if serverAt < 0 {
		t.Fatalf("server service missing\n%s", out)
	}
	if strings.Contains(out[:serverAt], "127.0.0.1:") || !strings.Contains(out[serverAt:], "127.0.0.1:") {
		t.Fatalf("host port must be on the server service only\n%s", out)
	}
	if strings.Contains(out, "{{") {
		t.Fatalf("unresolved placeholder left\n%s", out)
	}
	if !strings.Contains(out, "labels:\n      yuntun.app: immich") {
		t.Fatalf("missing app label\n%s", out)
	}
	if strings.Count(out, "restart: unless-stopped") != 4 {
		t.Fatalf("restart policy missing on a service\n%s", out)
	}
	for _, svc := range []string{"machine-learning", "postgres", "redis"} {
		start := strings.Index(out, "\n  "+svc+":")
		end := len(out)
		for _, other := range []string{"server", "machine-learning", "postgres", "redis"} {
			if i := strings.Index(out[start+1:], "\n  "+other+":"); i >= 0 && start+1+i < end {
				end = start + 1 + i
			}
		}
		if strings.Contains(out[start:end], "\n    ports:") {
			t.Errorf("%s must not publish a host port", svc)
		}
	}
}

func TestRenderSelfDefaultIsStable(t *testing.T) {
	spec, err := Find("../../catalog/apps", "immich")
	if err != nil {
		t.Fatal(err)
	}
	first, err := spec.RenderCompose(9410, nil, "/data", "http://127.0.0.1:8096", allPerms())
	if err != nil {
		t.Fatal(err)
	}
	second, err := spec.RenderCompose(9410, nil, "/data", "http://127.0.0.1:8096", allPerms())
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatal("self-default secret differs between renders")
	}
	secret := derivedSecret("immich", "POSTGRES_PASSWORD")
	if !strings.Contains(first, "POSTGRES_PASSWORD: "+secret) {
		t.Fatalf("self-default not resolved to %q\n%s", secret, first)
	}
}

func TestRenderRejectsUnknownPlaceholder(t *testing.T) {
	s := valid()
	s.Permissions = nil
	s.Compose.Services["web"].Extra["command"] = "serve {{url}} {{nope}}"
	if _, err := s.RenderCompose(9000, map[string]string{"api_key": "k"}, "/tmp/x", "http://h", nil); err == nil || !strings.Contains(err.Error(), "unknown placeholder") {
		t.Fatalf("want unknown placeholder error, got %v", err)
	}
}

func TestRenderRequiresFields(t *testing.T) {
	s := valid()
	s.Fields[0].Required = true
	if _, err := s.RenderCompose(9000, nil, "/tmp/x", "http://h", nil); err == nil {
		t.Fatal("expected missing required field to fail")
	}
}

func TestFindRejectsTraversal(t *testing.T) {
	if _, err := Find(t.TempDir(), "../etc"); err == nil {
		t.Fatal("expected ../etc to be rejected")
	}
}

func TestRenderAppliesGrantedPerms(t *testing.T) {
	s := valid()
	plain, err := s.RenderCompose(9000, map[string]string{"api_key": "k"}, "/d/appdata", "http://h", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{dockerSocket, ":/share", "nvidia"} {
		if strings.Contains(plain, want) {
			t.Errorf("ungranted %q mounted", want)
		}
	}

	out, err := s.RenderCompose(9000, map[string]string{"api_key": "k"}, "/d/appdata", "http://h", allPerms())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		dockerSocket + ":" + dockerSocket + ":ro",
		"/d/share:/share",
		"driver: nvidia",
		"count: all",
		"capabilities:",
		"- gpu",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("granted perm missing %q\n%s", want, out)
		}
	}
}

func TestRenderSharePlaceholderNeedsPerm(t *testing.T) {
	s := valid()
	s.Compose.Services["web"].Extra["volumes"] = []any{"{{share}}/music:/music:ro"}
	if _, err := s.RenderCompose(9000, map[string]string{"api_key": "k"}, "/d/appdata", "http://h", nil); err == nil ||
		!strings.Contains(err.Error(), "storage.share") {
		t.Fatalf("want storage.share error, got %v", err)
	}
	out, err := s.RenderCompose(9000, map[string]string{"api_key": "k"}, "/d/appdata", "http://h", []string{"storage.share"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "/d/share/music:/music:ro") {
		t.Fatalf("share placeholder not substituted\n%s", out)
	}
}

func TestRenderSocketNeedsPerm(t *testing.T) {
	s := valid()
	s.Compose.Services["web"].Extra["volumes"] = []any{dockerSocket + ":" + dockerSocket}
	if _, err := s.RenderCompose(9000, map[string]string{"api_key": "k"}, "/d/appdata", "http://h", nil); err == nil ||
		!strings.Contains(err.Error(), "docker.socket") {
		t.Fatalf("want docker.socket error, got %v", err)
	}
	out, err := s.RenderCompose(9000, map[string]string{"api_key": "k"}, "/d/appdata", "http://h", []string{"docker.socket"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(out, dockerSocket+":"+dockerSocket) != 1 {
		t.Fatalf("socket mounted twice\n%s", out)
	}
}

func TestFillSelfDefaults(t *testing.T) {
	s := valid()
	s.Fields[0].Default = "{{field.api_key}}"
	values := map[string]string{}
	if err := s.FillSelfDefaults(values); err != nil {
		t.Fatal(err)
	}
	secret := values["api_key"]
	if len(secret) != 64 {
		t.Fatalf("secret is not 32 bytes hex: %q", secret)
	}
	if err := s.FillSelfDefaults(values); err != nil || values["api_key"] != secret {
		t.Fatalf("existing secret overwritten: %q %v", values["api_key"], err)
	}
	out, err := s.RenderCompose(9000, values, "/d", "http://h", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, secret) {
		t.Fatalf("secret not rendered\n%s", out)
	}
}

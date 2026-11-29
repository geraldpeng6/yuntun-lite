package catalog

import (
	"strings"
	"testing"
)

func valid() Spec {
	return Spec{
		ID: "demo", Name: "Demo", Image: "example/demo:1.2.3", Port: 8000,
		Fields: []Field{{Key: "api_key", Label: "Key", Required: true, Secret: true}},
		Perms:  []Perm{{Name: "network", Why: "calls home"}},
	}
}

func TestValidateAcceptsPinnedImage(t *testing.T) {
	s := valid()
	if err := s.Validate(); err != nil {
		t.Fatalf("valid spec rejected: %v", err)
	}
}

func TestValidateRejects(t *testing.T) {
	cases := map[string]func(*Spec){
		"unpinned image":  func(s *Spec) { s.Image = "example/demo" },
		"bad id":          func(s *Spec) { s.ID = "Demo_Bad" },
		"port too low":    func(s *Spec) { s.Port = 80 },
		"duplicate field": func(s *Spec) { s.Fields = append(s.Fields, Field{Key: "api_key"}) },
		"bad health path": func(s *Spec) { s.HealthPath = "health" },
		"bad volume":      func(s *Spec) { s.Volumes = []string{"uploads"} },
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

func TestRenderCompose(t *testing.T) {
	s := valid()
	s.Volumes = []string{"./uploads:/app/uploads"}
	out, err := s.RenderCompose(9321, map[string]string{"api_key": `se"cret`}, "/srv/yuntun-lite/data/appdata")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`image: example/demo:1.2.3`,
		`"127.0.0.1:9321:8000"`,
		`api_key: "se\"cret"`,
		`container_name: yuntun-app-demo`,
		`- /srv/yuntun-lite/data/appdata/demo:/data`,
		`- ./uploads:/app/uploads`,
		`no-new-privileges:true`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("compose missing %q\n%s", want, out)
		}
	}
}

func TestRenderComposeRequiresFields(t *testing.T) {
	s := valid()
	if _, err := s.RenderCompose(9000, nil, "/tmp/x"); err == nil {
		t.Fatal("expected missing required field to fail")
	}
}

func TestFindRejectsTraversal(t *testing.T) {
	if _, err := Find(t.TempDir(), "../etc"); err == nil {
		t.Fatal("expected ../etc to be rejected")
	}
}

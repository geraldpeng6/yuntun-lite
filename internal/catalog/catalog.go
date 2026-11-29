// Package catalog loads app manifests, validates them and renders compose files.
package catalog

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Field is one value the launcher asks the admin for at install time.
type Field struct {
	Key      string `yaml:"key" json:"key"`
	Label    string `yaml:"label" json:"label"`
	Required bool   `yaml:"required" json:"required"`
	Secret   bool   `yaml:"secret" json:"secret"`
	Default  string `yaml:"default,omitempty" json:"default,omitempty"`
}

// Perm is a permission the app declares it needs. Manifests may spell an entry
// as a bare name or as a {name, why} mapping.
type Perm struct {
	Name string `yaml:"name" json:"name"`
	Why  string `yaml:"why,omitempty" json:"why,omitempty"`
}

// UnmarshalYAML accepts both "storage.share" and {name: storage.share, why: …}.
func (p *Perm) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		p.Name = node.Value
		return nil
	}
	type plain Perm
	var v plain
	if err := node.Decode(&v); err != nil {
		return err
	}
	*p = Perm(v)
	return nil
}

// MarshalYAML writes a bare name unless a reason is set.
func (p Perm) MarshalYAML() (any, error) {
	if p.Why == "" {
		return p.Name, nil
	}
	type plain Perm
	return plain(p), nil
}

// Web is the service the hub proxies to, and the container port it listens on.
type Web struct {
	Service string `yaml:"service" json:"service"`
	Port    int    `yaml:"port" json:"port"`
	Path    string `yaml:"path" json:"path"`
}

// Health is the readiness probe the hub runs against a service.
type Health struct {
	Service string `yaml:"service" json:"service"`
	Path    string `yaml:"path" json:"path"`
}

// Service is one container of a compose stack. Keys the launcher does not
// interpret are kept verbatim in Extra and rendered back unchanged.
type Service struct {
	Image    string         `yaml:"image" json:"image"`
	Networks []string       `yaml:"networks" json:"networks"`
	Ports    []string       `yaml:"ports,omitempty" json:"ports,omitempty"`
	Extra    map[string]any `yaml:",inline" json:"-"`
}

// Compose is the stack a manifest ships.
type Compose struct {
	Services map[string]Service `yaml:"services" json:"services"`
	Networks map[string]any     `yaml:"networks" json:"networks"`
}

// Spec is one catalog entry, as read from app.yaml.
type Spec struct {
	ID          string  `yaml:"id" json:"id"`
	Name        string  `yaml:"name" json:"name"`
	Description string  `yaml:"description" json:"description"`
	Category    string  `yaml:"category" json:"category"`
	Icon        string  `yaml:"icon" json:"icon"`
	Web         Web     `yaml:"web" json:"web"`
	Permissions []Perm  `yaml:"permissions" json:"permissions"`
	Fields      []Field `yaml:"fields" json:"fields"`
	Health      Health  `yaml:"health" json:"health"`
	Compose     Compose `yaml:"compose" json:"compose"`
}

var (
	idRe          = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$`)
	fieldKeyRe    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	placeholderRe = regexp.MustCompile(`\{\{([^{}]+)\}\}`)

	// dockerSocket is the host socket the docker.socket permission mounts.
	dockerSocket = "/var/run/docker.sock"

	allowedPerms = map[string]bool{
		"net.egress":    true,
		"storage.share": true,
		"docker.socket": true,
		"devices.gpu":   true,
	}
)

// Load reads every <dir>/<id>/app.yaml below root.
func Load(root string) ([]Spec, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var out []Spec
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(root, e.Name())
		spec, err := loadOne(dir)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		if spec.ID != e.Name() {
			return nil, fmt.Errorf("%s: id %q must match directory", e.Name(), spec.ID)
		}
		out = append(out, *spec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func loadOne(dir string) (*Spec, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "app.yaml"))
	if err != nil {
		return nil, err
	}
	var s Spec
	if err := yaml.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	if err := s.Validate(); err != nil {
		return nil, err
	}
	return &s, nil
}

// Find loads a single spec from <root>/<id>.
func Find(root, id string) (*Spec, error) {
	if !idRe.MatchString(id) {
		return nil, fmt.Errorf("bad app id %q", id)
	}
	return loadOne(filepath.Join(root, id))
}

// Image returns the image of the web service.
func (s *Spec) Image() string {
	svc, ok := s.Compose.Services[s.Web.Service]
	if !ok {
		return ""
	}
	return svc.Image
}

// Version returns the tag of the web image; the manifest has no version field.
func (s *Spec) Version() string {
	img := s.Image()
	i := strings.LastIndex(img, ":")
	if i < 0 {
		return img
	}
	return img[i+1:]
}

// Validate checks a spec for the invariants the launcher relies on.
func (s *Spec) Validate() error {
	if !idRe.MatchString(s.ID) {
		return errors.New("id: lowercase letters, digits and dashes, 3-40 chars")
	}
	if strings.TrimSpace(s.Name) == "" {
		return errors.New("name is required")
	}
	if strings.TrimSpace(s.Description) == "" {
		return errors.New("description is required")
	}
	if strings.TrimSpace(s.Category) == "" {
		return errors.New("category is required")
	}

	if s.Web.Service == "" {
		return errors.New("web.service is required")
	}
	if s.Web.Port < 1 || s.Web.Port > 65535 {
		return errors.New("web.port must be 1-65535")
	}
	if !strings.HasPrefix(s.Web.Path, "/") {
		return errors.New("web.path must start with /")
	}
	if s.Health.Service == "" {
		return errors.New("health.service is required")
	}
	if !strings.HasPrefix(s.Health.Path, "/") {
		return errors.New("health.path must start with /")
	}

	seenPerm := map[string]bool{}
	for _, p := range s.Permissions {
		if !allowedPerms[p.Name] {
			return fmt.Errorf("permission %q not in net.egress, storage.share, docker.socket, devices.gpu", p.Name)
		}
		if seenPerm[p.Name] {
			return fmt.Errorf("duplicate permission %q", p.Name)
		}
		seenPerm[p.Name] = true
	}

	if len(s.Compose.Services) == 0 {
		return errors.New("compose.services is required")
	}
	if _, ok := s.Compose.Services[s.Web.Service]; !ok {
		return fmt.Errorf("web.service %q not declared in compose.services", s.Web.Service)
	}
	if _, ok := s.Compose.Services[s.Health.Service]; !ok {
		return fmt.Errorf("health.service %q not declared in compose.services", s.Health.Service)
	}
	if _, ok := s.Compose.Networks["app"]; !ok {
		return errors.New("compose.networks must declare app")
	}
	names := make([]string, 0, len(s.Compose.Services))
	for name := range s.Compose.Services {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		svc := s.Compose.Services[name]
		if strings.TrimSpace(svc.Image) == "" {
			return fmt.Errorf("compose service %q: image is required", name)
		}
		if strings.ContainsAny(svc.Image, " \t") || !strings.Contains(svc.Image[strings.LastIndex(svc.Image, "/")+1:], ":") {
			return fmt.Errorf("compose service %q: image must be pinned as repo/name:tag", name)
		}
		if len(svc.Ports) > 0 {
			return fmt.Errorf("compose service %q: ports are authored, the launcher publishes web.port only", name)
		}
		if len(svc.Networks) == 0 {
			return fmt.Errorf("compose service %q: networks are required", name)
		}
		for _, n := range svc.Networks {
			if _, ok := s.Compose.Networks[n]; !ok {
				return fmt.Errorf("compose service %q: network %q is not declared", name, n)
			}
		}
	}

	declared := map[string]bool{}
	for _, f := range s.Fields {
		if !fieldKeyRe.MatchString(f.Key) {
			return fmt.Errorf("field key %q invalid", f.Key)
		}
		if declared[f.Key] {
			return fmt.Errorf("duplicate field %q", f.Key)
		}
		if strings.TrimSpace(f.Label) == "" {
			return fmt.Errorf("field %q: label is required", f.Key)
		}
		declared[f.Key] = true
	}
	for _, f := range s.Fields {
		if err := checkPlaceholders(f.Default, declared); err != nil {
			return fmt.Errorf("field %q default: %w", f.Key, err)
		}
	}
	for name, svc := range s.Compose.Services {
		if err := walkStrings(svc.Extra, func(v string) error { return checkPlaceholders(v, declared) }); err != nil {
			return fmt.Errorf("compose service %q: %w", name, err)
		}
	}
	return nil
}

func checkPlaceholders(s string, declared map[string]bool) error {
	for _, m := range placeholderRe.FindAllStringSubmatch(s, -1) {
		switch {
		case m[1] == "data", m[1] == "url", m[1] == "share":
		case strings.HasPrefix(m[1], "field."):
			if key := strings.TrimPrefix(m[1], "field."); !declared[key] {
				return fmt.Errorf("placeholder %q is not a declared field", m[0])
			}
		default:
			return fmt.Errorf("unknown placeholder %q", m[0])
		}
	}
	return nil
}

// RenderCompose renders the manifest's stack for an install. Values override
// fields and only the web service gets a loopback host port. Callers that keep
// values should run FillSelfDefaults first; a self-referential default left in
// place falls back to a derived secret. Granted permissions add the matching
// host wiring; a stack that needs one without the grant is refused.
func (s *Spec) RenderCompose(hostPort int, values map[string]string, dataDir, publicURL string, perms []string) (string, error) {
	if hostPort < 1 || hostPort > 65535 {
		return "", errors.New("host port out of range")
	}
	if err := s.Validate(); err != nil {
		return "", err
	}
	granted := make(map[string]bool, len(perms))
	for _, p := range perms {
		granted[p] = true
	}

	need := s.needPerms()
	if need["storage.share"] && !granted["storage.share"] {
		return "", errors.New(`compose uses the share folder but permission "storage.share" is not granted`)
	}
	if need["docker.socket"] && !granted["docker.socket"] {
		return "", errors.New(`compose uses the docker socket but permission "docker.socket" is not granted`)
	}

	declared := make(map[string]bool, len(s.Fields))
	vals := make(map[string]string, len(s.Fields))
	for _, f := range s.Fields {
		declared[f.Key] = true
		vals[f.Key] = ""
		if v := values[f.Key]; v != "" {
			vals[f.Key] = v
		}
	}
	// First pass: defaults. A default that is exactly its own placeholder is a
	// generated secret; other references resolve until the set stops shrinking.
	pending := map[string]string{}
	for _, f := range s.Fields {
		if vals[f.Key] != "" || f.Default == "" {
			continue
		}
		if f.Default == "{{field."+f.Key+"}}" {
			vals[f.Key] = derivedSecret(s.ID, f.Key)
			continue
		}
		pending[f.Key] = f.Default
	}
	// Second pass: fill remaining defaults now that values exist.
	for len(pending) > 0 {
		progress := false
		for key, def := range pending {
			out, unresolved := substituteFieldRefs(def, vals, pending)
			if unresolved {
				continue
			}
			vals[key] = out
			delete(pending, key)
			progress = true
		}
		if !progress {
			keys := make([]string, 0, len(pending))
			for k := range pending {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			return "", fmt.Errorf("unresolved defaults for fields %s", strings.Join(keys, ", "))
		}
	}
	for _, f := range s.Fields {
		if f.Required && vals[f.Key] == "" {
			return "", fmt.Errorf("missing required field %q", f.Key)
		}
	}

	data := filepath.Join(dataDir, s.ID)
	share := filepath.Join(filepath.Dir(filepath.Clean(dataDir)), "share")
	subst := func(v string) (string, error) {
		var unknown string
		out := placeholderRe.ReplaceAllStringFunc(v, func(m string) string {
			switch {
			case m == "{{share}}":
				return share
			case m == "{{data}}":
				return data
			case m == "{{url}}":
				return publicURL
			case strings.HasPrefix(m, "{{field.") && strings.HasSuffix(m, "}}"):
				key := strings.TrimSuffix(strings.TrimPrefix(m, "{{field."), "}}")
				if !declared[key] {
					unknown = m
					return m
				}
				return vals[key]
			default:
				unknown = m
				return m
			}
		})
		if unknown != "" {
			return out, fmt.Errorf("unknown placeholder %q", unknown)
		}
		return out, nil
	}

	services := make(map[string]any, len(s.Compose.Services))
	for name, svc := range s.Compose.Services {
		image, err := subst(svc.Image)
		if err != nil {
			return "", fmt.Errorf("compose service %q: %w", name, err)
		}
		extra, err := renderValue(svc.Extra, subst)
		if err != nil {
			return "", fmt.Errorf("compose service %q: %w", name, err)
		}
		m := extra.(map[string]any)
		delete(m, "ports")
		m["image"] = image
		nets := append([]string{}, svc.Networks...)
		if !contains(nets, "app") {
			nets = append(nets, "app")
		}
		m["networks"] = nets
		m["restart"] = "unless-stopped"
		m["labels"] = mergeLabels(m["labels"], map[string]string{"yuntun.app": s.ID})
		if granted["storage.share"] {
			addVolume(m, share+":/share")
		}
		if granted["docker.socket"] {
			addVolume(m, dockerSocket+":"+dockerSocket+":ro")
		}
		if granted["devices.gpu"] {
			addGPU(m)
		}
		if name == s.Web.Service {
			m["ports"] = []string{fmt.Sprintf("127.0.0.1:%d:%d", hostPort, s.Web.Port)}
		}
		services[name] = m
	}
	networks := make(map[string]any, len(s.Compose.Networks))
	for name, cfg := range s.Compose.Networks {
		v, err := renderValue(cfg, subst)
		if err != nil {
			return "", fmt.Errorf("compose network %q: %w", name, err)
		}
		networks[name] = v
	}
	networks["app"] = map[string]any{}
	doc := map[string]any{
		"name":     "yuntun-" + s.ID,
		"services": services,
		"networks": networks,
	}

	var b strings.Builder
	b.WriteString("# generated by the yuntun-lite hub, do not edit\n")
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return "", err
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	return b.String(), nil
}

// needPerms reports which permission-gated host paths the stack already uses.
func (s *Spec) needPerms() map[string]bool {
	need := map[string]bool{}
	visit := func(v string) {
		if strings.Contains(v, "{{share}}") {
			need["storage.share"] = true
		}
		if strings.Contains(v, dockerSocket) {
			need["docker.socket"] = true
		}
	}
	for _, svc := range s.Compose.Services {
		_ = walkStrings(svc.Extra, func(v string) error { visit(v); return nil })
		visit(svc.Image)
	}
	return need
}

// addVolume appends a mount unless the service already mounts its source.
func addVolume(m map[string]any, vol string) {
	source, _, _ := strings.Cut(vol, ":")
	list := volumesOf(m)
	for _, v := range list {
		if existing, _ := v.(string); existing == source || strings.HasPrefix(existing, source+":") {
			return
		}
	}
	m["volumes"] = append(list, vol)
}

func volumesOf(m map[string]any) []any {
	switch v := m["volumes"].(type) {
	case []any:
		return v
	case []string:
		out := make([]any, len(v))
		for i, s := range v {
			out[i] = s
		}
		return out
	}
	return nil
}

// addGPU reserves every GPU for the service.
func addGPU(m map[string]any) {
	deploy, _ := m["deploy"].(map[string]any)
	if deploy == nil {
		deploy = map[string]any{}
	}
	res, _ := deploy["resources"].(map[string]any)
	if res == nil {
		res = map[string]any{}
	}
	res["reservations"] = map[string]any{
		"devices": []any{map[string]any{"driver": "nvidia", "count": "all", "capabilities": []any{"gpu"}}},
	}
	deploy["resources"] = res
	m["deploy"] = deploy
}

// substituteFieldRefs replaces {{field.X}} with resolved values. A reference to
// a field still in pending leaves the placeholder and reports true.
func substituteFieldRefs(s string, vals, pending map[string]string) (out string, unresolved bool) {
	out = placeholderRe.ReplaceAllStringFunc(s, func(m string) string {
		if !strings.HasPrefix(m, "{{field.") || !strings.HasSuffix(m, "}}") {
			return m
		}
		key := strings.TrimSuffix(strings.TrimPrefix(m, "{{field."), "}}")
		if _, waiting := pending[key]; waiting {
			unresolved = true
			return m
		}
		return vals[key]
	})
	return out, unresolved
}

// HasPerm reports whether the spec declares perm name.
func (s *Spec) HasPerm(name string) bool {
	for _, p := range s.Permissions {
		if p.Name == name {
			return true
		}
	}
	return false
}

// FillSelfDefaults writes a random 32 byte hex secret into values for every
// self-referential field default that has none yet. Callers persist the filled
// map and pass it back on a re-render so the secret stays put.
func (s *Spec) FillSelfDefaults(values map[string]string) error {
	for _, f := range s.Fields {
		if values[f.Key] != "" || f.Default != "{{field."+f.Key+"}}" {
			continue
		}
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return err
		}
		values[f.Key] = hex.EncodeToString(raw)
	}
	return nil
}

// derivedSecret is a stable per-app, per-key secret for self-referential
// defaults, so re-renders keep the same value.
func derivedSecret(id, key string) string {
	sum := sha256.Sum256([]byte(id + "\x00" + key + "\x00yuntun"))
	return hex.EncodeToString(sum[:16])
}

// renderValue substitutes every string below v, keeping the YAML shapes intact.
func renderValue(v any, fn func(string) (string, error)) (any, error) {
	switch x := v.(type) {
	case string:
		return fn(x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			el, err := renderValue(e, fn)
			if err != nil {
				return nil, err
			}
			out[i] = el
		}
		return out, nil
	case []string:
		out := make([]string, len(x))
		for i, e := range x {
			el, err := fn(e)
			if err != nil {
				return nil, err
			}
			out[i] = el
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			el, err := renderValue(e, fn)
			if err != nil {
				return nil, err
			}
			out[k] = el
		}
		return out, nil
	default:
		return v, nil
	}
}

func walkStrings(v any, fn func(string) error) error {
	switch x := v.(type) {
	case string:
		return fn(x)
	case []string:
		for _, s := range x {
			if err := fn(s); err != nil {
				return err
			}
		}
	case []any:
		for _, e := range x {
			if err := walkStrings(e, fn); err != nil {
				return err
			}
		}
	case map[string]any:
		for _, e := range x {
			if err := walkStrings(e, fn); err != nil {
				return err
			}
		}
	}
	return nil
}

func mergeLabels(existing any, add map[string]string) map[string]string {
	out := make(map[string]string, len(add))
	switch x := existing.(type) {
	case map[string]any:
		for k, v := range x {
			out[k] = fmt.Sprint(v)
		}
	case map[string]string:
		for k, v := range x {
			out[k] = v
		}
	case []any:
		for _, e := range x {
			s, _ := e.(string)
			if k, v, ok := strings.Cut(s, "="); ok {
				out[k] = v
			}
		}
	case []string:
		for _, s := range x {
			if k, v, ok := strings.Cut(s, "="); ok {
				out[k] = v
			}
		}
	}
	for k, v := range add {
		out[k] = v
	}
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// Package config resolves a host's role list into a flat resource list.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/template"

	"github.com/dowhaus/gofig/internal/resource"
	"github.com/dowhaus/gofig/internal/secret"
	"gopkg.in/yaml.v3"
)

type Spec struct {
	Version  int               `yaml:"version"`
	Defaults *Host             `yaml:"defaults"`
	Identity map[string]string `yaml:"identity"` // host UUID -> profile name
	Hosts    map[string]Host   `yaml:"hosts"`
	Roles    map[string][]Def  `yaml:"roles"`
}

type Host struct {
	ID        string         `yaml:"id"`
	Roles     []RoleRef      `yaml:"roles"`
	Vars      map[string]any `yaml:"vars"`
	Resources []Def          `yaml:"resources"`
}

// RoleRef references a role by name, optionally with host-scoped variable overrides.
type RoleRef struct {
	Name string
	Vars map[string]any
}

// UnmarshalYAML decodes either a plain role name ("docker") or a single-key
// map ("nginx: { vars: ... }").
func (r *RoleRef) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode {
		var name string
		if err := value.Decode(&name); err != nil {
			return err
		}
		if name == "" {
			return errors.New("role name must not be empty")
		}
		r.Name = name
		return nil
	}
	if value.Kind != yaml.MappingNode || len(value.Content) != 2 {
		return errors.New("role entry must be a string or single-key map <role>: {vars: ...}")
	}
	var name string
	if err := value.Content[0].Decode(&name); err != nil || name == "" {
		return errors.New("role entry key must be a non-empty role name")
	}
	var body struct {
		Vars map[string]any `yaml:"vars"`
	}
	if err := value.Content[1].Decode(&body); err != nil {
		return fmt.Errorf("role %s: %w", name, err)
	}
	r.Name = name
	r.Vars = body.Vars
	return nil
}

// RoleDef is the on-disk format of roles/<name>/role.yaml.
type RoleDef struct {
	Vars      map[string]any `yaml:"vars"`
	Resources []Def          `yaml:"resources"`
}

type roleSpec struct {
	dir       string
	vars      map[string]any
	resources []Def
}

// Def is one declared resource. Exactly one of File, Exec, Service, Pkg,
// GitHubRelease, or Compose is set.
type Def struct {
	ID            string                  `yaml:"id"`
	When          string                  `yaml:"when"`
	File          *resource.File          `yaml:"file"`
	Exec          *resource.Exec          `yaml:"exec"`
	Service       *resource.Service       `yaml:"service"`
	Pkg           *resource.Pkg           `yaml:"pkg"`
	GitHubRelease *resource.GitHubRelease `yaml:"github_release"`
	Compose       *resource.Compose       `yaml:"compose"`
}

type Facts struct {
	Host  string
	Roles []string
	Vars  map[string]any
}

type loadOptions struct {
	hostname   func() (string, error)
	ageKeyPath string
}

// Option configures Load.
type Option func(*loadOptions)

// WithHostname overrides os.Hostname used as fallback when no identity file exists.
func WithHostname(fn func() (string, error)) Option {
	return func(o *loadOptions) {
		if fn != nil {
			o.hostname = fn
		}
	}
}

// WithAgeKeyPath overrides the age identity file used for decrypt: age resources.
func WithAgeKeyPath(path string) Option {
	return func(o *loadOptions) {
		if path != "" {
			o.ageKeyPath = path
		}
	}
}

// Load reads gofig.yaml from repoDir and resolves it for the current host.
func Load(repoDir, identityPath string, opts ...Option) ([]resource.Resource, error) {
	cfg := loadOptions{
		hostname:   os.Hostname,
		ageKeyPath: secret.KeyPath(repoDir),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	slog.Debug("loading config", "repo_dir", repoDir, "identity_path", identityPath)
	raw, err := os.ReadFile(filepath.Join(repoDir, "gofig.yaml")) //nolint:gosec // repoDir is the configured gofig repo
	if err != nil {
		return nil, err
	}
	var spec Spec
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		return nil, fmt.Errorf("parse gofig.yaml: %w", err)
	}
	if spec.Version != 1 {
		return nil, fmt.Errorf("unsupported config version %d (want 1)", spec.Version)
	}

	roles, err := loadRoles(repoDir, spec.Roles)
	if err != nil {
		return nil, err
	}
	if err := loadHosts(repoDir, &spec); err != nil {
		return nil, err
	}

	profile, host, err := resolveHost(spec, identityPath, cfg.hostname)
	if err != nil {
		return nil, err
	}
	roleNames := make([]string, len(host.Roles))
	for i, r := range host.Roles {
		roleNames[i] = r.Name
	}

	var out []resource.Resource
	for _, ref := range host.Roles {
		rs, ok := roles[ref.Name]
		if !ok {
			return nil, fmt.Errorf("role %q is not defined", ref.Name)
		}
		roleVars := mergeVars(rs.vars, host.Vars, ref.Vars)
		roleHost := Host{Roles: host.Roles, Vars: roleVars}
		facts := Facts{Host: profile, Roles: roleNames, Vars: roleVars}
		defsOut, err := evalDefs(rs.resources, repoDir, rs.dir, roleHost, facts, cfg.ageKeyPath)
		if err != nil {
			return nil, fmt.Errorf("role %s: %w", ref.Name, err)
		}
		out = append(out, defsOut...)
	}
	hostFacts := Facts{Host: profile, Roles: roleNames, Vars: host.Vars}
	hostOut, err := evalDefs(host.Resources, repoDir, repoDir, host, hostFacts, cfg.ageKeyPath)
	if err != nil {
		return nil, fmt.Errorf("host %s: %w", profile, err)
	}
	out = append(out, hostOut...)
	slog.Debug("loaded config", "host", profile, "roles", roleNames, "resources", len(out))
	return out, nil
}

func evalDefs(defs []Def, repoDir, baseDir string, host Host, facts Facts, ageKeyPath string) ([]resource.Resource, error) {
	var out []resource.Resource
	for _, def := range defs {
		include, err := included(def.When, host)
		if err != nil {
			return nil, err
		}
		if !include {
			continue
		}
		r, err := materialize(def, repoDir, baseDir, facts, ageKeyPath)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func loadRoles(repoDir string, inline map[string][]Def) (map[string]roleSpec, error) {
	out := make(map[string]roleSpec, len(inline))
	for name, defs := range inline {
		out[name] = roleSpec{dir: repoDir, resources: defs}
	}
	rolesDir := filepath.Join(repoDir, "roles")
	entries, err := os.ReadDir(rolesDir)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		roleDir := filepath.Join(rolesDir, name)
		raw, err := os.ReadFile(filepath.Join(roleDir, "role.yaml")) //nolint:gosec // roleDir is inside repoDir/roles
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		if _, exists := out[name]; exists {
			return nil, fmt.Errorf("duplicate role %q", name)
		}
		var rd RoleDef
		if err := yaml.Unmarshal(raw, &rd); err != nil {
			return nil, fmt.Errorf("parse roles/%s/role.yaml: %w", name, err)
		}
		slog.Debug("loaded role", "role", name, "resources", len(rd.Resources))
		out[name] = roleSpec{dir: roleDir, vars: rd.Vars, resources: rd.Resources}
	}
	return out, nil
}

func loadHosts(repoDir string, spec *Spec) error {
	hostsDir := filepath.Join(repoDir, "hosts")
	entries, err := os.ReadDir(hostsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if spec.Hosts == nil {
		spec.Hosts = make(map[string]Host)
	}
	if spec.Identity == nil {
		spec.Identity = make(map[string]string)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		ext := filepath.Ext(entry.Name())
		if ext != ".yaml" && ext != ".yml" {
			continue
		}
		name := strings.TrimSuffix(entry.Name(), ext)
		if _, exists := spec.Hosts[name]; exists {
			return fmt.Errorf("duplicate host %q", name)
		}
		raw, err := os.ReadFile(filepath.Join(hostsDir, entry.Name())) //nolint:gosec // entry is inside repoDir/hosts
		if err != nil {
			return err
		}
		var h Host
		if err := yaml.Unmarshal(raw, &h); err != nil {
			return fmt.Errorf("parse hosts/%s: %w", entry.Name(), err)
		}
		slog.Debug("loaded host", "host", name, "id", h.ID, "roles", len(h.Roles))
		spec.Hosts[name] = h
		if h.ID != "" {
			if prev, exists := spec.Identity[h.ID]; exists {
				return fmt.Errorf("duplicate host id %q (hosts %q and %q)", h.ID, prev, name)
			}
			spec.Identity[h.ID] = name
		}
	}
	return nil
}

// resolveHost prefers the UUID identity file so host renames do not change
// which config applies. The hostname is a fallback when no identity file
// exists. If defaults is defined, unmapped hosts receive defaults directly and
// mapped hosts inherit defaults merged with their host-specific roles and vars.
func resolveHost(spec Spec, identityPath string, hostname func() (string, error)) (string, Host, error) {
	slog.Debug("checking host identity", "identity_path", identityPath)
	id := ""
	fromIdentity := false
	if raw, err := os.ReadFile(identityPath); err == nil { //nolint:gosec // identityPath is configured by caller
		id = strings.TrimSpace(string(raw))
		fromIdentity = id != ""
	} else if !os.IsNotExist(err) {
		return "", Host{}, err
	}
	if id == "" {
		var err error
		id, err = hostname()
		if err != nil {
			return "", Host{}, err
		}
	}
	if profile, ok := spec.Identity[id]; ok {
		host, ok := spec.Hosts[profile]
		if !ok {
			return "", Host{}, fmt.Errorf("host profile %q has no entry in hosts", profile)
		}
		slog.Debug("resolved host profile by identity", "id", id, "profile", profile)
		return profile, mergeHost(spec.Defaults, host), nil
	}
	if host, ok := spec.Hosts[id]; ok {
		slog.Debug("resolved host profile by name", "profile", id)
		return id, mergeHost(spec.Defaults, host), nil
	}
	hostName := id
	if fromIdentity {
		if h, err := hostname(); err == nil && h != "" {
			hostName = h
		}
	}
	if spec.Defaults != nil {
		slog.Debug("resolved host using defaults", "host", hostName)
		return hostName, mergeHost(spec.Defaults, Host{}), nil
	}
	slog.Debug("no host profile or defaults matched", "host", hostName)
	return hostName, Host{}, nil
}

func mergeHost(defaults *Host, host Host) Host {
	if defaults == nil {
		return host
	}
	roles := make([]RoleRef, 0, len(defaults.Roles)+len(host.Roles))
	idx := make(map[string]int, len(defaults.Roles)+len(host.Roles))
	for _, list := range [][]RoleRef{defaults.Roles, host.Roles} {
		for _, r := range list {
			if i, ok := idx[r.Name]; ok {
				roles[i].Vars = mergeVars(roles[i].Vars, r.Vars)
				continue
			}
			idx[r.Name] = len(roles)
			roles = append(roles, RoleRef{Name: r.Name, Vars: mergeVars(r.Vars)})
		}
	}
	resources := make([]Def, 0, len(defaults.Resources)+len(host.Resources))
	resources = append(resources, defaults.Resources...)
	resources = append(resources, host.Resources...)
	return Host{
		Roles:     roles,
		Vars:      mergeVars(defaults.Vars, host.Vars),
		Resources: resources,
	}
}

func mergeVars(layers ...map[string]any) map[string]any {
	var out map[string]any
	for _, m := range layers {
		if len(m) == 0 {
			continue
		}
		if out == nil {
			out = make(map[string]any, len(m))
		}
		maps.Copy(out, m)
	}
	return out
}

// included evaluates a when condition:
//
//	""              include
//	role:name       include when the host has this role
//	!role:name      exclude when the host has this role
//	var:key         include when the var is truthy
//	!var:key        exclude when the var is truthy
func included(when string, host Host) (bool, error) {
	when = strings.TrimSpace(when)
	if when == "" {
		return true, nil
	}
	for _, p := range []struct {
		prefix string
		negate bool
	}{
		{"!role:", true}, {"role:", false}, {"!var:", true}, {"var:", false},
	} {
		if key, ok := strings.CutPrefix(when, p.prefix); ok {
			var hit bool
			if strings.HasPrefix(p.prefix, "!role") || strings.HasPrefix(p.prefix, "role") {
				hit = slices.ContainsFunc(host.Roles, func(r RoleRef) bool { return r.Name == key })
			} else {
				hit = truthy(host.Vars[key])
			}
			if p.negate {
				return !hit, nil
			}
			return hit, nil
		}
	}
	return false, fmt.Errorf("invalid when expression %q", when)
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != "" && x != "false" && x != "0" && x != "no"
	case int:
		return x != 0
	case float64:
		return x != 0
	default:
		return true
	}
}

func materialize(def Def, repoDir, baseDir string, facts Facts, ageKeyPath string) (resource.Resource, error) {
	var chosen resource.Resource
	n := 0
	for _, set := range []bool{
		def.File != nil,
		def.Exec != nil,
		def.Service != nil,
		def.Pkg != nil,
		def.GitHubRelease != nil,
		def.Compose != nil,
	} {
		if set {
			n++
		}
	}
	if n != 1 {
		return nil, fmt.Errorf("resource %q must set exactly one of file, exec, service, pkg, github_release, compose", def.ID)
	}

	tmplName := def.ID
	if tmplName == "" {
		tmplName = "resource"
	}

	switch {
	case def.File != nil:
		f := *def.File
		if def.ID != "" {
			f.IDField = def.ID
		}
		if err := renderFields(tmplName, facts, &f.Path, &f.Source, &f.Content, &f.Mode, &f.Owner, &f.Group, &f.Reload, &f.Decrypt); err != nil {
			return nil, err
		}
		if f.Source != "" {
			path, err := resolveSourcePath(repoDir, baseDir, f.Source)
			if err != nil {
				return nil, err
			}
			raw, err := os.ReadFile(path) //nolint:gosec // path is validated to stay inside repoDir
			if err != nil {
				return nil, err
			}
			if f.Decrypt == "age" {
				slog.Debug("decrypting age secret", "id", def.ID, "source", path)
				f.Sensitive = true
				plain, err := secret.Decrypt(raw, ageKeyPath)
				if err != nil {
					return nil, fmt.Errorf("decrypt %s: %w", f.Source, err)
				}
				f.SetContent(plain)
			} else {
				slog.Debug("rendering template", "id", def.ID, "source", path)
				rendered, err := executeTemplate(filepath.Base(path), path, string(raw), facts)
				if err != nil {
					return nil, err
				}
				f.SetContent([]byte(rendered))
			}
		}
		chosen = &f
	case def.Exec != nil:
		e := *def.Exec
		if def.ID != "" {
			e.IDField = def.ID
		}
		if err := renderFields(tmplName, facts, &e.Command, &e.OnlyIf, &e.Unless, &e.Creates); err != nil {
			return nil, err
		}
		chosen = &e
	case def.Service != nil:
		s := *def.Service
		if def.ID != "" {
			s.IDField = def.ID
		}
		if err := renderFields(tmplName, facts, &s.Name); err != nil {
			return nil, err
		}
		chosen = &s
	case def.Pkg != nil:
		p := *def.Pkg
		if def.ID != "" {
			p.IDField = def.ID
		}
		if len(p.Names) > 0 {
			p.Names = append([]string(nil), p.Names...)
		}
		if err := renderFields(tmplName, facts, &p.Name); err != nil {
			return nil, err
		}
		for i := range p.Names {
			if err := renderFields(tmplName, facts, &p.Names[i]); err != nil {
				return nil, err
			}
		}
		chosen = &p
	case def.GitHubRelease != nil:
		g := *def.GitHubRelease
		if def.ID != "" {
			g.IDField = def.ID
		}
		if err := renderFields(tmplName, facts, &g.Repo, &g.Version, &g.Asset, &g.Checksums, &g.Binary, &g.Dest, &g.VersionFile); err != nil {
			return nil, err
		}
		chosen = &g
	case def.Compose != nil:
		c := *def.Compose
		if def.ID != "" {
			c.IDField = def.ID
		}
		if err := renderFields(tmplName, facts, &c.File, &c.EnvFile); err != nil {
			return nil, err
		}
		chosen = &c
	}
	return chosen, chosen.Validate()
}

func renderFields(name string, facts Facts, fields ...*string) error {
	for _, f := range fields {
		if !strings.Contains(*f, "{{") {
			continue
		}
		rendered, err := executeTemplate(name, name, *f, facts)
		if err != nil {
			return err
		}
		*f = rendered
	}
	return nil
}

func executeTemplate(name, label, raw string, facts Facts) (string, error) {
	tmpl, err := template.New(name).Option("missingkey=error").Parse(raw)
	if err != nil {
		return "", fmt.Errorf("template %s: %w", label, err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, facts); err != nil {
		return "", fmt.Errorf("render %s: %w", label, err)
	}
	return buf.String(), nil
}

func resolveSourcePath(repoDir, baseDir, source string) (string, error) {
	if filepath.IsAbs(source) {
		return "", fmt.Errorf("source %q escapes the config repo", source)
	}
	if baseDir != repoDir {
		candidate := filepath.Join(baseDir, source)
		if insideRepo(repoDir, candidate) {
			if _, err := os.Stat(candidate); err == nil {
				return candidate, nil
			}
		}
	}
	candidate := filepath.Join(repoDir, source)
	if !insideRepo(repoDir, candidate) {
		return "", fmt.Errorf("source %q escapes the config repo", source)
	}
	return candidate, nil
}

func insideRepo(repoDir, target string) bool {
	rel, err := filepath.Rel(repoDir, target)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Truthy is exported for tests and for future custom facts.
func Truthy(v any) bool { return truthy(v) }

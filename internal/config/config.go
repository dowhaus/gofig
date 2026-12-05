// Package config resolves a host's role list into a flat resource list.
package config

import (
	"bytes"
	"fmt"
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
	Roles []string       `yaml:"roles"`
	Vars  map[string]any `yaml:"vars"`
}

// Def is one declared resource. Exactly one of File, Exec, or Service is set.
type Def struct {
	ID      string            `yaml:"id"`
	When    string            `yaml:"when"`
	File    *resource.File    `yaml:"file"`
	Exec    *resource.Exec    `yaml:"exec"`
	Service *resource.Service `yaml:"service"`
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

	profile, host, err := resolveHost(spec, identityPath, cfg.hostname)
	if err != nil {
		return nil, err
	}
	facts := Facts{Host: profile, Roles: host.Roles, Vars: host.Vars}

	var out []resource.Resource
	for _, role := range host.Roles {
		defs, ok := spec.Roles[role]
		if !ok {
			return nil, fmt.Errorf("role %q is not defined", role)
		}
		for _, def := range defs {
			include, err := included(def.When, host)
			if err != nil {
				return nil, fmt.Errorf("role %s: %w", role, err)
			}
			if !include {
				continue
			}
			r, err := materialize(def, repoDir, facts, cfg.ageKeyPath)
			if err != nil {
				return nil, fmt.Errorf("role %s: %w", role, err)
			}
			out = append(out, r)
		}
	}
	return out, nil
}

// resolveHost prefers the UUID identity file so host renames do not change
// which config applies. The hostname is a fallback when no identity file
// exists. If defaults is defined, unmapped hosts receive defaults directly and
// mapped hosts inherit defaults merged with their host-specific roles and vars.
func resolveHost(spec Spec, identityPath string, hostname func() (string, error)) (string, Host, error) {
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
		return profile, mergeHost(spec.Defaults, host), nil
	}
	if host, ok := spec.Hosts[id]; ok {
		return id, mergeHost(spec.Defaults, host), nil
	}
	if spec.Defaults != nil {
		hostName := id
		if fromIdentity {
			if h, err := hostname(); err == nil && h != "" {
				hostName = h
			}
		}
		return hostName, mergeHost(spec.Defaults, Host{}), nil
	}
	return "", Host{}, fmt.Errorf("no profile for identity %q; add it under identity", id)
}

func mergeHost(defaults *Host, host Host) Host {
	if defaults == nil {
		return host
	}
	roles := make([]string, 0, len(defaults.Roles)+len(host.Roles))
	for _, r := range defaults.Roles {
		if !slices.Contains(roles, r) {
			roles = append(roles, r)
		}
	}
	for _, r := range host.Roles {
		if !slices.Contains(roles, r) {
			roles = append(roles, r)
		}
	}
	var vars map[string]any
	if len(defaults.Vars) > 0 || len(host.Vars) > 0 {
		vars = make(map[string]any, len(defaults.Vars)+len(host.Vars))
		maps.Copy(vars, defaults.Vars)
		maps.Copy(vars, host.Vars)
	}
	return Host{Roles: roles, Vars: vars}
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
				hit = slices.Contains(host.Roles, key)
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

func materialize(def Def, repoDir string, facts Facts, ageKeyPath string) (resource.Resource, error) {
	n := 0
	if def.File != nil {
		n++
	}
	if def.Exec != nil {
		n++
	}
	if def.Service != nil {
		n++
	}
	if n != 1 {
		return nil, fmt.Errorf("resource %q must set exactly one of file, exec, service", def.ID)
	}

	// A declared id overrides the resource's derived ID.
	if def.ID != "" {
		if def.File != nil {
			def.File.IDField = def.ID
		}
		if def.Exec != nil {
			def.Exec.IDField = def.ID
		}
		if def.Service != nil {
			def.Service.IDField = def.ID
		}
	}

	if def.File != nil {
		if def.File.Source != "" {
			path := filepath.Join(repoDir, def.File.Source)
			rel, err := filepath.Rel(repoDir, path)
			if err != nil || strings.HasPrefix(rel, "..") {
				return nil, fmt.Errorf("source %q escapes the config repo", def.File.Source)
			}
			raw, err := os.ReadFile(path) //nolint:gosec // path is validated to stay inside repoDir
			if err != nil {
				return nil, err
			}
			if def.File.Decrypt == "age" {
				def.File.Sensitive = true
				plain, err := secret.Decrypt(raw, ageKeyPath)
				if err != nil {
					return nil, fmt.Errorf("decrypt %s: %w", def.File.Source, err)
				}
				def.File.SetContent(plain)
			} else {
				tmpl, err := template.New(filepath.Base(path)).Option("missingkey=error").Parse(string(raw))
				if err != nil {
					return nil, fmt.Errorf("template %s: %w", path, err)
				}
				var buf bytes.Buffer
				if err := tmpl.Execute(&buf, facts); err != nil {
					return nil, fmt.Errorf("render %s: %w", path, err)
				}
				def.File.SetContent(buf.Bytes())
			}
		}
		return def.File, def.File.Validate()
	}
	if def.Exec != nil {
		return def.Exec, def.Exec.Validate()
	}
	return def.Service, def.Service.Validate()
}

// Truthy is exported for tests and for future custom facts.
func Truthy(v any) bool { return truthy(v) }

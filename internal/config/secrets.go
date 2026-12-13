package config

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// HostSecretSet describes the age-encrypted secret paths resolved for one host.
type HostSecretSet struct {
	Name      string
	AgePubkey string
	Paths     []string // repo-relative, slash-separated
}

func loadAll(repoDir string) (Spec, map[string]roleSpec, error) {
	raw, err := os.ReadFile(filepath.Join(repoDir, "gofig.yaml")) //nolint:gosec // repoDir is the configured gofig repo
	if err != nil {
		return Spec{}, nil, err
	}
	var spec Spec
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		return Spec{}, nil, fmt.Errorf("parse gofig.yaml: %w", err)
	}
	if spec.Version != 1 {
		return Spec{}, nil, fmt.Errorf("unsupported config version %d (want 1)", spec.Version)
	}
	roles, err := loadRoles(repoDir, spec.Roles)
	if err != nil {
		return Spec{}, nil, err
	}
	if err := loadHosts(repoDir, &spec); err != nil {
		return Spec{}, nil, err
	}
	return spec, roles, nil
}

// HostSecrets resolves every host in repoDir and returns the repo-relative
// paths of all `decrypt: age` file resources that host uses.
func HostSecrets(repoDir string) ([]HostSecretSet, error) {
	spec, roles, err := loadAll(repoDir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(spec.Hosts))
	for name := range spec.Hosts {
		names = append(names, name)
	}
	slices.Sort(names)

	out := make([]HostSecretSet, 0, len(names))
	for _, name := range names {
		host := mergeHost(spec.Defaults, spec.Hosts[name])
		roleNames := make([]string, len(host.Roles))
		for i, r := range host.Roles {
			roleNames[i] = r.Name
		}

		var paths []string
		for _, ref := range host.Roles {
			rs, ok := roles[ref.Name]
			if !ok {
				return nil, fmt.Errorf("host %s: role %q is not defined", name, ref.Name)
			}
			roleVars := mergeVars(rs.vars, host.Vars, ref.Vars)
			roleHost := Host{Roles: host.Roles, Vars: roleVars}
			facts := Facts{Host: name, Roles: roleNames, Vars: roleVars}
			got, err := collectSecretPaths(rs.resources, repoDir, rs.dir, roleHost, facts)
			if err != nil {
				return nil, fmt.Errorf("host %s role %s: %w", name, ref.Name, err)
			}
			paths = append(paths, got...)
		}
		hostFacts := Facts{Host: name, Roles: roleNames, Vars: host.Vars}
		got, err := collectSecretPaths(host.Resources, repoDir, repoDir, host, hostFacts)
		if err != nil {
			return nil, fmt.Errorf("host %s: %w", name, err)
		}
		paths = append(paths, got...)
		slices.Sort(paths)
		paths = slices.Compact(paths)

		out = append(out, HostSecretSet{
			Name:      name,
			AgePubkey: strings.TrimSpace(host.AgePubkey),
			Paths:     paths,
		})
	}
	return out, nil
}

func collectSecretPaths(defs []Def, repoDir, baseDir string, host Host, facts Facts) ([]string, error) {
	var paths []string
	for _, def := range defs {
		if def.File == nil || def.File.Source == "" {
			continue
		}
		include, err := included(def.When, host)
		if err != nil {
			return nil, err
		}
		if !include {
			continue
		}
		f := *def.File
		if err := renderFields(def.ID, facts, &f.Source, &f.Decrypt); err != nil {
			return nil, err
		}
		if f.Decrypt != "age" {
			continue
		}
		abs, err := resolveSourcePath(repoDir, baseDir, f.Source)
		if err != nil {
			return nil, err
		}
		prefix := strings.TrimSuffix(filepath.ToSlash(filepath.Clean(repoDir)), "/") + "/"
		paths = append(paths, strings.TrimPrefix(filepath.ToSlash(abs), prefix))
	}
	return paths, nil
}

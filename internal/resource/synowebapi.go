package resource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

const defaultSynoWebAPIBin = "/usr/syno/bin/synowebapi"

// SynoWebAPI declaratively reconciles a Synology DSM API setting via
// synowebapi (get -> deep-compare -> merge -> set).
type SynoWebAPI struct {
	Meta         `yaml:"-"`
	IDField      string         `yaml:"id"`
	API          string         `yaml:"api"`
	Version      int            `yaml:"version"`
	GetMethod    string         `yaml:"get_method"`
	SetMethod    string         `yaml:"set_method"`
	PreserveKeys []string       `yaml:"preserve_keys"`
	Params       map[string]any `yaml:"params"`

	// Bin overrides /usr/syno/bin/synowebapi in tests.
	Bin string `yaml:"-"`
	// Run overrides exec.CommandContext in tests.
	Run func(ctx context.Context, name string, args ...string) ([]byte, error) `yaml:"-"`
}

func (s *SynoWebAPI) ID() string {
	if s.IDField != "" {
		return s.IDField
	}
	return "synowebapi:" + s.API
}

func (s *SynoWebAPI) Phase() Phase { return PhaseExec }

func (s *SynoWebAPI) Validate() error {
	if strings.TrimSpace(s.API) == "" {
		return errors.New("synowebapi: api is required")
	}
	if len(s.Params) == 0 {
		return errors.New("synowebapi: params is required")
	}
	return nil
}

func (s *SynoWebAPI) bin() string {
	if s.Bin != "" {
		return s.Bin
	}
	return defaultSynoWebAPIBin
}

func (s *SynoWebAPI) version() int {
	if s.Version > 0 {
		return s.Version
	}
	return 1
}

func (s *SynoWebAPI) getMethod() string {
	if strings.TrimSpace(s.GetMethod) != "" {
		return s.GetMethod
	}
	return "get"
}

func (s *SynoWebAPI) setMethod() string {
	if strings.TrimSpace(s.SetMethod) != "" {
		return s.SetMethod
	}
	return "set"
}

func (s *SynoWebAPI) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if s.Run != nil {
		return s.Run(ctx, name, args...)
	}
	return exec.CommandContext(ctx, name, args...).CombinedOutput() //nolint:gosec // api/params are declared in managed config
}

type synoResponse struct {
	Success bool           `json:"success"`
	Data    map[string]any `json:"data"`
	Error   any            `json:"error,omitempty"`
}

// parseSynoResponse skips any diagnostic prefix lines emitted by synowebapi
// before the first line starting with '{'.
func parseSynoResponse(raw []byte) (synoResponse, error) {
	lines := strings.Split(string(raw), "\n")
	start := -1
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimLeft(line, " \t"), "{") {
			start = i
			break
		}
	}
	if start < 0 {
		return synoResponse{}, fmt.Errorf("synowebapi: unexpected output (no JSON object): %s", strings.TrimSpace(string(raw)))
	}
	var resp synoResponse
	if err := json.Unmarshal([]byte(strings.Join(lines[start:], "\n")), &resp); err != nil {
		return synoResponse{}, fmt.Errorf("synowebapi: invalid JSON response: %w", err)
	}
	return resp, nil
}

func (s *SynoWebAPI) call(ctx context.Context, method string, params map[string]any) (synoResponse, error) {
	args := []string{
		"--exec",
		"api=" + s.API,
		"version=" + strconv.Itoa(s.version()),
		"method=" + method,
	}
	keys := slices.Sorted(maps.Keys(params))
	for _, k := range keys {
		b, err := json.Marshal(params[k])
		if err != nil {
			return synoResponse{}, fmt.Errorf("synowebapi: marshal param %q: %w", k, err)
		}
		args = append(args, k+"="+string(b))
	}
	out, err := s.run(ctx, s.bin(), args...)
	if err != nil {
		return synoResponse{}, fmt.Errorf("synowebapi: %s %s failed: %w", s.API, method, err)
	}
	resp, err := parseSynoResponse(out)
	if err != nil {
		return synoResponse{}, err
	}
	if !resp.Success {
		return synoResponse{}, fmt.Errorf("synowebapi: %s %s returned success=false (error=%v)", s.API, method, resp.Error)
	}
	return resp, nil
}

// coerceLike converts a templated string value to match the JSON type of the
// current field when possible (for example port: "{{.Vars.port}}" -> 514).
func coerceLike(cur, want any) any {
	ws, ok := want.(string)
	if !ok {
		return want
	}
	switch cur.(type) {
	case float64:
		if n, err := strconv.ParseInt(ws, 10, 64); err == nil {
			return n
		}
		if f, err := strconv.ParseFloat(ws, 64); err == nil {
			return f
		}
	case bool:
		if b, err := strconv.ParseBool(ws); err == nil {
			return b
		}
	}
	return want
}

func normalizeNum(v any) any {
	switch n := v.(type) {
	case int:
		return float64(n)
	case int64:
		return float64(n)
	default:
		return v
	}
}

func valueMatches(cur, want any) bool {
	want = coerceLike(cur, want)
	if wm, ok := want.(map[string]any); ok {
		cm, ok := cur.(map[string]any)
		if !ok {
			return false
		}
		for k, wv := range wm {
			if !valueMatches(cm[k], wv) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(normalizeNum(cur), normalizeNum(want))
}

func mergeParams(cur, want map[string]any, preserveKeys []string) map[string]any {
	out := make(map[string]any)
	for _, k := range preserveKeys {
		if v, ok := cur[k]; ok {
			out[k] = cloneValue(v)
		}
	}
	for k, wv := range want {
		cv := cur[k]
		if wm, ok := wv.(map[string]any); ok {
			base := make(map[string]any)
			if cm, ok := cv.(map[string]any); ok {
				maps.Copy(base, cm)
			}
			for mk, mv := range wm {
				base[mk] = coerceLike(base[mk], mv)
			}
			out[k] = base
			continue
		}
		out[k] = coerceLike(cv, wv)
	}
	return out
}

func cloneValue(v any) any {
	if m, ok := v.(map[string]any); ok {
		cp := make(map[string]any, len(m))
		for k, val := range m {
			cp[k] = cloneValue(val)
		}
		return cp
	}
	return v
}

func driftedKeys(cur, want map[string]any) []string {
	var keys []string
	for _, k := range slices.Sorted(maps.Keys(want)) {
		if !valueMatches(cur[k], want[k]) {
			keys = append(keys, k)
		}
	}
	return keys
}

// Check queries the DSM API via get_method and reports any keys in Params that drift.
func (s *SynoWebAPI) Check(ctx context.Context) (bool, string, error) {
	resp, err := s.call(ctx, s.getMethod(), nil)
	if err != nil {
		return false, "", err
	}
	diff := driftedKeys(resp.Data, s.Params)
	if len(diff) == 0 {
		return false, "", nil
	}
	return true, "drifted keys: " + strings.Join(diff, ", "), nil
}

// Apply fetches the current DSM API state, merges Params onto it (keeping
// PreserveKeys), and calls set_method if any declared key differs.
func (s *SynoWebAPI) Apply(ctx context.Context) (bool, error) {
	resp, err := s.call(ctx, s.getMethod(), nil)
	if err != nil {
		return false, err
	}
	if len(driftedKeys(resp.Data, s.Params)) == 0 {
		return false, nil
	}
	merged := mergeParams(resp.Data, s.Params, s.PreserveKeys)
	if _, err := s.call(ctx, s.setMethod(), merged); err != nil {
		return false, err
	}
	return true, nil
}

package resource_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/dowhaus/gofig/internal/resource"
)

func TestSynoWebAPIBasics(t *testing.T) {
	s := &resource.SynoWebAPI{
		API:    "SYNO.LogCenter.Client",
		Params: map[string]any{"enable": true},
	}
	if s.ID() != "synowebapi:SYNO.LogCenter.Client" {
		t.Fatalf("ID() = %q", s.ID())
	}
	s.IDField = "syno-syslog"
	if s.ID() != "syno-syslog" {
		t.Fatalf("ID() = %q", s.ID())
	}
	if s.Phase() != resource.PhaseExec {
		t.Fatalf("Phase() = %v, want PhaseExec", s.Phase())
	}
	if err := s.Validate(); err != nil {
		t.Fatalf("Validate() = %v", err)
	}
	if err := (&resource.SynoWebAPI{Params: map[string]any{"a": 1}}).Validate(); err == nil {
		t.Fatal("expected error for missing api")
	}
	if err := (&resource.SynoWebAPI{API: "SYNO.Test"}).Validate(); err == nil {
		t.Fatal("expected error for missing params")
	}
}

func TestSynoWebAPICheckAndApply(t *testing.T) {
	var setArgs []string
	curResp := "WARNING: diagnostic prefix line\n" +
		`{"success":true,"data":{"enable":false,"server":"old.local","port":514,"ssl":false,"level_filter":"error","app_filter":{"Disk":false,"System":true},"pkg_filter":{"Docker":true},"extra_ignored":"x"}}`

	s := &resource.SynoWebAPI{
		API:          "SYNO.LogCenter.Client",
		Version:      2,
		GetMethod:    "get",
		SetMethod:    "set",
		PreserveKeys: []string{"level_filter", "app_filter", "pkg_filter", "absent_key"},
		Bin:          "/fake/synowebapi",
		Params: map[string]any{
			"enable":     true,
			"server":     "syslog.dowhaus.com",
			"port":       "514",
			"ssl":        "false",
			"app_filter": map[string]any{"Disk": true},
			"count":      3,
			"big":        int64(4),
		},
		Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
			if name != "/fake/synowebapi" {
				return nil, errors.New("unexpected bin")
			}
			if slices.Contains(args, "method=set") {
				setArgs = append([]string(nil), args...)
				return []byte(`{"success":true}`), nil
			}
			return []byte(curResp), nil
		},
	}

	drifted, detail, err := s.Check(context.Background())
	if err != nil || !drifted {
		t.Fatalf("Check() = (%v, %q, %v), want drifted", drifted, detail, err)
	}
	if !strings.Contains(detail, "app_filter") || !strings.Contains(detail, "enable") || !strings.Contains(detail, "server") {
		t.Fatalf("unexpected detail: %q", detail)
	}

	changed, err := s.Apply(context.Background())
	if err != nil || !changed {
		t.Fatalf("Apply() = (%v, %v), want true, nil", changed, err)
	}
	joined := strings.Join(setArgs, " ")
	if !strings.Contains(joined, `app_filter={"Disk":true,"System":true}`) ||
		!strings.Contains(joined, `level_filter="error"`) ||
		!strings.Contains(joined, `port=514`) ||
		!strings.Contains(joined, `ssl=false`) ||
		strings.Contains(joined, "extra_ignored") {
		t.Fatalf("unexpected set args: %s", joined)
	}

	// Clean state when current matches desired (including nested map & coerced float/bool).
	sClean := &resource.SynoWebAPI{
		API: "SYNO.LogCenter.Client",
		Params: map[string]any{
			"enable":     true,
			"port":       "514",
			"ratio":      "1.5",
			"ssl":        "false",
			"app_filter": map[string]any{"Disk": true},
			"count":      3,
			"big":        int64(4),
		},
		Run: func(_ context.Context, _ string, _ ...string) ([]byte, error) {
			return []byte(`{"success":true,"data":{"enable":true,"port":514,"ratio":1.5,"ssl":false,"app_filter":{"Disk":true,"System":true},"count":3,"big":4}}`), nil
		},
	}
	drifted, detail, err = sClean.Check(context.Background())
	if err != nil || drifted || detail != "" {
		t.Fatalf("Check(clean) = (%v, %q, %v), want clean", drifted, detail, err)
	}
	changed, err = sClean.Apply(context.Background())
	if err != nil || changed {
		t.Fatalf("Apply(clean) = (%v, %v), want false, nil", changed, err)
	}
}

func TestSynoWebAPIErrorsAndEdgeCases(t *testing.T) {
	ctx := context.Background()

	// Default bin path & exec error.
	sExec := &resource.SynoWebAPI{
		API:    "SYNO.Test",
		Params: map[string]any{"a": 1},
		Run: func(_ context.Context, name string, _ ...string) ([]byte, error) {
			if name != "/usr/syno/bin/synowebapi" {
				return nil, errors.New("wrong default bin")
			}
			return nil, errors.New("exec boom")
		},
	}
	if _, _, err := sExec.Check(ctx); err == nil {
		t.Fatal("expected exec error on Check")
	}
	if _, err := sExec.Apply(ctx); err == nil {
		t.Fatal("expected exec error on Apply")
	}

	// Unmarshalable param value.
	sMarshal := &resource.SynoWebAPI{
		API:    "SYNO.Test",
		Params: map[string]any{"bad": func() {}},
		Run: func(_ context.Context, _ string, _ ...string) ([]byte, error) {
			return []byte(`{"success":true,"data":{}}`), nil
		},
	}
	if _, err := sMarshal.Apply(ctx); err == nil {
		t.Fatal("expected marshal error")
	}

	// Output without JSON object.
	sNoJSON := &resource.SynoWebAPI{
		API:    "SYNO.Test",
		Params: map[string]any{"a": 1},
		Run: func(_ context.Context, _ string, _ ...string) ([]byte, error) {
			return []byte("no json here"), nil
		},
	}
	if _, _, err := sNoJSON.Check(ctx); err == nil {
		t.Fatal("expected no-JSON error")
	}

	// Invalid JSON object.
	sBadJSON := &resource.SynoWebAPI{
		API:    "SYNO.Test",
		Params: map[string]any{"a": 1},
		Run: func(_ context.Context, _ string, _ ...string) ([]byte, error) {
			return []byte("{bad json"), nil
		},
	}
	if _, _, err := sBadJSON.Check(ctx); err == nil {
		t.Fatal("expected bad-JSON error")
	}

	// success=false on get and on set.
	sGetFail := &resource.SynoWebAPI{
		API:    "SYNO.Test",
		Params: map[string]any{"a": 1},
		Run: func(_ context.Context, _ string, _ ...string) ([]byte, error) {
			return []byte(`{"success":false,"error":{"code":101}}`), nil
		},
	}
	if _, _, err := sGetFail.Check(ctx); err == nil {
		t.Fatal("expected get success=false error")
	}

	sSetFail := &resource.SynoWebAPI{
		API:    "SYNO.Test",
		Params: map[string]any{"a": 1, "nested": map[string]any{"k": "v"}},
		Run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
			if slices.Contains(args, "method=set") {
				return []byte(`{"success":false,"error":{"code":102}}`), nil
			}
			return []byte(`{"success":true,"data":{"a":0,"nested":"not-a-map"}}`), nil
		},
	}
	if _, err := sSetFail.Apply(ctx); err == nil {
		t.Fatal("expected set success=false error")
	}
	// Trigger default Run path (binary won't exist in test env).
	sDefaultRun := &resource.SynoWebAPI{
		API:    "SYNO.Test",
		Bin:    "/nonexistent/synowebapi",
		Params: map[string]any{"a": 1},
	}
	if _, _, err := sDefaultRun.Check(ctx); err == nil {
		t.Fatal("expected default Run error")
	}

	// Cover cloneValue on nested map.
	sClone := &resource.SynoWebAPI{
		API:          "SYNO.Test",
		PreserveKeys: []string{"nested"},
		Params:       map[string]any{"a": 1},
		Run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
			if slices.Contains(args, "method=set") {
				return []byte(`{"success":true}`), nil
			}
			return []byte(`{"success":true,"data":{"a":0,"nested":{"x":{"y":1}}}}`), nil
		},
	}
	if changed, err := sClone.Apply(ctx); err != nil || !changed {
		t.Fatalf("Apply(clone) = (%v, %v)", changed, err)
	}
}

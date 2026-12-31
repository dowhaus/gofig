package hacall_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dowhaus/gofig/internal/hacall"
	"github.com/dowhaus/gofig/internal/hasync/ha"
)

type fakeClient struct {
	ha.Client
	calls    []string
	data     []map[string]any
	errs     map[string]error
	closeErr error
}

func (f *fakeClient) CallService(_ context.Context, domain, service string, data map[string]any) error {
	name := domain + "." + service
	f.calls = append(f.calls, name)
	f.data = append(f.data, data)
	return f.errs[name]
}

func (f *fakeClient) Close() error { return f.closeErr }

func noEnv(string) string { return "" }

func writeEnv(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "hass.env")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRunCallsServicesInOrder(t *testing.T) {
	env := writeEnv(t, "HASS_URL=http://ha.local:8123\nHASS_TOKEN=tok\n")
	fc := &fakeClient{closeErr: errors.New("close err")}
	err := hacall.Run(context.Background(), hacall.Options{
		EnvFile:  env,
		Services: []string{"input_text.set_value", " automation.reload "},
		Data:     []string{"entity_id=input_text.wall_panel_rev", "value=1767000000", "flag=true", "name=plain text"},
		Update:   true,
		Getenv:   noEnv,
		NewClient: func(u, tok string) (ha.Client, error) {
			if u != "http://ha.local:8123" || tok != "tok" {
				return nil, fmt.Errorf("unexpected creds %q %q", u, tok)
			}
			return fc, nil
		},
	})
	if err != nil {
		t.Fatalf("Run() = %v", err)
	}
	if strings.Join(fc.calls, ",") != "input_text.set_value,automation.reload" {
		t.Fatalf("calls = %v", fc.calls)
	}
	d := fc.data[0]
	if d["entity_id"] != "input_text.wall_panel_rev" || d["value"] != float64(1767000000) || d["flag"] != true || d["name"] != "plain text" {
		t.Fatalf("data = %#v", d)
	}
}

func TestRunDryRunAndValidation(t *testing.T) {
	ctx := context.Background()
	newClient := func(string, string) (ha.Client, error) { return nil, errors.New("must not connect") }

	if err := hacall.Run(ctx, hacall.Options{Services: []string{"automation.reload"}, NewClient: newClient}); err != nil {
		t.Fatalf("dry-run Run() = %v", err)
	}
	for _, opts := range []hacall.Options{
		{},
		{Services: []string{"noservice"}},
		{Services: []string{".reload"}},
		{Services: []string{"automation.reload"}, Data: []string{"novalue"}},
		{Services: []string{"automation.reload"}, Data: []string{"=v"}},
	} {
		opts.NewClient = newClient
		if err := hacall.Run(ctx, opts); err == nil {
			t.Fatalf("expected validation error for %+v", opts)
		}
	}
}

func TestRunCredentialsAndErrors(t *testing.T) {
	ctx := context.Background()
	base := hacall.Options{Services: []string{"automation.reload"}, Update: true, Getenv: noEnv}

	// Missing creds: skip by default, fail when strict.
	skip := base
	skip.NewClient = func(string, string) (ha.Client, error) { return nil, errors.New("must not connect") }
	if err := hacall.Run(ctx, skip); err != nil {
		t.Fatalf("skip Run() = %v", err)
	}
	strict := skip
	strict.Strict = true
	if err := hacall.Run(ctx, strict); err == nil {
		t.Fatal("expected strict missing-creds error")
	}

	// Unreadable env file.
	badEnv := base
	badEnv.EnvFile = t.TempDir()
	if err := hacall.Run(ctx, badEnv); err == nil {
		t.Fatal("expected env file error")
	}

	// Creds from the process environment; client constructor error.
	fromEnv := base
	fromEnv.Getenv = func(k string) string {
		return map[string]string{"HASS_URL": "http://ha.local:8123", "HASS_TOKEN": "tok"}[k]
	}
	clientErr := fromEnv
	clientErr.NewClient = func(string, string) (ha.Client, error) { return nil, errors.New("dial boom") }
	if err := hacall.Run(ctx, clientErr); err == nil {
		t.Fatal("expected client error")
	}

	// Default client rejects an invalid URL.
	defaultClient := base
	defaultClient.Getenv = func(k string) string {
		return map[string]string{"HASS_URL": "://bad", "HASS_TOKEN": "tok"}[k]
	}
	if err := hacall.Run(ctx, defaultClient); err == nil {
		t.Fatal("expected default client error")
	}

	// Service failure stops the run.
	fc := &fakeClient{errs: map[string]error{"automation.reload": errors.New("500")}}
	failing := fromEnv
	failing.Services = []string{"automation.reload", "script.reload"}
	failing.NewClient = func(string, string) (ha.Client, error) { return fc, nil }
	if err := hacall.Run(ctx, failing); err == nil || len(fc.calls) != 1 {
		t.Fatalf("Run() = %v calls=%v, want error after first call", err, fc.calls)
	}

	// Restart/stop tolerate the connection dropping; other EOFs do not.
	for _, svc := range []string{"homeassistant.restart", "homeassistant.stop"} {
		fc := &fakeClient{errs: map[string]error{svc: fmt.Errorf("post: %w", io.EOF)}}
		ok := fromEnv
		ok.Services = []string{svc}
		ok.NewClient = func(string, string) (ha.Client, error) { return fc, nil }
		if err := hacall.Run(ctx, ok); err != nil {
			t.Fatalf("%s Run() = %v, want nil", svc, err)
		}
	}
	for _, tc := range []struct {
		svc string
		err error
	}{
		{"homeassistant.restart", errors.New("401")},
		{"homeassistant.reload_all", io.ErrUnexpectedEOF},
		{"automation.reload", io.EOF},
	} {
		fc := &fakeClient{errs: map[string]error{tc.svc: tc.err}}
		bad := fromEnv
		bad.Services = []string{tc.svc}
		bad.NewClient = func(string, string) (ha.Client, error) { return fc, nil }
		if err := hacall.Run(ctx, bad); err == nil {
			t.Fatalf("%s with %v: expected error", tc.svc, tc.err)
		}
	}
}

package resource_test

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/dowhaus/gofig/internal/resource"
)

func exitError() error {
	return exec.Command("false").Run()
}

// statusRunner answers systemctl status calls with the configured results.
func statusRunner(active, enabled bool, fail string) func(context.Context, ...string) ([]byte, error) {
	return func(_ context.Context, args ...string) ([]byte, error) {
		if len(args) == 0 {
			return nil, errors.New("missing args")
		}
		if args[0] == fail {
			return []byte("boom"), errors.New("systemctl failed")
		}
		switch args[0] {
		case "is-active":
			if active {
				return nil, nil
			}
			return nil, exitError()
		case "is-enabled":
			if enabled {
				return nil, nil
			}
			return nil, exitError()
		}
		return nil, errors.New("unexpected args")
	}
}

func TestServiceIDAndValidate(t *testing.T) {
	s := &resource.Service{Name: "sshd"}
	if s.ID() != "service:sshd" {
		t.Fatalf("ID = %q", s.ID())
	}
	if s.Phase() != resource.PhaseServices {
		t.Fatalf("Phase = %v", s.Phase())
	}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (&resource.Service{}).Validate(); err == nil {
		t.Fatal("expected a name error")
	}
	named := &resource.Service{IDField: "ssh", Name: "sshd"}
	if named.ID() != "ssh" {
		t.Fatalf("ID = %q", named.ID())
	}
}

func TestServiceCheckStates(t *testing.T) {
	ctx := context.Background()

	s := &resource.Service{Name: "sshd", Run: statusRunner(true, true, "")}
	if drift, _, err := s.Check(ctx); err != nil || drift {
		t.Fatalf("healthy service: drift=%v err=%v", drift, err)
	}

	s = &resource.Service{Name: "sshd", Run: statusRunner(false, true, "")}
	if drift, detail, err := s.Check(ctx); err != nil || !drift || detail != "not active" {
		t.Fatalf("inactive service: drift=%v detail=%q err=%v", drift, detail, err)
	}

	s = &resource.Service{Name: "sshd", Run: statusRunner(true, false, "")}
	if drift, detail, err := s.Check(ctx); err != nil || !drift || detail != "not enabled" {
		t.Fatalf("disabled service: drift=%v detail=%q err=%v", drift, detail, err)
	}

	s = &resource.Service{Name: "sshd", Run: statusRunner(true, true, "is-active")}
	if _, _, err := s.Check(ctx); err == nil {
		t.Fatal("expected an is-active error")
	}

	s = &resource.Service{Name: "sshd", Run: statusRunner(true, true, "is-enabled")}
	if _, _, err := s.Check(ctx); err == nil {
		t.Fatal("expected an is-enabled error")
	}
}

func TestServiceApply(t *testing.T) {
	var got []string
	s := &resource.Service{Name: "sshd", Run: func(_ context.Context, args ...string) ([]byte, error) {
		got = args
		return nil, nil
	}}
	changed, err := s.Apply(context.Background())
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if strings.Join(got, " ") != "enable --now sshd" {
		t.Fatalf("args = %v", got)
	}

	s = &resource.Service{Name: "sshd", Run: func(context.Context, ...string) ([]byte, error) {
		return []byte("bad unit"), errors.New("exit status 1")
	}}
	changed, err = s.Apply(context.Background())
	if err == nil || changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if !strings.Contains(err.Error(), "bad unit") {
		t.Fatalf("missing output in %q", err)
	}
}

func TestServiceDefaultRunner(t *testing.T) {
	// Exercise the production command path. The result depends on the host, so
	// only ensure it does not panic.
	_, _, _ = (&resource.Service{Name: "gofig-no-such-unit"}).Check(context.Background())
	_, _ = (&resource.Service{Name: "gofig-no-such-unit"}).Apply(context.Background())
}

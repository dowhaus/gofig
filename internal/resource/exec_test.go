package resource_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dowhaus/gofig/internal/resource"
)

func TestExecIDAndValidateBranches(t *testing.T) {
	e := &resource.Exec{}
	if e.ID() != "exec:" {
		t.Fatalf("ID = %q", e.ID())
	}
	if e.Phase() != resource.PhaseExec {
		t.Fatalf("Phase = %v", e.Phase())
	}
	if err := e.Validate(); err == nil {
		t.Fatal("expected a command error")
	}
	named := &resource.Exec{IDField: "update", Command: "true", OnlyIf: "true"}
	if named.ID() != "update" {
		t.Fatalf("ID = %q", named.ID())
	}
	if err := named.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (&resource.Exec{Command: "true", OnlyIf: "true", Unless: "true"}).Validate(); err == nil {
		t.Fatal("expected a multiple-guard error")
	}
	if err := (&resource.Exec{Command: "true", Unless: "false"}).Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (&resource.Exec{Command: "true", Creates: "/tmp/x"}).Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestExecCreatesGuard(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "created")
	e := &resource.Exec{Command: "true", Creates: marker}
	if drift, detail, err := e.Check(context.Background()); err != nil || !drift || detail != "creates path absent" {
		t.Fatalf("drift=%v detail=%q err=%v", drift, detail, err)
	}
	if err := os.WriteFile(marker, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if drift, _, err := e.Check(context.Background()); err != nil || drift {
		t.Fatalf("drift=%v err=%v", drift, err)
	}

	bad := &resource.Exec{Command: "true", Creates: "/dev/null/nope"}
	if _, _, err := bad.Check(context.Background()); err == nil {
		t.Fatal("expected a stat error")
	}
}

func TestExecUnlessGuard(t *testing.T) {
	ctx := context.Background()
	e := &resource.Exec{Command: "true", Unless: "false"}
	if drift, detail, err := e.Check(ctx); err != nil || !drift || detail != "unless false" {
		t.Fatalf("drift=%v detail=%q err=%v", drift, detail, err)
	}
	e = &resource.Exec{Command: "true", Unless: "true"}
	if drift, _, err := e.Check(ctx); err != nil || drift {
		t.Fatalf("drift=%v err=%v", drift, err)
	}
}

func TestExecOnlyIfFalseIsClean(t *testing.T) {
	e := &resource.Exec{Command: "true", OnlyIf: "false"}
	if drift, _, err := e.Check(context.Background()); err != nil || drift {
		t.Fatalf("drift=%v err=%v", drift, err)
	}
}

func TestExecConditionErrorsPropagate(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	e := &resource.Exec{Command: "true", OnlyIf: "true"}
	if _, _, err := e.Check(ctx); err == nil {
		t.Fatal("expected a cancelled condition error")
	}
	e = &resource.Exec{Command: "true", Unless: "true"}
	if _, _, err := e.Check(ctx); err == nil {
		t.Fatal("expected a cancelled unless error")
	}
}

func TestExecApplyFailureIncludesOutput(t *testing.T) {
	e := &resource.Exec{Command: "echo broken >&2; exit 7", OnlyIf: "true"}
	changed, err := e.Apply(context.Background())
	if err == nil || changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if !strings.Contains(err.Error(), "broken") {
		t.Fatalf("missing output in %q", err)
	}
}

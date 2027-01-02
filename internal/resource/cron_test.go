package resource_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dowhaus/gofig/internal/bucket"
	"github.com/dowhaus/gofig/internal/resource"
)

func TestCronValidateAndMetadata(t *testing.T) {
	bad := []*resource.Cron{
		{},
		{Name: "has.dot", Schedule: "* * * * *", Command: "true"},
		{Name: "has/slash", Schedule: "* * * * *", Command: "true"},
		{Name: "ok", State: "weird", Schedule: "* * * * *", Command: "true"},
		{Name: "ok", Schedule: "bad", Command: "true"},
		{Name: "ok", Schedule: "* * * *", Command: "true"},
		{Name: "ok", Schedule: "* * * * *", Command: "   "},
		{Name: "ok", Schedule: "* * * * *", Command: "true", Jitter: -1},
		{Name: "ok", Schedule: "* * * * *", Command: "true", Env: map[string]string{"BAD=KEY": "1"}},
	}
	for i, c := range bad {
		if err := c.Validate(); err == nil {
			t.Fatalf("case %d: expected validate error for %+v", i, c)
		}
	}

	c := &resource.Cron{Name: "my-job_1", Schedule: "@daily", Command: "/usr/local/bin/job"}
	if err := c.Validate(); err != nil {
		t.Fatalf("validate macro: %v", err)
	}
	if c.ID() != "cron:my-job_1" {
		t.Fatalf("ID = %q", c.ID())
	}
	c.IDField = "daily-job"
	if c.ID() != "daily-job" {
		t.Fatalf("custom ID = %q", c.ID())
	}
	if c.Phase() != resource.PhaseFiles {
		t.Fatalf("Phase = %v", c.Phase())
	}
	if err := (&resource.Cron{Name: "old-job", State: "absent"}).Validate(); err != nil {
		t.Fatalf("absent validate: %v", err)
	}
}

func TestCronCheckApplyDiffBackupAndAbsent(t *testing.T) {
	ctx := context.Background()
	cronDir := t.TempDir()

	c := &resource.Cron{
		Name:     "calsyncer",
		Schedule: "*/30 * * * *",
		MailTo:   "ops@example.com",
		Lock:     "/run/calsyncer.lock",
		Jitter:   299,
		Env:      map[string]string{"B_VAR": "2", "A_VAR": "1"},
		Command:  "/usr/local/bin/calsyncer --update",
		Dir:      cronDir,
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	drifted, _, err := c.Check(ctx)
	if err != nil || !drifted {
		t.Fatalf("initial check: drifted=%v err=%v", drifted, err)
	}
	diff, err := c.Diff(ctx)
	if err != nil || !strings.Contains(diff, "A_VAR=1") || !strings.Contains(diff, "flock -n /run/calsyncer.lock") {
		t.Fatalf("unexpected diff:\n%s (err=%v)", diff, err)
	}
	if changed, err := c.Apply(ctx); err != nil || !changed {
		t.Fatalf("apply: changed=%v err=%v", changed, err)
	}
	if drifted, _, err := c.Check(ctx); err != nil || drifted {
		t.Fatalf("clean check: drifted=%v err=%v", drifted, err)
	}

	raw, err := os.ReadFile(filepath.Join(cronDir, "calsyncer"))
	if err != nil {
		t.Fatal(err)
	}
	want := "# Managed by gofig. Do not edit by hand.\n" +
		"SHELL=/bin/sh\n" +
		"PATH=/usr/local/sbin:/usr/local/bin:/sbin:/bin:/usr/sbin:/usr/bin\n" +
		"MAILTO=ops@example.com\n" +
		"A_VAR=1\n" +
		"B_VAR=2\n\n" +
		"*/30 * * * * root sleep $(shuf -i 0-299 -n 1) && flock -n /run/calsyncer.lock /usr/local/bin/calsyncer --update\n"
	if string(raw) != want {
		t.Fatalf("rendered cron:\n%s\nwant:\n%s", raw, want)
	}

	// Backup saves the file to filebucket.
	b, err := bucket.New(filepath.Join(t.TempDir(), "bucket"))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Backup(b, "run-1"); err != nil {
		t.Fatal(err)
	}
	entries, err := b.List()
	if err != nil || len(entries) != 1 {
		t.Fatalf("bucket entries = %+v, err = %v", entries, err)
	}

	// State absent removes cron file.
	cAbs := &resource.Cron{Name: "calsyncer", State: "absent", Dir: cronDir}
	if drifted, _, err := cAbs.Check(ctx); err != nil || !drifted {
		t.Fatalf("absent check: drifted=%v err=%v", drifted, err)
	}
	if changed, err := cAbs.Apply(ctx); err != nil || !changed {
		t.Fatalf("absent apply: changed=%v err=%v", changed, err)
	}
	if drifted, _, err := cAbs.Check(ctx); err != nil || drifted {
		t.Fatalf("absent clean: drifted=%v err=%v", drifted, err)
	}

	// Exercise default /etc/cron.d path in read-only Check.
	_, _, _ = (&resource.Cron{Name: "gofig-nonexistent-test-job", State: "absent"}).Check(ctx)
}

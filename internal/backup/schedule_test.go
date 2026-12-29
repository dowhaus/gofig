package backup_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dowhaus/gofig/internal/backup"
)

func TestScheduleValidation(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		schedule string
		maxDelay time.Duration
		want     string
	}{
		{name: "negative max_delay", schedule: "15 11 * * *", maxDelay: -time.Minute, want: "max_delay must be >= 0"},
		{name: "max_delay without schedule", schedule: "", maxDelay: time.Hour, want: "max_delay requires schedule"},
		{name: "wrong field count", schedule: "15 11 * *", want: "expected 5 cron fields"},
		{name: "empty list item", schedule: "15,,30 11 * * *", want: "empty list item"},
		{name: "invalid step", schedule: "*/0 11 * * *", want: "invalid step"},
		{name: "non-numeric step", schedule: "*/x 11 * * *", want: "invalid step"},
		{name: "invalid range start", schedule: "a-5 11 * * *", want: "invalid range start"},
		{name: "invalid range end", schedule: "1-b 11 * * *", want: "invalid range end"},
		{name: "invalid value", schedule: "abc 11 * * *", want: "invalid value"},
		{name: "minute out of range", schedule: "60 11 * * *", want: "out of range"},
		{name: "hour out of range", schedule: "15 25 * * *", want: "out of range"},
		{name: "dom out of range", schedule: "15 11 0 * *", want: "out of range"},
		{name: "month out of range", schedule: "15 11 * 13 *", want: "out of range"},
		{name: "dow out of range", schedule: "15 11 * * 8", want: "out of range"},
		{name: "valid complex cron", schedule: "0,30 1-5/2 1-15 * 0,7", maxDelay: time.Hour, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := (backup.Spec{
				Dest: "/d",
				Targets: []backup.Target{{
					Name:     "t",
					Archive:  "t.tar.gz",
					Dir:      "/x",
					Schedule: tc.schedule,
					MaxDelay: tc.maxDelay,
				}},
			}).Validate()
			if tc.want == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("got %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestScheduleDelayAndMaxDelay(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "settings.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(root, "dest")
	nowTime := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	// 1. Due + no archive + delay_if exits 0 (playing) -> delayed (exit 0, no prune).
	sum := newFakeSummary()
	delayActive := fakeCmd{runFn: func(_ context.Context, _ string, _ ...string) ([]byte, error) {
		return nil, nil // exit 0 -> delay
	}}
	res, err := backup.New(
		backup.WithUpdate(true),
		backup.WithSummary(sum),
		backup.WithCommandRunner(delayActive),
		backup.WithClock(fixedClock(nowTime)),
	).Run(context.Background(), backup.Spec{
		Dest:     dest,
		KeepDays: 14,
		Targets: []backup.Target{{
			Name:     "ma",
			Archive:  "ma.tar.gz",
			Dir:      dataDir,
			Schedule: "15 11 * * *",
			DelayIf:  "is-playing",
			MaxDelay: 6 * time.Hour,
		}},
	}, "")
	if err != nil {
		t.Fatalf("delayed backup should exit 0: %v", err)
	}
	if res.Delayed != 1 || res.Succeeded != 0 || res.Saved != 0 {
		t.Fatalf("unexpected delayed result: %+v", res)
	}
	if got := sum.fields["prune"]; got != "skipped due to delayed target(s)" {
		t.Fatalf("prune field = %v, want skipped due to delayed target(s)", got)
	}

	// 2. Dry-run when delayed.
	drySum := newFakeSummary()
	dryRes, err := backup.New(
		backup.WithSummary(drySum),
		backup.WithCommandRunner(delayActive),
		backup.WithClock(fixedClock(nowTime)),
	).Run(context.Background(), backup.Spec{
		Dest: dest,
		Targets: []backup.Target{{
			Name:     "ma",
			Archive:  "ma.tar.gz",
			Dir:      dataDir,
			Schedule: "15 11 * * *",
			DelayIf:  "is-playing",
			MaxDelay: 6 * time.Hour,
		}},
	}, "")
	if err != nil || dryRes.Delayed != 1 {
		t.Fatalf("dry delayed: res=%+v err=%v", dryRes, err)
	}

	// 3. Due + delay_if exits 0 + max_delay exceeded (12:00 -> 17:30 is > 6h past 11:15) -> forced with warning.
	forcedTime := time.Date(2026, 12, 29, 17, 30, 0, 0, time.UTC)
	forceSum := newFakeSummary()
	forceRes, err := backup.New(
		backup.WithUpdate(true),
		backup.WithSummary(forceSum),
		backup.WithCommandRunner(delayActive),
		backup.WithClock(fixedClock(forcedTime)),
	).Run(context.Background(), backup.Spec{
		Dest: dest,
		Targets: []backup.Target{{
			Name:     "ma",
			Archive:  "ma.tar.gz",
			Dir:      dataDir,
			Schedule: "15 11 * * *",
			DelayIf:  "is-playing",
			MaxDelay: 6 * time.Hour,
		}},
	}, "")
	if err != nil || forceRes.Succeeded != 1 {
		t.Fatalf("forced backup: res=%+v err=%v", forceRes, err)
	}
	if len(forceSum.warnings) == 0 || !strings.Contains(forceSum.warnings[0], "exceeded max_delay") {
		t.Fatalf("expected max_delay warning, got %v", forceSum.warnings)
	}

	// 4. Dry-run when max_delay exceeded emits warning and plans backup.
	dryForceSum := newFakeSummary()
	otherDest := filepath.Join(root, "dest-other")
	if _, err := backup.New(
		backup.WithSummary(dryForceSum),
		backup.WithCommandRunner(delayActive),
		backup.WithClock(fixedClock(forcedTime)),
	).Run(context.Background(), backup.Spec{
		Dest: otherDest,
		Targets: []backup.Target{{
			Name:     "ma",
			Archive:  "ma.tar.gz",
			Dir:      dataDir,
			Schedule: "15 11 * * *",
			DelayIf:  "is-playing",
			MaxDelay: 6 * time.Hour,
		}},
	}, ""); err != nil {
		t.Fatalf("dry forced backup: %v", err)
	}
	if len(dryForceSum.warnings) == 0 {
		t.Fatal("expected dry-run max_delay warning")
	}

	// 5. Already backed up for this window -> skipped (both real and dry run).
	// Also put a non-dated dir and a missing archive dir to cover latestArchiveModTime branches.
	if err := os.WriteFile(filepath.Join(dest, "README.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dest, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dest, "2026-12-28"), 0o755); err != nil {
		t.Fatal(err)
	}
	archivePath := filepath.Join(dest, "2026-12-29", "ma.tar.gz")
	if err := os.Chtimes(archivePath, forcedTime, forcedTime); err != nil {
		t.Fatal(err)
	}
	skipRes, err := backup.New(
		backup.WithUpdate(true),
		backup.WithClock(fixedClock(forcedTime.Add(30*time.Minute))),
	).Run(context.Background(), backup.Spec{
		Dest: dest,
		Targets: []backup.Target{{
			Name:     "ma",
			Archive:  "ma.tar.gz",
			Dir:      dataDir,
			Schedule: "15 11 * * *",
		}},
	}, "")
	if err != nil || skipRes.Skipped != 1 {
		t.Fatalf("expected skipped: res=%+v err=%v", skipRes, err)
	}
	drySkipRes, err := backup.New(
		backup.WithClock(fixedClock(forcedTime.Add(30*time.Minute))),
	).Run(context.Background(), backup.Spec{
		Dest: dest,
		Targets: []backup.Target{{
			Name:     "ma",
			Archive:  "ma.tar.gz",
			Dir:      dataDir,
			Schedule: "15 11 * * *",
		}},
	}, "")
	if err != nil || drySkipRes.Skipped != 1 {
		t.Fatalf("expected dry skipped: res=%+v err=%v", drySkipRes, err)
	}

	// 6. Unmatchable schedule (Feb 31) skips cleanly.
	unmatchRes, err := backup.New(
		backup.WithUpdate(true),
		backup.WithClock(fixedClock(nowTime)),
	).Run(context.Background(), backup.Spec{
		Dest: dest,
		Targets: []backup.Target{{
			Name:     "never",
			Archive:  "never.tar.gz",
			Dir:      dataDir,
			Schedule: "0 0 31 2 *",
		}},
	}, "")
	if err != nil || unmatchRes.Skipped != 1 {
		t.Fatalf("expected unmatchable skipped: res=%+v err=%v", unmatchRes, err)
	}

	// 7. Dest is a regular file -> latestArchiveModTime error in both real and dry runs.
	fileDest := filepath.Join(root, "file-dest")
	if err := os.WriteFile(fileDest, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := backup.New(backup.WithUpdate(true), backup.WithClock(fixedClock(nowTime))).Run(context.Background(), backup.Spec{
		Dest:    fileDest,
		Targets: []backup.Target{{Name: "ma", Archive: "ma.tar.gz", Dir: dataDir, Schedule: "15 11 * * *"}},
	}, ""); err == nil {
		t.Fatal("expected latestArchiveModTime error on file dest")
	}
	if _, err := backup.New(backup.WithClock(fixedClock(nowTime))).Run(context.Background(), backup.Spec{
		Dest:    fileDest,
		Targets: []backup.Target{{Name: "ma", Archive: "ma.tar.gz", Dir: dataDir, Schedule: "15 11 * * *"}},
	}, ""); err == nil {
		t.Fatal("expected dry-run latestArchiveModTime error on file dest")
	}

	// 8. Unreadable dated directory -> os.Stat permission error in latestArchiveModTime.
	permDest := filepath.Join(root, "perm-dest")
	lockedDay := filepath.Join(permDest, "2026-12-29")
	if err := os.MkdirAll(lockedDay, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(lockedDay, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(lockedDay, 0o700) })
	if _, err := backup.New(backup.WithClock(fixedClock(nowTime))).Run(context.Background(), backup.Spec{
		Dest:    permDest,
		Targets: []backup.Target{{Name: "ma", Archive: "ma.tar.gz", Dir: dataDir, Schedule: "15 11 * * *"}},
	}, ""); err == nil {
		t.Fatal("expected stat permission error on locked dated dir")
	}
}

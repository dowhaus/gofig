package resource_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dowhaus/gofig/internal/bucket"
	"github.com/dowhaus/gofig/internal/resource"
)

func TestFileAbsentAndLinkAndPrefix(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	// IDPrefix.
	tmpl := &resource.File{Path: "/etc/a", IDPrefix: "template:"}
	if tmpl.ID() != "template:/etc/a" {
		t.Fatalf("ID = %q", tmpl.ID())
	}

	// Validation errors for state/link combinations.
	for _, f := range []*resource.File{
		{Path: "/tmp/x", State: "invalid"},
		{Path: "/tmp/x", State: "absent", Content: "hi"},
		{Path: "/tmp/x", State: "absent", Link: "/tmp/y"},
		{Path: "/tmp/x", Link: "/tmp/y", Content: "hi"},
		{Path: "/tmp/x", Link: "/tmp/y", Source: "s"},
	} {
		if err := f.Validate(); err == nil {
			t.Fatalf("expected validate error for %+v", f)
		}
	}
	if err := (&resource.File{Path: "/tmp/x", State: "absent"}).Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (&resource.File{Path: "/tmp/x", Link: "/tmp/y"}).Validate(); err != nil {
		t.Fatal(err)
	}

	// File state: absent lifecycle (missing -> clean; existing -> drift/diff/apply/reload).
	p := filepath.Join(dir, "remove-me")
	marker := filepath.Join(dir, "reloaded")
	fAbs := &resource.File{Path: p, State: "absent", Reload: "touch " + marker}
	if drifted, _, err := fAbs.Check(ctx); err != nil || drifted {
		t.Fatalf("missing absent check: drifted=%v err=%v", drifted, err)
	}
	if diff, err := fAbs.Diff(ctx); err != nil || diff != "" {
		t.Fatalf("missing absent diff: %q err=%v", diff, err)
	}
	if changed, err := fAbs.Apply(ctx); err != nil || changed {
		t.Fatalf("missing absent apply: changed=%v err=%v", changed, err)
	}

	if err := os.WriteFile(p, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if drifted, detail, err := fAbs.Check(ctx); err != nil || !drifted || !strings.Contains(detail, "exists") {
		t.Fatalf("existing absent check: drifted=%v detail=%q err=%v", drifted, detail, err)
	}
	if diff, err := fAbs.Diff(ctx); err != nil || !strings.Contains(diff, "-old") {
		t.Fatalf("absent diff = %q err=%v", diff, err)
	}
	fAbsSens := &resource.File{Path: p, State: "absent", Sensitive: true}
	if diff, err := fAbsSens.Diff(ctx); err != nil || !strings.Contains(diff, "redacted") {
		t.Fatalf("absent sensitive diff = %q err=%v", diff, err)
	}
	if changed, err := fAbs.Apply(ctx); err != nil || !changed {
		t.Fatalf("absent apply: changed=%v err=%v", changed, err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("reload did not fire on absent removal")
	}

	// Binary file absent diff.
	binPath := filepath.Join(dir, "bin")
	_ = os.WriteFile(binPath, []byte{0, 1, 2}, 0o644)
	if diff, err := (&resource.File{Path: binPath, State: "absent"}).Diff(ctx); err != nil || !strings.Contains(diff, "binary") {
		t.Fatalf("binary absent diff = %q err=%v", diff, err)
	}

	// Symlink lifecycle (missing -> create -> clean -> retarget -> regular file -> diff/backup/absent).
	linkPath := filepath.Join(dir, "sub", "cur")
	linkMarker := filepath.Join(dir, "link-reloaded")
	fLink := &resource.File{Path: linkPath, Link: "/opt/v1", Reload: "touch " + linkMarker}
	if drifted, _, err := fLink.Check(ctx); err != nil || !drifted {
		t.Fatalf("missing link check: drifted=%v err=%v", drifted, err)
	}
	if diff, err := fLink.Diff(ctx); err != nil || !strings.Contains(diff, "+-> /opt/v1") {
		t.Fatalf("missing link diff = %q err=%v", diff, err)
	}
	if changed, err := fLink.Apply(ctx); err != nil || !changed {
		t.Fatalf("create link: changed=%v err=%v", changed, err)
	}
	if _, err := os.Stat(linkMarker); err != nil {
		t.Fatal("reload did not fire on link")
	}
	if drifted, _, err := fLink.Check(ctx); err != nil || drifted {
		t.Fatalf("clean link check: drifted=%v err=%v", drifted, err)
	}
	if diff, err := fLink.Diff(ctx); err != nil || diff != "" {
		t.Fatalf("clean link diff = %q err=%v", diff, err)
	}
	if changed, err := fLink.Apply(ctx); err != nil || changed {
		t.Fatalf("noop link apply: changed=%v err=%v", changed, err)
	}

	// Backup skips symlinks cleanly.
	b, err := bucket.New(filepath.Join(dir, "bucket"))
	if err != nil {
		t.Fatal(err)
	}
	if err := fLink.Backup(b, "r1"); err != nil {
		t.Fatalf("symlink backup: %v", err)
	}

	// Absent diff on symlink.
	if diff, err := (&resource.File{Path: linkPath, State: "absent"}).Diff(ctx); err != nil || !strings.Contains(diff, "-/opt/v1") {
		t.Fatalf("symlink absent diff = %q err=%v", diff, err)
	}

	// Retarget symlink.
	fLink.Link = "/opt/v2"
	if drifted, detail, err := fLink.Check(ctx); err != nil || !drifted || !strings.Contains(detail, "symlink") {
		t.Fatalf("retarget check: drifted=%v detail=%q err=%v", drifted, detail, err)
	}
	if diff, err := fLink.Diff(ctx); err != nil || !strings.Contains(diff, "+-> /opt/v2") {
		t.Fatalf("retarget diff = %q err=%v", diff, err)
	}
	if changed, err := fLink.Apply(ctx); err != nil || !changed {
		t.Fatalf("retarget apply: changed=%v err=%v", changed, err)
	}

	// Replace regular file with symlink.
	regPath := filepath.Join(dir, "reg")
	_ = os.WriteFile(regPath, []byte("hi"), 0o644)
	fOverReg := &resource.File{Path: regPath, Link: "/opt/v3"}
	if drifted, detail, err := fOverReg.Check(ctx); err != nil || !drifted || !strings.Contains(detail, "not a symlink") {
		t.Fatalf("regular file check: drifted=%v detail=%q err=%v", drifted, detail, err)
	}
	if diff, err := fOverReg.Diff(ctx); err != nil || !strings.Contains(diff, "(regular file)") {
		t.Fatalf("regular file link diff = %q err=%v", diff, err)
	}

	// Absent/link error paths.
	if _, _, err := (&resource.File{Path: "/dev/null/nope", State: "absent"}).Check(ctx); err == nil {
		t.Fatal("expected lstat error on absent check")
	}
	if _, err := (&resource.File{Path: "/dev/null/nope", State: "absent"}).Diff(ctx); err == nil {
		t.Fatal("expected lstat error on absent diff")
	}
	if _, _, err := (&resource.File{Path: "/dev/null/nope", Link: "/a"}).Check(ctx); err == nil {
		t.Fatal("expected lstat error on link check")
	}
	if _, err := (&resource.File{Path: "/dev/null/nope", Link: "/a"}).Diff(ctx); err == nil {
		t.Fatal("expected lstat error on link diff")
	}
	// Reload error on absent and link.
	p2 := filepath.Join(dir, "rm-fail-reload")
	_ = os.WriteFile(p2, []byte("x"), 0o644)
	if changed, err := (&resource.File{Path: p2, State: "absent", Reload: "exit 1"}).Apply(ctx); err == nil || !changed {
		t.Fatalf("expected absent reload error: changed=%v err=%v", changed, err)
	}
	if changed, err := (&resource.File{Path: filepath.Join(dir, "lnk-fail-reload"), Link: "/a", Reload: "exit 1"}).Apply(ctx); err == nil || !changed {
		t.Fatalf("expected link reload error: changed=%v err=%v", changed, err)
	}
	// Rename error on link.
	if _, err := (&resource.File{
		Path: filepath.Join(dir, "lnk-rename-err"),
		Link: "/a",
		FS:   fakeFileFS{renameFn: func(string, string) error { return errors.New("rename failed") }},
	}).Apply(ctx); err == nil {
		t.Fatal("expected link rename error")
	}
}

func TestPkgAbsentAndPrefix(t *testing.T) {
	ctx := context.Background()
	exitErr := exec.Command("false").Run()

	if err := (&resource.Pkg{Name: "vim", State: "bogus"}).Validate(); err == nil {
		t.Fatal("expected invalid state error")
	}
	pPrefix := &resource.Pkg{Name: "vim", IDPrefix: "package:"}
	if pPrefix.ID() != "package:vim" {
		t.Fatalf("ID = %q", pPrefix.ID())
	}

	installed := []string{"vim", "nano"}
	var calls []string
	p := &resource.Pkg{
		Names: []string{"vim", "curl"},
		State: "absent",
		LookPath: func(bin string) (string, error) {
			if bin == "apt-get" {
				return "/usr/bin/apt-get", nil
			}
			return "", errors.New("missing")
		},
		Run: func(_ context.Context, bin string, args ...string) ([]byte, error) {
			calls = append(calls, bin+" "+strings.Join(args, " "))
			if bin == "dpkg-query" {
				pkg := args[len(args)-1]
				if slices.Contains(installed, pkg) {
					return []byte("install ok installed"), nil
				}
				return nil, exitErr
			}
			if bin == "apt-get" && slices.Contains(args, "remove") {
				installed = []string{"nano"}
			}
			return nil, nil
		},
	}
	drifted, detail, err := p.Check(ctx)
	if err != nil || !drifted || detail != "installed: vim" {
		t.Fatalf("absent check: drifted=%v detail=%q err=%v", drifted, detail, err)
	}
	if changed, err := p.Apply(ctx); err != nil || !changed {
		t.Fatalf("absent apply: changed=%v err=%v", changed, err)
	}
	if drifted, _, err := p.Check(ctx); err != nil || drifted {
		t.Fatalf("absent clean check: drifted=%v err=%v", drifted, err)
	}
	if changed, err := p.Apply(ctx); err != nil || changed {
		t.Fatalf("absent noop apply: changed=%v err=%v", changed, err)
	}
}

func TestServiceStatesAndNotify(t *testing.T) {
	ctx := context.Background()

	if err := (&resource.Service{Name: "ssh", State: "weird"}).Validate(); err == nil {
		t.Fatal("expected state error")
	}
	if err := (&resource.Service{Name: "ssh", NotifyAction: "bogus"}).Validate(); err == nil {
		t.Fatal("expected notify_action error")
	}

	// State stopped + enabled combinations in Check and Apply.
	sStop := &resource.Service{Name: "foo", State: "stopped", Run: statusRunner(true, false, "")}
	if drifted, detail, err := sStop.Check(ctx); err != nil || !drifted || detail != "active" {
		t.Fatalf("active when want stopped: drifted=%v detail=%q err=%v", drifted, detail, err)
	}
	sStopEn := &resource.Service{Name: "foo", State: "stopped", Run: statusRunner(false, true, "")}
	if drifted, detail, err := sStopEn.Check(ctx); err != nil || !drifted || detail != "enabled" {
		t.Fatalf("enabled when want disabled: drifted=%v detail=%q err=%v", drifted, detail, err)
	}

	// Apply combinations: disable --now, disable+start, enable+stop, daemon-reload.
	for _, tc := range []struct {
		name    string
		state   string
		enabled *bool
		reload  bool
		want    []string
	}{
		{"stop+disable", "stopped", new(false), true, []string{"daemon-reload", "disable --now foo"}},
		{"start+disable", "running", new(false), false, []string{"disable foo", "start foo"}},
		{"stop+enable", "stopped", new(true), false, []string{"enable foo", "stop foo"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			s := &resource.Service{
				Name:         "foo",
				State:        tc.state,
				Enabled:      tc.enabled,
				DaemonReload: tc.reload,
				Run: func(_ context.Context, args ...string) ([]byte, error) {
					calls = append(calls, strings.Join(args, " "))
					return nil, nil
				},
			}
			if changed, err := s.Apply(ctx); err != nil || !changed {
				t.Fatalf("apply: changed=%v err=%v", changed, err)
			}
			if !slices.Equal(calls, tc.want) {
				t.Fatalf("calls = %v, want %v", calls, tc.want)
			}
		})
	}

	// Apply error branches for daemon-reload, disable --now, disable, start, enable, stop.
	for _, failOn := range []string{"daemon-reload", "disable", "start", "enable", "stop"} {
		for _, tc := range []struct {
			state   string
			enabled *bool
			reload  bool
		}{
			{"stopped", new(false), failOn == "daemon-reload"},
			{"running", new(false), false},
			{"stopped", new(true), false},
		} {
			s := &resource.Service{
				Name:         "foo",
				State:        tc.state,
				Enabled:      tc.enabled,
				DaemonReload: tc.reload,
				Run: func(_ context.Context, args ...string) ([]byte, error) {
					if args[0] == failOn {
						return []byte("err"), errors.New("fail")
					}
					return nil, nil
				},
			}
			_, _ = s.Apply(ctx)
		}
	}

	// Notify: stopped desired state -> noop.
	if err := (&resource.Service{Name: "foo", State: "stopped"}).Notify(ctx, "reload"); err != nil {
		t.Fatalf("stopped notify: %v", err)
	}
	// Notify: inactive -> noop.
	if err := (&resource.Service{Name: "foo", Run: statusRunner(false, true, "")}).Notify(ctx, "reload"); err != nil {
		t.Fatalf("inactive notify: %v", err)
	}
	// Notify: is-active error propagates.
	if err := (&resource.Service{Name: "foo", Run: statusRunner(true, true, "is-active")}).Notify(ctx, "reload"); err == nil {
		t.Fatal("expected is-active error")
	}
	// Notify: active with validate, daemon-reload, default/explicit action.
	var calls []string
	var validated string
	sNot := &resource.Service{
		Name:         "ssh",
		DaemonReload: true,
		ValidateCmd:  "sshd -t",
		NotifyAction: "reload",
		Run: func(_ context.Context, args ...string) ([]byte, error) {
			calls = append(calls, strings.Join(args, " "))
			return nil, nil
		},
		RunShell: func(_ context.Context, script string) ([]byte, error) {
			validated = script
			return nil, nil
		},
	}
	if err := sNot.Notify(ctx, ""); err != nil {
		t.Fatalf("notify: %v", err)
	}
	if validated != "sshd -t" || !slices.Equal(calls, []string{"is-active ssh", "daemon-reload", "reload ssh"}) {
		t.Fatalf("validated=%q calls=%v", validated, calls)
	}

	// Notify default restart when NotifyAction empty.
	calls = nil
	sDef := &resource.Service{
		Name: "docker",
		Run: func(_ context.Context, args ...string) ([]byte, error) {
			calls = append(calls, strings.Join(args, " "))
			return nil, nil
		},
	}
	if err := sDef.Notify(ctx, ""); err != nil {
		t.Fatalf("default notify: %v", err)
	}
	if !slices.Equal(calls, []string{"is-active docker", "restart docker"}) {
		t.Fatalf("default notify calls = %v", calls)
	}

	// Notify error paths: validate fails (also exercises default RunShell), daemon-reload fails, action fails.
	sValFail := &resource.Service{
		Name:        "ssh",
		ValidateCmd: "exit 1",
		Run:         func(context.Context, ...string) ([]byte, error) { return nil, nil },
	}
	if err := sValFail.Notify(ctx, "reload"); err == nil || !strings.Contains(err.Error(), "validate ssh failed") {
		t.Fatalf("expected validate error, got %v", err)
	}
	sDrFail := &resource.Service{
		Name:         "ssh",
		DaemonReload: true,
		Run: func(_ context.Context, args ...string) ([]byte, error) {
			if args[0] == "daemon-reload" {
				return []byte("fail"), errors.New("dr")
			}
			return nil, nil
		},
	}
	if err := sDrFail.Notify(ctx, "reload"); err == nil {
		t.Fatal("expected daemon-reload error")
	}
	sActFail := &resource.Service{
		Name: "ssh",
		Run: func(_ context.Context, args ...string) ([]byte, error) {
			if args[0] == "restart" {
				return []byte("fail"), errors.New("act")
			}
			return nil, nil
		},
	}
	if err := sActFail.Notify(ctx, "restart"); err == nil {
		t.Fatal("expected restart error")
	}
}

func TestComposeStatesProjectAndNotify(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	composeFile := filepath.Join(dir, "docker-compose.yaml")
	envFile := filepath.Join(dir, ".env")
	_ = os.WriteFile(composeFile, []byte("services: {}\n"), 0o644)
	_ = os.WriteFile(envFile, []byte("A=1\n"), 0o600)
	haveDocker := func(string) (string, error) { return "/usr/bin/docker", nil }

	if err := (&resource.Compose{File: composeFile, State: "bad"}).Validate(); err == nil {
		t.Fatal("expected state error")
	}
	if err := (&resource.Compose{File: composeFile, NotifyAction: "bad"}).Validate(); err == nil {
		t.Fatal("expected notify_action error")
	}
	cPref := &resource.Compose{File: composeFile, IDPrefix: "docker_service:"}
	if cPref.ID() != "docker_service:"+composeFile {
		t.Fatalf("ID = %q", cPref.ID())
	}

	// Stopped state check & apply (down).
	var calls []string
	running := []byte("web\n")
	cStop := &resource.Compose{
		File:     composeFile,
		EnvFile:  envFile,
		Project:  "myproj",
		State:    "stopped",
		LookPath: haveDocker,
		Run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
			calls = append(calls, strings.Join(args, " "))
			if slices.Contains(args, "config") {
				return []byte("web\n"), nil
			}
			if slices.Contains(args, "ps") {
				return running, nil
			}
			if slices.Contains(args, "down") {
				running = nil
			}
			return nil, nil
		},
	}
	if drifted, detail, err := cStop.Check(ctx); err != nil || !drifted || !strings.Contains(detail, "web") {
		t.Fatalf("stopped check: drifted=%v detail=%q err=%v", drifted, detail, err)
	}
	if changed, err := cStop.Apply(ctx); err != nil || !changed {
		t.Fatalf("stopped apply: changed=%v err=%v", changed, err)
	}
	if !strings.Contains(calls[len(calls)-1], "--env-file "+envFile+" -p myproj down") {
		t.Fatalf("unexpected down args: %v", calls)
	}
	if drifted, _, err := cStop.Check(ctx); err != nil || drifted {
		t.Fatalf("stopped clean: drifted=%v err=%v", drifted, err)
	}
	// Stopped notify is a no-op.
	if err := cStop.Notify(ctx, "recreate"); err != nil {
		t.Fatalf("stopped notify: %v", err)
	}
	// Down error propagates.
	cStop.Run = func(context.Context, string, ...string) ([]byte, error) {
		return []byte("boom"), errors.New("down err")
	}
	if _, err := cStop.Apply(ctx); err == nil {
		t.Fatal("expected down error")
	}

	// Notify actions: up, recreate, restart, default from NotifyAction, prereq skip, stat error, run error.
	cNot := &resource.Compose{
		File:         composeFile,
		EnvFile:      envFile,
		Project:      "app",
		NotifyAction: "recreate",
		LookPath:     haveDocker,
		Run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
			calls = append(calls, strings.Join(args, " "))
			return nil, nil
		},
	}
	calls = nil
	for _, act := range []string{"", "reload", "restart"} {
		if err := cNot.Notify(ctx, act); err != nil {
			t.Fatalf("notify %q: %v", act, err)
		}
	}
	if len(calls) != 3 ||
		!strings.HasSuffix(calls[0], "up -d --force-recreate") ||
		!strings.HasSuffix(calls[1], "up -d") ||
		!strings.HasSuffix(calls[2], "restart") {
		t.Fatalf("notify calls = %v", calls)
	}
	cNot.LookPath = func(string) (string, error) { return "", errors.New("no docker") }
	if err := cNot.Notify(ctx, "up"); err != nil {
		t.Fatalf("skip notify without docker: %v", err)
	}
	cNot.LookPath = haveDocker
	cNot.File = "/dev/null/bad"
	if err := cNot.Notify(ctx, "up"); err == nil {
		t.Fatal("expected prereq stat error in Notify")
	}
	cNot.File = composeFile
	cNot.Run = func(context.Context, string, ...string) ([]byte, error) { return []byte("err"), errors.New("fail") }
	if err := cNot.Notify(ctx, "recreate"); err == nil {
		t.Fatal("expected notify run error")
	}
}

func TestExecNotify(t *testing.T) {
	ctx := context.Background()
	marker := filepath.Join(t.TempDir(), "ran")
	e := &resource.Exec{IDField: "hook", Command: "touch " + marker, Creates: marker}
	if err := e.ValidateNotifyAction(""); err != nil {
		t.Fatal(err)
	}
	if err := e.ValidateNotifyAction("run"); err != nil {
		t.Fatal(err)
	}
	if err := e.ValidateNotifyAction("restart"); err == nil {
		t.Fatal("expected invalid notify action error")
	}
	if err := e.Notify(ctx, "run"); err != nil {
		t.Fatalf("exec notify: %v", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("exec notify did not run command")
	}
}

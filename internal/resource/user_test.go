package resource_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dowhaus/gofig/internal/resource"
)

func TestUserValidateAndMetadata(t *testing.T) {
	bad := []*resource.User{
		{},
		{Name: "bad name"},
		{Name: "bad:name"},
		{Name: "alice", State: "invalid"},
		{Name: "alice", Home: "relative"},
		{Name: "alice", Shell: "bash"},
		{Name: "alice", UID: "-1"},
		{Name: "alice", UID: "abc"},
	}
	for i, u := range bad {
		if err := u.Validate(); err == nil {
			t.Fatalf("case %d: expected validate error for %+v", i, u)
		}
	}

	u := &resource.User{Name: "alice", Home: "/home/alice", Shell: "/bin/bash", UID: "1001"}
	if err := u.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if u.ID() != "user:alice" {
		t.Fatalf("ID = %q", u.ID())
	}
	u.IDField = "ensure-alice"
	if u.ID() != "ensure-alice" {
		t.Fatalf("custom ID = %q", u.ID())
	}
	if u.Phase() != resource.PhaseUsers {
		t.Fatalf("Phase = %v", u.Phase())
	}
}

func TestUserCreateModifyLingerAndRemove(t *testing.T) {
	ctx := context.Background()
	lingerDir := t.TempDir()

	var exists bool
	var cur resource.UserInfo
	var cmds []string

	lookup := func(string) (resource.UserInfo, bool, error) {
		return cur, exists, nil
	}
	run := func(_ context.Context, bin string, args ...string) ([]byte, error) {
		cmds = append(cmds, bin+" "+strings.Join(args, " "))
		switch bin {
		case "useradd":
			exists = true
			cur = resource.UserInfo{
				UID:          "1050",
				GID:          "1050",
				PrimaryGroup: "svc",
				Home:         "/home/svc",
				Shell:        "/bin/bash",
				Groups:       []string{"sudo", "docker"},
			}
		case "usermod":
			cur.Home = "/srv/svc"
			cur.Shell = "/bin/zsh"
			cur.UID = "1051"
			cur.GID = "1051"
			cur.PrimaryGroup = "svc2"
			cur.Groups = append(cur.Groups, "video")
		case "loginctl":
			p := filepath.Join(lingerDir, "svc")
			if args[0] == "enable-linger" {
				return nil, os.WriteFile(p, nil, 0o644)
			}
			return nil, os.Remove(p)
		case "userdel":
			exists = false
			cur = resource.UserInfo{}
		}
		return nil, nil
	}

	u := &resource.User{
		Name:       "svc",
		Home:       "/home/svc",
		Shell:      "/bin/bash",
		UID:        "1050",
		GID:        "svc",
		Groups:     []string{"sudo", "docker", "", "svc"},
		System:     true,
		CreateHome: new(true),
		Linger:     new(true),
		LookupUser: lookup,
		LingerDir:  lingerDir,
		Run:        run,
	}

	drifted, detail, err := u.Check(ctx)
	if err != nil || !drifted || detail != "user missing" {
		t.Fatalf("missing check: drifted=%v detail=%q err=%v", drifted, detail, err)
	}
	changed, err := u.Apply(ctx)
	if err != nil || !changed {
		t.Fatalf("create apply: changed=%v err=%v", changed, err)
	}
	if len(cmds) != 2 ||
		cmds[0] != "useradd -r -m -d /home/svc -s /bin/bash -u 1050 -g svc -G sudo,docker,svc svc" ||
		cmds[1] != "loginctl enable-linger svc" {
		t.Fatalf("unexpected create cmds: %v", cmds)
	}
	if drifted, detail, err := u.Check(ctx); err != nil || drifted {
		t.Fatalf("clean check: drifted=%v detail=%q err=%v", drifted, detail, err)
	}
	if changed, err := u.Apply(ctx); err != nil || changed {
		t.Fatalf("clean apply: changed=%v err=%v", changed, err)
	}

	// Drift every attribute + disable linger -> usermod + disable-linger.
	cmds = nil
	u.Home = "/srv/svc"
	u.Shell = "/bin/zsh"
	u.UID = "1051"
	u.GID = "svc2"
	u.Groups = []string{"sudo", "docker", "video"}
	u.Linger = new(false)
	drifted, detail, err = u.Check(ctx)
	if err != nil || !drifted ||
		!strings.Contains(detail, "home") ||
		!strings.Contains(detail, "shell") ||
		!strings.Contains(detail, "uid") ||
		!strings.Contains(detail, "gid") ||
		!strings.Contains(detail, "video") ||
		!strings.Contains(detail, "linger enabled") {
		t.Fatalf("drift check: drifted=%v detail=%q err=%v", drifted, detail, err)
	}
	if changed, err := u.Apply(ctx); err != nil || !changed {
		t.Fatalf("modify apply: changed=%v err=%v", changed, err)
	}
	if len(cmds) != 2 ||
		cmds[0] != "usermod -d /srv/svc -s /bin/zsh -u 1051 -g svc2 -a -G video svc" ||
		cmds[1] != "loginctl disable-linger svc" {
		t.Fatalf("unexpected modify cmds: %v", cmds)
	}

	// Linger disabled -> wanted enabled check message.
	u.Linger = new(true)
	if drifted, detail, err := u.Check(ctx); err != nil || !drifted || detail != "linger disabled" {
		t.Fatalf("linger disabled check: drifted=%v detail=%q err=%v", drifted, detail, err)
	}

	// State absent removes user.
	cmds = nil
	uAbs := &resource.User{Name: "svc", State: "absent", LookupUser: lookup, Run: run}
	if drifted, detail, err := uAbs.Check(ctx); err != nil || !drifted || detail != "user exists" {
		t.Fatalf("absent check: drifted=%v detail=%q err=%v", drifted, detail, err)
	}
	if changed, err := uAbs.Apply(ctx); err != nil || !changed {
		t.Fatalf("absent apply: changed=%v err=%v", changed, err)
	}
	if !slices.Equal(cmds, []string{"userdel svc"}) {
		t.Fatalf("absent cmds = %v", cmds)
	}
	if drifted, _, err := uAbs.Check(ctx); err != nil || drifted {
		t.Fatalf("absent clean: drifted=%v err=%v", drifted, err)
	}
	if changed, err := uAbs.Apply(ctx); err != nil || changed {
		t.Fatalf("absent noop apply: changed=%v err=%v", changed, err)
	}

	// Default CreateHome for system user uses -M.
	cmds = nil
	uSys := &resource.User{Name: "daemon", System: true, LookupUser: lookup, Run: run}
	if _, err := uSys.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cmds, []string{"useradd -r -M daemon"}) {
		t.Fatalf("system user cmds = %v", cmds)
	}
}

func TestUserLocalPasswdGroupLookupAndErrors(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	passwd := filepath.Join(dir, "passwd")
	group := filepath.Join(dir, "group")
	if err := os.WriteFile(passwd, []byte("# comment\n\nbadline\nalice:x:1000:1000:Alice:/home/alice:/bin/bash\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(group, []byte("# comment\n\nbad\nalice:x:1000:\nsudo:x:27:bob,alice\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	u := &resource.User{
		Name:       "alice",
		Home:       "/home/alice",
		Shell:      "/bin/bash",
		UID:        "1000",
		GID:        "alice",
		Groups:     []string{"sudo"},
		PasswdPath: passwd,
		GroupPath:  group,
	}
	if drifted, detail, err := u.Check(ctx); err != nil || drifted {
		t.Fatalf("local lookup clean: drifted=%v detail=%q err=%v", drifted, detail, err)
	}

	// Missing user via local passwd.
	uMiss := &resource.User{Name: "ghost", PasswdPath: passwd, GroupPath: group}
	if drifted, detail, err := uMiss.Check(ctx); err != nil || !drifted || detail != "user missing" {
		t.Fatalf("ghost check: drifted=%v detail=%q err=%v", drifted, detail, err)
	}

	// Missing group file still succeeds with passwd info.
	uNoGrp := &resource.User{Name: "alice", Home: "/home/alice", PasswdPath: passwd, GroupPath: filepath.Join(dir, "missing-group")}
	if drifted, _, err := uNoGrp.Check(ctx); err != nil || drifted {
		t.Fatalf("no group file: drifted=%v err=%v", drifted, err)
	}

	// Read errors on passwd and group.
	if _, _, err := (&resource.User{Name: "alice", PasswdPath: filepath.Join(dir, "nope")}).Check(ctx); err == nil {
		t.Fatal("expected passwd read error")
	}
	if _, _, err := (&resource.User{Name: "alice", PasswdPath: passwd, GroupPath: dir}).Check(ctx); err == nil {
		t.Fatal("expected group read error")
	}

	// Default OS passwd/group/linger/run paths don't panic.
	_, _, _ = (&resource.User{Name: "gofig-no-such-user-999", Linger: new(false)}).Check(ctx)

	// Error propagation in Check/Apply.
	boom := errors.New("boom")
	errLookup := func(string) (resource.UserInfo, bool, error) { return resource.UserInfo{}, false, boom }
	if _, err := (&resource.User{Name: "a", LookupUser: errLookup}).Apply(ctx); err == nil {
		t.Fatal("expected apply lookup error")
	}
	errRun := func(context.Context, string, ...string) ([]byte, error) { return []byte("denied"), boom }
	if _, err := (&resource.User{Name: "a", State: "absent", LookupUser: func(string) (resource.UserInfo, bool, error) {
		return resource.UserInfo{}, true, nil
	}, Run: errRun}).Apply(ctx); err == nil {
		t.Fatal("expected userdel error")
	}
	if _, err := (&resource.User{Name: "a", LookupUser: func(string) (resource.UserInfo, bool, error) {
		return resource.UserInfo{}, false, nil
	}, Run: errRun}).Apply(ctx); err == nil {
		t.Fatal("expected useradd error")
	}
	if _, err := (&resource.User{Name: "a", Shell: "/bin/zsh", LookupUser: func(string) (resource.UserInfo, bool, error) {
		return resource.UserInfo{Shell: "/bin/sh"}, true, nil
	}, Run: errRun}).Apply(ctx); err == nil {
		t.Fatal("expected usermod error")
	}
	if _, err := (&resource.User{Name: "a", Linger: new(true), LingerDir: dir, LookupUser: func(string) (resource.UserInfo, bool, error) {
		return resource.UserInfo{}, true, nil
	}, Run: errRun}).Apply(ctx); err == nil {
		t.Fatal("expected loginctl error")
	}
	// Linger stat error (file as dir).
	badLinger := filepath.Join(dir, "file")
	_ = os.WriteFile(badLinger, nil, 0o644)
	if _, _, err := (&resource.User{Name: "a", Linger: new(true), LingerDir: badLinger, LookupUser: func(string) (resource.UserInfo, bool, error) {
		return resource.UserInfo{}, true, nil
	}}).Check(ctx); err == nil {
		t.Fatal("expected linger stat error in Check")
	}
	if _, err := (&resource.User{Name: "a", Linger: new(true), LingerDir: badLinger, LookupUser: func(string) (resource.UserInfo, bool, error) {
		return resource.UserInfo{}, true, nil
	}}).Apply(ctx); err == nil {
		t.Fatal("expected linger stat error in Apply")
	}
	// Default run path with missing binary / non-root.
	_, _ = (&resource.User{Name: "gofig-no-such-user-999", State: "absent", LookupUser: func(string) (resource.UserInfo, bool, error) {
		return resource.UserInfo{}, true, nil
	}}).Apply(ctx)
}

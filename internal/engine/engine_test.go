package engine_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dowhaus/gofig/internal/bucket"
	"github.com/dowhaus/gofig/internal/engine"
	"github.com/dowhaus/gofig/internal/resource"
)

func changesFor(ids ...string) []engine.Change {
	out := make([]engine.Change, 0, len(ids))
	for _, id := range ids {
		out = append(out, engine.Change{ID: id, State: "drift"})
	}
	return out
}

func TestPlanDoesNotMutate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "conf")
	f := &resource.File{Path: path, Content: "new", Mode: "0644"}
	f.SetContent([]byte("new"))
	e := &engine.Engine{}
	changes, err := e.Plan(context.Background(), []resource.Resource{f})
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 1 || changes[0].State != "drift" {
		t.Fatalf("unexpected plan: %+v", changes)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("plan created the file")
	}
}

func TestApplyBucketsBeforeWritingAndCanRestore(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "conf")
	if err := os.WriteFile(target, []byte("before\n"), 0644); err != nil {
		t.Fatal(err)
	}
	f := &resource.File{Path: target, Content: "after\n", Mode: "0644"}
	f.SetContent([]byte("after\n"))
	b, err := bucket.New(filepath.Join(dir, "bucket"))
	if err != nil {
		t.Fatal(err)
	}
	e := &engine.Engine{Bucket: b}
	changes, err := e.Plan(context.Background(), []resource.Resource{f})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := e.Apply(context.Background(), []resource.Resource{f}, changes, "run-1", true); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "after\n" {
		t.Fatalf("apply produced %q, err %v", got, err)
	}
	entries, err := b.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].RunID != "run-1" {
		t.Fatalf("unexpected bucket entries: %+v", entries)
	}
	if err := b.Restore(entries[0].Hash, target); err != nil {
		t.Fatal(err)
	}
	got, err = os.ReadFile(target)
	if err != nil || string(got) != "before\n" {
		t.Fatalf("restore produced %q, err %v", got, err)
	}
}

type fakeResource struct {
	id      string
	phase   resource.Phase
	checked *[]string
}

func (f *fakeResource) ID() string                          { return f.id }
func (f *fakeResource) Phase() resource.Phase               { return f.phase }
func (f *fakeResource) Validate() error                     { return nil }
func (f *fakeResource) Apply(context.Context) (bool, error) { return false, nil }
func (f *fakeResource) Check(context.Context) (bool, string, error) {
	*f.checked = append(*f.checked, f.id)
	return true, "", nil
}

func TestPhaseOrdering(t *testing.T) {
	var checked []string
	rs := []resource.Resource{
		&fakeResource{id: "exec", phase: resource.PhaseExec, checked: &checked},
		&fakeResource{id: "service", phase: resource.PhaseServices, checked: &checked},
		&fakeResource{id: "file", phase: resource.PhaseFiles, checked: &checked},
	}
	e := &engine.Engine{}
	changes, err := e.Plan(context.Background(), rs)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"file", "service", "exec"}
	for i, id := range want {
		if checked[i] != id {
			t.Fatalf("check %d ran %s, want %s", i, checked[i], id)
		}
		if changes[i].ID != id {
			t.Fatalf("change %d is %s, want %s", i, changes[i].ID, id)
		}
	}
}

// scripted is a resource whose Check, Apply, and Backup results are driven by
// the test. It implements resource.Backupper.
type scripted struct {
	id           string
	validateErr  error
	checkErrs    []error
	drifts       []bool
	checks       int
	applyErr     error
	applyChanged bool
	applyCalls   int
	backupErr    error
	backupCalls  int
}

func (s *scripted) ID() string            { return s.id }
func (s *scripted) Phase() resource.Phase { return resource.PhaseFiles }
func (s *scripted) Validate() error       { return s.validateErr }
func (s *scripted) Check(context.Context) (bool, string, error) {
	i := s.checks
	s.checks++
	if i < len(s.checkErrs) && s.checkErrs[i] != nil {
		return false, "", s.checkErrs[i]
	}
	if i < len(s.drifts) {
		return s.drifts[i], "", nil
	}
	return false, "", nil
}
func (s *scripted) Apply(context.Context) (bool, error) {
	s.applyCalls++
	return s.applyChanged, s.applyErr
}
func (s *scripted) Backup(*bucket.Bucket, string) error {
	s.backupCalls++
	return s.backupErr
}

// plainResource implements Resource without Backupper.
type plainResource struct {
	id      string
	drifts  []bool
	checks  int
	applies int
}

func (p *plainResource) ID() string            { return p.id }
func (p *plainResource) Phase() resource.Phase { return resource.PhaseFiles }
func (p *plainResource) Validate() error       { return nil }
func (p *plainResource) Check(context.Context) (bool, string, error) {
	i := p.checks
	p.checks++
	if i < len(p.drifts) {
		return p.drifts[i], "", nil
	}
	return false, "", nil
}
func (p *plainResource) Apply(context.Context) (bool, error) {
	p.applies++
	return true, nil
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestPlanPropagatesValidateError(t *testing.T) {
	e := &engine.Engine{}
	_, err := e.Plan(context.Background(), []resource.Resource{
		&scripted{id: "bad", validateErr: io.ErrUnexpectedEOF},
	})
	if err == nil {
		t.Fatal("expected a validation error")
	}
}

func TestPlanPropagatesCheckError(t *testing.T) {
	e := &engine.Engine{}
	_, err := e.Plan(context.Background(), []resource.Resource{
		&scripted{id: "bad", checkErrs: []error{io.ErrUnexpectedEOF}},
	})
	if err == nil {
		t.Fatal("expected a check error")
	}
}

func TestApplyAbortsWhenDeclined(t *testing.T) {
	var prompt bytes.Buffer
	e := &engine.Engine{
		Input: strings.NewReader("n\n"),
		Err:   &prompt,
	}
	r := &scripted{id: "x", drifts: []bool{true}}
	if _, err := e.Apply(context.Background(), []resource.Resource{r}, changesFor("x"), "run", false); err == nil {
		t.Fatal("expected an abort")
	}
	if r.applyCalls != 0 {
		t.Fatal("declined apply still ran")
	}
	if !strings.Contains(prompt.String(), "[y/N]") {
		t.Fatalf("missing prompt: %q", prompt.String())
	}
}

func TestApplyTreatsEOFAsNo(t *testing.T) {
	e := &engine.Engine{
		Input: strings.NewReader(""),
		Err:   io.Discard,
	}
	r := &scripted{id: "x", drifts: []bool{true}}
	if _, err := e.Apply(context.Background(), []resource.Resource{r}, changesFor("x"), "run", false); err == nil {
		t.Fatal("expected an abort")
	}
}

func TestApplyPropagatesPromptReadError(t *testing.T) {
	e := &engine.Engine{
		Input: errReader{},
		Err:   io.Discard,
	}
	r := &scripted{id: "x", drifts: []bool{true}}
	_, err := e.Apply(context.Background(), []resource.Resource{r}, changesFor("x"), "run", false)
	if err == nil || !strings.Contains(err.Error(), "closed pipe") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestApplyRunsConfirmedChanges(t *testing.T) {
	e := &engine.Engine{
		Input: strings.NewReader("yes\n"),
		Err:   io.Discard,
	}
	r := &scripted{id: "x", drifts: []bool{true}, applyChanged: true}
	results, err := e.Apply(context.Background(), []resource.Resource{r}, changesFor("x"), "run", false)
	if err != nil {
		t.Fatal(err)
	}
	if r.applyCalls != 1 {
		t.Fatalf("apply calls = %d", r.applyCalls)
	}
	if len(results) != 1 || !results[0].Changed {
		t.Fatalf("unexpected results: %+v", results)
	}
}

func TestApplySkipsSecondCheckThatIsClean(t *testing.T) {
	e := &engine.Engine{}
	r := &scripted{id: "x", drifts: []bool{false}}
	results, err := e.Apply(context.Background(), []resource.Resource{r}, changesFor("x"), "run", true)
	if err != nil {
		t.Fatal(err)
	}
	if r.applyCalls != 0 {
		t.Fatal("applied a resource that became clean")
	}
	if len(results) != 1 || results[0].Changed {
		t.Fatalf("unexpected results: %+v", results)
	}
}

func TestApplyPropagatesApplyError(t *testing.T) {
	e := &engine.Engine{}
	r := &scripted{id: "x", drifts: []bool{true}, applyErr: io.ErrUnexpectedEOF}
	if _, err := e.Apply(context.Background(), []resource.Resource{r}, changesFor("x"), "run", true); err == nil {
		t.Fatal("expected an apply error")
	}
}

func TestApplyPropagatesBackupError(t *testing.T) {
	b, err := bucket.New(filepath.Join(t.TempDir(), "bucket"))
	if err != nil {
		t.Fatal(err)
	}
	e := &engine.Engine{Bucket: b}
	r := &scripted{id: "x", drifts: []bool{true}, backupErr: io.ErrUnexpectedEOF}
	if _, err := e.Apply(context.Background(), []resource.Resource{r}, changesFor("x"), "run", true); err == nil {
		t.Fatal("expected a backup error")
	}
	if r.applyCalls != 0 {
		t.Fatal("applied after a backup failure")
	}
}

func TestApplySkipsBackupWithoutBucket(t *testing.T) {
	e := &engine.Engine{}
	r := &scripted{id: "x", drifts: []bool{true}, applyChanged: true}
	if _, err := e.Apply(context.Background(), []resource.Resource{r}, changesFor("x"), "run", true); err != nil {
		t.Fatal(err)
	}
	if r.backupCalls != 0 || r.applyCalls != 1 {
		t.Fatalf("backup=%d apply=%d", r.backupCalls, r.applyCalls)
	}
}

func TestApplyHandlesNonBackupper(t *testing.T) {
	b, err := bucket.New(filepath.Join(t.TempDir(), "bucket"))
	if err != nil {
		t.Fatal(err)
	}
	e := &engine.Engine{Bucket: b}
	r := &plainResource{id: "x", drifts: []bool{true}}
	if _, err := e.Apply(context.Background(), []resource.Resource{r}, changesFor("x"), "run", true); err != nil {
		t.Fatal(err)
	}
	if r.applies != 1 {
		t.Fatalf("applies = %d", r.applies)
	}
}

func TestApplyRunsWithoutInputOrOutputOverrides(t *testing.T) {
	e := &engine.Engine{}
	r := &scripted{id: "x", drifts: []bool{true}, applyChanged: true}
	if _, err := e.Apply(context.Background(), []resource.Resource{r}, changesFor("x"), "run", true); err != nil {
		t.Fatal(err)
	}
	if r.applyCalls != 1 {
		t.Fatalf("apply calls = %d", r.applyCalls)
	}
}

func TestApplyWithNoDriftDoesNotPrompt(t *testing.T) {
	e := &engine.Engine{
		Input: errReader{},
		Err:   io.Discard,
	}
	r := &scripted{id: "x"}
	if _, err := e.Apply(context.Background(), []resource.Resource{r}, []engine.Change{{ID: "x", State: "ok"}}, "run", false); err != nil {
		t.Fatal(err)
	}
	if r.applyCalls != 0 {
		t.Fatal("applied a clean resource")
	}
}

func TestApplyPropagatesRecheckError(t *testing.T) {
	e := &engine.Engine{}
	r := &scripted{id: "x", checkErrs: []error{io.ErrUnexpectedEOF}}
	if _, err := e.Apply(context.Background(), []resource.Resource{r}, changesFor("x"), "run", true); err == nil {
		t.Fatal("expected a recheck error")
	}
}

func TestApplyIgnoresUnknownChangeIDs(t *testing.T) {
	e := &engine.Engine{}
	if _, err := e.Apply(context.Background(), nil, []engine.Change{{ID: "missing", State: "drift"}}, "run", true); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestApplyDefaultConfirmDependencies(t *testing.T) {
	var prompt bytes.Buffer
	e := &engine.Engine{Err: &prompt}
	r := &scripted{id: "x", drifts: []bool{true}}
	if _, err := e.Apply(context.Background(), []resource.Resource{r}, changesFor("x"), "run", false); err == nil {
		t.Fatal("expected an abort")
	}
	if r.applyCalls != 0 {
		t.Fatal("declined apply still ran")
	}
	if !strings.Contains(prompt.String(), "[y/N]") {
		t.Fatalf("missing prompt: %q", prompt.String())
	}

	rp, wpipe, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldStderr := os.Stderr
	os.Stderr = wpipe
	defer func() { os.Stderr = oldStderr }()
	e2 := &engine.Engine{Input: strings.NewReader("n\n")}
	if _, err := e2.Apply(context.Background(), []resource.Resource{r}, changesFor("x"), "run", false); err == nil {
		t.Fatal("expected an abort")
	}
	if err := wpipe.Close(); err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(rp)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "[y/N]") {
		t.Fatalf("missing prompt on default stderr: %q", out)
	}
	if err := rp.Close(); err != nil {
		t.Fatal(err)
	}
}

type diffResource struct {
	scripted
	diff    string
	diffErr error
}

func (d *diffResource) Diff(context.Context) (string, error) {
	return d.diff, d.diffErr
}

func TestPlanIncludesDiffAndPropagatesDiffError(t *testing.T) {
	e := &engine.Engine{}
	okRes := &diffResource{diff: "--- /dev/null\n+++ /etc/motd\n@@ -0,0 +1,1 @@\n+hi"}
	okRes.id = "f1"
	okRes.drifts = []bool{true}
	changes, err := e.Plan(context.Background(), []resource.Resource{okRes})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(changes) != 1 || changes[0].Diff != okRes.diff {
		t.Fatalf("unexpected diff: %+v", changes)
	}

	badRes := &diffResource{diffErr: io.ErrUnexpectedEOF}
	badRes.id = "f2"
	badRes.drifts = []bool{true}
	if _, err := e.Plan(context.Background(), []resource.Resource{badRes}); err == nil {
		t.Fatal("expected diff error")
	}
}

func TestApplyRechecksCleanResourceAfterPriorChange(t *testing.T) {
	e := &engine.Engine{}
	first := &scripted{id: "compose", drifts: []bool{true, true}, applyChanged: true}
	// Plan sees ok (false), then Apply re-checks after first changes and sees drift (true).
	second := &scripted{id: "up", drifts: []bool{false, true}, applyChanged: true}

	rs := []resource.Resource{first, second}
	changes, err := e.Plan(context.Background(), rs)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if changes[0].State != "drift" || changes[1].State != "ok" {
		t.Fatalf("unexpected plan states: %+v", changes)
	}

	results, err := e.Apply(context.Background(), rs, changes, "run-1", true)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if len(results) != 2 || !results[0].Changed || !results[1].Changed {
		t.Fatalf("expected both resources to apply in one run, got %+v", results)
	}
}

func TestApplyRunsPostReloadAfterAllPhases(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "order.log")

	f := &resource.File{
		IDField:    "cfg",
		Path:       filepath.Join(dir, "cfg.yaml"),
		Content:    "a: 1\n",
		Mode:       "0644",
		PostReload: "printf 'post_reload\\n' >> " + logPath,
	}
	f.SetContent([]byte("a: 1\n"))
	ex := &resource.Exec{
		IDField: "later",
		Command: "printf 'exec\\n' >> " + logPath + " && touch " + filepath.Join(dir, "later.done"),
		Creates: filepath.Join(dir, "later.done"),
	}

	e := &engine.Engine{}
	rs := []resource.Resource{f, ex}
	changes, err := e.Plan(context.Background(), rs)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if _, err := e.Apply(context.Background(), rs, changes, "run-1", true); err != nil {
		t.Fatalf("apply: %v", err)
	}

	got, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	if string(got) != "exec\npost_reload\n" {
		t.Fatalf("order = %q, want %q", string(got), "exec\npost_reload\n")
	}

	// Clean re-run must not fire post_reload.
	if err := os.Remove(logPath); err != nil {
		t.Fatal(err)
	}
	changes, err = e.Plan(context.Background(), rs)
	if err != nil {
		t.Fatalf("plan 2: %v", err)
	}
	if _, err := e.Apply(context.Background(), rs, changes, "run-2", true); err != nil {
		t.Fatalf("apply 2: %v", err)
	}
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatalf("expected post_reload skipped when clean, stat err=%v", err)
	}

	// PostReload error is returned by Apply.
	fFail := &resource.File{
		IDField:    "fail",
		Path:       filepath.Join(dir, "fail.yaml"),
		Content:    "b: 2\n",
		Mode:       "0644",
		PostReload: "exit 1",
	}
	fFail.SetContent([]byte("b: 2\n"))
	changes, err = e.Plan(context.Background(), []resource.Resource{fFail})
	if err != nil {
		t.Fatalf("plan 3: %v", err)
	}
	if _, err := e.Apply(context.Background(), []resource.Resource{fFail}, changes, "run-3", true); err == nil {
		t.Fatal("expected post_reload error from Apply")
	}
}

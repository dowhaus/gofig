package engine_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/dowhaus/gofig/internal/engine"
	"github.com/dowhaus/gofig/internal/resource"
)

type depResource struct {
	resource.Meta
	id           string
	phase        resource.Phase
	drifted      bool
	applyChanged bool
	orderLog     *[]string
	notifyLog    *[]string
	notifyErr    error
	validateAct  error
}

func (d *depResource) ID() string            { return d.id }
func (d *depResource) Phase() resource.Phase { return d.phase }
func (d *depResource) Validate() error       { return nil }
func (d *depResource) Check(context.Context) (bool, string, error) {
	if d.orderLog != nil {
		*d.orderLog = append(*d.orderLog, "check:"+d.id)
	}
	return d.drifted, "drift", nil
}
func (d *depResource) Apply(context.Context) (bool, error) {
	if d.orderLog != nil {
		*d.orderLog = append(*d.orderLog, "apply:"+d.id)
	}
	return d.applyChanged, nil
}
func (d *depResource) ValidateNotifyAction(action string) error {
	if d.validateAct != nil {
		return d.validateAct
	}
	switch action {
	case "", "reload", "restart", "recreate", "up", "custom":
		return nil
	default:
		return errors.New("bad action")
	}
}
func (d *depResource) Notify(_ context.Context, action string) error {
	if d.notifyLog != nil {
		*d.notifyLog = append(*d.notifyLog, d.id+":"+action)
	}
	return d.notifyErr
}

type nonNotifierDep struct {
	resource.Meta
	id    string
	phase resource.Phase
}

func (n *nonNotifierDep) ID() string                                  { return n.id }
func (n *nonNotifierDep) Phase() resource.Phase                       { return n.phase }
func (n *nonNotifierDep) Validate() error                             { return nil }
func (n *nonNotifierDep) Check(context.Context) (bool, string, error) { return false, "", nil }
func (n *nonNotifierDep) Apply(context.Context) (bool, error)         { return false, nil }

func TestBeforeAfterOverridesPhases(t *testing.T) {
	var log []string
	// Exec normally runs after Files, but before/after flips them.
	ex := &depResource{id: "run-first", phase: resource.PhaseExec, orderLog: &log}
	ex.SetMeta([]string{"cfg"}, nil, nil)
	cfg := &depResource{id: "cfg", phase: resource.PhaseFiles, orderLog: &log}
	cfg.SetMeta(nil, []string{"run-first"}, nil) // duplicate edge with ex.Before
	svc := &depResource{id: "svc", phase: resource.PhaseServices, orderLog: &log}
	svc.SetMeta(nil, []string{"cfg"}, nil)
	early := &depResource{id: "early", phase: resource.PhaseUsers, orderLog: &log}

	e := &engine.Engine{}
	changes, err := e.Plan(context.Background(), []resource.Resource{svc, cfg, ex, early})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	got := make([]string, len(changes))
	for i, c := range changes {
		got[i] = c.ID
	}
	want := []string{"early", "run-first", "cfg", "svc"}
	if !slices.Equal(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

func TestDependencyValidationErrors(t *testing.T) {
	ctx := context.Background()
	e := &engine.Engine{}

	cases := []struct {
		name string
		rs   []resource.Resource
		want string
	}{
		{
			name: "duplicate id",
			rs: []resource.Resource{
				&depResource{id: "dup"},
				&depResource{id: "dup"},
			},
			want: "duplicate resource id",
		},
		{
			name: "unknown before",
			rs: func() []resource.Resource {
				a := &depResource{id: "a"}
				a.SetMeta([]string{"nope"}, nil, nil)
				return []resource.Resource{a}
			}(),
			want: "unknown before target",
		},
		{
			name: "self before",
			rs: func() []resource.Resource {
				a := &depResource{id: "a"}
				a.SetMeta([]string{"a"}, nil, nil)
				return []resource.Resource{a}
			}(),
			want: "cannot declare before on itself",
		},
		{
			name: "unknown after",
			rs: func() []resource.Resource {
				a := &depResource{id: "a"}
				a.SetMeta(nil, []string{"nope"}, nil)
				return []resource.Resource{a}
			}(),
			want: "unknown after target",
		},
		{
			name: "self after",
			rs: func() []resource.Resource {
				a := &depResource{id: "a"}
				a.SetMeta(nil, []string{"a"}, nil)
				return []resource.Resource{a}
			}(),
			want: "cannot declare after on itself",
		},
		{
			name: "cycle",
			rs: func() []resource.Resource {
				a := &depResource{id: "a"}
				b := &depResource{id: "b"}
				a.SetMeta(nil, []string{"b"}, nil)
				b.SetMeta(nil, []string{"a"}, nil)
				return []resource.Resource{a, b}
			}(),
			want: "dependency cycle involving: a, b",
		},
		{
			name: "unknown notify",
			rs: func() []resource.Resource {
				a := &depResource{id: "a"}
				a.SetMeta(nil, nil, []string{"missing:reload"})
				return []resource.Resource{a}
			}(),
			want: "unknown notify target",
		},
		{
			name: "self notify",
			rs: func() []resource.Resource {
				a := &depResource{id: "a"}
				a.SetMeta(nil, nil, []string{"a"})
				return []resource.Resource{a}
			}(),
			want: "cannot notify itself",
		},
		{
			name: "non-notifier target",
			rs: func() []resource.Resource {
				a := &depResource{id: "a"}
				b := &nonNotifierDep{id: "b"}
				a.SetMeta(nil, nil, []string{"b"})
				return []resource.Resource{a, b}
			}(),
			want: "does not support notifications",
		},
		{
			name: "invalid notify action",
			rs: func() []resource.Resource {
				a := &depResource{id: "a"}
				b := &depResource{id: "b"}
				a.SetMeta(nil, nil, []string{"b:bogus"})
				return []resource.Resource{a, b}
			}(),
			want: "bad action",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := e.Plan(ctx, tc.rs)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got err=%v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestApplyNotifyDedupMergeAndColonIDs(t *testing.T) {
	ctx := context.Background()
	var notified []string
	// Target ID itself contains a colon (like default "service:nginx").
	svc := &depResource{id: "service:nginx", phase: resource.PhaseServices, notifyLog: &notified}
	app := &depResource{id: "app", phase: resource.PhaseServices, notifyLog: &notified}

	f1 := &depResource{id: "f1", phase: resource.PhaseFiles, drifted: true, applyChanged: true}
	f1.SetMeta(nil, nil, []string{"service:nginx", "service:nginx:reload", "app:custom", "app:recreate"})
	f2 := &depResource{id: "f2", phase: resource.PhaseFiles, drifted: true, applyChanged: true}
	f2.SetMeta(nil, nil, []string{"service:nginx:restart", "app:up"})
	f3 := &depResource{id: "f3", phase: resource.PhaseFiles, drifted: false, applyChanged: false}
	f3.SetMeta(nil, nil, []string{"app:restart"})

	rs := []resource.Resource{f1, f2, f3, svc, app}
	e := &engine.Engine{}
	changes, err := e.Plan(ctx, rs)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if _, err := e.Apply(ctx, rs, changes, "run-1", true); err != nil {
		t.Fatalf("apply: %v", err)
	}
	want := []string{"service:nginx:restart", "app:recreate"}
	if !slices.Equal(notified, want) {
		t.Fatalf("notified = %v, want %v", notified, want)
	}
}

func TestApplyNotifyErrorAndDirectApplyEdgeCases(t *testing.T) {
	ctx := context.Background()
	e := &engine.Engine{}

	// Target in changes fails notify.
	svcFail := &depResource{id: "svc", phase: resource.PhaseServices, notifyErr: errors.New("reload failed")}
	f := &depResource{id: "f", phase: resource.PhaseFiles, drifted: true, applyChanged: true}
	f.SetMeta(nil, nil, []string{"svc:reload"})
	rs := []resource.Resource{f, svcFail}
	changes, err := e.Plan(ctx, rs)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Apply(ctx, rs, changes, "run-1", true); err == nil || !strings.Contains(err.Error(), "notify svc") {
		t.Fatalf("expected notify error, got %v", err)
	}

	// Direct Apply without target in changes slice (covers fallback loop, unknown notify skip, non-notifier skip, and error).
	var log []string
	notInChanges := &depResource{id: "late", phase: resource.PhaseServices, notifyLog: &log}
	plain := &nonNotifierDep{id: "plain", phase: resource.PhaseFiles}
	f2 := &depResource{id: "f2", phase: resource.PhaseFiles, drifted: true, applyChanged: true}
	f2.SetMeta(nil, nil, []string{"unknown-id", "plain", "late:reload"})
	if _, err := e.Apply(ctx, []resource.Resource{f2, plain, notInChanges}, changesFor("f2"), "run-2", true); err != nil {
		t.Fatalf("direct apply: %v", err)
	}
	if !slices.Equal(log, []string{"late:reload"}) {
		t.Fatalf("log = %v", log)
	}

	// Error in fallback loop when target is not in changes.
	lateFail := &depResource{id: "late-fail", phase: resource.PhaseServices, notifyErr: errors.New("boom")}
	f3 := &depResource{id: "f3", phase: resource.PhaseFiles, drifted: true, applyChanged: true}
	f3.SetMeta(nil, nil, []string{"late-fail"})
	if _, err := e.Apply(ctx, []resource.Resource{f3, lateFail}, changesFor("f3"), "run-3", true); err == nil {
		t.Fatal("expected error from fallback notify loop")
	}
}

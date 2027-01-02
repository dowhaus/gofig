// Package resource defines the resource contract used by gofig, executed in
// phase and dependency order with native notifications and local hooks.
package resource

import (
	"context"
	"slices"

	"github.com/dowhaus/gofig/internal/bucket"
)

// Phase is the default execution order when no explicit before/after
// dependencies override it. Within a phase, declaration order wins.
type Phase int

const (
	PhaseUsers Phase = iota
	PhaseDirs
	PhaseFiles
	PhasePackages
	PhaseServices
	PhaseExec
)

func (p Phase) String() string {
	switch p {
	case PhaseUsers:
		return "users"
	case PhaseDirs:
		return "dirs"
	case PhaseFiles:
		return "files"
	case PhasePackages:
		return "packages"
	case PhaseServices:
		return "services"
	case PhaseExec:
		return "exec"
	default:
		return "unknown"
	}
}

// Meta holds ordering and notification metadata shared by all resource types.
type Meta struct {
	Before []string `yaml:"-"`
	After  []string `yaml:"-"`
	Notify []string `yaml:"-"`
}

// BeforeIDs returns resource IDs this resource must run before.
func (m *Meta) BeforeIDs() []string { return m.Before }

// AfterIDs returns resource IDs this resource must run after.
func (m *Meta) AfterIDs() []string { return m.After }

// NotifyTargets returns notification targets ("<id>" or "<id>:<action>").
func (m *Meta) NotifyTargets() []string { return m.Notify }

// SetMeta records ordering and notification metadata on the resource.
func (m *Meta) SetMeta(before, after, notify []string) {
	m.Before = slices.Clone(before)
	m.After = slices.Clone(after)
	m.Notify = slices.Clone(notify)
}

// DependencyProvider is implemented by resources that declare ordering or
// notification relationships with other resources.
type DependencyProvider interface {
	BeforeIDs() []string
	AfterIDs() []string
	NotifyTargets() []string
}

// MetaSetter is implemented by resources that accept ordering and notification
// metadata from the config loader.
type MetaSetter interface {
	SetMeta(before, after, notify []string)
}

// Notifier is implemented by resources that react when another resource
// changes and notifies them (for example, reloading a service or recreating a
// docker compose stack).
type Notifier interface {
	ValidateNotifyAction(action string) error
	Notify(ctx context.Context, action string) error
}

// Resource is implemented by every resource type.
//
// Check MUST be read-only: `gofig run` without -u calls it without ever
// calling Apply.
// Apply is called only when Check reported drift, and returns whether anything
// actually changed so notifications and hooks fire exactly once.
type Resource interface {
	ID() string
	Phase() Phase
	Validate() error
	Check(ctx context.Context) (drifted bool, detail string, err error)
	Apply(ctx context.Context) (changed bool, err error)
}

// Backupper is implemented by resources whose target has previous contents
// worth keeping. The engine calls it before Apply, never after.
type Backupper interface {
	Backup(b *bucket.Bucket, runID string) error
}

// Differ is implemented by resources that can render a human-readable diff
// between current on-disk state and desired state.
type Differ interface {
	Diff(ctx context.Context) (string, error)
}

// PostReloader is implemented by resources that defer an on-change hook until
// all phases in a run have finished applying.
type PostReloader interface {
	RunPostReload(ctx context.Context) error
}

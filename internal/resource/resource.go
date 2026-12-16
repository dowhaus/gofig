// Package resource defines the resource contract used by gofig, executed in
// fixed phases in declaration order with local on-change hooks.
package resource

import (
	"context"

	"github.com/dowhaus/gofig/internal/bucket"
)

// Phase is the fixed execution order. Within a phase, declaration order wins.
type Phase int

const (
	PhaseFiles Phase = iota
	PhasePackages
	PhaseServices
	PhaseExec
)

func (p Phase) String() string {
	switch p {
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

// Resource is implemented by every resource type.
//
// Check MUST be read-only: `gofig run` without -u calls it without ever
// calling Apply.
// Apply is called only when Check reported drift, and returns whether anything
// actually changed so on-change hooks fire exactly once.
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

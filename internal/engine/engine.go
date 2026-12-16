// Package engine performs plan and apply with fixed phase ordering.
package engine

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sort"
	"strings"

	"github.com/dowhaus/gofig/internal/bucket"
	"github.com/dowhaus/gofig/internal/resource"
)

// Change is one resource's plan result.
type Change struct {
	ID     string `json:"id"`
	Phase  string `json:"phase"`
	State  string `json:"state"` // drift | ok
	Detail string `json:"detail,omitempty"`
	Diff   string `json:"diff,omitempty"`
}

// Result reports whether a resource actually changed during apply.
type Result struct {
	ID      string
	Changed bool
}

// Engine plans and applies resources in fixed phase order.
type Engine struct {
	Bucket *bucket.Bucket
	Input  io.Reader // confirmation stdin; defaults to os.Stdin
	Err    io.Writer // prompt output; defaults to os.Stderr
}

func ordered(rs []resource.Resource) []resource.Resource {
	cp := append([]resource.Resource(nil), rs...)
	sort.SliceStable(cp, func(i, j int) bool { return cp[i].Phase() < cp[j].Phase() })
	return cp
}

// Plan is strictly read-only: it calls Check and never Apply.
func (e *Engine) Plan(ctx context.Context, rs []resource.Resource) ([]Change, error) {
	var changes []Change
	for _, r := range ordered(rs) {
		slog.Debug("checking resource", "id", r.ID(), "phase", r.Phase().String())
		if err := r.Validate(); err != nil {
			return nil, err
		}
		drifted, detail, err := r.Check(ctx)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", r.ID(), err)
		}
		state := "ok"
		var diff string
		if drifted {
			state = "drift"
			if d, ok := r.(resource.Differ); ok {
				diff, err = d.Diff(ctx)
				if err != nil {
					return nil, fmt.Errorf("%s: diff: %w", r.ID(), err)
				}
			}
		}
		slog.Debug("checked resource", "id", r.ID(), "state", state, "detail", detail)
		changes = append(changes, Change{
			ID: r.ID(), Phase: r.Phase().String(), State: state, Detail: detail, Diff: diff,
		})
	}
	return changes, nil
}

// Apply asks for confirmation when needed, then converges the given plan. The
// plan may be stale: every drifted resource is re-checked and skipped when it
// is already clean. Every changed file is bucketed BEFORE it is touched.
func (e *Engine) Apply(ctx context.Context, rs []resource.Resource, changes []Change, runID string, assumeYes bool) ([]Result, error) {
	if !assumeYes && HasDrift(changes) {
		ok, err := e.confirm()
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errors.New("aborted by user")
		}
	}

	byID := make(map[string]resource.Resource, len(rs))
	for _, r := range rs {
		byID[r.ID()] = r
	}
	var results []Result
	var postReloads []resource.PostReloader
	anyChanged := false
	for _, c := range changes {
		if c.State != "drift" && !anyChanged {
			continue
		}
		r := byID[c.ID]
		if r == nil {
			continue
		}
		drifted, _, err := r.Check(ctx)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", r.ID(), err)
		}
		if !drifted {
			results = append(results, Result{ID: r.ID()})
			continue
		}
		if b, ok := r.(resource.Backupper); ok && e.Bucket != nil {
			slog.Debug("backing up resource", "id", r.ID(), "run_id", runID)
			if err := b.Backup(e.Bucket, runID); err != nil {
				return nil, fmt.Errorf("%s: backup: %w", r.ID(), err)
			}
		}
		slog.Info("applying resource", "id", r.ID())
		changed, err := r.Apply(ctx)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", r.ID(), err)
		}
		slog.Info("applied resource", "id", r.ID(), "changed", changed)
		if changed {
			anyChanged = true
			if pr, ok := r.(resource.PostReloader); ok {
				postReloads = append(postReloads, pr)
			}
		}
		results = append(results, Result{ID: r.ID(), Changed: changed})
	}
	for _, pr := range postReloads {
		if err := pr.RunPostReload(ctx); err != nil {
			return results, err
		}
	}
	return results, nil
}

func (e *Engine) confirm() (bool, error) {
	in := e.Input
	if in == nil {
		in = os.Stdin
	}
	errOut := e.Err
	if errOut == nil {
		errOut = os.Stderr
	}
	fmt.Fprint(errOut, "Apply these changes? [y/N] ")
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && err != io.EOF {
		return false, err
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes", nil
}

// HasDrift reports whether any planned resource differs from its desired state.
func HasDrift(changes []Change) bool {
	for _, c := range changes {
		if c.State == "drift" {
			return true
		}
	}
	return false
}

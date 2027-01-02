// Package engine performs plan and apply with phase and dependency ordering.
package engine

import (
	"bufio"
	"container/heap"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"

	"github.com/dowhaus/gofig/internal/bucket"
	"github.com/dowhaus/gofig/internal/resource"
	"github.com/dowhaus/sets"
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

// Engine plans and applies resources in dependency and phase order.
type Engine struct {
	Bucket *bucket.Bucket
	Input  io.Reader // confirmation stdin; defaults to os.Stdin
	Err    io.Writer // prompt output; defaults to os.Stderr
}

type readyNode struct {
	idx   int
	phase resource.Phase
}

type readyHeap []readyNode

func (h *readyHeap) Len() int { return len(*h) }
func (h *readyHeap) Less(i, j int) bool {
	if (*h)[i].phase != (*h)[j].phase {
		return (*h)[i].phase < (*h)[j].phase
	}
	return (*h)[i].idx < (*h)[j].idx
}
func (h *readyHeap) Swap(i, j int) { (*h)[i], (*h)[j] = (*h)[j], (*h)[i] }
func (h *readyHeap) Push(x any)    { *h = append(*h, x.(readyNode)) } //nolint:forcetypeassert // heap element type is fixed to readyNode
func (h *readyHeap) Pop() any {
	old := *h
	n := len(old)
	item := old[n-1]
	*h = old[:n-1]
	return item
}

func parseNotifyTarget(raw string, idToIdx map[string]int) (string, string, bool) {
	if _, ok := idToIdx[raw]; ok {
		return raw, "", true
	}
	if idx := strings.LastIndex(raw, ":"); idx > 0 {
		id, action := raw[:idx], raw[idx+1:]
		if _, ok := idToIdx[id]; ok {
			return id, action, true
		}
	}
	return "", "", false
}

func order(rs []resource.Resource) ([]resource.Resource, error) {
	n := len(rs)
	idToIdx := make(map[string]int, n)
	for i, r := range rs {
		id := r.ID()
		if _, dup := idToIdx[id]; dup {
			return nil, fmt.Errorf("duplicate resource id %q", id)
		}
		idToIdx[id] = i
	}

	edges := make([]sets.Set[int], n)
	inDegree := make([]int, n)
	addEdge := func(from, to int) {
		if !edges[from].Contains(to) {
			edges[from].Add(to)
			inDegree[to]++
		}
	}

	for i, r := range rs {
		dp, ok := r.(resource.DependencyProvider)
		if !ok {
			continue
		}
		id := r.ID()
		for _, target := range dp.BeforeIDs() {
			j, exists := idToIdx[target]
			if !exists {
				return nil, fmt.Errorf("%s: unknown before target %q", id, target)
			}
			if j == i {
				return nil, fmt.Errorf("%s: cannot declare before on itself", id)
			}
			addEdge(i, j)
		}
		for _, target := range dp.AfterIDs() {
			j, exists := idToIdx[target]
			if !exists {
				return nil, fmt.Errorf("%s: unknown after target %q", id, target)
			}
			if j == i {
				return nil, fmt.Errorf("%s: cannot declare after on itself", id)
			}
			addEdge(j, i)
		}
		for _, raw := range dp.NotifyTargets() {
			targetID, action, exists := parseNotifyTarget(raw, idToIdx)
			if !exists {
				return nil, fmt.Errorf("%s: unknown notify target %q", id, raw)
			}
			if targetID == id {
				return nil, fmt.Errorf("%s: cannot notify itself", id)
			}
			notifier, ok := rs[idToIdx[targetID]].(resource.Notifier)
			if !ok {
				return nil, fmt.Errorf("%s: notify target %q does not support notifications", id, targetID)
			}
			if err := notifier.ValidateNotifyAction(action); err != nil {
				return nil, fmt.Errorf("%s: %w", id, err)
			}
		}
	}

	var ready readyHeap
	for i, r := range rs {
		if inDegree[i] == 0 {
			ready = append(ready, readyNode{idx: i, phase: r.Phase()})
		}
	}
	heap.Init(&ready)

	out := make([]resource.Resource, 0, n)
	for ready.Len() > 0 {
		node := heap.Pop(&ready).(readyNode) //nolint:forcetypeassert // heap element type is fixed to readyNode
		out = append(out, rs[node.idx])
		for next := range edges[node.idx].All() {
			inDegree[next]--
			if inDegree[next] == 0 {
				heap.Push(&ready, readyNode{idx: next, phase: rs[next].Phase()})
			}
		}
	}

	if len(out) != n {
		var stuck []string
		for i, deg := range inDegree {
			if deg > 0 {
				stuck = append(stuck, rs[i].ID())
			}
		}
		slices.Sort(stuck)
		return nil, fmt.Errorf("dependency cycle involving: %s", strings.Join(stuck, ", "))
	}
	return out, nil
}

func notifyActionRank(action string) int {
	switch action {
	case "":
		return 0
	case "reload", "up":
		return 1
	case "restart", "reload-or-restart":
		return 2
	case "recreate":
		return 3
	default:
		return 1
	}
}

func mergeNotifyAction(cur, next string) string {
	if notifyActionRank(next) > notifyActionRank(cur) {
		return next
	}
	return cur
}

// Plan is strictly read-only: it validates, orders, and calls Check without
// ever calling Apply.
func (e *Engine) Plan(ctx context.Context, rs []resource.Resource) ([]Change, error) {
	ordered, err := order(rs)
	if err != nil {
		return nil, err
	}
	var changes []Change
	for _, r := range ordered {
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
	idToIdx := make(map[string]int, len(rs))
	for i, r := range rs {
		byID[r.ID()] = r
		idToIdx[r.ID()] = i
	}
	var results []Result
	var postReloads []resource.PostReloader
	pendingNotify := make(map[string]string)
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
			if dp, ok := r.(resource.DependencyProvider); ok {
				for _, raw := range dp.NotifyTargets() {
					targetID, action, exists := parseNotifyTarget(raw, idToIdx)
					if !exists {
						continue
					}
					if prev, seen := pendingNotify[targetID]; seen {
						pendingNotify[targetID] = mergeNotifyAction(prev, action)
					} else {
						pendingNotify[targetID] = action
					}
				}
			}
		}
		results = append(results, Result{ID: r.ID(), Changed: changed})
	}
	if len(pendingNotify) > 0 {
		notified := sets.New[string]()
		notifyTarget := func(id string) error {
			action, want := pendingNotify[id]
			if !want || notified.Contains(id) {
				return nil
			}
			notified.Add(id)
			notifier, ok := byID[id].(resource.Notifier)
			if !ok {
				return nil
			}
			slog.Info("notifying resource", "id", id, "action", action)
			if err := notifier.Notify(ctx, action); err != nil {
				return fmt.Errorf("notify %s: %w", id, err)
			}
			return nil
		}
		for _, c := range changes {
			if err := notifyTarget(c.ID); err != nil {
				return results, err
			}
		}
		for _, r := range rs {
			if err := notifyTarget(r.ID()); err != nil {
				return results, err
			}
		}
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

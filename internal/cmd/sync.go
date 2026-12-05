package cmd

import (
	"github.com/dowhaus/apprun"
	"github.com/dowhaus/gofig/internal/runner"
)

func syncCmd(c *apprun.Cmd) func() error {
	diff := c.RegisterBool("diff", "d", false, "show config diff against upstream")
	plan := c.RegisterBool("plan", "p", false, "plan drift against the upstream commit")

	return func() error {
		r, err := runner.New(
			c.GetString("config-dir"),
			c.GetString("bucket"),
			c.GetString("key"),
			runner.WithUpdate(c.GetBool("update")),
			runner.WithDiff(diff || c.GetBool("verbose")),
			runner.WithVersion(apprun.Version),
			runner.WithSummary(c.AddSummary("gofig")),
		)
		if err != nil {
			return err
		}
		return r.Sync(c.Context(), runner.SyncOptions{Diff: diff, Plan: plan})
	}
}

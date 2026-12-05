package cmd

import (
	"github.com/dowhaus/apprun"
	"github.com/dowhaus/gofig/internal/runner"
)

func runCmd(c *apprun.Cmd) func() error {
	return func() error {
		r, err := runner.New(
			c.GetString("config-dir"),
			c.GetString("bucket"),
			c.GetString("key"),
			runner.WithUpdate(c.GetBool("update")),
			runner.WithInput(c.Stdin()),
			runner.WithErrorOutput(c.Stderr()),
			runner.WithSummary(c.AddSummary("gofig")),
		)
		if err != nil {
			return err
		}
		return r.Run(c.Context(), c.GetBool("yes"))
	}
}

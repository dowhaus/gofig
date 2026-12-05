package cmd

import (
	"time"

	"github.com/dowhaus/apprun"
	"github.com/dowhaus/gofig/internal/runner"
)

func gcCmd(c *apprun.Cmd) func() error {
	keep := c.RegisterInt("keep", "", 20, "keep this many newest entries")
	maxAge := c.RegisterDuration("age", "", 30*24*time.Hour, "prune entries older than this")

	return func() error {
		r, err := runner.New(
			c.GetString("config-dir"),
			c.GetString("bucket"),
			c.GetString("key"),
			runner.WithUpdate(c.GetBool("update")),
			runner.WithSummary(c.AddSummary("gofig")),
		)
		if err != nil {
			return err
		}
		_, err = r.GC(maxAge, keep)
		return err
	}
}

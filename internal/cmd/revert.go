package cmd

import (
	"github.com/dowhaus/apprun"
	"github.com/dowhaus/gofig/internal/runner"
)

func revertCmd(c *apprun.Cmd) func() error {
	hash := c.RegisterString("hash", "", "", "filebucket content hash", apprun.Required())
	target := c.RegisterString("target", "t", "", "target path", apprun.Required())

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
		return r.Restore(hash, target)
	}
}

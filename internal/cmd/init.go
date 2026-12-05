package cmd

import (
	"github.com/dowhaus/apprun"
	"github.com/dowhaus/gofig/internal/runner"
)

func initCmd(c *apprun.Cmd) func() error {
	url := c.RegisterString("url", "r", "", "config repository URL", apprun.Required())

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
		return r.Init(c.Context(), url)
	}
}

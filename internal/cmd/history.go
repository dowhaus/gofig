package cmd

import (
	"time"

	"github.com/dowhaus/apprun"
	"github.com/dowhaus/gofig/internal/runner"
)

func historyCmd(c *apprun.Cmd) func() error {
	return func() error {
		r, err := runner.New(
			c.GetString("config-dir"),
			c.GetString("bucket"),
			c.GetString("key"),
			runner.WithSummary(c.AddSummary("gofig")),
		)
		if err != nil {
			return err
		}
		entries, err := r.History()
		if err != nil {
			return err
		}
		s := c.Summary()
		for _, e := range entries {
			s.AddLinef("%s  %s  %s  %s", e.SavedAt.Format(time.RFC3339), e.RunID, e.Hash, e.Path)
		}
		s.SetCounter("entries", int64(len(entries)))
		return nil
	}
}

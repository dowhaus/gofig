package cmd

import (
	"github.com/dowhaus/apprun"
	"github.com/dowhaus/gofig/internal/doctor"
	"github.com/dowhaus/gofig/internal/identity"
)

func doctorCmd(c *apprun.Cmd) func() error {
	return func() error {
		configDir := c.GetString("config-dir")
		doctor.New(
			configDir,
			identity.Path(configDir),
			c.GetString("key"),
		).Run(c.Context(), c.Stdout())
		return nil
	}
}

package cmd

import (
	"os"

	"github.com/dowhaus/apprun"
	"github.com/dowhaus/gofig/internal/hacall"
)

func haCallCmd(c *apprun.Cmd) func() error {
	c.RegisterString("env-file", "", "", "env file providing HASS_URL and HASS_TOKEN (process environment wins)")
	c.RegisterStrings("service", "s", nil, "service to call as domain.service (repeatable, called in order)")
	c.RegisterStrings("data", "", nil, "service data as key=value; JSON values are sent typed (repeatable)")
	c.RegisterBool("strict", "", false, "fail instead of skipping when HASS_URL or HASS_TOKEN is missing")

	return func() error {
		return hacall.Run(c.Context(), hacall.Options{
			EnvFile:  c.GetString("env-file"),
			Services: c.GetStrings("service"),
			Data:     c.GetStrings("data"),
			Update:   c.GetBool("update"),
			Strict:   c.GetBool("strict"),
			Getenv:   os.Getenv,
		})
	}
}

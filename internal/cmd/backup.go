package cmd

import (
	"github.com/dowhaus/apprun"
	"github.com/dowhaus/gofig/internal/runner"
)

func backupCmd(c *apprun.Cmd) func() error {
	backupConfig := c.RegisterString("backup-config", "", "", "standalone YAML backup config file (default: load from --config-dir)")
	target := c.RegisterString("target", "t", "", "run only the named backup target")

	return func() error {
		r, err := runner.New(
			c.GetString("config-dir"),
			c.GetString("bucket"),
			c.GetString("key"),
			runner.WithUpdate(c.GetBool("update")),
			runner.WithSummary(c.AddSummary("gofig backup")),
		)
		if err != nil {
			return err
		}
		return r.Backup(c.Context(), runner.BackupOptions{
			BackupConfig: backupConfig,
			Target:       target,
		})
	}
}

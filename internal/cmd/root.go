// Package cmd wires gofig subcommands into apprun.
package cmd

import "github.com/dowhaus/apprun"

const (
	defaultConfigDir  = "/etc/gofig/config"
	defaultBucketRoot = "/var/lib/gofig/bucket"
	defaultKeyPath    = "/etc/gofig/deploy_key"
)

// RootCmd registers persistent flags and gofig subcommands.
func RootCmd(c *apprun.Cmd) func() error {
	c.RegisterPersistentString("config-dir", "", defaultConfigDir, "config repo directory")
	c.RegisterPersistentString("bucket", "", defaultBucketRoot, "filebucket root")
	c.RegisterPersistentString("key", "", defaultKeyPath, "read-only GitHub deploy key")
	c.RegisterPersistentBool("yes", "y", false, "skip run confirmation")

	c.AddSubCommand("init", "generate deploy and age keys, host identity, and config repo (use -u to write)", initCmd)
	c.AddSubCommand("sync", "check or pull the config repo (use -u to write)", syncCmd)
	c.AddSubCommand("run", "plan or converge against the local config (use -u to write)", runCmd)
	c.AddSubCommand("history", "list filebucket entries", historyCmd)
	c.AddSubCommand("revert", "restore a filebucket entry to a target (use -u to write)", revertCmd)
	c.AddSubCommand("gc", "prune old filebucket entries (use -u to write)", gcCmd)
	c.AddSubCommand("doctor", "check bootstrap prerequisites", doctorCmd)
	c.AddSubCommand("secrets", "manage least-privilege age recipients for config repo secrets", secretsCmd)
	c.AddSubCommand("backup", "back up configured host databases and files (use -u to write)", backupCmd)
	c.AddSubCommand("self-update", "check for or install the latest gofig release (use -u to write)", selfUpdateCmd)
	c.AddSubCommand("ha-call", "call Home Assistant services, e.g. from reload hooks (use -u to write)", haCallCmd)

	// No root action: bare `gofig` prints help.
	return nil
}

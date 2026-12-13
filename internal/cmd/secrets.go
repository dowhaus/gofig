package cmd

import (
	"errors"
	"fmt"
	"strings"

	"github.com/dowhaus/apprun"
	"github.com/dowhaus/gofig/internal/secrets"
)

func secretsCmd(c *apprun.Cmd) func() error {
	c.RegisterPersistentString("repo", "", ".", "gofig config repo root")
	c.RegisterPersistentString("identity", "i", "", "age identity file (defaults to $AGE_IDENTITY or ~/.config/age/{keys.txt,key.txt})")

	c.AddSubCommand("plan", "show who can decrypt each secret and what is stale", secretsPlanCmd(false))
	c.AddSubCommand("check", "fail if any secret is stale or inconsistent", secretsPlanCmd(true))
	c.AddSubCommand("sync", "re-encrypt stale secrets to their computed recipients (use -u to write)", secretsSyncCmd)
	c.AddSubCommand("encrypt", "encrypt <plaintext|-> <secrets/....age> to computed recipients (use -u to write)", secretsEncryptCmd)

	return nil
}

func secretsPlanCmd(strict bool) func(*apprun.Cmd) func() error {
	return func(c *apprun.Cmd) func() error {
		return func() error {
			p, _, err := secrets.BuildPlan(c.GetString("repo"))
			if err != nil {
				return err
			}
			for _, e := range p.Entries {
				status := "ok"
				switch {
				case !e.Exists:
					status = "MISSING"
				case e.Stale:
					status = "STALE"
				}
				who := "admins only"
				if len(e.Hosts) > 0 {
					who = "admins + " + strings.Join(e.Hosts, ", ")
				}
				fmt.Fprintf(c.Stdout(), "%-8s %s  ->  %s\n", status, e.Path, who)
			}
			for _, o := range p.Orphans {
				fmt.Fprintf(c.Stdout(), "warning: %s is not decrypted by any host (admin-only)\n", o)
			}
			for _, pr := range p.Problems {
				fmt.Fprintf(c.Stdout(), "problem: %s\n", pr)
			}
			if len(p.Stale) > 0 {
				fmt.Fprintf(c.Stdout(), "%d secret(s) need re-encryption: run `gofig secrets sync -u`\n", len(p.Stale))
			}
			if strict && (len(p.Stale) > 0 || len(p.Problems) > 0) {
				return errors.New("secrets are out of date or inconsistent")
			}
			return nil
		}
	}
}

func secretsSyncCmd(c *apprun.Cmd) func() error {
	force := c.RegisterBool("force", "f", false, "re-encrypt even if the index is up to date")

	return func() error {
		_, err := secrets.Sync(c.GetString("repo"), secrets.SyncOptions{
			Identity: c.GetString("identity"),
			Update:   c.GetBool("update"),
			Force:    force,
		})
		return err
	}
}

func secretsEncryptCmd(c *apprun.Cmd) func() error {
	from := c.RegisterString("from", "f", "", "plaintext file path or - for stdin", apprun.Required())
	to := c.RegisterString("to", "t", "", "repo-relative secrets/**/*.age destination", apprun.Required())

	return func() error {
		return secrets.Encrypt(c.GetString("repo"), from, to, secrets.EncryptOptions{
			Update: c.GetBool("update"),
			Stdin:  c.Stdin(),
		})
	}
}

// Command gofig is a small, declarative, idempotent config manager.
package main

import (
	"os"

	"github.com/dowhaus/apprun"
	"github.com/dowhaus/gofig/internal/cmd"
	"github.com/dowhaus/gofig/internal/notify"
)

func main() {
	gofig := apprun.NewCLI(
		cmd.RootCmd,
		"gofig",
		"Declarative, idempotent configuration management",
		apprun.WithAutoDotEnv(true),
		apprun.WithSummaryMailer(notify.NewFromConfig(
			"gofig",
			os.Getenv,
			"/config/gofig",
			"/config/gofig/secrets",
			"/etc/gofig",
			"/etc/gofig/secrets",
		)),
	)
	gofig.Run()
}

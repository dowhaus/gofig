// Command gofig is a small, declarative, idempotent config manager.
package main

import (
	"fmt"
	"os"

	"github.com/dowhaus/apprun"
	"github.com/dowhaus/gofig/internal/cmd"
	"github.com/dowhaus/gofig/internal/notify"
)

func main() {
	if err := notify.LoadEnvFileFromArgs(os.Args[1:], os.Setenv, os.Getenv); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	gofig := apprun.NewCLI(
		cmd.RootCmd,
		"gofig",
		"Declarative, idempotent configuration management",
		apprun.WithAutoDotEnv(true),
		apprun.WithSummaryMailer(notify.NewFromEnv(os.Getenv)),
	)
	gofig.Run()
}

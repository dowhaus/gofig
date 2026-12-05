// Command gofig is a small, declarative, idempotent config manager.
package main

import (
	"github.com/dowhaus/apprun"
	"github.com/dowhaus/gofig/internal/cmd"
)

func main() {
	gofig := apprun.NewCLI(
		cmd.RootCmd,
		"gofig",
		"Declarative, idempotent configuration management",
		apprun.WithAutoDotEnv(true),
	)
	gofig.Run()
}

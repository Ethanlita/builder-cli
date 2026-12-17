// Command xb is the XBuilder CLI.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/goplus/builder-cli/internal/cli"
	"github.com/goplus/builder-cli/internal/clierr"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	app, err := cli.NewSystemApp(version)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(int(clierr.ExitError))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := cli.Run(ctx, app, os.Args[1:])
	stop()
	os.Exit(int(code))
}

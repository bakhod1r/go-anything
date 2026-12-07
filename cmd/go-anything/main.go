// Command go-anything ports code to Go piece by piece and checks each piece
// against what the original did.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/bakhod1r/go-anything/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := cli.Run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

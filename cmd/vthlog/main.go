// Command vthlog answers "what just went wrong?" from Veratheon's JSON log
// lines. Run `vthlog help` for the commands; the work is in internal/logread.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/rafritts/veratheon-tyrant/internal/logread"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := logread.Run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

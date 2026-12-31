package main

import (
	"context"
	"os"
	"os/signal"
	"remoteagent/internal/cli"
	"syscall"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := cli.Controller(ctx)
	stop()
	os.Exit(code)
}

package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"remoteagent/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := cli.RemoteAgent(ctx)
	stop()
	os.Exit(code)
}

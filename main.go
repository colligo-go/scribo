package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/colligo-go/scribo/internal/cli"
)

func main() {
	os.Exit(run())
}

func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		stop()
	}()

	return cli.Execute(ctx)
}

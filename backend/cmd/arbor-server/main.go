package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/songsong/arbor/backend/bootstrap"
)

func main() {
	opts := bootstrap.OptionsFromEnv()

	app, err := bootstrap.Start(context.Background(), opts)
	if err != nil {
		log.Fatalf("[arbor-server] failed to start: %v", err)
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-sigCh:
		log.Printf("[arbor-server] received signal %s, shutting down...", sig)
	case err := <-app.Err():
		if err != nil {
			log.Fatalf("[arbor-server] server error: %v", err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := app.Shutdown(ctx); err != nil {
		log.Printf("[arbor-server] shutdown warning: %v", err)
	}
}

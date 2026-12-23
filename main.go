package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func setting(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func main() {
	port := setting("PORT", "8787")
	if len(os.Args) > 1 && os.Args[1] == "health" {
		reply, err := http.Get("http://127.0.0.1:" + port + "/healthz")
		if err != nil || reply.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		return
	}
	dir := setting("DATA_DIR", "data")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	hub := newHub(time.Duration(loadSettings(dir).DelaySeconds) * time.Second)
	feed := &Feed{league: setting("LEAGUE", "football/nfl"), hub: hub}
	go feed.run(ctx)
	go func() {
		for now := range time.Tick(100 * time.Millisecond) {
			hub.tick(now)
		}
	}()

	server := &http.Server{
		Addr:              ":" + port,
		Handler:           (&Server{hub: hub, dir: dir}).routes(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		<-ctx.Done()
		server.Close()
	}()
	log.Printf("listening on :%s for %s", port, feed.league)
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

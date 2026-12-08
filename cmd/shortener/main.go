package main

import (
	"crypto/rand"
	"errors"
	"flag"
	"log"
	"net/http"
	"time"

	"shortener/internal/app"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "HTTP listen address")
	base := flag.String("base-url", "http://localhost:8080", "public base URL")
	flag.Parse()

	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		log.Fatalf("generate session secret: %v", err)
	}
	handler, err := app.New(*base, secret)
	if err != nil {
		log.Fatal(err)
	}
	server := http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	log.Printf("listening on %s", *addr)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

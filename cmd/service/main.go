package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/nicumicle/parallel/internal/api"
)

func main() {
	port := flag.Int("port", 8080, "HTTP server port. Default 8080.")
	flag.Parse()

	if err := run(*port); err != nil {
		log.Fatalf("Error running server: %s", err.Error())
	}
}

func run(port int) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	srv := &http.Server{
		Addr:         fmt.Sprintf(":%d", port),
		BaseContext:  func(l net.Listener) context.Context { return ctx },
		ReadTimeout:  time.Second * 30,
		WriteTimeout: time.Second * 30,
		Handler:      api.NewAPI(),
	}

	srvErr := make(chan error, 1)
	go func() {
		log.Printf("Server started at 0.0.0.0:%d\n", port)
		srvErr <- srv.ListenAndServe()
	}()

	select {
	case err := <-srvErr:
		return err
	case <-ctx.Done():
		stop()
	}

	return srv.Shutdown(context.Background())
}

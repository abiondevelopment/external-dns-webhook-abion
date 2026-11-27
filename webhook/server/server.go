package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/abiondevelopment/external-dns-webhook-abion/webhook"
	"github.com/abiondevelopment/external-dns-webhook-abion/webhook/configuration"
	"github.com/go-chi/chi/v5"

	log "github.com/sirupsen/logrus"
)

// Init server initialization function
// The server will respond to the following endpoints:
// - / (GET): initialization, negotiates headers and returns the domain filter
// - /records (GET): returns the current records
// - /records (POST): applies the changes
// - /adjustendpoints (POST): executes the AdjustEndpoints method
func Init(config configuration.Configuration, p *webhook.Webhook) *http.Server {
	r := chi.NewRouter()
	r.Get("/", p.Negotiate)
	r.Get("/records", p.Records)
	r.Post("/records", p.ApplyChanges)
	r.Post("/adjustendpoints", p.AdjustEndpoints)

	srv := createHTTPServer(fmt.Sprintf("%s:%d", config.ServerHost, config.ServerPort), r, config.ServerReadTimeout, config.ServerWriteTimeout)
	start(srv)
	return srv
}

// InitHealth starts the health server, responding to /healthz (GET), which is exposed for Kubernetes probes
func InitHealth(config configuration.Configuration) *http.Server {
	r := chi.NewRouter()
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	srv := createHTTPServer(fmt.Sprintf("%s:%d", config.HealthHost, config.HealthPort), r, config.ServerReadTimeout, config.ServerWriteTimeout)
	start(srv)
	return srv
}

func start(srv *http.Server) {
	go func() {
		log.Infof("starting server on addr: '%s' ", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("can't serve on addr: '%s', error: %v", srv.Addr, err)
		}
	}()
}

func createHTTPServer(addr string, hand http.Handler, readTimeout, writeTimeout time.Duration) *http.Server {
	return &http.Server{
		ReadTimeout:       readTimeout,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      writeTimeout,
		Addr:              addr,
		Handler:           hand,
	}
}

// ShutdownGracefully gracefully shutdown the http servers
func ShutdownGracefully(servers ...*http.Server) {
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT)
	sig := <-sigCh
	log.Infof("shutting down server due to received signal: %v", sig)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, srv := range servers {
		if err := srv.Shutdown(ctx); err != nil {
			log.Errorf("error shutting down server on addr: '%s', error: %v", srv.Addr, err)
		}
	}
}

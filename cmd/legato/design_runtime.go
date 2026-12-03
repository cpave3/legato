package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/server"
	"github.com/cpave3/legato/internal/service"
)

// wireDesigns gives a web server its designs (LEG-768) and starts the
// design content origin beside it: a listener of its own, with the web
// server's TLS, that serves only the files of design revisions. It returns
// what stops that listener.
func wireDesigns(srv *server.Server, cfg *config.Config, db *store.Store, bus *events.Bus, agents service.AgentService, webPort, certFile, keyFile string) func() {
	svc := newDesignService(cfg, db, bus)
	if messenger, ok := agents.(service.DesignMessenger); ok && agents != nil {
		svc.SetMessenger(messenger)
	}
	go func() {
		if err := svc.SweepFiles(context.Background()); err != nil {
			log.Printf("designs: sweeping kept files: %v", err)
		}
	}()
	srv.StartDesignEvents()
	addr := config.DesignContentAddr(cfg, webPort)
	ln, err := net.Listen("tcp", addr)
	if addr == "" || err != nil {
		log.Printf("designs: the content origin cannot listen on %q: %v; designs are listed, but their frames do not show", addr, err)
		srv.SetDesignService(svc, "")
		return func() {}
	}
	_, contentPort, _ := net.SplitHostPort(ln.Addr().String())
	srv.SetDesignService(svc, contentPort)
	scheme := "http"
	if certFile != "" && keyFile != "" {
		scheme = "https"
	}
	handler := server.NewDesignContentHandler(svc, server.DesignContentOptions{
		// Legato's own web UI, on the host the frame was asked for: the
		// page that embeds it built its address from that host.
		FrameAncestors: func(r *http.Request) []string {
			host := r.Host
			if h, _, err := net.SplitHostPort(r.Host); err == nil {
				host = h
			}
			return []string{scheme + "://" + net.JoinHostPort(host, webPort)}
		},
	})
	content := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		var err error
		if scheme == "https" {
			err = content.ServeTLS(ln, certFile, keyFile)
		} else {
			err = content.Serve(ln)
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("designs: content origin: %v", err)
		}
	}()
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = content.Shutdown(ctx)
	}
}

package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"golang.org/x/sys/unix"
)

const (
	applicationShutdownTimeout = 10 * time.Second
	tuiShutdownTimeout         = 2 * time.Second
)

type teaProgram interface {
	Run() (tea.Model, error)
	Quit()
	Kill()
}

func hostSignals() chan os.Signal {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM)
	return ch
}

func logHostSignal(host string, sig os.Signal) {
	reason := sig.String()
	if s, ok := sig.(syscall.Signal); ok {
		reason = unix.SignalName(s)
	}
	if restartInPlace.Load() {
		reason += " (restart requested)"
	} else if restartRequested.Load() {
		reason += " (update)"
	}
	log.Printf("%s stopping: %s", host, reason)
}

func hostFailure(host, step string, err error) {
	log.Printf("%s stopping: %s: %v", host, step, err)
	if host == "TUI" {
		fmt.Fprintf(os.Stderr, "%s: %v\n", step, err)
	}
}

func runHTTPServer(signals <-chan os.Signal, start func() error, stop func(context.Context) error) error {
	done := make(chan error, 1)
	go func() { done <- start() }()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			hostFailure("serve", "server", err)
			return err
		}
		log.Print("serve stopping: server closed")
	case sig := <-signals:
		logHostSignal("serve", sig)
		fmt.Println("\nShutting down...")
		if err := stopWithTimeout(applicationShutdownTimeout, stop); err != nil {
			log.Printf("server shutdown: %v", err)
			return err
		}
		if err := <-done; err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("server: %v", err)
			return err
		}
	}
	return nil
}

func runProgram(program teaProgram, signals <-chan os.Signal) error {
	return runProgramWithTimeout(program, signals, tuiShutdownTimeout)
}

func runProgramWithTimeout(program teaProgram, signals <-chan os.Signal, timeout time.Duration) error {
	done := make(chan error, 1)
	go func() {
		_, err := program.Run()
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			log.Print("TUI stopping: quit")
		} else {
			log.Printf("TUI stopping: %v", err)
		}
		return err
	case sig := <-signals:
		logHostSignal("TUI", sig)
		// Quit sends on an unbuffered channel. A stuck Update must not
		// prevent the timeout from calling Kill.
		go program.Quit()
		select {
		case err := <-done:
			return err
		case <-time.After(timeout):
			program.Kill()
		}
		select {
		case err := <-done:
			// A forced Kill is expected. Bubble Tea also wraps real
			// failures (input errors and panics) with ErrProgramKilled.
			if err == tea.ErrProgramKilled {
				return nil
			}
			return err
		case <-time.After(timeout):
			return context.DeadlineExceeded
		}
	}
}

func stopWithTimeout(timeout time.Duration, stop func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return stop(ctx)
}

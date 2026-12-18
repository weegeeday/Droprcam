package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	fmt.Println("======================================")
	fmt.Println("      Dropcam Connect Replacement     ")
	fmt.Println("======================================")

	// Catch termination even during the initial filter pulse.
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(c)

	// 1. Initialize Hardware (ALSA, GPIOs, mediaserver)
	if err := initHDHardware(); err != nil {
		log.Printf("Failed to initialize hardware: %v", err)
		os.Exit(1)
	}

	// 2. Start HTTP API
	apiFailure := make(chan error, 1)
	go func() { apiFailure <- StartAPI() }()

	if err := waitForShutdown(c, apiFailure, nil); err != nil {
		log.Printf("%v", err)
	}
	fmt.Println("\nShutting down Dropcam Daemon...")
}

func waitForShutdown(signals <-chan os.Signal, apiFailure, streamFailure <-chan error) error {
	var reason error
	select {
	case <-signals:
	case err := <-apiFailure:
		reason = fmt.Errorf("HTTP API stopped: %v", err)
	case err := <-streamFailure:
		reason = fmt.Errorf("Video stream stopped: %v. Restarting through boot supervisor.", err)
	}
	if err := controls.shutdown(); err != nil {
		reason = errors.Join(reason, fmt.Errorf("release IR strobe: %w", err))
	}
	return reason
}

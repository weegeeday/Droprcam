package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
)

// A nil channel leaves RTSP entirely to the HD firmware.
func startPublisher(profile boardProfile, publish func() error) <-chan error {
	if !profile.framedVideo {
		return nil
	}
	stopped := make(chan error, 1)
	go func() { stopped <- publish() }()
	return stopped
}

func main() {
	version, err := readHWVersion("/mnt/dropcam/hwver")
	if err != nil {
		reportFailure("Skipping hardware initialization: %v", err)
		os.Exit(1)
	}
	active = profileFor(version)
	if active.framedVideo {
		if output, err := cameraLog("droprcam"); err == nil {
			defer output.Close()
			os.Stdout, os.Stderr = output, output
			log.SetOutput(output)
		} else {
			log.Printf("Could not open syslog output: %v", err)
		}
	}
	fmt.Println("======================================")
	fmt.Println("      Dropcam Connect Replacement     ")
	fmt.Println("======================================")

	// Catch termination even during the initial filter pulse.
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(c)

	// 1. Initialize Hardware (ALSA, GPIOs, mediaserver)
	if err := InitHardware(version); err != nil {
		reportFailure("Failed to initialize hardware: %v", err)
		os.Exit(1)
	}

	// 2. Only the Pro v3 needs the Go RTSP publisher.
	if active.framedVideo {
		defer stopMedia()
	}
	streamFailure := startPublisher(active, StartStreamMuxer)

	// 3. Start HTTP API
	apiFailure := make(chan error, 1)
	go func() { apiFailure <- StartAPI() }()

	if err := waitForShutdown(c, apiFailure, streamFailure); err != nil {
		reportFailure("%v", err)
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

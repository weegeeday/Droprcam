package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"time"
)

// Give native children a real file descriptor so their descendants inherit it.
// The logger drains the pipe independently of the daemon's supervision loop.
func cameraLog(tag string) (*os.File, error) {
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	logger := exec.Command("logger", "-t", tag)
	logger.Stdin = reader
	if err := logger.Start(); err != nil {
		writer.Close()
		return nil, err
	}
	go logger.Wait()
	return writer, nil
}

func startMedia(cmd *exec.Cmd, tag string) error {
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if output, err := cameraLog(tag); err == nil {
		defer output.Close()
		cmd.Stdout, cmd.Stderr = output, output
	} else {
		fmt.Fprintf(os.Stderr, "%s logger unavailable: %v\n", tag, err)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		err := cmd.Wait()
		fmt.Fprintf(os.Stderr, "%s exited: %v (%s)\n", tag, err, cmd.ProcessState)
	}()
	return nil
}

// The local BusyBox log retains only errors. Keep diagnostics available
// during a network outage without blocking the supervisor indefinitely.
func reportFailure(format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	if !active.framedVideo {
		log.Print(message)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, "logger", "-p", "user.err", "-t", "droprcam", message).Run(); err != nil {
		log.Print(message)
	}
}

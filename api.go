package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"strings"
)

func audioCommand(ctx context.Context, program string) *exec.Cmd {
	args := []string{"-f", "S16_LE", "-r", "16000", "-c", "1"}
	if active.audioPCMConfig == "" {
		return exec.CommandContext(ctx, program, args...)
	}
	cmd := exec.CommandContext(ctx, program, append(args, "-D", "droprcam", "-t", "raw")...)
	cmd.Env = append(os.Environ(), "ALSA_CONFIG_PATH="+audioPCMConfigPath)
	return cmd
}

type Response struct {
	Status  string `json:"status"`
	Message string `json:"message"`
}

func sendJSON(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(Response{
		Status:  "ok",
		Message: msg,
	})
}

func apiHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		id, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
		if err != nil {
			http.Error(w, "Boot identifier unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprintf(w, "droprcam %s", strings.TrimSpace(string(id)))
	})
	mux.HandleFunc("/night_vision/on", func(w http.ResponseWriter, r *http.Request) {
		if err := controls.setNight(true); err != nil {
			log.Printf("Camera control: %v", err)
			http.Error(w, "Camera control failed", http.StatusInternalServerError)
			return
		}
		sendJSON(w, http.StatusOK, "Night vision enabled")
	})

	mux.HandleFunc("/night_vision/off", func(w http.ResponseWriter, r *http.Request) {
		if err := controls.setNight(false); err != nil {
			log.Printf("Camera control: %v", err)
			http.Error(w, "Camera control failed", http.StatusInternalServerError)
			return
		}
		sendJSON(w, http.StatusOK, "Night vision disabled")
	})

	mux.HandleFunc("/led/", func(w http.ResponseWriter, r *http.Request) {
		color := r.URL.Path[len("/led/"):]
		switch color {
		case "blue", "yellow", "red", "off":
		case "white":
			if active.framedVideo {
				http.Error(w, "Unsupported LED effect", http.StatusBadRequest)
				return
			}
		default:
			http.Error(w, "Unsupported LED effect", http.StatusBadRequest)
			return
		}
		if err := controls.setLED(color); err != nil {
			log.Printf("Camera control: %v", err)
			http.Error(w, "Camera control failed", http.StatusInternalServerError)
			return
		}
		sendJSON(w, http.StatusOK, fmt.Sprintf("LED set to %s", color))
	})

	mux.HandleFunc("/intercom", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		// Pipe the HTTP request body directly to aplay
		// We expect RAW S16_LE 16kHz audio or similar.
		// You might need to adjust the format parameters depending on what the client sends.
		cmd := audioCommand(r.Context(), "aplay")
		cmd.Stdin = r.Body
		if err := cmd.Run(); err != nil {
			http.Error(w, fmt.Sprintf("aplay failed: %v", err), http.StatusInternalServerError)
			return
		}

		sendJSON(w, http.StatusOK, "Audio played successfully")
	})

	mux.HandleFunc("/mic", func(w http.ResponseWriter, r *http.Request) {
		// Set headers for raw PCM audio stream
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Connection", "keep-alive")

		// Bind the command strictly to the HTTP request context.
		// When the client disconnects, the context cancels and kills arecord automatically!
		cmd := audioCommand(r.Context(), "arecord")
		cmd.Stdout = w

		fmt.Println("[+] Client connected to /mic. Streaming audio...")
		if err := cmd.Run(); err != nil {
			fmt.Printf("[-] arecord stopped: %v\n", err)
		}
		fmt.Println("[+] Client disconnected from /mic.")
	})

	return mux
}

func StartAPI() error {
	fmt.Println("[+] Starting HTTP API on port 8080...")
	return http.ListenAndServe(":8080", apiHandler())
}

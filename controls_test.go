package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func mockControls(t *testing.T, write func(string, string) error) {
	previous, profile := controls, active
	t.Cleanup(func() { controls, active = previous, profile })
	active = proV3Profile
	controls = &cameraControls{dir: t.TempDir(), write: func(path string, data []byte, _ os.FileMode) error {
		return write(strings.TrimPrefix(path, "/sys/class/gpio/gpio"), string(data))
	}}
}

func controlResponse(path string) int {
	rr := httptest.NewRecorder()
	apiHandler().ServeHTTP(rr, httptest.NewRequest("GET", path, nil))
	return rr.Code
}

func TestControlErrorsAndStrobeCleanup(t *testing.T) {
	var calls []string
	fail := "88/value"
	mockControls(t, func(path, value string) error {
		calls = append(calls, path+"="+value)
		if path == fail {
			return os.ErrPermission
		}
		return nil
	})
	for _, profile := range []boardProfile{proV3Profile, hdProfile} {
		active = profile
		fail = active.irStrobe + "/value"
		for _, path := range []string{"/night_vision/on", "/night_vision/off"} {
			calls = nil
			if controlResponse(path) != 500 || len(calls) < 3 || calls[2] != fail+"=0" {
				t.Errorf("%s: %v", path, calls)
			}
		}
		fail = active.ledRed + "/value"
		if controlResponse("/led/red") != 500 {
			t.Error("ignored LED error")
		}
		fail = "/sys/class/backlight/pwm-backlight.0/brightness"
		if controlResponse("/night_vision/on") != 500 || calls[len(calls)-1] != "16/value=0" {
			t.Error("ignored brightness error")
		}
	}
}

func TestOppositePulsesCannotOverlap(t *testing.T) {
	var mu sync.Mutex
	var high bool
	started := make(chan struct{}, 2)
	mockControls(t, func(path, value string) error {
		mu.Lock()
		defer mu.Unlock()
		if path == active.irDir+"/value" && high {
			t.Error("changed direction during pulse")
		}
		if path == active.irStrobe+"/value" {
			high = value == "1"
			if high {
				started <- struct{}{}
			}
		}
		return nil
	})
	done := make(chan error, 2)
	go func() { done <- controls.setNight(true) }()
	<-started
	go func() { done <- controls.setNight(false) }()
	for i := 0; i < 2; i++ {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
}

func TestProWarmControlsAndColdDefaults(t *testing.T) {
	values := map[string]string{}
	mockControls(t, func(path, value string) error { values[path] = value; return nil })
	if controlResponse("/night_vision/on") != 200 || controlResponse("/led/off") != 200 {
		t.Fatal("failed to set controls")
	}
	dir := controls.dir
	controls = &cameraControls{dir: dir, write: controls.write}
	values = map[string]string{}
	controls.initialize()
	if values["16/value"] != "1" || values["46/value"] != "0" {
		t.Fatalf("warm restart: %v", values)
	}
	if err := os.WriteFile(filepath.Join(dir, "droprcam-led"), []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	controls.initialize()
	if values["46/value"] != "1" {
		t.Fatal("corrupt LED did not default to blue")
	}
	controls.dir = t.TempDir()
	controls.initialize()
	if values["16/value"] != "0" || values["46/value"] != "1" {
		t.Fatalf("cold restart: %v", values)
	}
	controls.dir = filepath.Join(dir, "absent")
	if controlResponse("/led/off") != 500 {
		t.Error("failed save was acknowledged")
	}
	active = hdProfile
	controls.dir = dir
	controls.initialize()
	if values["16/value"] != "0" || values["88/value"] != "1" || controls.load("night") != "1" {
		t.Error("HD shared Pro state")
	}
}

func TestShutdownDrainsPulseAndRefusesNewControls(t *testing.T) {
	for _, event := range []string{"signal", "publisher", "api"} {
		t.Run(event, func(t *testing.T) {
			high := make(chan struct{})
			var pulses []string
			mockControls(t, func(path, value string) error {
				if path == "88/value" {
					pulses = append(pulses, value)
					if value == "1" {
						close(high)
					}
				}
				return nil
			})
			signals := make(chan os.Signal, 1)
			api, publisher := make(chan error, 1), make(chan error, 1)
			command := make(chan int, 1)
			go func() { command <- controlResponse("/night_vision/on") }()
			<-high
			switch event {
			case "signal":
				signals <- os.Interrupt
			case "publisher":
				publisher <- os.ErrClosed
			case "api":
				api <- os.ErrClosed
			}
			err := waitForShutdown(signals, api, publisher)
			if (event == "signal") != (err == nil) {
				t.Fatalf("shutdown reason %v", err)
			}
			if got := strings.Join(pulses, ""); got != "100" {
				t.Errorf("pulse sequence at shutdown %q", got)
			}
			if <-command != 200 {
				t.Fatal("interrupted an accepted command")
			}
			if controls.setLED("blue") != errControlsStopped || controls.setNight(true) != errControlsStopped {
				t.Fatal("accepted after shutdown")
			}
		})
	}
}

package main

import (
	"errors"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestProfileForHWVersion(t *testing.T) {
	cases := map[string]bool{
		"1": false, "2": false, "3": true,
		"4": false, "5": false, "": false, "unknown": false,
	}
	for version, wantPro := range cases {
		got := profileFor(version)
		if got.framedVideo != wantPro {
			t.Errorf("hwver %q: framedVideo=%v, want %v", version, got.framedVideo, wantPro)
		}
		if !wantPro && got.name != hdProfile.name {
			t.Errorf("hwver %q: profile %q, want Dropcam HD", version, got.name)
		}
	}
}

func TestHDProfileMatchesUpstreamHardware(t *testing.T) {
	if hdProfile.sensorArg != "--ov9710" {
		t.Errorf("HD sensor %q", hdProfile.sensorArg)
	}
	if hdProfile.audioPCMConfig != "" {
		t.Errorf("HD must use the firmware default ALSA device")
	}
	if hdProfile.irStrobe != "45" || hdProfile.irDir != "46" ||
		hdProfile.ledBlue != "88" || hdProfile.ledYellow != "89" || hdProfile.ledRed != "90" ||
		hdProfile.alsInput != "31" {
		t.Errorf("HD GPIO map differs from upstream: %+v", hdProfile)
	}
}

func TestPublisherSelection(t *testing.T) {
	for _, version := range []string{"1", "2", "", "unknown"} {
		if stopped := startPublisher(profileFor(version), func() error { return nil }); stopped != nil {
			t.Errorf("hwver %q started a publisher alongside stock RTSP", version)
		}
	}
	failure := errors.New("encoder stopped")
	stopped := startPublisher(profileFor("3"), func() error { return failure })
	if stopped == nil || <-stopped != failure {
		t.Fatal("Pro v3 must report publisher failure to the boot supervisor")
	}
}

func TestVersionReadFailureIsNotAnEmptyProfile(t *testing.T) {
	path := t.TempDir() + "/hwver"
	if _, err := readHWVersion(path); err == nil {
		t.Fatal("missing hardware version must fail before hardware initialization")
	}
	for _, input := range []string{"", "3\r\n", " 2 "} {
		if err := os.WriteFile(path, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := readHWVersion(path)
		if err != nil || got != strings.TrimSpace(input) {
			t.Fatalf("got %q, %v", got, err)
		}
	}
}

func TestProHealthAndUnsupportedLED(t *testing.T) {
	previous := active
	active = profileFor("3")
	defer func() { active = previous }()
	handler := apiHandler()
	for _, color := range []string{"white", "invalid"} {
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, httptest.NewRequest("GET", "/led/"+color, nil))
		if rr.Code != 400 {
			t.Errorf("Pro accepted %q: %d", color, rr.Code)
		}
	}
	id, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		t.Skip("Linux boot identifier unavailable")
	}
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, httptest.NewRequest("GET", "/health", nil))
	if rr.Code != 200 || rr.Body.String() != "droprcam "+strings.TrimSpace(string(id)) {
		t.Errorf("unexpected health response: %q", rr.Body.String())
	}
}

func TestFatalLoggerPriority(t *testing.T) {
	previous := active
	active = profileFor("3")
	defer func() { active = previous }()
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("LOGFILE", dir+"/log")
	if err := os.WriteFile(dir+"/logger", []byte("#!/bin/sh\necho \"$*\" > \"$LOGFILE\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	reportFailure("listener stopped: %d", 42)
	out, err := os.ReadFile(dir + "/log")
	if err != nil || string(out) != "-p user.err -t droprcam listener stopped: 42\n" {
		t.Fatalf("logger command: %s (%v)", out, err)
	}
}

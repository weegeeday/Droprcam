package main

import (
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

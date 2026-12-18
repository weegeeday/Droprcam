package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// Dropcam HD (hwver 1 and 2) and Dropcam Pro hwver 3 do not share a sensor
// or a GPIO map. Pin numbers come from wiki/gpios.md. The Pro VIN mode and
// bayer pattern come from the on-camera /etc/dropcam/encode-crownroyal.cfg,
// which selects AMBA_VIDEO_MODE_2304x1296 for the AR0330. Native encode size
// is the 1920x1080 reported by /etc/dropcam.conf for hwver 3.
type boardProfile struct {
	name           string
	framedVideo    bool
	sensorArg      string
	encodeCfg      string
	alsa           string
	audioPCMConfig string
	irStrobe       string
	irDir          string
	ledYellow      string
	ledBlue        string
	ledRed         string
	alsInput       string
}

var active = hdProfile

const audioPCMConfigPath = "/tmp/droprcam-pcm.conf"

var hdProfile = boardProfile{
	name:      "Dropcam HD",
	sensorArg: "--ov9710",
	encodeCfg: `vin_mode        = 65524
vin_framerate   = 17083750
vout_type       = 1
vout_mode       = 65520
vin_mirror      = 0
vin_bayer       = 1
s0_type         = 1
s0_width        = 1280
s0_height       = 720
s0_brc          = 1
s0_vbr_min_bps  = 500000
s0_vbr_max_bps  = 1500000
s0_N            = 30
s0_start        = 1
s1_type         = 0
s2_type         = 0
s3_type         = 0
`,
	alsa: `
		amixer -q sset 'Input Mux',0 'Both Mic'
		amixer -q sset 'Mic Gain',0 '+20db'
		amixer -q sset 'Speaker Enable',0 on
		amixer -q sset 'Speaker Gain',0 '+12.65db'
		amixer -q sset 'Speaker Mixer SP',0 on
		amixer -q sset 'ALC',0 on
	`,
	irStrobe:  "45",
	irDir:     "46",
	ledYellow: "89",
	ledBlue:   "88",
	ledRed:    "90",
	alsInput:  "31",
}

var proV3Profile = boardProfile{
	name:        "Dropcam Pro version 3",
	framedVideo: true,
	sensorArg:   "--ar0330",
	encodeCfg: `vin_mode        = 30
vin_framerate   = 17083750
vout_type       = 1
vout_mode       = 65520
vin_bayer       = 1
s0_type         = 1
s0_width        = 1920
s0_height       = 1080
s0_enc_fps      = 34167500
s0_brc          = 0
s0_cbr_avg_bps  = 1000000
s0_N            = 15
s0_start        = 1
s1_type         = 0
s2_type         = 0
s3_type         = 0
`,
	// WM8974 simple controls. The AK4642 names are not on this codec.
	// MicP/MicN feed the capture PGA; Aux is left off. Speaker Mixer PCM
	// and Mono are the playback path used by the stock driver.
	alsa: `
		amixer -q sset 'Input PGA MicP',0 on
		amixer -q sset 'Input PGA MicN',0 on
		amixer -q sset 'Input PGA Aux',0 off
		amixer -q sset 'Capture Boost(+20dB)',0 on
		amixer -q sset 'Capture PGA',0 63
		amixer -q sset 'ALC Enable',0 on
		amixer -q sset 'Speaker',0 37
		amixer -q sset 'Speaker',0 on
		amixer -q sset 'Speaker Mixer PCM',0 on
		amixer -q sset 'Speaker Mixer Aux',0 off
		amixer -q sset 'Mono',0 on
	`,
	// Opening the Pro codec at 16 kHz also slows sensor capture. Keep the
	// hardware at 48 kHz and have ALSA convert the HTTP audio to 16 kHz.
	audioPCMConfig: `</usr/share/alsa/alsa.conf>
pcm.droprcam { type plug slave { pcm "hw:0,0" rate 48000 } }
`,
	irStrobe:  "88",
	irDir:     "89",
	ledYellow: "45",
	ledBlue:   "46",
	ledRed:    "90",
}

func readHWVersion(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read hardware version: %w", err)
	}
	return strings.TrimSpace(string(data)), nil
}

func profileFor(version string) boardProfile {
	switch version {
	case "3":
		return proV3Profile
	case "1", "2":
		return hdProfile
	default:
		if version == "" {
			fmt.Println("[-] Hardware version unknown. Using the Dropcam HD profile.")
		} else {
			fmt.Printf("[-] Hardware version %s has no profile. Using the Dropcam HD profile.\n", version)
		}
		return hdProfile
	}
}

func InitHardware(version string) error {
	if !active.framedVideo {
		return initHDHardware()
	}
	fmt.Printf("[+] Initializing %s (hwver %s, sensor %s)...\n", active.name, version, active.sensorArg)
	return initProV3Hardware()
}

// initHDHardware keeps the upstream weegeeday/Droprcam initialization order.
// It runs on the Dropcam HD (hwver 1 and 2) and on any hwver without a profile.
func initHDHardware() error {
	fmt.Println("[+] Initializing hardware...")

	// 1. Run the camera init script
	cmd := exec.Command("/usr/local/bin/init.sh", active.sensorArg)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Printf("[-] Warning: init.sh failed: %v\n", err)
	}

	// 2. Load the microcode
	cmd = exec.Command("/usr/local/bin/load_ucode", "/lib/firmware")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Printf("[-] Warning: load_ucode failed: %v\n", err)
	}

	// 3. Setup encode.cfg
	if err := os.WriteFile("/tmp/encode.cfg", []byte(active.encodeCfg), 0644); err != nil {
		return fmt.Errorf("failed to write encode.cfg: %v", err)
	}

	// 4. Start mediaserver and image_server
	exec.Command("killall", "-9", "mediaserver", "image_server", "rtsp_server").Run()
	time.Sleep(1 * time.Second)

	fmt.Println("[+] Starting mediaserver...")
	mediaCmd := exec.Command("/usr/local/bin/mediaserver", "-a", "-f", "/tmp/encode.cfg")
	mediaCmd.Start()

	fmt.Println("[+] Starting image_server...")
	imageCmd := exec.Command("/usr/local/bin/image_server")
	imageCmd.Start()

	// 5. Configure ALSA for AK4642
	fmt.Println("[+] Configuring ALSA...")

	alsaCmd := exec.Command("sh", "-c", active.alsa)
	alsaCmd.Stdout = os.Stdout
	alsaCmd.Stderr = os.Stderr
	if err := alsaCmd.Run(); err != nil {
		fmt.Printf("[-] Warning: ALSA amixer init failed: %v\n", err)
	}

	// 6. Export GPIOs
	exportGPIO("45")
	exportGPIO("46")
	exportGPIO("16")
	exportGPIO("88")
	exportGPIO("89")
	exportGPIO("90")
	exportGPIO("11")

	setGPIODirection("45", "out")
	setGPIODirection("46", "out")
	setGPIODirection("16", "out")
	setGPIODirection("88", "out")
	setGPIODirection("89", "out")
	setGPIODirection("90", "out")
	setGPIODirection("11", "out")

	exportGPIO("31")
	setGPIODirection("31", "in")

	// Set Default State (Day Mode, LED Blue)
	controls.initialize()

	return nil
}

// initProV3Hardware is the Pro v3 initialization added by this fork.
func initProV3Hardware() error {
	stopMedia()
	// init.sh loads the sensor and DSP microcode. These survive a daemon
	// restart, but the marker in tmpfs disappears on a cold boot.
	ready, _ := os.ReadFile("/tmp/droprcam-sensor-ready")
	if string(ready) != active.sensorArg {
		cmd := exec.Command("/usr/local/bin/init.sh", active.sensorArg)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("initialize %s: %w", active.sensorArg, err)
		}
		if err := os.WriteFile("/tmp/droprcam-sensor-ready", []byte(active.sensorArg), 0644); err != nil {
			return err
		}
	}

	if err := os.WriteFile("/tmp/encode.cfg", []byte(active.encodeCfg), 0644); err != nil {
		return fmt.Errorf("failed to write encode.cfg: %v", err)
	}

	fmt.Printf("[+] Configuring ALSA for %s...\n", active.name)
	if active.audioPCMConfig != "" {
		if err := os.WriteFile(audioPCMConfigPath, []byte(active.audioPCMConfig), 0644); err != nil {
			return fmt.Errorf("write Pro audio configuration: %w", err)
		}
	}

	fmt.Println("[+] Starting mediaserver...")
	args := []string{"-e", "-i", "-t"}
	mediaCmd := exec.Command("/usr/local/bin/mediaserver", append(args, "-f", "/tmp/encode.cfg")...)
	if err := startMedia(mediaCmd, "dropcam-media"); err != nil {
		return fmt.Errorf("start mediaserver: %w", err)
	}

	alsaCmd := exec.Command("sh", "-c", active.alsa)
	alsaCmd.Stdout = os.Stdout
	alsaCmd.Stderr = os.Stderr
	if err := alsaCmd.Run(); err != nil {
		fmt.Printf("[-] Warning: ALSA amixer init failed: %v\n", err)
	}

	configureGPIOs(active)

	controls.initialize()

	return nil
}

func stopMedia() {
	if exec.Command("pidof", "mediaserver").Run() == nil {
		exec.Command("killall", "-TERM", "mediaserver").Run()
		for i := 0; i < 20; i++ {
			if exec.Command("pidof", "mediaserver").Run() != nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	// Also clean up workers left behind by a previous interrupted launch.
	exec.Command("killall", "-9", "mediaserver", "image_server", "rtsp_server", "tcp_stream_server", "encode_server").Run()
}

func configureGPIOs(p boardProfile) {
	outputs := []string{"11", "16", p.irStrobe, p.irDir, p.ledYellow, p.ledBlue, p.ledRed}
	seen := map[string]bool{}
	for _, pin := range outputs {
		if pin == "" || seen[pin] {
			continue
		}
		seen[pin] = true
		exportGPIO(pin)
		setGPIODirection(pin, "out")
	}
	if p.alsInput != "" {
		exportGPIO(p.alsInput)
		setGPIODirection(p.alsInput, "in")
	}
}

func exportGPIO(pin string) {
	if err := os.WriteFile("/sys/class/gpio/export", []byte(pin), 0644); err != nil && !errors.Is(err, syscall.EBUSY) {
		log.Printf("GPIO %s export: %v", pin, err)
	}
}

func setGPIODirection(pin, dir string) {
	if err := os.WriteFile(fmt.Sprintf("/sys/class/gpio/gpio%s/direction", pin), []byte(dir), 0644); err != nil {
		log.Printf("GPIO %s direction: %v", pin, err)
	}
}

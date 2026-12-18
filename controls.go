package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// /tmp is tmpfs on the Pro. Remember acknowledged settings through publisher
// restarts without changing cold-boot defaults or writing camera flash.
var controls = &cameraControls{write: os.WriteFile, dir: "/tmp"}

type cameraControls struct {
	mu       sync.Mutex
	stopping atomic.Bool
	write    func(string, []byte, os.FileMode) error
	dir      string
}

var errControlsStopped = errors.New("camera controls shutting down")

// Stop admitting work before waiting for the current pulse. Streaming audio
// requests can outlive shutdown and must not hold up the final low write.
func (c *cameraControls) shutdown() error {
	c.stopping.Store(true)
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gpio(active.irStrobe, "0")
}

func (c *cameraControls) initialize() {
	night, color := false, "blue"
	if active.framedVideo {
		night = c.load("night") == "1"
		switch saved := c.load("led"); saved {
		case "red", "blue", "yellow", "off":
			color = saved
		}
	}
	if err := c.setNight(night); err != nil {
		log.Printf("Initialize night vision: %v", err)
	}
	if err := c.setLED(color); err != nil {
		log.Printf("Initialize status LED: %v", err)
	}
}

func (c *cameraControls) load(key string) string {
	data, err := os.ReadFile(filepath.Join(c.dir, "droprcam-"+key))
	if err != nil && !os.IsNotExist(err) {
		log.Printf("Read %s state: %v", key, err)
	}
	return string(data)
}

func (c *cameraControls) save(key, value string) error {
	if !active.framedVideo {
		return nil
	}
	f, err := os.CreateTemp(c.dir, ".droprcam-control-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(value)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(c.dir, "droprcam-"+key))
}

func (c *cameraControls) gpio(pin, val string) error {
	return c.write(fmt.Sprintf("/sys/class/gpio/gpio%s/value", pin), []byte(val), 0644)
}

func (c *cameraControls) pulse(direction string) (err error) {
	if err = c.gpio(active.irDir, direction); err != nil {
		return err
	}
	// A failed sysfs write may still have asserted the strobe.
	defer func() {
		if low := c.gpio(active.irStrobe, "0"); low != nil {
			err = errors.Join(err, low, c.gpio(active.irStrobe, "0"))
		}
	}()
	if err = c.gpio(active.irStrobe, "1"); err != nil {
		return err
	}
	time.Sleep(100 * time.Millisecond)
	return nil
}

func (c *cameraControls) setNight(on bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopping.Load() {
		return errControlsStopped
	}
	const brightness = "/sys/class/backlight/pwm-backlight.0/brightness"
	if on {
		if err := c.pulse("1"); err != nil {
			return err
		}
		if err := c.gpio("16", "1"); err != nil {
			return err
		}
		if err := c.write(brightness, []byte("1000"), 0644); err != nil {
			return errors.Join(err, c.gpio("16", "0"))
		}
		return c.save("night", "1")
	}
	// Even if the filter fails, try both ways of turning illumination off.
	if err := errors.Join(c.pulse("0"), c.write(brightness, []byte("0"), 0644), c.gpio("16", "0")); err != nil {
		return err
	}
	return c.save("night", "0")
}

func (c *cameraControls) setLED(color string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopping.Load() {
		return errControlsStopped
	}
	if err := errors.Join(c.gpio(active.ledBlue, "0"), c.gpio(active.ledYellow, "0"), c.gpio(active.ledRed, "0")); err != nil {
		return err
	}
	// HD white and off both leave all three outputs low.
	pin := map[string]string{"blue": active.ledBlue, "yellow": active.ledYellow, "red": active.ledRed}[color]
	if pin != "" {
		if err := c.gpio(pin, "1"); err != nil {
			return err
		}
	}
	return c.save("led", color)
}

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// Device is a Bluetooth device paired with the Pi.
type Device struct {
	MAC       string `json:"mac"`
	Name      string `json:"name"`
	Connected bool   `json:"connected"`
}

var macPattern = regexp.MustCompile(`^([0-9A-F]{2}:){5}[0-9A-F]{2}$`)

// builtIn stands in for the address of the computer's own speaker.
const builtIn = "built-in"

// Bluetooth controls speakers through bluetoothctl. The computer's own speaker
// is one more device in its list, and is always connected.
type Bluetooth struct {
	audioDevice string // fixed mpv device, or "" to find the speaker's own
}

func bluetoothctl(ctx context.Context, timeout time.Duration, args ...string) (string, error) {
	// Without the Bluetooth service bluetoothctl waits forever.
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bluetoothctl", args...)
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if errors.Is(err, exec.ErrNotFound) {
		return "", errors.New("bluetoothctl is not installed on the Pi")
	}
	if ctx.Err() == context.DeadlineExceeded {
		return string(out), errors.New("Bluetooth on the Pi does not answer")
	}
	return string(out), err
}

func parseDevices(out string) []Device {
	list := []Device{}
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		f := strings.SplitN(strings.TrimSpace(sc.Text()), " ", 3)
		if len(f) == 3 && f[0] == "Device" && macPattern.MatchString(f[1]) {
			list = append(list, Device{MAC: f[1], Name: f[2]})
		}
	}
	return list
}

// Paired lists the paired devices, and the built-in speaker if there is one.
func (b *Bluetooth) Paired(ctx context.Context) ([]Device, error) {
	own := make(chan bool, 1)
	go func() { own <- findBuiltIn(mpvDevices(ctx)) != "" }()
	out, err := bluetoothctl(ctx, 5*time.Second, "devices", "Paired")
	list := parseDevices(out)
	for i := range list {
		list[i].Connected, _ = b.Connected(ctx, list[i].MAC)
	}
	if <-own {
		list = append(list, Device{MAC: builtIn, Name: "Built-in speaker", Connected: true})
	}
	if err != nil && len(list) == 0 {
		return nil, fmt.Errorf("could not list the paired devices: %w", err)
	}
	return list, nil
}

// Connected says whether the device is connected. An error means unknown.
func (b *Bluetooth) Connected(ctx context.Context, mac string) (bool, error) {
	if mac == builtIn {
		return true, nil
	}
	out, err := bluetoothctl(ctx, 5*time.Second, "info", mac)
	switch {
	case strings.Contains(out, "Connected: yes"):
		return true, nil
	case strings.Contains(out, "Connected: no"):
		return false, nil
	case err != nil:
		return false, err
	}
	return false, errors.New("bluetoothctl gave no connection state")
}

// Ensure connects the speaker when needed, and returns the mpv audio device
// that plays on it.
func (b *Bluetooth) Ensure(ctx context.Context, d Device) (string, error) {
	if d.MAC == builtIn {
		if dev := findBuiltIn(mpvDevices(ctx)); dev != "" {
			return dev, nil
		}
		return "", errors.New("The built-in speaker is gone. Check the PipeWire setup in the README.")
	}
	on, err := b.Connected(ctx, d.MAC)
	if !on {
		_, connectErr := bluetoothctl(ctx, 20*time.Second, "connect", d.MAC)
		on, err = b.Connected(ctx, d.MAC)
		if err != nil {
			return "", fmt.Errorf("Could not check %s: %w.", d.Name, errors.Join(err, connectErr))
		}
		if !on {
			return "", fmt.Errorf("Could not connect to %s. Switch it on or move it closer, then try again.", d.Name)
		}
	}
	if b.audioDevice != "" {
		return b.audioDevice, nil
	}
	// The sound output shows up a moment after the connection.
	for range 8 {
		if dev := findAudioDevice(mpvDevices(ctx), d.MAC); dev != "" {
			return dev, nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return "", fmt.Errorf("%s is connected, but the Pi has no sound output for it. Check the PipeWire setup in the README.", d.Name)
}

func mpvDevices(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "mpv", "--no-config", "--audio-device=help").Output()
	return string(out)
}

// findAudioDevice finds the output of a Bluetooth address in mpv's list, for
// example 'pipewire/bluez_output.AA_BB_CC_DD_EE_FF.1'.
func findAudioDevice(list, mac string) string {
	want := strings.ReplaceAll(mac, ":", "_")
	for line := range strings.Lines(list) {
		_, rest, ok := strings.Cut(line, "'")
		name, _, ok2 := strings.Cut(rest, "'")
		if ok && ok2 && strings.Contains(strings.ToUpper(strings.ReplaceAll(name, ":", "_")), want) {
			return name
		}
	}
	return ""
}

// findBuiltIn finds a sound output of the computer itself, such as
// 'pipewire/alsa_output.pci-0000_00_1f.3.HiFi__Speaker__sink'. Screens do not
// count.
func findBuiltIn(list string) string {
	for line := range strings.Lines(list) {
		_, rest, _ := strings.Cut(line, "'")
		name, about, ok := strings.Cut(rest, "'")
		own := strings.HasPrefix(name, "pipewire/alsa_output.") || strings.HasPrefix(name, "pulse/alsa_output.")
		if ok && own && !strings.Contains(strings.ToLower(name+about), "hdmi") {
			return name
		}
	}
	return ""
}

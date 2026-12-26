# Pi radio

Internet radio on a Raspberry Pi with a Bluetooth speaker, controlled from your phone.
Stations come from [Radio Browser](https://www.radio-browser.info), and mpv plays them.

Written for a Raspberry Pi 3B with Debian 13 (64-bit) and the user `pi`.

## Set up the Pi, once

Run these on the Pi, as user `pi`.

**1. Install what is needed**

```sh
sudo apt install mpv bluez pipewire pipewire-pulse pipewire-alsa wireplumber libspa-0.2-bluetooth pulseaudio-utils
```

**2. Let sound work without anyone logged in**

```sh
sudo loginctl enable-linger pi
mkdir -p ~/.config/wireplumber/wireplumber.conf.d
cat > ~/.config/wireplumber/wireplumber.conf.d/50-headless-bluetooth.conf <<'EOF'
wireplumber.profiles = {
  main = {
    monitor.bluez.seat-monitoring = disabled
  }
}
EOF
sudo reboot
```

**3. Pair the speaker.** Put it in pairing mode, then:

```sh
bluetoothctl
```

and inside it, with your speaker's address in place of `AA:BB:CC:DD:EE:FF`:

```
power on
scan on
pair AA:BB:CC:DD:EE:FF
trust AA:BB:CC:DD:EE:FF
connect AA:BB:CC:DD:EE:FF
scan off
quit
```

**4. Test the sound**

```sh
mpv --audio-device=help | grep bluez
mpv --no-video https://ice1.somafm.com/groovesalad-128-mp3
```

The first line must show your speaker, and the second must play on it (`q` stops).
Do not go on before this works: the server needs the same things.

## Install or update the server

On your computer, with Go 1.25 or newer:

```sh
make update                      # to pi@pi.local
make update PI=pi@192.168.1.20   # to another address
```

This builds the program, copies it to `~/opt/pi-radio` on the Pi together with `systemd/pi-radio.service`,
and restarts it. The same command installs it the first time.

Open `http://<address of the Pi>:8080` on your phone, tap the speaker name at the top, and pick
your speaker. The first download of the station list can take a while on a Pi.

## Good to know

- There is no login: anyone on your network can control the radio. Do not open the port on your router.
- Favorites, blocked stations, history and settings are in `~/.local/share/pi-radio/radio.json`.
- The server stays silent after a start until you press play.
- If the speaker disconnects, the radio stops within a few seconds and stays stopped.

Options, to add to `ExecStart` in `systemd/pi-radio.service`:

| Option | Meaning |
| --- | --- |
| `-addr :8080` | Port of the page |
| `-data <folder>` | Where favorites and the station list are kept |
| `-audio-device <name>` | A fixed mpv audio device, for example with BlueALSA. Normally the server finds the speaker's own. |

## When something is wrong

```sh
journalctl --user -u pi-radio -f      # what the server says
systemctl --user status pipewire wireplumber
```

- **"The Pi has no sound output for it"**: PipeWire does not offer the speaker. Repeat steps 2 and 4.
- **"Could not connect"**: the speaker is off, out of range, or connected to a phone.

## Development

`make test` runs the tests, and `make run` starts the server on this computer.
Pick "Built-in speaker" in Settings to hear it there.

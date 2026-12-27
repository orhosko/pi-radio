package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const startTimeout = 10 * time.Second

// MPV plays one stream at a time, each in its own mpv process.
type MPV struct {
	dir string // for the control sockets

	mu   sync.Mutex
	n    int
	conn net.Conn
}

type mpvMessage struct {
	Event string          `json:"event"`
	Name  string          `json:"name"`
	Data  json.RawMessage `json:"data"`
}

// Play runs until the stream ends or ctx is cancelled. It calls started once
// sound is coming out, and live whenever the stream tells something new.
func (m *MPV) Play(ctx context.Context, url, device string, volume int, started func(), live func(map[string]string)) error {
	if !validStreamURL(url) {
		return errors.New("not a web address")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	m.mu.Lock()
	m.n++
	sock := filepath.Join(m.dir, fmt.Sprintf("mpv-%d.sock", m.n))
	m.mu.Unlock()
	defer os.Remove(sock)

	var output tailBuffer
	cmd := exec.CommandContext(ctx, "mpv",
		"--no-config", "--no-video", "--ytdl=no",
		"--input-terminal=no", "--msg-level=all=error",
		"--input-ipc-server="+sock,
		"--audio-device="+device,
		"--volume="+strconv.Itoa(volume), "--volume-max=100",
		"--", url)
	cmd.Stdout, cmd.Stderr = &output, &output
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 3 * time.Second
	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return errors.New("mpv is not installed on the Pi")
		}
		return err
	}
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()
	defer func() { cancel(); <-exited }()

	ended := func() error {
		if text := output.String(); text != "" {
			log.Printf("mpv: %s: %s", url, text)
			return errors.New(text)
		}
		return errors.New("the stream ended")
	}

	conn, err := dialSocket(sock, exited)
	if err != nil {
		if ctx.Err() == nil {
			return ended()
		}
		return ctx.Err()
	}
	defer conn.Close()
	for i, p := range []string{"metadata", "audio-codec-name", "audio-params", "file-format"} {
		fmt.Fprintf(conn, `{"command":["observe_property",%d,"%s"]}`+"\n", i+1, p)
	}
	m.mu.Lock()
	m.conn = conn
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.conn = nil
		m.mu.Unlock()
	}()

	messages := make(chan mpvMessage)
	go func() {
		defer close(messages)
		sc := bufio.NewScanner(conn)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			var msg mpvMessage
			if json.Unmarshal(sc.Bytes(), &msg) != nil {
				continue
			}
			select {
			case messages <- msg:
			case <-ctx.Done():
				return
			}
		}
	}()

	tooSlow := time.After(startTimeout)
	props := map[string]json.RawMessage{}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-exited:
			return ended()
		case <-tooSlow:
			return errors.New("no sound within 10 seconds")
		case msg, ok := <-messages:
			if !ok {
				messages = nil // mpv is closing; exited follows
				continue
			}
			switch msg.Event {
			case "property-change":
				props[msg.Name] = msg.Data
				live(liveInfo(props))
			case "playback-restart":
				tooSlow = nil
				started()
			}
		}
	}
}

// SetVolume changes the volume of what is playing now.
func (m *MPV) SetVolume(v int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.conn != nil {
		m.conn.SetWriteDeadline(time.Now().Add(time.Second))
		fmt.Fprintf(m.conn, `{"command":["set_property","volume",%d]}`+"\n", v)
	}
}

func dialSocket(path string, exited <-chan struct{}) (net.Conn, error) {
	deadline := time.After(startTimeout)
	for {
		if conn, err := net.Dial("unix", path); err == nil {
			return conn, nil
		}
		select {
		case <-exited:
			return nil, errors.New("mpv stopped")
		case <-deadline:
			return nil, errors.New("mpv did not answer")
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// iHeart stations send data for their own player along with the title:
// Bing Crosby - text="White Christmas" song_spot="M" length="00:02:44" ...
// title="White Christmas",artist="Bing Crosby",url="song_spot="M" ...
var (
	iHeartTitle  = regexp.MustCompile(`^(.*?)text="(.*?)" \w+=".*$`)
	iHeartAds    = regexp.MustCompile(`^(- )?Spot Block( End)?$`) // marks their ad breaks
	iHeartTitle2 = regexp.MustCompile(`^title="(.*?)",\s*artist="(.*?)",\s*url=".*$`)
)

// liveInfo turns mpv's properties into names and values for the page.
// "song" is the current title, when the station sends one.
func liveInfo(props map[string]json.RawMessage) map[string]string {
	info := map[string]string{}
	var meta map[string]string
	json.Unmarshal(props["metadata"], &meta)
	for k, v := range meta {
		if v = strings.TrimSpace(decodeHTML(v)); v != "" {
			info[strings.ToLower(k)] = v
		}
	}
	song := info["icy-title"]
	if song == "" && info["title"] != "" {
		song = info["title"]
		if a := info["artist"]; a != "" {
			song = a + " - " + song
		}
	}
	song = iHeartTitle.ReplaceAllString(song, "$1$2")
	song = strings.TrimSpace(iHeartTitle2.ReplaceAllString(song, "$2 - $1"))
	song = iHeartAds.ReplaceAllString(song, "")
	if song = strings.TrimPrefix(song, "- "); strings.Trim(song, "- ") != "" {
		info["song"] = song
	}
	var s string
	if json.Unmarshal(props["audio-codec-name"], &s) == nil && s != "" {
		info["stream codec"] = s
	}
	s = ""
	if json.Unmarshal(props["file-format"], &s) == nil && s != "" {
		info["stream format"] = s
	}
	var a struct {
		Rate     int    `json:"samplerate"`
		Channels string `json:"hr-channels"`
	}
	if json.Unmarshal(props["audio-params"], &a) == nil && a.Rate > 0 {
		info["stream sound"] = fmt.Sprintf("%g kHz, %s", float64(a.Rate)/1000, a.Channels)
	}
	return info
}

// tailBuffer keeps the last bit of mpv's output for the log.
type tailBuffer struct {
	mu sync.Mutex
	b  []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > 500 {
		t.b = t.b[len(t.b)-500:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(bytes.TrimSpace(t.b))
}

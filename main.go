// pi-radio plays internet radio on a Bluetooth speaker and is controlled
// from a web page on the home network.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

func main() {
	home, _ := os.UserHomeDir()
	addr := flag.String("addr", ":8080", "address and port of the page")
	data := flag.String("data", filepath.Join(home, ".local", "share", "pi-radio"), "folder for favorites, settings and the station list")
	audio := flag.String("audio-device", "", "mpv audio device to use, as listed by 'mpv --audio-device=help' (default: find the speaker's own)")
	flag.Parse()
	if err := run(*addr, *data, *audio); err != nil {
		log.Fatal(err)
	}
}

func run(addr, data, audio string) error {
	if err := os.MkdirAll(data, 0o755); err != nil {
		return err
	}
	sockets, err := os.MkdirTemp("", "pi-radio-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(sockets)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	catalog := NewCatalog(filepath.Join(data, "stations.json.gz"))
	radio := NewRadio(filepath.Join(data, "radio.json"), catalog, &Bluetooth{audioDevice: audio}, &MPV{dir: sockets})
	go catalog.Run(ctx, radio.CatalogChanged)
	go radio.WatchSpeaker(ctx, 4*time.Second)

	srv := &http.Server{Addr: addr, Handler: newServer(radio), ReadHeaderTimeout: 10 * time.Second}
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	log.Printf("pi-radio is on %s", addr)

	select {
	case err = <-failed:
	case <-ctx.Done():
	}
	srv.Close() // open pages hold a connection, so there is nothing to wait for
	radio.Stop()
	radio.Flush()
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return err
}

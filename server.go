package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"time"
)

//go:embed web
var webFiles embed.FS

// command is the body of every POST; each address uses the fields it needs.
type command struct {
	ID      string   `json:"id"`
	IDs     []string `json:"ids"`
	On      bool     `json:"on"`
	Where   string   `json:"where"`
	All     bool     `json:"all"`
	Volume  int      `json:"volume"`
	Minutes int      `json:"minutes"`
	Name    string   `json:"name"`
	URL     string   `json:"url"`
	MAC     string   `json:"mac"`
}

func newServer(r *Radio) http.Handler {
	mux := http.NewServeMux()
	web, err := fs.Sub(webFiles, "web")
	if err != nil {
		panic(err)
	}
	files := http.FileServerFS(web)
	mux.HandleFunc("GET /", func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, req)
	})

	mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, req *http.Request) { events(r, w, req) })
	mux.HandleFunc("GET /api/search", func(w http.ResponseWriter, req *http.Request) {
		reply(w, r.catalog.Search(req.URL.Query().Get("q"), 60), nil)
	})
	mux.HandleFunc("GET /api/popular", func(w http.ResponseWriter, req *http.Request) {
		reply(w, map[string][]Station{"turkey": r.catalog.Popular("turkey", 10), "world": r.catalog.Popular("world", 10)}, nil)
	})
	mux.HandleFunc("GET /api/devices", func(w http.ResponseWriter, req *http.Request) {
		list, err := r.speaker.Paired(req.Context())
		reply(w, list, err)
	})

	post := func(path string, do func(*http.Request, command) error) {
		mux.HandleFunc("POST /api/"+path, func(w http.ResponseWriter, req *http.Request) {
			var c command
			if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, 1<<16)).Decode(&c); err != nil {
				reply(w, nil, fmt.Errorf("unreadable request: %w", err))
				return
			}
			reply(w, struct{}{}, do(req, c))
		})
	}
	post("play", func(_ *http.Request, c command) error { return r.PlayID(c.ID) })
	post("row", func(_ *http.Request, c command) error { return r.GoTo(c.ID) })
	post("more", func(*http.Request, command) error { r.More(); return nil })
	post("filter", func(_ *http.Request, c command) error { return r.SetFilter(Filter{c.Where, c.All}) })
	post("resume", func(*http.Request, command) error { return r.Resume() })
	post("stop", func(*http.Request, command) error { r.Stop(); return nil })
	post("volume", func(_ *http.Request, c command) error { r.SetVolume(c.Volume); return nil })
	post("sleep", func(_ *http.Request, c command) error { return r.Sleep(c.Minutes) })
	post("favorite", func(_ *http.Request, c command) error { return r.Favorite(c.ID, c.On) })
	post("order", func(_ *http.Request, c command) error { r.OrderFavorites(c.IDs); return nil })
	post("block", func(_ *http.Request, c command) error { return r.Block(c.ID, c.On) })
	post("custom", func(_ *http.Request, c command) error { return r.AddCustom(c.Name, c.URL) })
	post("speaker", func(req *http.Request, c command) error { return r.ChooseSpeaker(req.Context(), c.MAC) })

	// There is no login, so at least keep other websites open on the same
	// phone from controlling the radio.
	return http.NewCrossOriginProtection().Handler(mux)
}

func reply(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		v = map[string]string{"error": err.Error()}
	}
	json.NewEncoder(w).Encode(v)
}

// events sends the whole state at once and again after every change.
func events(r *Radio, w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	out := http.NewResponseController(w)
	changed, stop := r.Watch()
	defer stop()
	for {
		data, err := r.SnapshotJSON()
		if err != nil {
			return
		}
		out.SetWriteDeadline(time.Now().Add(15 * time.Second))
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil || out.Flush() != nil {
			return
		}
		select {
		case <-req.Context().Done():
			return
		case <-changed:
		case <-time.After(25 * time.Second): // also finds phones that left
		}
	}
}

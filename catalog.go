package main

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	refreshEvery    = 24 * time.Hour
	turkeyMinClicks = 5
	worldPopular    = 3000
	minStations     = 1000 // fewer than this means the download is broken
)

var radioBrowserServers = []string{
	"https://all.api.radio-browser.info",
	"https://de1.api.radio-browser.info",
	"https://de2.api.radio-browser.info",
	"https://fi1.api.radio-browser.info",
}

// Catalog is the copy of the Radio Browser list.
type Catalog struct {
	path string

	mu      sync.RWMutex
	all     []Station // most listened first
	folded  []string  // folded names, same order as all
	byID    map[string]int
	pools   map[string][]int // "turkey", "turkey-all", "world", "world-all"
	updated time.Time
}

func NewCatalog(path string) *Catalog { return &Catalog{path: path} }

// set replaces the list and works out what random can pick from.
func (c *Catalog) set(list []Station, updated time.Time) {
	sort.SliceStable(list, func(i, j int) bool { return list[i].ClickCount > list[j].ClickCount })
	folded := make([]string, len(list))
	byID := make(map[string]int, len(list))
	pools := map[string][]int{}
	for i := range list {
		s := &list[i]
		folded[i] = fold(s.Name)
		byID[s.ID] = i
		if s.CountryCode == "TR" {
			pools["turkey-all"] = append(pools["turkey-all"], i)
			if s.ClickCount >= turkeyMinClicks {
				pools["turkey"] = append(pools["turkey"], i)
			}
			continue
		}
		pools["world-all"] = append(pools["world-all"], i)
		if len(pools["world"]) < worldPopular {
			pools["world"] = append(pools["world"], i)
		}
	}
	c.mu.Lock()
	c.all, c.folded, c.byID, c.pools, c.updated = list, folded, byID, pools, updated
	c.mu.Unlock()
}

func (c *Catalog) Info() (count int, updated time.Time) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.all), c.updated
}

func (c *Catalog) Get(id string) (Station, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	i, ok := c.byID[id]
	if !ok {
		return Station{}, false
	}
	return c.all[i], true
}

// Random picks a station from "turkey" or "world" that skip does not reject.
func (c *Catalog) Random(where string, all bool, skip func(*Station) bool) (Station, bool) {
	if all {
		where += "-all"
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	pool := c.pools[where]
	if len(pool) == 0 {
		return Station{}, false
	}
	for range 50 {
		if s := &c.all[pool[rand.IntN(len(pool))]]; !skip(s) {
			return *s, true
		}
	}
	// Nearly everything is skipped: look at each station once, in random order.
	for _, p := range rand.Perm(len(pool)) {
		if s := &c.all[pool[p]]; !skip(s) {
			return *s, true
		}
	}
	return Station{}, false
}

// Popular gives the most listened stations of "turkey" or "world".
func (c *Catalog) Popular(where string, limit int) []Station {
	c.mu.RLock()
	defer c.mu.RUnlock()
	pool := c.pools[where]
	top := []Station{}
	for _, i := range pool[:min(limit, len(pool))] {
		top = append(top, c.all[i])
	}
	return top
}

// Search finds stations whose name has every word of the query.
func (c *Catalog) Search(query string, limit int) []Station {
	words := strings.Fields(fold(query))
	found := []Station{}
	if len(words) == 0 {
		return found
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
next:
	for i, name := range c.folded {
		for _, w := range words {
			if !strings.Contains(name, w) {
				continue next
			}
		}
		found = append(found, c.all[i])
		if len(found) == limit {
			break
		}
	}
	return found
}

// Run loads the saved copy, then keeps it fresh until ctx ends.
func (c *Catalog) Run(ctx context.Context, changed func()) {
	if err := c.load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("stations: saved copy is unusable: %v", err)
	}
	changed()
	for {
		count, updated := c.Info()
		wait := time.Until(updated.Add(refreshEvery))
		if count == 0 || wait <= 0 {
			if err := c.refresh(ctx); err != nil {
				log.Printf("stations: refresh failed, trying again later: %v", err)
				wait = 10 * time.Minute
				if count == 0 {
					wait = 30 * time.Second
				}
			} else {
				wait = refreshEvery
				changed()
			}
		}
		select {
		case <-ctx.Done():
			return
		// A Pi has no clock of its own, so look again within the hour in
		// case the time jumped after start.
		case <-time.After(min(wait, time.Hour)):
		}
	}
}

func (c *Catalog) refresh(ctx context.Context) error {
	var errs []error
	for _, server := range radioBrowserServers {
		list, err := download(ctx, server)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		now := time.Now()
		c.set(list, now)
		log.Printf("stations: %d loaded from Radio Browser", len(list))
		if err := c.save(list, now); err != nil {
			log.Printf("stations: could not save the copy: %v", err)
		}
		return nil
	}
	return errors.Join(errs...)
}

func download(ctx context.Context, server string) ([]Station, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", server+"/json/stations?hidebroken=true&limit=200000", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "go-internet-radio/1.0")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", server, res.Status)
	}
	list, err := decodeStations(res.Body)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", server, err)
	}
	if len(list) < minStations {
		return nil, fmt.Errorf("%s sent only %d stations", server, len(list))
	}
	return list, nil
}

// decodeStations reads the list one station at a time, because the whole
// answer is about 80 MB and the Pi has 1 GB of memory.
func decodeStations(r io.Reader) ([]Station, error) {
	dec := json.NewDecoder(bufio.NewReaderSize(r, 1<<16))
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	shared := map[string]string{} // countries and languages repeat a lot
	share := func(s *string) {
		if v, ok := shared[*s]; ok {
			*s = v
		} else {
			shared[*s] = *s
		}
	}
	seen := map[string]bool{}
	var list []Station
	for dec.More() {
		var s Station
		if err := dec.Decode(&s); err != nil {
			return nil, err
		}
		s.Name = strings.TrimSpace(s.Name)
		if s.ID == "" || s.Name == "" || seen[s.ID] || !validStreamURL(s.StreamURL()) {
			continue
		}
		seen[s.ID] = true
		if s.URLResolved == s.URL {
			s.URLResolved = ""
		}
		share(&s.Country)
		share(&s.CountryCode)
		share(&s.State)
		share(&s.Language)
		share(&s.Codec)
		list = append(list, s)
	}
	_, err := dec.Token()
	return list, err
}

func (c *Catalog) load() error {
	f, err := os.Open(c.path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	z, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	list, err := decodeStations(z)
	if err != nil {
		return err
	}
	c.set(list, info.ModTime())
	log.Printf("stations: %d loaded from the saved copy", len(list))
	return nil
}

func (c *Catalog) save(list []Station, at time.Time) error {
	err := writeFile(c.path, func(w io.Writer) error {
		z, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
		b := bufio.NewWriter(z)
		enc := json.NewEncoder(b)
		sep := "["
		for i := range list {
			b.WriteString(sep)
			if err := enc.Encode(&list[i]); err != nil {
				return err
			}
			sep = ","
		}
		b.WriteString("]")
		if err := b.Flush(); err != nil {
			return err
		}
		return z.Close()
	})
	if err != nil {
		return err
	}
	return os.Chtimes(c.path, at, at)
}

// writeFile replaces a file in one step, so a power cut leaves either the old
// or the new version, never half of one.
func writeFile(path string, write func(io.Writer) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = write(f)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

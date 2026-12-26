package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	randomAttempts = 5
	historySize    = 50
	recentSkip     = 20 // random avoids the last few stations you heard
)

// Status of the player.
const (
	Stopped    = "stopped"
	Connecting = "connecting" // to the speaker
	Loading    = "loading"
	Playing    = "playing"
	Failed     = "error"
)

type speakerControl interface {
	Paired(ctx context.Context) ([]Device, error)
	Connected(ctx context.Context, mac string) (bool, error)
	Ensure(ctx context.Context, d Device) (audioDevice string, err error)
}

type streamPlayer interface {
	Play(ctx context.Context, url, device string, volume int, started func(), live func(map[string]string)) error
	SetVolume(v int)
}

// Played is a station in the history.
type Played struct {
	Station Station   `json:"station"`
	At      time.Time `json:"at"`
}

// Saved is what survives a restart.
type Saved struct {
	Favorites []Station `json:"favorites"`
	Blocked   []Station `json:"blocked"`
	History   []Played  `json:"history"`
	Volume    int       `json:"volume"`
	AllRadios bool      `json:"allRadios"`
	Speaker   *Device   `json:"speaker"`
}

// Now is what the player does at the moment.
type Now struct {
	Status    string            `json:"status"`
	Station   *Station          `json:"station"`
	Origin    string            `json:"origin"` // "turkey" or "world" after random, else ""
	Message   string            `json:"message"`
	MessageNo int               `json:"messageNo"` // grows, so that the page sees the same message twice
	Live      map[string]string `json:"live"`
	SleepAt   *time.Time        `json:"sleepAt"`
	SpeakerOn bool              `json:"speakerOn"`
}

// Snapshot is everything the page shows.
type Snapshot struct {
	Now      Now       `json:"now"`
	Saved    Saved     `json:"saved"`
	Stations int       `json:"stations"`
	Updated  time.Time `json:"updated"`
}

type Radio struct {
	path      string
	catalog   *Catalog
	speaker   speakerControl
	player    streamPlayer
	retryWait time.Duration

	// opMu makes starting and stopping happen one at a time. It is taken
	// before mu, and never by the playing goroutine itself.
	opMu   sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}

	mu         sync.Mutex
	session    int
	now        Now
	saved      Saved
	sleepTimer *time.Timer
	saveTimer  *time.Timer
	watchers   map[chan struct{}]bool

	saveMu sync.Mutex
}

func NewRadio(path string, c *Catalog, s speakerControl, p streamPlayer) *Radio {
	r := &Radio{
		path: path, catalog: c, speaker: s, player: p, retryWait: 2 * time.Second,
		now:      Now{Status: Stopped},
		saved:    Saved{Volume: 60},
		watchers: map[chan struct{}]bool{},
	}
	if err := r.load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		// Keep the broken file, so favorites can still be rescued by hand.
		log.Printf("could not read %s, starting fresh and keeping it as %s.broken: %v", path, path, err)
		os.Rename(path, path+".broken")
	}
	if len(r.saved.History) > 0 {
		st := r.saved.History[0].Station
		r.now.Station = &st
	}
	return r
}

func (r *Radio) load() error {
	data, err := os.ReadFile(r.path)
	if err != nil {
		return err
	}
	saved := r.saved
	if err := json.Unmarshal(data, &saved); err != nil {
		return err
	}
	r.saved = saved
	return nil
}

// Flush writes favorites, history and settings to disk.
func (r *Radio) Flush() {
	r.saveMu.Lock()
	defer r.saveMu.Unlock()
	r.mu.Lock()
	r.saveTimer = nil
	data, err := json.MarshalIndent(r.saved, "", " ")
	r.mu.Unlock()
	if err == nil {
		err = writeFile(r.path, func(w io.Writer) error { _, err := w.Write(data); return err })
	}
	if err != nil {
		log.Printf("could not save %s: %v", r.path, err)
	}
}

// changed tells every open page. Call it with mu held.
func (r *Radio) changed() {
	for ch := range r.watchers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// changedSaved is changed, for things that must survive a restart. Writes
// are gathered for a second, to spare the SD card.
func (r *Radio) changedSaved() {
	if r.saveTimer == nil {
		r.saveTimer = time.AfterFunc(time.Second, r.Flush)
	}
	r.changed()
}

// CatalogChanged tells the pages that the station list is new.
func (r *Radio) CatalogChanged() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.changed()
}

func (r *Radio) Watch() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	r.mu.Lock()
	r.watchers[ch] = true
	r.mu.Unlock()
	return ch, func() {
		r.mu.Lock()
		delete(r.watchers, ch)
		r.mu.Unlock()
	}
}

func (r *Radio) SnapshotJSON() ([]byte, error) {
	count, updated := r.catalog.Info()
	r.mu.Lock()
	defer r.mu.Unlock()
	return json.Marshal(Snapshot{Now: r.now, Saved: r.saved, Stations: count, Updated: updated})
}

// --- starting and stopping ---

// PlayID plays a station chosen by hand.
func (r *Radio) PlayID(id string) error {
	st, ok := r.find(id)
	if !ok {
		return errors.New("This station is not in the list any more.")
	}
	r.start("", &st)
	return nil
}

// Random plays a random station from "turkey" or "world".
func (r *Radio) Random(where string) error {
	if where != "turkey" && where != "world" {
		return errors.New("Random works for Turkey and World only.")
	}
	if n, _ := r.catalog.Info(); n == 0 {
		return errors.New("The station list is still loading. Try again in a minute.")
	}
	r.start(where, nil)
	return nil
}

// Resume plays the shown station again, or retries what failed.
func (r *Radio) Resume() error {
	r.mu.Lock()
	n := r.now
	r.mu.Unlock()
	if n.Origin != "" && (n.Status == Failed || n.Station == nil) {
		return r.Random(n.Origin)
	}
	if n.Station == nil {
		return errors.New("Pick a station first.")
	}
	r.start(n.Origin, n.Station)
	return nil
}

func (r *Radio) Stop() {
	r.opMu.Lock()
	defer r.opMu.Unlock()
	r.endSession()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.setStopped("")
}

// setStopped needs mu.
func (r *Radio) setStopped(message string) {
	r.now.Status, r.now.Message, r.now.Live = Stopped, message, nil
	if message != "" {
		r.now.MessageNo++
	}
	r.clearSleep()
	r.changed()
}

// endSession stops the playing goroutine and waits for mpv to go. It needs opMu.
func (r *Radio) endSession() {
	if r.cancel != nil {
		r.cancel()
		<-r.done
		r.cancel = nil
	}
}

func (r *Radio) start(origin string, st *Station) {
	r.opMu.Lock()
	defer r.opMu.Unlock()
	r.startLocked(origin, st)
}

func (r *Radio) startLocked(origin string, st *Station) {
	r.endSession()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	r.cancel, r.done = cancel, done
	r.mu.Lock()
	r.session++
	r.now.Status, r.now.Station, r.now.Origin = Connecting, st, origin
	r.now.Message, r.now.Live = "", nil
	r.changed()
	r.mu.Unlock()
	go func() {
		defer close(done)
		r.run(ctx, origin, st)
	}()
}

// fail ends a session with a message, unless the session was replaced.
func (r *Radio) fail(ctx context.Context, message string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ctx.Err() == nil {
		r.now.Status, r.now.Message, r.now.Live = Failed, message, nil
		r.now.MessageNo++
		r.changed()
	}
}

func (r *Radio) run(ctx context.Context, origin string, first *Station) {
	r.mu.Lock()
	speaker := r.saved.Speaker
	r.mu.Unlock()
	if speaker == nil {
		r.fail(ctx, "Choose your speaker in Settings first.")
		return
	}
	device, err := r.speaker.Ensure(ctx, *speaker)
	if err != nil {
		r.mu.Lock()
		if ctx.Err() == nil {
			r.now.SpeakerOn = false
		}
		r.mu.Unlock()
		r.fail(ctx, err.Error())
		return
	}

	tried := map[string]bool{}
	for attempt := 1; ; attempt++ {
		st := first
		first = nil
		if st == nil {
			pick, ok := r.pick(origin, tried)
			if !ok {
				r.fail(ctx, "There is no station left to pick from. Unblock some in Settings.")
				return
			}
			st = &pick
		}
		tried[st.ID] = true
		started := r.playStation(ctx, st, device)
		if ctx.Err() != nil {
			return
		}
		if on, err := r.speaker.Connected(ctx, speaker.MAC); err == nil && !on {
			r.mu.Lock()
			if ctx.Err() == nil {
				r.now.SpeakerOn = false
				r.setStopped(speaker.Name + " disconnected, so the radio stopped.")
			}
			r.mu.Unlock()
			return
		}
		switch {
		case started:
			r.fail(ctx, st.Name+" stopped sending.")
			return
		case origin == "":
			r.fail(ctx, st.Name+" did not start. It may be offline.")
			return
		case attempt == randomAttempts:
			r.fail(ctx, fmt.Sprintf("%d stations in a row did not start. Check the internet connection of the Pi.", randomAttempts))
			return
		}
	}
}

// playStation plays until the stream is gone for good, and says whether there
// was ever sound. A station that drops out gets three tries to come back.
func (r *Radio) playStation(ctx context.Context, st *Station, device string) (everStarted bool) {
	for try := 0; ; try++ {
		r.mu.Lock()
		if ctx.Err() != nil {
			r.mu.Unlock()
			return everStarted
		}
		r.now.Status, r.now.Station, r.now.Live, r.now.SpeakerOn = Loading, st, nil, true
		volume := r.saved.Volume
		r.changed()
		r.mu.Unlock()

		var since time.Time
		err := r.player.Play(ctx, st.StreamURL(), device, volume,
			func() {
				if !since.IsZero() {
					return
				}
				since = time.Now()
				r.mu.Lock()
				defer r.mu.Unlock()
				if ctx.Err() != nil {
					return
				}
				r.now.Status = Playing
				// The volume may have moved while mpv was starting.
				if r.saved.Volume != volume {
					r.player.SetVolume(r.saved.Volume)
				}
				if !everStarted {
					everStarted = true
					r.remember(*st)
				}
				r.changed()
			},
			func(live map[string]string) {
				st.fixLive(live)
				r.mu.Lock()
				defer r.mu.Unlock()
				if ctx.Err() == nil {
					r.now.Live = live
					r.changed()
				}
			})
		if ctx.Err() != nil {
			return everStarted
		}
		log.Printf("%s: %v", st.Name, err)
		if !since.IsZero() && time.Since(since) > time.Minute {
			try = 0
		}
		if !everStarted || try == 3 {
			return everStarted
		}
		select {
		case <-ctx.Done():
			return everStarted
		case <-time.After(r.retryWait):
		}
	}
}

// remember puts a station on top of the history. It needs mu.
func (r *Radio) remember(st Station) {
	h := slices.DeleteFunc(slices.Clone(r.saved.History), func(p Played) bool { return p.Station.ID == st.ID })
	h = slices.Insert(h, 0, Played{st, time.Now()})
	r.saved.History = h[:min(len(h), historySize)]
	r.changedSaved()
}

func (r *Radio) pick(where string, tried map[string]bool) (Station, bool) {
	r.mu.Lock()
	all := r.saved.AllRadios
	blocked := map[string]bool{}
	for _, s := range r.saved.Blocked {
		// The list has some stations twice, so block the stream as well.
		blocked[s.ID], blocked[s.StreamURL()] = true, true
	}
	recent := map[string]bool{}
	for i, p := range r.saved.History {
		if i < recentSkip {
			recent[p.Station.ID] = true
		}
	}
	r.mu.Unlock()
	skip := func(s *Station) bool { return tried[s.ID] || blocked[s.ID] || blocked[s.StreamURL()] }
	if st, ok := r.catalog.Random(where, all, func(s *Station) bool { return skip(s) || recent[s.ID] }); ok {
		return st, true
	}
	return r.catalog.Random(where, all, skip)
}

// WatchSpeaker keeps the connection state fresh, and stops the radio when the
// speaker goes away.
func (r *Radio) WatchSpeaker(ctx context.Context, every time.Duration) {
	for {
		r.checkSpeaker(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

func (r *Radio) checkSpeaker(ctx context.Context) {
	r.mu.Lock()
	speaker, session := r.saved.Speaker, r.session
	wasActive := r.now.Status == Loading || r.now.Status == Playing
	r.mu.Unlock()
	if speaker == nil {
		return
	}
	on, err := r.speaker.Connected(ctx, speaker.MAC)
	if err != nil {
		return
	}
	r.mu.Lock()
	if r.now.SpeakerOn != on && r.session == session {
		r.now.SpeakerOn = on
		r.changed()
	}
	r.mu.Unlock()
	if on || !wasActive {
		return
	}
	r.opMu.Lock()
	defer r.opMu.Unlock()
	r.mu.Lock()
	same := r.session == session && (r.now.Status == Loading || r.now.Status == Playing)
	r.mu.Unlock()
	if !same {
		return
	}
	r.endSession()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.setStopped(speaker.Name + " disconnected, so the radio stopped.")
}

// --- settings and lists ---

func (r *Radio) SetVolume(v int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.saved.Volume = max(0, min(100, v))
	r.player.SetVolume(r.saved.Volume)
	r.changedSaved()
}

func (r *Radio) SetAllRadios(all bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.saved.AllRadios = all
	r.changedSaved()
}

// Sleep stops the radio after some minutes. Zero switches the timer off.
func (r *Radio) Sleep(minutes int) error {
	if minutes < 0 || minutes > 24*60 {
		return errors.New("The sleep timer goes up to 24 hours.")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.clearSleep()
	if minutes > 0 {
		d := time.Duration(minutes) * time.Minute
		at := time.Now().Add(d)
		r.now.SleepAt = &at
		r.sleepTimer = time.AfterFunc(d, func() {
			r.mu.Lock()
			current := r.now.SleepAt == &at
			r.mu.Unlock()
			if current {
				r.Stop()
			}
		})
	}
	r.changed()
	return nil
}

// clearSleep needs mu.
func (r *Radio) clearSleep() {
	if r.sleepTimer != nil {
		r.sleepTimer.Stop()
		r.sleepTimer = nil
	}
	r.now.SleepAt = nil
}

// find looks a station up in the list, then among the saved ones.
func (r *Radio) find(id string) (Station, bool) {
	if st, ok := r.catalog.Get(id); ok {
		return st, true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, list := range [][]Station{r.saved.Favorites, r.saved.Blocked} {
		for _, s := range list {
			if s.ID == id {
				return s, true
			}
		}
	}
	for _, p := range r.saved.History {
		if p.Station.ID == id {
			return p.Station, true
		}
	}
	if r.now.Station != nil && r.now.Station.ID == id {
		return *r.now.Station, true
	}
	return Station{}, false
}

func toggle(list []Station, st Station, on bool) []Station {
	list = slices.DeleteFunc(slices.Clone(list), func(s Station) bool { return s.ID == st.ID })
	if on {
		list = append(list, st)
	}
	return list
}

func (r *Radio) Favorite(id string, on bool) error {
	st, ok := r.find(id)
	if !ok {
		return errors.New("This station is not in the list any more.")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.saved.Favorites = toggle(r.saved.Favorites, st, on)
	r.changedSaved()
	return nil
}

// OrderFavorites puts the favorites in the order of ids. Favorites that are
// not in ids, such as one just added on another phone, stay at the end.
func (r *Radio) OrderFavorites(ids []string) {
	place := map[string]int{}
	for i, id := range ids {
		place[id] = i
	}
	at := func(s Station) int {
		if i, ok := place[s.ID]; ok {
			return i
		}
		return len(ids)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.saved.Favorites = slices.Clone(r.saved.Favorites)
	slices.SortStableFunc(r.saved.Favorites, func(a, b Station) int { return at(a) - at(b) })
	r.changedSaved()
}

// Block keeps a station out of random. If random is playing it right now,
// another random station follows.
func (r *Radio) Block(id string, on bool) error {
	st, ok := r.find(id)
	if !ok {
		return errors.New("This station is not in the list any more.")
	}
	r.opMu.Lock()
	defer r.opMu.Unlock()
	r.mu.Lock()
	r.saved.Blocked = toggle(r.saved.Blocked, st, on)
	r.changedSaved()
	n := r.now
	r.mu.Unlock()
	active := n.Status == Loading || n.Status == Playing || n.Status == Connecting
	if on && active && n.Origin != "" && n.Station != nil && n.Station.ID == id {
		r.startLocked(n.Origin, nil)
	}
	return nil
}

// AddCustom saves a station by its stream address as a favorite.
func (r *Radio) AddCustom(name, address string) error {
	name, address = strings.TrimSpace(name), strings.TrimSpace(address)
	if name == "" {
		return errors.New("Give the station a name.")
	}
	if !validStreamURL(address) {
		return errors.New("The address must start with http:// or https://.")
	}
	h := fnv.New64a()
	h.Write([]byte(address))
	st := Station{ID: fmt.Sprintf("custom-%x", h.Sum64()), Name: name, URL: address}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.saved.Favorites = toggle(r.saved.Favorites, st, true)
	r.changedSaved()
	return nil
}

// ChooseSpeaker saves one of the paired devices as the speaker. What is
// playing moves over to it.
func (r *Radio) ChooseSpeaker(ctx context.Context, mac string) error {
	list, err := r.speaker.Paired(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(list, func(d Device) bool { return d.MAC == mac })
	if i < 0 {
		return errors.New("This device is not paired with the Pi any more.")
	}
	d := list[i]
	r.opMu.Lock()
	defer r.opMu.Unlock()
	r.mu.Lock()
	changed := r.saved.Speaker == nil || r.saved.Speaker.MAC != mac
	r.now.SpeakerOn = d.Connected
	d.Connected = false // only the live state counts, so do not save this
	r.saved.Speaker = &d
	r.changedSaved()
	n := r.now
	r.mu.Unlock()
	if changed && (n.Status == Loading || n.Status == Playing || n.Status == Connecting) {
		r.startLocked(n.Origin, n.Station)
	}
	return nil
}

package main

import (
	"errors"
	"math/rand/v2"
	"slices"
	"time"
)

// The row is what you scroll through on the page: the stations you heard on
// the left, the one that plays, and new random ones on the right. After going
// back, the stations you came from are on the right too, before the new ones.

const (
	rowBack    = 20 // stations kept on the left
	rowAhead   = 10 // stations picked in advance
	rowMost    = 50 // the same, while someone keeps scrolling
	recentSkip = 20 // random avoids the last few stations you heard
	deadFor    = time.Hour
)

type rowEntry struct {
	Station
	random bool // picked by the radio, not by hand
	heard  bool // there was sound
}

// Filter says where new stations come from.
type Filter struct {
	Where string `json:"where"` // "turkey", "world" or "both"
	All   bool   `json:"all"`   // not only the popular ones
}

func (r *Radio) filter() Filter { return Filter{r.saved.Where, r.saved.AllRadios} }

// rowFromHistory fills the left side after a restart.
func (r *Radio) rowFromHistory() {
	for i, p := range r.saved.History[:min(len(r.saved.History), rowBack+1)] {
		if i == 0 || !r.isBlocked(&p.Station) {
			r.row = append(r.row, rowEntry{Station: p.Station, heard: true})
		}
	}
	slices.Reverse(r.row)
	r.at = max(0, len(r.row)-1)
}

// All below need mu.

// arrange brings the row in order after a change, and picks new stations until
// there are enough ahead.
func (r *Radio) arrange(ahead int) {
	r.at = min(r.at, len(r.row))
	var row []rowEntry
	at := 0
	for i, e := range r.row {
		// Stations you only scrolled past do not stay on the left.
		if i == r.at || !r.isBlocked(&e.Station) && (i > r.at || e.heard) {
			row = append(row, e)
			if i < r.at {
				at++
			}
		}
	}
	extra := max(0, at-rowBack)
	r.row, r.at = row[extra:], at-extra

	skip := map[string]bool{}
	for _, e := range r.row {
		skip[e.ID], skip[e.StreamURL()] = true, true
	}
	for id, at := range r.dead {
		if time.Since(at) < deadFor {
			skip[id] = true
		} else {
			delete(r.dead, id)
		}
	}
	for len(r.row)-r.at-1 < ahead {
		st, ok := r.pick(skip)
		if !ok {
			break
		}
		skip[st.ID], skip[st.StreamURL()] = true, true
		r.row = append(r.row, rowEntry{Station: st, random: true})
	}

	if r.at == len(r.row) {
		r.now.Station = nil
	} else if st := r.row[r.at].Station; r.now.Station == nil || r.now.Station.ID != st.ID {
		r.now.Station, r.now.Live = &st, nil
	}
}

func (r *Radio) isBlocked(st *Station) bool {
	// The list has some stations twice, so compare the stream as well.
	return slices.ContainsFunc(r.saved.Blocked, func(b Station) bool {
		return b.ID == st.ID || b.StreamURL() == st.StreamURL()
	})
}

// pick finds a random station that fits the filter and is not in skip.
func (r *Radio) pick(skip map[string]bool) (Station, bool) {
	places := []string{r.saved.Where}
	if r.saved.Where == "both" {
		places = []string{"turkey", "world"}
		if rand.IntN(2) == 0 {
			slices.Reverse(places)
		}
	}
	recent := map[string]bool{}
	for _, p := range r.saved.History[:min(len(r.saved.History), recentSkip)] {
		recent[p.Station.ID] = true
	}
	no := func(s *Station) bool { return skip[s.ID] || skip[s.StreamURL()] || r.isBlocked(s) }
	for _, where := range places {
		if st, ok := r.catalog.Random(where, r.saved.AllRadios, func(s *Station) bool { return recent[s.ID] || no(s) }); ok {
			return st, true
		}
		if st, ok := r.catalog.Random(where, r.saved.AllRadios, no); ok {
			return st, true
		}
	}
	return Station{}, false
}

func (r *Radio) inRow(id string) int {
	return slices.IndexFunc(r.row, func(e rowEntry) bool { return e.ID == id })
}

// --- what the page asks for ---

// GoTo plays a station of the row, and leaves the others where they are.
func (r *Radio) GoTo(id string) error {
	r.opMu.Lock()
	defer r.opMu.Unlock()
	r.mu.Lock()
	i := r.inRow(id)
	r.mu.Unlock()
	if i < 0 { // the row changed in the meantime, for example from another phone
		return r.playLocked(id)
	}
	r.startLocked(func() {
		if i := r.inRow(id); i >= 0 {
			r.at = i
		}
	})
	return nil
}

// PlayID plays a station chosen from a list. It goes into the row right after
// the one that was playing.
func (r *Radio) PlayID(id string) error {
	r.opMu.Lock()
	defer r.opMu.Unlock()
	return r.playLocked(id)
}

func (r *Radio) playLocked(id string) error {
	st, ok := r.find(id)
	if !ok {
		return errors.New("This station is not in the list any more.")
	}
	r.startLocked(func() {
		i := r.inRow(id)
		if i >= 0 && i == r.at {
			return
		}
		if i >= 0 {
			r.row = slices.Delete(r.row, i, i+1)
			if i < r.at {
				r.at--
			}
		}
		r.at = min(r.at+1, len(r.row))
		r.row = slices.Insert(r.row, r.at, rowEntry{Station: st})
	})
	return nil
}

// More picks further stations for someone who scrolls on without stopping.
func (r *Radio) More() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.arrange(min(rowMost, len(r.row)-r.at-1+rowAhead))
	r.changed()
}

// SetFilter changes where new stations come from, and plays one right away.
func (r *Radio) SetFilter(f Filter) error {
	if f.Where != "turkey" && f.Where != "world" && f.Where != "both" {
		return errors.New("Choose Turkey, World or Both.")
	}
	r.opMu.Lock()
	defer r.opMu.Unlock()
	r.mu.Lock()
	same := r.filter() == f
	if !same {
		r.saved.Where, r.saved.AllRadios = f.Where, f.All
		r.changedSaved()
	}
	r.mu.Unlock()
	if same {
		return nil
	}
	if n, _ := r.catalog.Info(); n == 0 {
		return errLoading
	}
	r.startLocked(func() {
		var row []rowEntry
		for i, e := range r.row {
			if i <= r.at || e.heard || !e.random {
				row = append(row, e)
			}
		}
		r.row, r.at = row, len(row)
	})
	return nil
}

var errLoading = errors.New("The station list is still loading. Try again in a minute.")

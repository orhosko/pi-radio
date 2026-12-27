package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type fakeSpeaker struct {
	mu sync.Mutex
	on bool
	ok bool // Ensure succeeds
}

func (f *fakeSpeaker) set(on bool) { f.mu.Lock(); f.on = on; f.mu.Unlock() }
func (f *fakeSpeaker) Paired(context.Context) ([]Device, error) {
	return []Device{{MAC: "AA:BB:CC:DD:EE:FF", Name: "Box"}}, nil
}
func (f *fakeSpeaker) Connected(context.Context, string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.on, nil
}
func (f *fakeSpeaker) Ensure(context.Context, Device) (string, error) {
	if !f.ok {
		return "", errors.New("Could not connect to Box.")
	}
	f.set(true)
	return "dev", nil
}

type fakePlayer struct {
	mu   sync.Mutex
	dead func(url string) bool
	urls []string
}

func (f *fakePlayer) SetVolume(int) {}
func (f *fakePlayer) Play(ctx context.Context, url, _ string, _ int, started func(), _ func(map[string]string)) error {
	f.mu.Lock()
	f.urls = append(f.urls, url)
	dead := f.dead != nil && f.dead(url)
	f.mu.Unlock()
	if dead {
		return errors.New("dead")
	}
	started()
	<-ctx.Done()
	return ctx.Err()
}

func testStations(n int) []Station {
	var list []Station
	for i := range n {
		for _, cc := range []string{"TR", "FR"} {
			id := fmt.Sprintf("%s-%d", cc, i)
			list = append(list, Station{ID: id, Name: id, URL: "http://x/" + id, CountryCode: cc, ClickCount: i})
		}
	}
	return list
}

func newTest(t *testing.T) (*Radio, *fakeSpeaker, *fakePlayer) {
	c := NewCatalog("")
	c.set(testStations(40), time.Now())
	s, p := &fakeSpeaker{ok: true}, &fakePlayer{}
	r := NewRadio(filepath.Join(t.TempDir(), "radio.json"), c, s, p)
	r.saved.Speaker = &Device{MAC: "AA:BB:CC:DD:EE:FF", Name: "Box"}
	return r, s, p
}

func (r *Radio) state() Now { r.mu.Lock(); defer r.mu.Unlock(); return r.now }

// scenario runs with a fake clock, and stops the radio at the end.
func scenario(t *testing.T, f func(t *testing.T, r *Radio, s *fakeSpeaker, p *fakePlayer)) {
	synctest.Test(t, func(t *testing.T) {
		r, s, p := newTest(t)
		f(t, r, s, p)
		r.Stop()
		time.Sleep(2 * time.Second) // let the last save happen
	})
}

func TestRandomSkipsDeadStations(t *testing.T) {
	scenario(t, func(t *testing.T, r *Radio, _ *fakeSpeaker, p *fakePlayer) {
		p.dead = func(string) bool { return len(p.urls) < 4 }
		if err := r.Random("turkey"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		n := r.state()
		if n.Status != Playing || n.Station.CountryCode != "TR" || len(p.urls) != 4 {
			t.Fatalf("got %+v after %v", n, p.urls)
		}
		seen := map[string]bool{}
		for _, u := range p.urls {
			if seen[u] {
				t.Fatalf("tried %s twice", u)
			}
			seen[u] = true
		}
	})
}

func TestRandomGivesUpAfterFive(t *testing.T) {
	scenario(t, func(t *testing.T, r *Radio, _ *fakeSpeaker, p *fakePlayer) {
		p.dead = func(string) bool { return true }
		r.Random("world")
		synctest.Wait()
		if n := r.state(); n.Status != Failed || len(p.urls) != 5 {
			t.Fatalf("got %+v after %d tries", n, len(p.urls))
		}
	})
}

func TestChosenStationIsNeverSwapped(t *testing.T) {
	scenario(t, func(t *testing.T, r *Radio, _ *fakeSpeaker, p *fakePlayer) {
		p.dead = func(string) bool { return true }
		r.PlayID("TR-7")
		synctest.Wait()
		if n := r.state(); n.Status != Failed || n.Station.ID != "TR-7" || len(p.urls) != 1 {
			t.Fatalf("got %+v after %v", n, p.urls)
		}
	})
}

func TestNothingPlaysWithoutSpeaker(t *testing.T) {
	scenario(t, func(t *testing.T, r *Radio, s *fakeSpeaker, p *fakePlayer) {
		s.ok = false
		r.PlayID("TR-7")
		synctest.Wait()
		if n := r.state(); n.Status != Failed || !strings.Contains(n.Message, "Box") || len(p.urls) != 0 {
			t.Fatalf("got %+v after %v", n, p.urls)
		}
	})
}

func TestSpeakerDropStopsAndStaysStopped(t *testing.T) {
	scenario(t, func(t *testing.T, r *Radio, s *fakeSpeaker, p *fakePlayer) {
		r.PlayID("TR-7")
		synctest.Wait()
		s.set(false)
		r.checkSpeaker(t.Context())
		s.set(true)
		r.checkSpeaker(t.Context())
		if n := r.state(); n.Status != Stopped || !strings.Contains(n.Message, "disconnected") || len(p.urls) != 1 {
			t.Fatalf("got %+v after %v", n, p.urls)
		}
	})
}

func TestBlock(t *testing.T) {
	scenario(t, func(t *testing.T, r *Radio, _ *fakeSpeaker, p *fakePlayer) {
		// By hand: blocked, but it keeps playing.
		r.PlayID("TR-7")
		synctest.Wait()
		r.Block("TR-7", true)
		synctest.Wait()
		if n := r.state(); n.Station.ID != "TR-7" || n.Status != Playing || len(p.urls) != 1 {
			t.Fatalf("got %+v", n)
		}
		// By random: another station from the same button.
		r.Random("turkey")
		synctest.Wait()
		first := r.state().Station.ID
		r.Block(first, true)
		synctest.Wait()
		if n := r.state(); n.Station.ID == first || n.Station.CountryCode != "TR" || n.Status != Playing {
			t.Fatalf("got %+v", n)
		}
		for range 500 {
			if st, ok := r.pick("turkey", nil); !ok || st.ID == "TR-7" || st.ID == first {
				t.Fatalf("picked %v %v", st.ID, ok)
			}
		}
	})
}

func TestSleepTimer(t *testing.T) {
	scenario(t, func(t *testing.T, r *Radio, _ *fakeSpeaker, _ *fakePlayer) {
		r.PlayID("TR-7")
		r.Sleep(30)
		time.Sleep(29 * time.Minute)
		if r.state().Status != Playing {
			t.Fatal("stopped too early")
		}
		time.Sleep(2 * time.Minute)
		if n := r.state(); n.Status != Stopped || n.SleepAt != nil {
			t.Fatalf("got %+v", n)
		}
	})
}

func TestSavedAcrossRestart(t *testing.T) {
	r, s, p := newTest(t)
	r.Favorite("TR-7", true)
	r.SetVolume(33)
	r.SetAllRadios(true)
	if err := r.AddCustom("Mine", "file:///etc/passwd"); err == nil {
		t.Fatal("took a file as a station")
	}
	if err := r.AddCustom("Mine", "https://x/mine"); err != nil {
		t.Fatal(err)
	}
	r.Flush()
	again := NewRadio(r.path, r.catalog, s, p).saved
	if len(again.Favorites) != 2 || again.Volume != 33 || !again.AllRadios || again.Speaker == nil {
		t.Fatalf("got %+v", again)
	}
	os.WriteFile(r.path, []byte("{broken"), 0o644)
	if fresh := NewRadio(r.path, r.catalog, s, p); fresh.saved.Volume != 60 {
		t.Fatalf("got %+v", fresh.saved)
	}
	if _, err := os.Stat(r.path + ".broken"); err != nil {
		t.Fatal("the broken file is gone")
	}
}

func TestOrderFavorites(t *testing.T) {
	r, _, _ := newTest(t)
	for _, id := range []string{"TR-1", "TR-2", "TR-3", "TR-4"} {
		r.Favorite(id, true)
	}
	r.OrderFavorites([]string{"TR-3", "gone", "TR-1", "TR-2"})
	var got []string
	for _, s := range r.saved.Favorites {
		got = append(got, s.ID)
	}
	if strings.Join(got, " ") != "TR-3 TR-1 TR-2 TR-4" {
		t.Fatalf("got %v", got)
	}
	r.Flush()
}

func TestCatalog(t *testing.T) {
	c := NewCatalog(filepath.Join(t.TempDir(), "s.gz"))
	list := testStations(4000)
	list = append(list, Station{ID: "t", Name: "TRT TÜRKÜ Işık", URL: "https://x/t", CountryCode: "TR"})
	c.set(list, time.Now())
	for name, want := range map[string]int{"turkey": 3995, "turkey-all": 4001, "world": 3000, "world-all": 4000} {
		if got := len(c.pools[name]); got != want {
			t.Errorf("%s has %d stations, want %d", name, got, want)
		}
	}
	top := c.Popular("turkey", 10)
	if len(top) != 10 || top[0].ID != "TR-3999" || top[9].ID != "TR-3990" {
		t.Errorf("popular is %+v", top)
	}
	if got := NewCatalog("").Popular("world", 10); got == nil || len(got) != 0 {
		t.Errorf("popular without a list is %v", got)
	}
	for _, q := range []string{"türkü", "turku trt", "ISIK", "ışık"} {
		if got := c.Search(q, 10); len(got) != 1 {
			t.Errorf("%q found %d", q, len(got))
		}
	}
	at := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := c.save(c.all, at); err != nil {
		t.Fatal(err)
	}
	c2 := NewCatalog(c.path)
	if err := c2.load(); err != nil {
		t.Fatal(err)
	}
	if n, u := c2.Info(); n != len(list) || !u.Equal(at) {
		t.Fatalf("loaded %d from %v", n, u)
	}
}

func TestParsing(t *testing.T) {
	d := parseDevices("Device AA:BB:CC:DD:EE:FF JBL Flip 5\nsome noise\nDevice 11:22:33:44:55:66 Phone\n")
	if len(d) != 2 || d[0].Name != "JBL Flip 5" {
		t.Fatalf("got %+v", d)
	}
	help := "List of detected audio devices:\n  'auto' (Autoselect device)\n  'pipewire/alsa_output.x' (HDMI)\n  'pipewire/bluez_output.AA_BB_CC_DD_EE_FF.1' (JBL)\n"
	if got := findAudioDevice(help, "AA:BB:CC:DD:EE:FF"); got != "pipewire/bluez_output.AA_BB_CC_DD_EE_FF.1" {
		t.Fatalf("got %q", got)
	}
	if got := findAudioDevice(help, "11:22:33:44:55:66"); got != "" {
		t.Fatalf("got %q", got)
	}
	if got := findBuiltIn(help); got != "" { // only a screen and a Bluetooth speaker
		t.Fatalf("got %q", got)
	}
	laptop := "  'auto' (Autoselect device)\n  'pipewire' (Default (pipewire))\n  'pipewire/alsa_output.pci.HiFi__HDMI1__sink' (HD Audio)\n  'pipewire/alsa_output.pci.HiFi__Speaker__sink' (HD Audio Speaker)\n"
	if got := findBuiltIn(laptop); got != "pipewire/alsa_output.pci.HiFi__Speaker__sink" {
		t.Fatalf("got %q", got)
	}
}

func TestTurkishLetters(t *testing.T) {
	const broken = "Ahmet Özhan - Bak Yeþil Yeþil"
	for _, c := range []struct {
		st   Station
		want string
	}{
		{Station{CountryCode: "TR"}, "Ahmet Özhan - Bak Yeşil Yeşil"},
		{Station{CountryCode: "DE", Language: "german,turkish"}, "Ahmet Özhan - Bak Yeşil Yeşil"},
		{Station{ID: "custom-1"}, "Ahmet Özhan - Bak Yeşil Yeşil"},
		{Station{CountryCode: "IS", Language: "icelandic"}, broken},
	} {
		live := map[string]string{"song": broken}
		if c.st.fixLive(live); live["song"] != c.want {
			t.Errorf("%+v: got %q", c.st, live["song"])
		}
	}
}

func TestSongTitle(t *testing.T) {
	for sent, want := range map[string]string{
		"Lady (Lyrics)Radyo G&ouml;k&ccedil;eada":  "Lady (Lyrics)Radyo Gökçeada",
		"Guns N&amp;#039; Roses &amp; R&B &copy=1": "Guns N' Roses & R&B &copy=1",
		"Artist - Song": "Artist - Song",
		`Bing Crosby - text="It's Beginning To Look A Lot Like Christmas" song_spot="M" spotInstanceId="-1" length="00:02:44"`:       "Bing Crosby - It's Beginning To Look A Lot Like Christmas",
		`A - text="The "Best" Song" song_spot="M" TAID="0"`:                                                                          `A - The "Best" Song`,
		` - text="Spot Block" song_spot="T" TAID="0"`:                                                                                "",
		` - text="" song_spot="T"`:                                                                                                   "",
		`title="Stateside",artist="PINK PANTHERESS / ZARA LARSSON",url="song_spot="F" MediaBaseId="0" length="00:03:03" unsID="-1""`: "PINK PANTHERESS / ZARA LARSSON - Stateside",
		`title="Spot Block",artist="",url="song_spot="T" TAID="0""`:                                                                  "",
		`title="",artist="",url="song_spot="T""`:                                                                                     "",
		`text="Spot Block End" amgTrackId="9876543" length="00:00:00"`:                                                               "",
		`A - text="Song" amgTrackId="1" length="00:00:00"`:                                                                           "A - Song",
		" - ": "",
	} {
		meta, _ := json.Marshal(map[string]string{"icy-title": sent})
		if got := liveInfo(map[string]json.RawMessage{"metadata": meta})["song"]; got != want {
			t.Errorf("%s: got %q, want %q", sent, got, want)
		}
	}
}

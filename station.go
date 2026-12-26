package main

import (
	"html"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

// Station is one radio station, with every useful field Radio Browser has.
type Station struct {
	ID          string   `json:"stationuuid"`
	Name        string   `json:"name"`
	URL         string   `json:"url"`
	URLResolved string   `json:"url_resolved,omitempty"`
	Homepage    string   `json:"homepage,omitempty"`
	Favicon     string   `json:"favicon,omitempty"`
	Tags        string   `json:"tags,omitempty"`
	Country     string   `json:"country,omitempty"`
	CountryCode string   `json:"countrycode,omitempty"`
	State       string   `json:"state,omitempty"`
	Language    string   `json:"language,omitempty"`
	Codec       string   `json:"codec,omitempty"`
	Bitrate     int      `json:"bitrate,omitempty"`
	HLS         int      `json:"hls,omitempty"`
	Votes       int      `json:"votes,omitempty"`
	ClickCount  int      `json:"clickcount,omitempty"`
	ClickTrend  int      `json:"clicktrend,omitempty"`
	LastCheckOK string   `json:"lastcheckoktime_iso8601,omitempty"`
	LastChange  string   `json:"lastchangetime_iso8601,omitempty"`
	Lat         *float64 `json:"geo_lat,omitempty"`
	Long        *float64 `json:"geo_long,omitempty"`
}

// StreamURL is the address mpv opens.
func (s *Station) StreamURL() string {
	if s.URLResolved != "" {
		return s.URLResolved
	}
	return s.URL
}

// validStreamURL allows web addresses only, so nobody can make mpv open
// files or devices on the Pi.
func validStreamURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

var foldLetters = map[rune]rune{
	'ı': 'i', 'ş': 's', 'ğ': 'g', 'ç': 'c', 'ö': 'o', 'ü': 'u',
	'â': 'a', 'á': 'a', 'à': 'a', 'ä': 'a', 'ã': 'a', 'å': 'a',
	'é': 'e', 'è': 'e', 'ê': 'e', 'ë': 'e', 'î': 'i', 'í': 'i', 'ì': 'i', 'ï': 'i',
	'ó': 'o', 'ò': 'o', 'ô': 'o', 'õ': 'o', 'ø': 'o', 'ú': 'u', 'ù': 'u', 'û': 'u',
	'ñ': 'n', 'ý': 'y', 'š': 's', 'ž': 'z', 'č': 'c', 'ř': 'r', 'ł': 'l',
}

// fold makes text comparable: "TÜRKÜ", "Türkü" and "turku" become the same.
func fold(s string) string {
	return strings.Map(func(r rune) rune {
		if r == 'İ' {
			return 'i'
		}
		r = unicode.ToLower(r)
		if f, ok := foldLetters[r]; ok {
			return f
		}
		if unicode.Is(unicode.Mn, r) { // a loose accent, such as in "i̇"
			return -1
		}
		return r
	}, s)
}

// Only codes that end in a semicolon, so that addresses such as ?a=1&copy=2
// stay as they are.
var htmlCode = regexp.MustCompile(`&(#[0-9]+|#[xX][0-9a-fA-F]+|[a-zA-Z][a-zA-Z0-9]*);`)

// decodeHTML turns codes that some stations send into the letters they stand
// for: "G&ouml;k&ccedil;eada" is "Gökçeada". Some encode twice.
func decodeHTML(s string) string {
	for range 2 {
		s = htmlCode.ReplaceAllStringFunc(s, html.UnescapeString)
	}
	return s
}

// turkishLetters undoes the six letters that go wrong when Turkish text is
// read as Western European, as some stations send it: "Yeþil" is "Yeşil".
var turkishLetters = strings.NewReplacer("þ", "ş", "Þ", "Ş", "ð", "ğ", "Ð", "Ğ", "ý", "ı", "Ý", "İ")

// fixLive repairs the letters in what a stream says about itself. Only for
// Turkish stations, and for those added by hand, whose country is not known:
// elsewhere, such as in Iceland, these letters are right.
func (s *Station) fixLive(live map[string]string) {
	if s.CountryCode != "TR" && s.CountryCode != "" && !strings.Contains(strings.ToLower(s.Language), "turkish") {
		return
	}
	for k, v := range live {
		live[k] = turkishLetters.Replace(v)
	}
}

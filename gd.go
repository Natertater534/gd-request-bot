package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Level is a snapshot of a Geometry Dash online level, as returned by RobTop's servers.
type Level struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	Creator       string `json:"creator"`
	Difficulty    string `json:"difficulty"` // display label, e.g. "Insane Demon"
	DiffKey       string `json:"diffKey"`    // e.g. "insane_demon"
	Stars         int    `json:"stars"`
	Rating        string `json:"rating"` // "", featured, epic, legendary, mythic
	Length        string `json:"length"`
	LengthKey     string `json:"lengthKey"`
	Song          string `json:"song"`
	SongAuthor    string `json:"songAuthor"`
	SongID        int64  `json:"songId"`
	CustomSong    bool   `json:"customSong"`
	Downloads     int64  `json:"downloads"`
	Likes         int64  `json:"likes"`
	Coins         int    `json:"coins"`
	CoinsVerified bool   `json:"coinsVerified"`
	TwoPlayer     bool   `json:"twoPlayer"`
	CopiedFrom    int64  `json:"copiedFrom,omitempty"`
	Description   string `json:"description,omitempty"`
	Objects       int    `json:"objects,omitempty"`
	GameVersion   int    `json:"gameVersion,omitempty"`
}

func (l Level) Rated() bool { return l.Stars > 0 }

var difficultyLabels = map[string]string{
	"na": "N/A", "auto": "Auto", "easy": "Easy", "normal": "Normal", "hard": "Hard", "harder": "Harder",
	"insane": "Insane", "easy_demon": "Easy Demon", "medium_demon": "Medium Demon", "hard_demon": "Hard Demon",
	"insane_demon": "Insane Demon", "extreme_demon": "Extreme Demon",
}

var lengthKeys = []string{"tiny", "short", "medium", "long", "xl", "platformer"}
var lengthLabels = map[string]string{"tiny": "Tiny", "short": "Short", "medium": "Medium", "long": "Long", "xl": "XL", "platformer": "Platformer"}

// Official (built-in) songs by index, used when a level has no custom song.
var officialSongs = []struct{ Name, Artist string }{
	{"Stereo Madness", "ForeverBound"}, {"Back On Track", "DJVI"}, {"Polargeist", "Step"},
	{"Dry Out", "DJVI"}, {"Base After Base", "DJVI"}, {"Can't Let Go", "DJVI"}, {"Jumper", "Waterflame"},
	{"Time Machine", "Waterflame"}, {"Cycles", "DJVI"}, {"xStep", "DJVI"}, {"Clutterfunk", "Waterflame"},
	{"Theory of Everything", "DJ-Nate"}, {"Electroman Adventures", "Waterflame"}, {"Clubstep", "DJ-Nate"},
	{"Electrodynamix", "DJ-Nate"}, {"Hexagon Force", "Waterflame"}, {"Blast Processing", "Waterflame"},
	{"Theory of Everything 2", "DJ-Nate"}, {"Geometrical Dominator", "Waterflame"}, {"Deadlocked", "F-777"},
	{"Fingerdash", "MDK"}, {"Dash", "MDK"}, {"Explorers", "Hinkik"},
}

var (
	ErrLevelNotFound = errors.New("level not found")
	ErrGDBlocked     = errors.New("the GD servers refused the request")
	ErrGDUnavailable = errors.New("couldn't reach the GD servers")
)

// ---------------------------------------------------------------------------
// Response parsing (getGJLevels21.php)
//   levels#creators#songs#total:offset:amount#hash
//   levels:   k:v:k:v...|k:v...
//   creators: userID:username:accountID|...
//   songs:    1~|~id~|~2~|~name~|~...~:~1~|~...
// ---------------------------------------------------------------------------

func parseKV(s, sep string) map[string]string {
	f := strings.Split(s, sep)
	m := make(map[string]string, len(f)/2)
	for i := 0; i+1 < len(f); i += 2 {
		m[f[i]] = f[i+1]
	}
	return m
}

func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

func atoi64(s string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n
}

func parseLevelsResponse(text string) ([]Level, error) {
	text = strings.TrimSpace(text)
	if text == "" || text == "-1" || text == "-2" || text == "0" {
		return nil, nil
	}
	low := strings.ToLower(text)
	if strings.HasPrefix(low, "error code") {
		return nil, fmt.Errorf("%w (%s)", ErrGDBlocked, text)
	}
	if strings.HasPrefix(text, "<") || strings.Contains(low, "<html") {
		return nil, fmt.Errorf("%w (got a web page instead of level data)", ErrGDBlocked)
	}
	if !strings.Contains(text, ":") {
		return nil, fmt.Errorf("unexpected response from the GD servers: %.60q", text)
	}

	parts := strings.Split(text, "#")
	levelsPart := parts[0]
	creatorsPart, songsPart := "", ""
	switch {
	case len(parts) >= 5: // songs may contain '#' in a title, so take page info + hash from the end
		creatorsPart = parts[1]
		songsPart = strings.Join(parts[2:len(parts)-2], "#")
	case len(parts) >= 3:
		creatorsPart = parts[1]
		songsPart = parts[2]
	case len(parts) == 2:
		creatorsPart = parts[1]
	}

	creators := map[string]string{}
	for _, c := range strings.Split(creatorsPart, "|") {
		f := strings.Split(c, ":")
		if len(f) >= 2 && f[0] != "" {
			creators[f[0]] = f[1]
		}
	}
	songs := map[string]map[string]string{}
	if songsPart != "" {
		for _, s := range strings.Split(songsPart, "~:~") {
			kv := parseKV(s, "~|~")
			if id := kv["1"]; id != "" {
				songs[id] = kv
			}
		}
	}

	var out []Level
	for _, raw := range strings.Split(levelsPart, "|") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		kv := parseKV(raw, ":")
		lv := buildLevel(kv, creators, songs)
		if lv.ID > 0 {
			out = append(out, lv)
		}
	}
	return out, nil
}

func buildLevel(kv map[string]string, creators map[string]string, songs map[string]map[string]string) Level {
	lv := Level{
		ID:          atoi64(kv["1"]),
		Name:        kv["2"],
		Downloads:   atoi64(kv["10"]),
		Likes:       atoi64(kv["14"]),
		Stars:       atoi(kv["18"]),
		Coins:       atoi(kv["37"]),
		TwoPlayer:   kv["31"] == "1",
		CopiedFrom:  atoi64(kv["30"]),
		Objects:     atoi(kv["45"]),
		GameVersion: atoi(kv["13"]),
	}
	lv.CoinsVerified = kv["38"] == "1"
	lv.Creator = creators[kv["6"]]
	if lv.Creator == "" {
		lv.Creator = "-" // unregistered ("green") player or missing data
	}
	if d := kv["3"]; d != "" {
		lv.Description = decodeB64(d)
	}

	// difficulty
	switch {
	case kv["25"] == "1":
		lv.DiffKey = "auto"
	case kv["17"] == "1":
		switch kv["43"] {
		case "3":
			lv.DiffKey = "easy_demon"
		case "4":
			lv.DiffKey = "medium_demon"
		case "5":
			lv.DiffKey = "insane_demon"
		case "6":
			lv.DiffKey = "extreme_demon"
		default:
			lv.DiffKey = "hard_demon"
		}
	default:
		num, den := atoi(kv["9"]), atoi(kv["8"])
		if den == 0 {
			den = 10
		}
		switch num / den {
		case 1:
			lv.DiffKey = "easy"
		case 2:
			lv.DiffKey = "normal"
		case 3:
			lv.DiffKey = "hard"
		case 4:
			lv.DiffKey = "harder"
		case 5:
			lv.DiffKey = "insane"
		default:
			lv.DiffKey = "na"
		}
	}
	lv.Difficulty = difficultyLabels[lv.DiffKey]

	// rating
	switch kv["42"] {
	case "1":
		lv.Rating = "epic"
	case "2":
		lv.Rating = "legendary"
	case "3":
		lv.Rating = "mythic"
	default:
		if atoi(kv["19"]) > 0 {
			lv.Rating = "featured"
		}
	}

	// length
	li := atoi(kv["15"])
	if li < 0 || li >= len(lengthKeys) {
		li = 0
	}
	lv.LengthKey = lengthKeys[li]
	lv.Length = lengthLabels[lv.LengthKey]

	// song
	if sid := atoi64(kv["35"]); sid > 0 {
		lv.SongID = sid
		lv.CustomSong = true
		if s, ok := songs[kv["35"]]; ok {
			lv.Song = s["2"]
			lv.SongAuthor = s["4"]
		} else {
			lv.Song = fmt.Sprintf("Song %d", sid)
		}
	} else {
		idx := atoi(kv["12"])
		if idx >= 0 && idx < len(officialSongs) {
			lv.Song = officialSongs[idx].Name
			lv.SongAuthor = officialSongs[idx].Artist
		} else {
			lv.Song = fmt.Sprintf("Official song %d", idx)
		}
	}
	return lv
}

func decodeB64(s string) string {
	s = strings.TrimSpace(s)
	for _, enc := range []*base64.Encoding{base64.URLEncoding, base64.RawURLEncoding, base64.StdEncoding, base64.RawStdEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// Client
// ---------------------------------------------------------------------------

type GDStatus struct {
	State     string    `json:"state"` // unknown | ok | error
	Error     string    `json:"error,omitempty"`
	LastOK    time.Time `json:"lastOk"`
	LastCheck time.Time `json:"lastCheck"`
}

type gdCacheEntry struct {
	levels []Level
	at     time.Time
}

type GDClient struct {
	bases    []string // tried in order; the one that last worked goes first
	baseMu   sync.Mutex
	hc       *http.Client
	rlMu     sync.Mutex
	nextAt   time.Time
	spacing  time.Duration
	cacheMu  sync.Mutex
	cache    map[string]gdCacheEntry
	statusMu sync.Mutex
	status   GDStatus
	onStatus func()
}

func NewGDClient() *GDClient {
	bases := []string{"https://www.boomlings.com/database", "http://www.boomlings.com/database"}
	if b := strings.TrimRight(os.Getenv("GDRB_GD_URL"), "/"); b != "" {
		bases = []string{b}
	}
	return &GDClient{
		bases:   bases,
		hc:      &http.Client{Timeout: 15 * time.Second},
		spacing: 700 * time.Millisecond, // RobTop allows roughly 2 requests/second for data endpoints
		cache:   map[string]gdCacheEntry{},
		status:  GDStatus{State: "unknown"},
	}
}

func (c *GDClient) Status() GDStatus {
	c.statusMu.Lock()
	defer c.statusMu.Unlock()
	return c.status
}

func (c *GDClient) setStatus(err error) {
	c.statusMu.Lock()
	prev := c.status.State
	c.status.LastCheck = time.Now()
	if err == nil {
		c.status.State = "ok"
		c.status.Error = ""
		c.status.LastOK = time.Now()
	} else {
		c.status.State = "error"
		c.status.Error = err.Error()
	}
	changed := prev != c.status.State
	cb := c.onStatus
	c.statusMu.Unlock()
	if changed && cb != nil {
		cb()
	}
}

func (c *GDClient) waitTurn(ctx context.Context) error {
	c.rlMu.Lock()
	now := time.Now()
	at := c.nextAt
	if at.Before(now) {
		at = now
	}
	c.nextAt = at.Add(c.spacing)
	c.rlMu.Unlock()
	if d := time.Until(at); d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
	return nil
}

func (c *GDClient) post(ctx context.Context, endpoint string, form url.Values) (string, error) {
	if err := c.waitTurn(ctx); err != nil {
		return "", err
	}
	c.baseMu.Lock()
	bases := append([]string(nil), c.bases...)
	c.baseMu.Unlock()
	var resp *http.Response
	var err error
	for i, base := range bases {
		var req *http.Request
		req, err = http.NewRequestWithContext(ctx, "POST", base+"/"+endpoint, strings.NewReader(form.Encode()))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "*/*")
		// The GD servers sit behind Cloudflare, which rejects requests that carry a
		// User-Agent (the game sends none). An empty value makes Go omit the header.
		req.Header.Set("User-Agent", "")
		resp, err = c.hc.Do(req)
		if err == nil {
			if i > 0 { // remember the address that works
				c.baseMu.Lock()
				c.bases = append([]string{base}, append(bases[:i:i], bases[i+1:]...)...)
				c.baseMu.Unlock()
			}
			break
		}
		if ctx.Err() != nil {
			break
		}
	}
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrGDUnavailable, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	text := string(body)
	switch {
	case resp.StatusCode == 403 || resp.StatusCode == 429 || strings.HasPrefix(strings.TrimSpace(text), "error code"):
		snippet := strings.TrimSpace(text)
		if len(snippet) > 40 || strings.Contains(snippet, "<") {
			snippet = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return "", fmt.Errorf("%w (%s)", ErrGDBlocked, snippet)
	case resp.StatusCode >= 500:
		return "", fmt.Errorf("%w (HTTP %d)", ErrGDUnavailable, resp.StatusCode)
	case resp.StatusCode != 200:
		return "", fmt.Errorf("unexpected HTTP %d from the GD servers", resp.StatusCode)
	}
	return text, nil
}

// search runs a type-0 search (level ID or name) and returns up to one page of results.
func (c *GDClient) search(ctx context.Context, str string) ([]Level, error) {
	key := "q:" + strings.ToLower(str)
	c.cacheMu.Lock()
	if e, ok := c.cache[key]; ok && time.Since(e.at) < 10*time.Minute {
		c.cacheMu.Unlock()
		return e.levels, nil
	}
	c.cacheMu.Unlock()

	form := url.Values{
		"secret":        {"Wmfd2893gb7"},
		"gameVersion":   {"22"},
		"binaryVersion": {"51"},
		"type":          {"0"},
		"str":           {str},
		"page":          {"0"},
		"total":         {"0"},
	}
	var text string
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		text, err = c.post(ctx, "getGJLevels21.php", form)
		if err == nil || errors.Is(err, ErrGDBlocked) || ctx.Err() != nil {
			break
		}
		time.Sleep(time.Second)
	}
	if err != nil {
		c.setStatus(err)
		return nil, err
	}
	levels, err := parseLevelsResponse(text)
	if err != nil {
		c.setStatus(err)
		return nil, err
	}
	c.setStatus(nil)
	c.cacheMu.Lock()
	if len(c.cache) > 2000 {
		c.cache = map[string]gdCacheEntry{}
	}
	c.cache[key] = gdCacheEntry{levels: levels, at: time.Now()}
	c.cacheMu.Unlock()
	return levels, nil
}

// LookupID fetches one level by its ID.
func (c *GDClient) LookupID(ctx context.Context, id int64) (*Level, error) {
	levels, err := c.search(ctx, strconv.FormatInt(id, 10))
	if err != nil {
		return nil, err
	}
	for i := range levels {
		if levels[i].ID == id {
			return &levels[i], nil
		}
	}
	return nil, ErrLevelNotFound
}

// LookupName searches by name and prefers an exact (case-insensitive) title match.
func (c *GDClient) LookupName(ctx context.Context, name string) (*Level, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, ErrLevelNotFound
	}
	levels, err := c.search(ctx, name)
	if err != nil {
		return nil, err
	}
	if len(levels) == 0 {
		return nil, ErrLevelNotFound
	}
	for i := range levels {
		if strings.EqualFold(strings.TrimSpace(levels[i].Name), name) {
			return &levels[i], nil
		}
	}
	return &levels[0], nil
}

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// ---------------------------------------------------------------------------
// Settings (data/settings.json)
// ---------------------------------------------------------------------------

type CommandConfig struct {
	Enabled bool     `json:"enabled"`
	Aliases []string `json:"aliases"`
}

type TwitchSettings struct {
	Enabled      bool   `json:"enabled"`
	Channel      string `json:"channel"`
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret,omitempty"`
}

type YouTubeSettings struct {
	Enabled      bool   `json:"enabled"`
	Channel      string `json:"channel"` // @handle, channel URL/ID, or a live video URL/ID
	Replies      bool   `json:"replies"` // send replies through the official API (needs Google sign-in)
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret,omitempty"`
}

type BlockedUser struct {
	Platform string `json:"platform"` // twitch | youtube
	ID       string `json:"id,omitempty"`
	Name     string `json:"name"`
}

type RequestSettings struct {
	MaxQueue        int           `json:"maxQueue"`      // 0 = unlimited
	MaxPerUser      int           `json:"maxPerUser"`    // 0 = unlimited
	CooldownSec     int           `json:"cooldownSec"`   // per user, after a successful request
	WhoCanRequest   string        `json:"whoCanRequest"` // everyone | subs | vips | mods
	RepeatHours     int           `json:"repeatHours"`   // block levels played in the last N hours (0 = allow repeats)
	OpenOnStart     bool          `json:"openOnStart"`   // open requests every time the bot starts
	AllowNotes      bool          `json:"allowNotes"`
	ModsBypass      bool          `json:"modsBypass"` // mods + broadcaster skip limits/filters/closed queue
	Rated           string        `json:"rated"`      // any | rated | unrated
	Difficulties    []string      `json:"difficulties"`
	Lengths         []string      `json:"lengths"`
	BlockedUsers    []BlockedUser `json:"blockedUsers"`
	BlockedLevels   []int64       `json:"blockedLevels"`
	BlockedCreators []string      `json:"blockedCreators"`
}

type HotkeySettings struct {
	Enabled         bool   `json:"enabled"`
	Next            string `json:"next"`
	TypeID          string `json:"typeId"`
	CopyID          string `json:"copyId"`
	ToggleOpen      string `json:"toggleOpen"`
	Complete        string `json:"complete"`
	CopyOnNext      bool   `json:"copyOnNext"`
	TypeOnNext      bool   `json:"typeOnNext"`
	ClearBeforeType bool   `json:"clearBeforeType"`
	EnterAfterType  bool   `json:"enterAfterType"`
}

type OverlaySettings struct {
	ShowNext      int     `json:"showNext"`
	ShowRequester bool    `json:"showRequester"`
	ShowToasts    bool    `json:"showToasts"`
	ShowHint      bool    `json:"showHint"`
	Theme         string  `json:"theme"`  // dark | light
	Accent        string  `json:"accent"` // #rrggbb
	Scale         float64 `json:"scale"`
	Style         string  `json:"style"`     // one of overlayStyles
	DiffNames     bool    `json:"diffNames"` // difficulty name under its icon
}

// UpdateSettings: how the bot keeps itself up to date (Settings > App).
type UpdateSettings struct {
	Check       bool `json:"check"`       // ask GitHub now and then whether a newer version exists
	AutoAtStart bool `json:"autoAtStart"` // install a newer version when the bot starts, before it reads chat
}

// overlayStyles are the looks every overlay can wear (Settings > Stream overlay).
// The first one is the default.
var overlayStyles = []string{"arcade", "glass", "neon", "blocks"}

type Settings struct {
	Port          int                       `json:"port"`
	AllowLAN      bool                      `json:"allowLan"`
	OpenBrowser   bool                      `json:"openBrowser"`
	AnnounceNext  bool                      `json:"announceNext"`
	Twitch        TwitchSettings            `json:"twitch"`
	YouTube       YouTubeSettings           `json:"youtube"`
	Prefix        string                    `json:"prefix"`
	AutoDetectIDs bool                      `json:"autoDetectIds"`
	Commands      map[string]*CommandConfig `json:"commands"`
	Requests      RequestSettings           `json:"requests"`
	Messages      map[string]string         `json:"messages"`
	Hotkeys       HotkeySettings            `json:"hotkeys"`
	Overlay       OverlaySettings           `json:"overlay"`
	Effects       EffectsSettings           `json:"effects"`
	Updates       UpdateSettings            `json:"updates"`
}

var allDifficultyKeys = []string{"na", "auto", "easy", "normal", "hard", "harder", "insane",
	"easy_demon", "medium_demon", "hard_demon", "insane_demon", "extreme_demon"}
var allLengthKeys = []string{"tiny", "short", "medium", "long", "xl", "platformer"}

func defaultSettings() Settings {
	s := Settings{
		Port:          7272,
		OpenBrowser:   true,
		AnnounceNext:  true,
		Twitch:        TwitchSettings{Enabled: true},
		YouTube:       YouTubeSettings{Enabled: true},
		Prefix:        "!",
		AutoDetectIDs: true,
		Commands:      map[string]*CommandConfig{},
		Requests: RequestSettings{
			MaxQueue:      0,
			MaxPerUser:    1,
			CooldownSec:   0,
			WhoCanRequest: "everyone",
			RepeatHours:   12,
			OpenOnStart:   true,
			AllowNotes:    true,
			ModsBypass:    true,
			Rated:         "any",
			Difficulties:  append([]string(nil), allDifficultyKeys...),
			Lengths:       append([]string(nil), allLengthKeys...),
		},
		Messages: map[string]string{},
		Hotkeys: HotkeySettings{
			Enabled:         true,
			Next:            "Ctrl+Alt+N",
			TypeID:          "Ctrl+Alt+T",
			Complete:        "Ctrl+Alt+C",
			CopyID:          "Ctrl+Alt+I",
			ToggleOpen:      "Ctrl+Alt+O",
			CopyOnNext:      true,
			ClearBeforeType: true,
		},
		Overlay: OverlaySettings{
			ShowNext:      3,
			ShowRequester: true,
			ShowToasts:    true,
			ShowHint:      true,
			Theme:         "dark",
			Accent:        "#6ee7ff",
			Scale:         1,
			Style:         overlayStyles[0],
			DiffNames:     true,
		},
		Effects: defaultEffects(),
		Updates: UpdateSettings{Check: true},
	}
	for _, c := range commandDefs {
		s.Commands[c.Name] = &CommandConfig{Enabled: true, Aliases: append([]string(nil), c.Aliases...)}
	}
	for k, v := range defaultMessages {
		s.Messages[k] = v
	}
	return s
}

var reHexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// normalize fixes up anything a hand-edited or older settings file could get wrong.
func (s *Settings) normalize() {
	d := defaultSettings()
	if s.Port < 1024 || s.Port > 65535 {
		s.Port = d.Port
	}
	s.Prefix = strings.TrimSpace(s.Prefix)
	if s.Prefix == "" || len(s.Prefix) > 3 {
		s.Prefix = "!"
	}
	s.Twitch.Channel = normalizeTwitchChannel(s.Twitch.Channel)
	s.Twitch.ClientID = strings.TrimSpace(s.Twitch.ClientID)
	s.Twitch.ClientSecret = strings.TrimSpace(s.Twitch.ClientSecret)
	s.YouTube.Channel = strings.TrimSpace(s.YouTube.Channel)
	s.YouTube.ClientID = strings.TrimSpace(s.YouTube.ClientID)
	s.YouTube.ClientSecret = strings.TrimSpace(s.YouTube.ClientSecret)

	if s.Commands == nil {
		s.Commands = map[string]*CommandConfig{}
	}
	for _, c := range commandDefs {
		cc, ok := s.Commands[c.Name]
		if !ok || cc == nil {
			s.Commands[c.Name] = &CommandConfig{Enabled: true, Aliases: append([]string(nil), c.Aliases...)}
			continue
		}
		var clean []string
		seen := map[string]bool{}
		for _, a := range cc.Aliases {
			a = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(a), s.Prefix)))
			if a == "" || strings.ContainsAny(a, " \t") || seen[a] || a == c.Name {
				continue
			}
			seen[a] = true
			clean = append(clean, a)
		}
		cc.Aliases = clean
	}
	for name := range s.Commands {
		if findCommandDef(name) == nil {
			delete(s.Commands, name)
		}
	}
	if s.Messages == nil {
		s.Messages = map[string]string{}
	}
	for k, v := range defaultMessages {
		if _, ok := s.Messages[k]; !ok {
			s.Messages[k] = v
		}
	}
	for k := range s.Messages {
		if _, ok := defaultMessages[k]; !ok {
			delete(s.Messages, k)
		}
	}
	for k, olds := range legacyMessages {
		for _, old := range olds {
			if s.Messages[k] == old {
				s.Messages[k] = defaultMessages[k]
			}
		}
	}

	r := &s.Requests
	if r.MaxQueue < 0 {
		r.MaxQueue = 0
	}
	if r.MaxPerUser < 0 {
		r.MaxPerUser = 0
	}
	if r.CooldownSec < 0 {
		r.CooldownSec = 0
	}
	if r.RepeatHours < 0 {
		r.RepeatHours = 0
	}
	switch r.WhoCanRequest {
	case "everyone", "subs", "vips", "mods":
	default:
		r.WhoCanRequest = "everyone"
	}
	switch r.Rated {
	case "any", "rated", "unrated":
	default:
		r.Rated = "any"
	}
	r.Difficulties = filterKnown(r.Difficulties, allDifficultyKeys)
	r.Lengths = filterKnown(r.Lengths, allLengthKeys)
	if len(r.Difficulties) == 0 { // never lock everything out by accident
		r.Difficulties = append([]string(nil), allDifficultyKeys...)
	}
	if len(r.Lengths) == 0 {
		r.Lengths = append([]string(nil), allLengthKeys...)
	}
	var bu []BlockedUser
	for _, u := range r.BlockedUsers {
		u.Platform = strings.ToLower(strings.TrimSpace(u.Platform))
		u.Name = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(u.Name), "@"))
		if u.Platform != "twitch" && u.Platform != "youtube" {
			u.Platform = "twitch"
		}
		if u.Name == "" && u.ID == "" {
			continue
		}
		bu = append(bu, u)
	}
	r.BlockedUsers = bu
	var bc []string
	for _, c := range r.BlockedCreators {
		c = strings.TrimSpace(c)
		if c != "" {
			bc = append(bc, c)
		}
	}
	r.BlockedCreators = bc
	var bl []int64
	seenL := map[int64]bool{}
	for _, id := range r.BlockedLevels {
		if id > 0 && !seenL[id] {
			seenL[id] = true
			bl = append(bl, id)
		}
	}
	r.BlockedLevels = bl

	o := &s.Overlay
	if o.ShowNext < 0 {
		o.ShowNext = 0
	}
	if o.ShowNext > 10 {
		o.ShowNext = 10
	}
	if o.Theme != "light" {
		o.Theme = "dark"
	}
	if !reHexColor.MatchString(o.Accent) {
		o.Accent = d.Overlay.Accent
	}
	if o.Scale < 0.5 || o.Scale > 3 {
		o.Scale = 1
	}
	if !containsStr(overlayStyles, o.Style) {
		o.Style = overlayStyles[0]
	}
	s.Effects.normalize()

	// Hotkeys: tidy the spelling, then make sure no two actions share a shortcut.
	// (1.2-1.4 shipped "mark completed" and "copy ID" both on Ctrl+Alt+C, which
	// silently killed copy ID.) Earlier entries in this list keep a shared shortcut;
	// a later one moves to its own default if that is free, otherwise it is cleared.
	h := &s.Hotkeys
	keys := []struct{ p, def *string }{
		{&h.Next, &d.Hotkeys.Next}, {&h.TypeID, &d.Hotkeys.TypeID}, {&h.Complete, &d.Hotkeys.Complete},
		{&h.ToggleOpen, &d.Hotkeys.ToggleOpen}, {&h.CopyID, &d.Hotkeys.CopyID},
	}
	used := map[string]bool{}
	for _, k := range keys {
		*k.p = strings.TrimSpace(*k.p)
		if hk, err := ParseHotkey(*k.p); err == nil {
			*k.p = hk.String()
		}
	}
	for _, k := range keys {
		if *k.p == "" {
			continue
		}
		if used[strings.ToLower(*k.p)] {
			*k.p = ""
			if !used[strings.ToLower(*k.def)] && !hotkeyTaken(keys, *k.def) {
				*k.p = *k.def
			}
		}
		if *k.p != "" {
			used[strings.ToLower(*k.p)] = true
		}
	}
}

func hotkeyTaken(keys []struct{ p, def *string }, combo string) bool {
	for _, k := range keys {
		if strings.EqualFold(*k.p, combo) {
			return true
		}
	}
	return false
}

func filterKnown(list, known []string) []string {
	ok := map[string]bool{}
	for _, k := range known {
		ok[k] = true
	}
	var out []string
	seen := map[string]bool{}
	for _, v := range list {
		v = strings.ToLower(strings.TrimSpace(v))
		if ok[v] && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

var reTwitchLogin = regexp.MustCompile(`^[a-z0-9_]{1,25}$`)

func normalizeTwitchChannel(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	if i := strings.Index(s, "twitch.tv/"); i >= 0 {
		s = s[i+len("twitch.tv/"):]
	}
	s = strings.TrimLeft(s, "#@ ")
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if !reTwitchLogin.MatchString(s) {
		return ""
	}
	return s
}

func loadSettings(path string) (Settings, error) {
	s := defaultSettings()
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.normalize()
			return s, nil
		}
		return s, err
	}
	// Decode on top of defaults so new fields keep their defaults. Maps/slices from
	// the file replace the defaults entirely, normalize() fills gaps back in.
	s.Commands = nil
	s.Messages = nil
	if err := json.Unmarshal(b, &s); err != nil {
		d := defaultSettings()
		d.normalize()
		return d, err
	}
	s.normalize()
	return s, nil
}

func saveJSONAtomic(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	var lastErr error
	for i := 0; i < 5; i++ { // Windows can briefly lock files (antivirus, indexer)
		if lastErr = os.Rename(tmp, path); lastErr == nil {
			return nil
		}
		time.Sleep(time.Duration(50*(i+1)) * time.Millisecond)
	}
	return lastErr
}

// ---------------------------------------------------------------------------
// Auth tokens (data/auth.json) – kept apart from settings so settings can be shared.
// ---------------------------------------------------------------------------

type TwitchAuth struct {
	AccessToken  string    `json:"accessToken,omitempty"`
	RefreshToken string    `json:"refreshToken,omitempty"`
	ExpiresAt    time.Time `json:"expiresAt"`
	Login        string    `json:"login,omitempty"`
	UserID       string    `json:"userId,omitempty"`
	ValidatedAt  time.Time `json:"validatedAt"`
	ClientID     string    `json:"clientId,omitempty"` // which app the token belongs to
}

type YouTubeAuth struct {
	AccessToken  string    `json:"accessToken,omitempty"`
	RefreshToken string    `json:"refreshToken,omitempty"`
	ExpiresAt    time.Time `json:"expiresAt"`
	ChannelID    string    `json:"channelId,omitempty"`
	ChannelTitle string    `json:"channelTitle,omitempty"`
	ClientID     string    `json:"clientId,omitempty"`
}

type AuthData struct {
	Twitch  TwitchAuth  `json:"twitch"`
	YouTube YouTubeAuth `json:"youtube"`
}

func loadAuth(path string) AuthData {
	var a AuthData
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &a)
	}
	return a
}

// ---------------------------------------------------------------------------
// Public (dashboard) view of settings: secrets are never sent to the browser.
// ---------------------------------------------------------------------------

type PublicSettings struct {
	Settings
	TwitchHasSecret  bool `json:"twitchHasSecret"`
	YouTubeHasSecret bool `json:"youtubeHasSecret"`
}

func (s Settings) public() PublicSettings {
	p := PublicSettings{Settings: s.clone()}
	p.TwitchHasSecret = s.Twitch.ClientSecret != ""
	p.YouTubeHasSecret = s.YouTube.ClientSecret != ""
	p.Settings.Twitch.ClientSecret = ""
	p.Settings.YouTube.ClientSecret = ""
	return p
}

// clone deep-copies maps and slices so callers can't mutate shared state.
func (s Settings) clone() Settings {
	b, _ := json.Marshal(s)
	var c Settings
	_ = json.Unmarshal(b, &c)
	return c
}

func sortedKeys[M ~map[string]V, V any](m M) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

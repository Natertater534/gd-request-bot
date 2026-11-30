package main

import (
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------
// Effects: a "pop" (the frame scales up for a moment) and a sound, per moment.
// The dashboard's Effects page edits these; overlays play them when the bot
// broadcasts an "fx" event.
// ---------------------------------------------------------------------------

// FXMoment is how one moment looks and sounds.
type FXMoment struct {
	Pop     bool    `json:"pop"`
	Scale   float64 `json:"scale"`   // how big it gets (1 = no change)
	In      float64 `json:"in"`      // seconds to grow
	Hold    float64 `json:"hold"`    // seconds it stays big
	Out     float64 `json:"out"`     // seconds to settle back
	Ease    string  `json:"ease"`    // one of fxEases
	OriginX float64 `json:"originX"` // where it grows from: 0 = left edge, 100 = right edge
	OriginY float64 `json:"originY"` // 0 = top edge, 100 = bottom edge
	Glow    bool    `json:"glow"`
	Sound   string  `json:"sound"`  // "" = none, "b:pop" = built in, "c:file.mp3" = from data/sounds
	Volume  int     `json:"volume"` // 0-100, on top of the master volume
}

type EffectsSettings struct {
	Sounds  bool                 `json:"sounds"` // master switch for every sound
	Volume  int                  `json:"volume"` // master volume 0-100
	Moments map[string]*FXMoment `json:"moments"`
}

// FXMomentInfo describes a moment for the Effects page.
type FXMomentInfo struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Help  string `json:"help"`
	El    string `json:"el"` // the overlay element that pops: queue | timer | completed | lives | t (a custom timer) | any
}

var fxMoments = []FXMomentInfo{
	{"next", "Next level", "When you move to the next level (button, hotkey or !next).", "queue"},
	{"request", "New request", "When a level is added to the queue.", "queue"},
	{"complete", "Level completed", "When Levels completed goes up. Confetti plays as well.", "completed"},
	{"lifeLost", "Life lost", "When you lose a life.", "lives"},
	{"lifeGained", "Life gained", "When you gain a life.", "lives"},
	{"timerStart", "Timer started", "When the session timer or one of your timers starts or resumes.", "t"},
	{"timerDone", "Timer finished", "When a countdown reaches zero.", "t"},
	{"spotlight", "Spotlight", "Pop any frame whenever you want, with the Spotlight buttons at the top of this page.", "any"},
}

// Easing styles, named like Roblox's Enum.EasingStyle. Grow and settle both ease out.
var fxEases = []string{"back", "elastic", "bounce", "quad", "cubic", "quart", "quint", "sine", "expo", "circ", "linear"}

func defaultEffects() EffectsSettings {
	pop := func(scale, in, hold, out float64, ease, sound string, on bool) *FXMoment {
		return &FXMoment{Pop: on, Scale: scale, In: in, Hold: hold, Out: out, Ease: ease, OriginX: 50, OriginY: 50, Glow: on, Sound: sound, Volume: 100}
	}
	return EffectsSettings{
		Sounds: true,
		Volume: 70,
		Moments: map[string]*FXMoment{
			"next":       pop(1.18, 0.16, 0.35, 0.5, "back", "b:pop", true),
			"request":    pop(1.06, 0.12, 0.1, 0.3, "quad", "", false),
			"complete":   pop(1.15, 0.15, 0.3, 0.45, "back", "b:win", false),
			"lifeLost":   pop(1.12, 0.1, 0.15, 0.4, "elastic", "b:hit", false),
			"lifeGained": pop(1.12, 0.12, 0.2, 0.4, "back", "b:powerup", false),
			"timerStart": pop(1.12, 0.12, 0.1, 0.35, "back", "", true),
			"timerDone":  pop(1.3, 0.2, 1.2, 0.6, "elastic", "b:alarm", true),
			"spotlight":  pop(1.35, 0.25, 1.5, 0.5, "back", "b:whoosh", true),
		},
	}
}

var reSoundID = regexp.MustCompile(`^(b:[a-z0-9-]{1,40}|c:[A-Za-z0-9 ._()-]{1,80})$`)

func clampF(v, lo, hi, def float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return def
	}
	return math.Max(lo, math.Min(hi, v))
}

func (m *FXMoment) normalize(def *FXMoment) {
	if m.Scale == 0 { // a moment saved before a field existed: take the default
		m.Scale = def.Scale
	}
	m.Scale = math.Round(clampF(m.Scale, 0.5, 3, def.Scale)*100) / 100
	m.In = clampF(m.In, 0, 10, def.In)
	m.Hold = clampF(m.Hold, 0, 30, def.Hold)
	m.Out = clampF(m.Out, 0, 10, def.Out)
	m.OriginX = clampF(m.OriginX, 0, 100, 50)
	m.OriginY = clampF(m.OriginY, 0, 100, 50)
	if !containsStr(fxEases, m.Ease) {
		m.Ease = def.Ease
	}
	if m.Sound != "" && !reSoundID.MatchString(m.Sound) {
		m.Sound = ""
	}
	m.Volume = max(0, min(100, m.Volume))
}

func (e *EffectsSettings) normalize() {
	d := defaultEffects()
	e.Volume = max(0, min(100, e.Volume))
	if e.Moments == nil {
		e.Moments = map[string]*FXMoment{}
	}
	for _, info := range fxMoments {
		m := e.Moments[info.Key]
		if m == nil {
			e.Moments[info.Key] = d.Moments[info.Key]
			continue
		}
		m.normalize(d.Moments[info.Key])
	}
	for k := range e.Moments {
		if _, ok := d.Moments[k]; !ok {
			delete(e.Moments, k)
		}
	}
}

// ---------------------------------------------------------------------------
// Firing
// ---------------------------------------------------------------------------

type FXPop struct {
	Scale   float64 `json:"scale"`
	In      float64 `json:"in"`
	Hold    float64 `json:"hold"`
	Out     float64 `json:"out"`
	Ease    string  `json:"ease"`
	OriginX float64 `json:"originX"`
	OriginY float64 `json:"originY"`
	Glow    bool    `json:"glow"`
}

type FXSound struct {
	URL    string  `json:"url"`
	Volume float64 `json:"volume"` // 0-1, master already applied
}

// FXEvent is what overlays receive. El says which element pops; any overlay that
// is on screen may play the sound (they agree among themselves on who does).
type FXEvent struct {
	ID     string   `json:"id"`
	Moment string   `json:"moment"`
	El     string   `json:"el"`
	Pop    *FXPop   `json:"pop,omitempty"`
	Sound  *FXSound `json:"sound,omitempty"`
}

// fxEvent builds the event for a moment from its settings (nil when it does nothing).
func (b *Bot) fxEvent(moment, el string, m *FXMoment, e *EffectsSettings) *FXEvent {
	if m == nil {
		return nil
	}
	ev := &FXEvent{ID: newID(), Moment: moment, El: el}
	if m.Pop && m.Scale != 1 {
		ev.Pop = &FXPop{Scale: m.Scale, In: m.In, Hold: m.Hold, Out: m.Out, Ease: m.Ease, OriginX: m.OriginX, OriginY: m.OriginY, Glow: m.Glow}
	}
	if e.Sounds && m.Sound != "" && m.Volume > 0 && e.Volume > 0 {
		if u := b.soundURL(m.Sound); u != "" {
			ev.Sound = &FXSound{URL: u, Volume: float64(e.Volume) * float64(m.Volume) / 10000}
		}
	}
	if ev.Pop == nil && ev.Sound == nil {
		return nil
	}
	return ev
}

// fireFX plays a moment on the overlays, with the saved settings. The new state
// follows straight behind it (not after the usual short wait), so the pop and
// its sound land together with the change they belong to.
func (b *Bot) fireFX(moment, el string) {
	set := b.Settings()
	if ev := b.fxEvent(moment, el, set.Effects.Moments[moment], &set.Effects); ev != nil {
		b.hub.Broadcast("fx", ev)
		b.flushState()
	}
}

// ---------------------------------------------------------------------------
// Sounds: an original built-in set (web/assets/sfx, made by tools/sfx) plus any
// files the streamer adds, kept in data/sounds.
// ---------------------------------------------------------------------------

type SoundInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

var soundExts = map[string]string{".mp3": "audio/mpeg", ".wav": "audio/wav", ".ogg": "audio/ogg"}

func soundLabel(file string) string {
	n := strings.TrimSuffix(file, filepath.Ext(file))
	n = strings.NewReplacer("-", " ", "_", " ").Replace(n)
	if n == "" {
		return file
	}
	return strings.ToUpper(n[:1]) + n[1:]
}

var builtinSounds = sync.OnceValue(func() []SoundInfo {
	var out []SoundInfo
	entries, _ := fs.ReadDir(webFS, "web/assets/sfx")
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".wav" {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".wav")
		out = append(out, SoundInfo{ID: "b:" + id, Name: soundLabel(e.Name()), URL: "/assets/sfx/" + e.Name()})
	}
	return out
})

func (b *Bot) soundsDir() string { return filepath.Join(b.dataDir, "sounds") }

func (b *Bot) customSounds() []SoundInfo {
	out := []SoundInfo{}
	entries, _ := os.ReadDir(b.soundsDir())
	for _, e := range entries {
		if e.IsDir() || soundExts[strings.ToLower(filepath.Ext(e.Name()))] == "" || !reSoundID.MatchString("c:"+e.Name()) {
			continue
		}
		out = append(out, SoundInfo{ID: "c:" + e.Name(), Name: soundLabel(e.Name()), URL: "/sounds/" + urlPathEscape(e.Name())})
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

func urlPathEscape(s string) string {
	return strings.NewReplacer("%", "%25", " ", "%20", "(", "%28", ")", "%29", "#", "%23", "?", "%3F").Replace(s)
}

// soundURL turns a sound id into the URL overlays load ("" when it no longer exists).
func (b *Bot) soundURL(id string) string {
	if !reSoundID.MatchString(id) {
		return ""
	}
	if name, ok := strings.CutPrefix(id, "b:"); ok {
		for _, s := range builtinSounds() {
			if s.ID == "b:"+name {
				return s.URL
			}
		}
		return ""
	}
	name := strings.TrimPrefix(id, "c:")
	if _, err := os.Stat(filepath.Join(b.soundsDir(), name)); err != nil {
		return ""
	}
	return "/sounds/" + urlPathEscape(name)
}

// cleanSoundName makes an uploaded file name safe to keep in data/sounds.
func cleanSoundName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	ext := strings.ToLower(filepath.Ext(name))
	if soundExts[ext] == "" {
		return ""
	}
	base := strings.TrimSuffix(name, filepath.Ext(name))
	var sb strings.Builder
	for _, r := range base {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == ' ', r == '-', r == '_', r == '(', r == ')':
			sb.WriteRune(r)
		case r == '.':
			sb.WriteRune('-')
		}
	}
	base = strings.TrimSpace(sb.String())
	if len(base) > 60 {
		base = strings.TrimSpace(base[:60])
	}
	if base == "" {
		return ""
	}
	return base + ext
}

// ---------------------------------------------------------------------------
// Which overlays are open, and how big. Each overlay page reports its Browser
// Source size and where its frame sits, so the Effects page can say whether a
// pop fits or gets cut off at the edges.
// ---------------------------------------------------------------------------

type OverlayInfo struct {
	El     string  `json:"el"`
	VW     float64 `json:"vw"` // Browser Source width and height
	VH     float64 `json:"vh"`
	X      float64 `json:"x"` // the frame inside it
	Y      float64 `json:"y"`
	W      float64 `json:"w"`
	H      float64 `json:"h"`
	Hidden bool    `json:"hidden"`
	SeenAt int64   `json:"seenAt"`
}

type overlayRegistry struct {
	mu   sync.Mutex
	seen map[string]OverlayInfo // by page instance id
}

func (o *overlayRegistry) report(page string, in OverlayInfo) (changed bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.seen == nil {
		o.seen = map[string]OverlayInfo{}
	}
	old, had := o.seen[page]
	in.SeenAt = time.Now().UnixMilli()
	o.seen[page] = in
	for k, v := range o.seen { // pages that stopped reporting are gone
		if in.SeenAt-v.SeenAt > 100_000 {
			delete(o.seen, k)
			changed = true
		}
	}
	old.SeenAt, in.SeenAt = 0, 0
	return changed || !had || old != in
}

// forget drops a page that said it is closing. True when it was known.
func (o *overlayRegistry) forget(page string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	_, had := o.seen[page]
	delete(o.seen, page)
	return had
}

// list returns one entry per element, preferring a visible page over a hidden one.
func (o *overlayRegistry) list() map[string]OverlayInfo {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := map[string]OverlayInfo{}
	now := time.Now().UnixMilli()
	for _, v := range o.seen {
		if now-v.SeenAt > 100_000 {
			continue
		}
		if cur, ok := out[v.El]; !ok || (cur.Hidden && !v.Hidden) || (cur.Hidden == v.Hidden && v.SeenAt > cur.SeenAt) {
			out[v.El] = v
		}
	}
	return out
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Timer is one custom timer frame: its own OBS Browser Source at /overlay/t/<id>,
// styled like the session timer, with a label, an icon and a color the streamer
// picks. It either counts up (a stopwatch) or down from DurationMs (a timer).
type Timer struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Icon       string `json:"icon"`  // a name from web/assets/icons
	Color      string `json:"color"` // #rrggbb for the label and the clock
	Mode       string `json:"mode"`  // stopwatch | timer
	DurationMs int64  `json:"durationMs"`
	Running    bool   `json:"running"`
	StartedAt  int64  `json:"startedAt"` // unix ms when the running stretch began
	BankedMs   int64  `json:"bankedMs"`  // time from earlier stretches (before a pause)
	Done       bool   `json:"done"`      // a countdown that reached zero
}

// Timers is what the dashboard and overlays receive.
type Timers struct {
	List []Timer `json:"list"`
	Now  int64   `json:"now"` // bot clock when this was sent
}

const (
	maxTimers        = 8
	maxTimerDuration = 100 * 3600 * 1000 // 100 hours
	defaultTimerMs   = 5 * 60 * 1000
)

// timerColors is the palette the dashboard offers; any #rrggbb is accepted.
var timerColors = []string{"#ffffff", "#ffd84a", "#ff9d3c", "#ff5d6c", "#ff7ad1", "#b98cff", "#6a8dff", "#5fd6ff", "#5ee27a", "#c8d2e8"}

// timerIcons are the icons a timer can wear: every icon in web/assets/icons
// (a larger "-256" version is used on the overlay when there is one).
var timerIcons = sync.OnceValue(func() []string {
	preferred := []string{"hourglass", "clock", "star", "trophy", "heart", "rocket", "medal", "coin", "bell", "dice", "music", "like",
		"checkmark", "warning", "lock", "search", "skip", "rebirth", "pencil", "settings", "chat", "save", "info", "help"}
	have := map[string]bool{}
	entries, _ := fs.ReadDir(webFS, "web/assets/icons")
	for _, e := range entries {
		if n, ok := strings.CutSuffix(e.Name(), ".png"); ok && !strings.HasSuffix(n, "-256") {
			have[n] = true
		}
	}
	var out []string
	for _, n := range preferred {
		if have[n] {
			out = append(out, n)
		}
	}
	return out
})

// bigIcons are the icons that also come in a sharper "-256" size; overlays use
// that one, because a frame is often shown larger than the dashboard's icons.
var bigIcons = sync.OnceValue(func() []string {
	out := []string{}
	entries, _ := fs.ReadDir(webFS, "web/assets/icons")
	for _, e := range entries {
		if n, ok := strings.CutSuffix(e.Name(), "-256.png"); ok {
			out = append(out, n)
		}
	}
	return out
})

func (t *Timer) elapsed(now int64) int64 {
	ms := t.BankedMs
	if t.Running {
		ms += max(0, now-t.StartedAt)
	}
	return ms
}

func (t *Timer) clean() {
	t.Label = strings.TrimSpace(t.Label)
	if utf8.RuneCountInString(t.Label) > 24 {
		t.Label = string([]rune(t.Label)[:24])
	}
	if !slices.Contains(timerIcons(), t.Icon) {
		t.Icon = "hourglass"
	}
	if !reHexColor.MatchString(t.Color) {
		t.Color = timerColors[0]
	}
	t.Color = strings.ToLower(t.Color)
	if t.Mode != "timer" {
		t.Mode = "stopwatch"
	}
	if t.DurationMs <= 0 {
		t.DurationMs = defaultTimerMs
	}
	t.DurationMs = min(t.DurationMs, maxTimerDuration)
	t.BankedMs = max(0, t.BankedMs)
	if t.Mode != "timer" {
		t.Done = false
	}
}

type TimerStore struct {
	mu   sync.Mutex
	path string
	list []Timer
}

// NewTimerStore loads data/timers.json. The very first run gets one example
// timer so the card isn't empty; after that the list is whatever was saved.
func NewTimerStore(path string) *TimerStore {
	st := &TimerStore{path: path}
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			st.list = []Timer{{ID: "1", Label: "Timer", Icon: "hourglass", Color: timerColors[0], Mode: "stopwatch", DurationMs: defaultTimerMs}}
		}
		return st
	}
	var f struct {
		List []Timer `json:"list"`
	}
	if json.Unmarshal(b, &f) == nil {
		seen := map[string]bool{}
		for _, t := range f.List {
			if _, err := strconv.Atoi(t.ID); err != nil || seen[t.ID] || len(st.list) >= maxTimers {
				continue
			}
			seen[t.ID] = true
			t.clean()
			st.list = append(st.list, t)
		}
	}
	return st
}

func (st *TimerStore) Get() Timers {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := Timers{List: slices.Clone(st.list), Now: time.Now().UnixMilli()}
	if out.List == nil {
		out.List = []Timer{}
	}
	return out
}

func (st *TimerStore) saveLocked() error {
	return saveJSONAtomic(st.path, map[string]any{"list": st.list})
}

// timerPatch is the body of timerSet: only the fields that are present change.
type timerPatch struct {
	Label      *string `json:"label"`
	Icon       *string `json:"icon"`
	Color      *string `json:"color"`
	Mode       *string `json:"mode"`
	DurationMs *int64  `json:"durationMs"`
}

// timerAction applies one action from the dashboard. It returns a toast message,
// and an error text when the action could not be done.
func (b *Bot) timerAction(a actionReq) (msg string, fail string) {
	now := time.Now().UnixMilli()
	st := b.timers
	var fx []string // moments to play on this timer's frame, once the lock is released
	st.mu.Lock()
	i := slices.IndexFunc(st.list, func(t Timer) bool { return t.ID == a.ID })
	if a.Action != "timerAdd" && i < 0 {
		st.mu.Unlock()
		return "", "That timer doesn't exist anymore"
	}
	switch a.Action {
	case "timerAdd":
		if len(st.list) >= maxTimers {
			st.mu.Unlock()
			return "", fmt.Sprintf("You can have up to %d timers", maxTimers)
		}
		next := 1
		for _, t := range st.list {
			if n, _ := strconv.Atoi(t.ID); n >= next {
				next = n + 1
			}
		}
		t := Timer{ID: strconv.Itoa(next), Label: "Timer " + strconv.Itoa(next), Icon: "hourglass", Color: timerColors[0], Mode: "stopwatch", DurationMs: defaultTimerMs}
		if a.Text == "timer" {
			t.Mode = "timer"
		}
		t.clean()
		st.list = append(st.list, t)
		a.ID = t.ID
	case "timerDelete":
		st.list = slices.Delete(st.list, i, i+1)
	case "timerStart":
		t := &st.list[i]
		if t.Mode == "timer" && (t.Done || t.elapsed(now) >= t.DurationMs) { // a finished countdown starts over
			t.BankedMs, t.Done = 0, false
		}
		if !t.Running {
			t.Running, t.StartedAt = true, now
			fx = append(fx, "timerStart")
		}
	case "timerPause":
		t := &st.list[i]
		if t.Running {
			t.BankedMs = t.elapsed(now)
			t.Running = false
		}
	case "timerReset":
		t := &st.list[i]
		t.Running, t.StartedAt, t.BankedMs, t.Done = false, 0, 0, false
	case "timerAddTime": // To = seconds to add to (or take from) a countdown
		t := &st.list[i]
		if t.Mode == "timer" {
			t.DurationMs = max(1000, min(maxTimerDuration, t.DurationMs+int64(a.To)*1000))
			if t.Done && t.DurationMs > t.BankedMs {
				t.Done = false
			}
		}
	case "timerSet":
		var p timerPatch
		if err := json.Unmarshal([]byte(a.Text), &p); err != nil {
			st.mu.Unlock()
			return "", "Couldn't read that change"
		}
		t := &st.list[i]
		oldMode := t.Mode
		if p.Label != nil {
			t.Label = *p.Label
		}
		if p.Icon != nil {
			t.Icon = *p.Icon
		}
		if p.Color != nil {
			t.Color = *p.Color
		}
		if p.Mode != nil {
			t.Mode = *p.Mode
		}
		if p.DurationMs != nil {
			t.DurationMs = *p.DurationMs
		}
		t.clean()
		if t.Mode != oldMode { // a different kind of clock starts from zero
			t.Running, t.StartedAt, t.BankedMs, t.Done = false, 0, 0, false
		} else if t.Mode == "timer" && !t.Running && t.BankedMs < t.DurationMs {
			t.Done = false
		}
	default:
		st.mu.Unlock()
		return "", "Unknown timer action"
	}
	err := st.saveLocked()
	st.mu.Unlock()
	if err != nil {
		b.logActivity("error", "", "Couldn't save timers.json: "+err.Error())
	}
	b.stateChanged()
	for _, m := range fx {
		b.fireFX(m, "t:"+a.ID)
	}
	return msg, ""
}

// runTimers finishes countdowns when they reach zero: the frame shows 0:00 and
// the "Timer finished" effect plays once.
func (b *Bot) runTimers(ctx context.Context) {
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		now := time.Now().UnixMilli()
		var done []Timer
		st := b.timers
		st.mu.Lock()
		for i := range st.list {
			t := &st.list[i]
			if t.Mode == "timer" && t.Running && t.elapsed(now) >= t.DurationMs {
				t.Running, t.BankedMs, t.Done = false, t.DurationMs, true
				done = append(done, *t)
			}
		}
		if len(done) > 0 {
			_ = st.saveLocked()
		}
		st.mu.Unlock()
		for _, t := range done {
			b.logActivity("action", "local", fmt.Sprintf("Timer \"%s\" finished", t.Label))
			b.stateChanged()
			b.fireFX("timerDone", "t:"+t.ID)
		}
	}
}

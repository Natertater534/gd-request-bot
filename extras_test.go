package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// Tests for what 1.5 added: timers, effects, sounds, difficulty icons, overlay
// styles, the hotkey clash fix and the "why wasn't it added" activity lines.

// fxEvents collects the "fx" events the bot broadcasts to overlays.
func fxEvents(t *testing.T, b *Bot) func() []FXEvent {
	t.Helper()
	c := b.hub.add(true)
	t.Cleanup(func() { b.hub.remove(c) })
	return func() []FXEvent {
		var out []FXEvent
		for {
			select {
			case msg := <-c.ch:
				if msg.event != "fx" {
					continue
				}
				var ev FXEvent
				if err := json.Unmarshal(msg.data, &ev); err != nil {
					t.Fatalf("bad fx event %q: %v", msg.data, err)
				}
				out = append(out, ev)
			default:
				return out
			}
		}
	}
}

func activityKinds(b *Bot, kind string) []string {
	acts, _ := b.recentFeeds()
	var out []string
	for _, a := range acts {
		if a.Kind == kind {
			out = append(out, a.Text)
		}
	}
	return out
}

func TestEffectsDefaultsAndNormalize(t *testing.T) {
	d := defaultEffects()
	for _, info := range fxMoments {
		m := d.Moments[info.Key]
		if m == nil {
			t.Fatalf("no default for moment %q", info.Key)
		}
		if !containsStr(fxEases, m.Ease) {
			t.Errorf("%s: default ease %q isn't an ease", info.Key, m.Ease)
		}
		if m.Sound != "" && soundURLBuiltin(m.Sound) == "" {
			t.Errorf("%s: default sound %q isn't one of the built-in sounds", info.Key, m.Sound)
		}
	}
	if !d.Moments["next"].Pop || d.Moments["next"].Sound != "b:pop" {
		t.Errorf("next level should pop with a sound out of the box: %+v", d.Moments["next"])
	}

	// a file from an older version, a hand-edited one, junk
	e := EffectsSettings{Sounds: true, Volume: 250, Moments: map[string]*FXMoment{
		"next":    {Pop: true, Scale: 9, In: -1, Hold: 99, Out: 0.3, Ease: "wobble", OriginX: 140, OriginY: -5, Sound: "../../evil.mp3", Volume: 400},
		"madeUp":  {Pop: true, Scale: 2},
		"request": {Pop: true}, // no size saved: takes the default
	}}
	e.normalize()
	n := e.Moments["next"]
	if n.Scale != 3 || n.In != 0 || n.Hold != 30 || n.Ease != "back" || n.OriginX != 100 || n.OriginY != 0 || n.Sound != "" || n.Volume != 100 {
		t.Errorf("next not cleaned up: %+v", n)
	}
	if e.Volume != 100 {
		t.Errorf("master volume = %d, want 100", e.Volume)
	}
	if _, ok := e.Moments["madeUp"]; ok {
		t.Error("an unknown moment should be dropped")
	}
	if e.Moments["request"].Scale != d.Moments["request"].Scale {
		t.Errorf("request scale = %v, want the default %v", e.Moments["request"].Scale, d.Moments["request"].Scale)
	}
	if len(e.Moments) != len(fxMoments) {
		t.Errorf("%d moments after normalize, want %d (missing ones filled in)", len(e.Moments), len(fxMoments))
	}
}

func soundURLBuiltin(id string) string {
	for _, s := range builtinSounds() {
		if s.ID == id {
			return s.URL
		}
	}
	return ""
}

func TestBuiltinSoundsAndIcons(t *testing.T) {
	if n := len(builtinSounds()); n < 12 {
		t.Fatalf("only %d built-in sounds are embedded", n)
	}
	for _, s := range builtinSounds() {
		data, err := webFS.ReadFile("web" + s.URL)
		if err != nil {
			t.Errorf("%s: %v", s.ID, err)
			continue
		}
		if !looksLikeAudio(data, ".wav") {
			t.Errorf("%s isn't a WAV file", s.ID)
		}
		if len(data) > 400_000 {
			t.Errorf("%s is %d bytes; effects should stay small", s.ID, len(data))
		}
	}
	for _, k := range allDifficultyKeys {
		data, err := webFS.ReadFile("web/assets/difficulty/" + k + ".svg")
		if err != nil || !bytes.Contains(data, []byte("<svg")) {
			t.Errorf("no built-in difficulty icon for %q (%v)", k, err)
		}
	}
	for _, n := range timerIcons() {
		if _, err := webFS.ReadFile("web/assets/icons/" + n + ".png"); err != nil {
			t.Errorf("timer icon %q is missing", n)
		}
	}
	if len(timerIcons()) < 12 {
		t.Errorf("only %d timer icons", len(timerIcons()))
	}
	for _, n := range bigIcons() {
		if _, err := webFS.ReadFile("web/assets/icons/" + n + "-256.png"); err != nil {
			t.Errorf("big icon %q is missing", n)
		}
	}
}

func TestEffectsFire(t *testing.T) {
	b, _, _ := newTestBot(t)
	events := fxEvents(t, b)

	// next level pops and plays "pop" at the master volume
	chat(b, "alice", "10565740", PermEveryone)
	chat(b, "bobby", "!req 128", PermEveryone)
	events()
	b.actNext("local", "You")
	evs := events()
	var next *FXEvent
	for i := range evs {
		if evs[i].Moment == "next" {
			next = &evs[i]
		}
	}
	if next == nil || next.El != "queue" || next.Pop == nil || next.Pop.Scale != 1.18 || next.Sound == nil || next.Sound.URL != "/assets/sfx/pop.wav" {
		t.Fatalf("next level fx = %+v (all: %+v)", next, evs)
	}
	if v := next.Sound.Volume; v < 0.699 || v > 0.701 {
		t.Errorf("sound volume = %v, want 0.7 (master 70%% x 100%%)", v)
	}
	if next.ID == "" {
		t.Error("fx events need an id so overlays can agree on who plays the sound")
	}

	// a new request does nothing by default (pop off, no sound)
	chat(b, "carl", "!req 333", PermEveryone)
	for _, ev := range events() {
		if ev.Moment == "request" {
			t.Errorf("a quiet moment was broadcast: %+v", ev)
		}
	}

	// master switch off: the pop stays, the sound goes
	_ = b.UpdateSettings(func(s *Settings) { s.Effects.Sounds = false })
	b.actNext("local", "You")
	evs = events()
	if len(evs) != 1 || evs[0].Pop == nil || evs[0].Sound != nil {
		t.Errorf("with sounds off: %+v", evs)
	}

	// session moments
	_ = b.UpdateSettings(func(s *Settings) { s.Effects.Sounds = true; s.Effects.Moments["lifeLost"].Pop = true })
	b.sessionAction(actionReq{Action: "completedAdd", To: 1})
	b.sessionAction(actionReq{Action: "completedAdd", To: -1}) // going down is not a moment
	b.sessionAction(actionReq{Action: "livesAdd", To: -1})
	b.sessionAction(actionReq{Action: "livesAdd", To: 1})
	b.sessionAction(actionReq{Action: "livesAdd", To: 1}) // already full... but LivesMax grows, so this is a gain too
	b.sessionAction(actionReq{Action: "sessionStart"})
	b.sessionAction(actionReq{Action: "sessionStart"}) // already running: nothing
	var got []string
	for _, ev := range events() {
		got = append(got, ev.Moment+"@"+ev.El)
	}
	want := "complete@completed lifeLost@lives lifeGained@lives lifeGained@lives timerStart@timer"
	if strings.Join(got, " ") != want {
		t.Errorf("session moments = %v\nwant %s", got, want)
	}

	// "Try it on stream": unsaved settings, a chosen frame; junk names are ignored
	b.fxFire(actionReq{ID: "spotlight", Name: "lives", Text: `{"pop":true,"scale":1.5,"in":0.1,"hold":0,"out":0.1,"ease":"linear","originX":0,"originY":100,"sound":"b:ding","volume":50}`})
	b.fxFire(actionReq{ID: "spotlight", Name: "../../x"})
	b.fxFire(actionReq{ID: "nope", Name: "queue"})
	evs = events()
	if len(evs) != 1 || evs[0].El != "lives" || evs[0].Pop.Scale != 1.5 || evs[0].Pop.OriginY != 100 || evs[0].Sound.URL != "/assets/sfx/ding.wav" {
		t.Fatalf("fxFire = %+v", evs)
	}
	if v := evs[0].Sound.Volume; v < 0.349 || v > 0.351 {
		t.Errorf("tried volume = %v, want 0.35", v)
	}
	if b.Settings().Effects.Moments["spotlight"].Scale == 1.5 {
		t.Error("trying a setting must not save it")
	}
}

func TestTimers(t *testing.T) {
	b, _, _ := newTestBot(t)
	events := fxEvents(t, b)
	list := func() []Timer { return b.timers.Get().List }
	do := func(a actionReq) string { _, bad := b.timerAction(a); return bad }

	if l := list(); len(l) != 1 || l[0].ID != "1" || l[0].Mode != "stopwatch" || l[0].Color != "#ffffff" || l[0].Icon != "hourglass" {
		t.Fatalf("a fresh install should have one white stopwatch: %+v", l)
	}
	if bad := do(actionReq{Action: "timerAdd", Text: "timer"}); bad != "" {
		t.Fatal(bad)
	}
	l := list()
	if len(l) != 2 || l[1].ID != "2" || l[1].Mode != "timer" || l[1].DurationMs != defaultTimerMs {
		t.Fatalf("added timer: %+v", l)
	}

	// edit: only the fields sent change; junk is cleaned
	do(actionReq{Action: "timerSet", ID: "2", Text: `{"label":"  A very long label that goes on and on  ","icon":"nonsense","color":"red"}`})
	tm := list()[1]
	if tm.Label != "A very long label that g" || tm.Icon != "hourglass" || tm.Color != "#ffffff" || tm.Mode != "timer" {
		t.Errorf("after a junk edit: %+v", tm)
	}
	do(actionReq{Action: "timerSet", ID: "2", Text: `{"label":"Break","icon":"bell","color":"#FFD84A","durationMs":60000}`})
	tm = list()[1]
	if tm.Label != "Break" || tm.Icon != "bell" || tm.Color != "#ffd84a" || tm.DurationMs != 60000 {
		t.Errorf("after an edit: %+v", tm)
	}

	// start, pause, resume: time is banked across pauses
	events()
	do(actionReq{Action: "timerStart", ID: "2"})
	do(actionReq{Action: "timerStart", ID: "2"}) // already running: no second pop
	if evs := events(); len(evs) != 1 || evs[0].Moment != "timerStart" || evs[0].El != "t:2" {
		t.Errorf("start fx = %+v", evs)
	}
	time.Sleep(30 * time.Millisecond)
	do(actionReq{Action: "timerPause", ID: "2"})
	tm = list()[1]
	if tm.Running || tm.BankedMs < 20 || tm.BankedMs > 2000 {
		t.Errorf("paused timer: %+v", tm)
	}
	do(actionReq{Action: "timerAddTime", ID: "2", To: 60})
	do(actionReq{Action: "timerAddTime", ID: "2", To: -100000}) // never below one second
	if d := list()[1].DurationMs; d != 1000 {
		t.Errorf("duration after add/take = %d, want 1000", d)
	}
	do(actionReq{Action: "timerReset", ID: "2"})
	if tm = list()[1]; tm.Running || tm.BankedMs != 0 || tm.Done {
		t.Errorf("reset timer: %+v", tm)
	}

	// a countdown finishes by itself, once, and plays "timer finished"
	ctx := b.ctx
	go b.runTimers(ctx)
	do(actionReq{Action: "timerSet", ID: "2", Text: `{"durationMs":1000}`})
	events()
	do(actionReq{Action: "timerStart", ID: "2"})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && !list()[1].Done {
		time.Sleep(20 * time.Millisecond)
	}
	tm = list()[1]
	if !tm.Done || tm.Running || tm.BankedMs != tm.DurationMs {
		t.Fatalf("finished countdown: %+v", tm)
	}
	time.Sleep(250 * time.Millisecond)
	var moments []string
	for _, ev := range events() {
		moments = append(moments, ev.Moment+"@"+ev.El)
	}
	if strings.Join(moments, " ") != "timerStart@t:2 timerDone@t:2" {
		t.Errorf("countdown moments = %v", moments)
	}
	if got := activityKinds(b, "action"); len(got) == 0 || !strings.Contains(got[len(got)-1], `Timer "Break" finished`) {
		t.Errorf("no activity line for the finished timer: %v", got)
	}
	// starting it again runs it from the top
	do(actionReq{Action: "timerStart", ID: "2"})
	if tm = list()[1]; !tm.Running || tm.Done || tm.BankedMs != 0 {
		t.Errorf("restarted countdown: %+v", tm)
	}
	// switching kind starts from zero
	do(actionReq{Action: "timerSet", ID: "2", Text: `{"mode":"stopwatch"}`})
	if tm = list()[1]; tm.Running || tm.BankedMs != 0 || tm.Mode != "stopwatch" {
		t.Errorf("after switching to a stopwatch: %+v", tm)
	}

	// it survives a restart
	st := NewTimerStore(filepath.Join(b.dataDir, "timers.json"))
	if l := st.Get().List; len(l) != 2 || l[1].Label != "Break" || l[1].Icon != "bell" {
		t.Errorf("reloaded timers: %+v", l)
	}

	// limits and bad ids
	for i := 0; i < 10; i++ {
		do(actionReq{Action: "timerAdd"})
	}
	if len(list()) != maxTimers {
		t.Errorf("%d timers, want the cap of %d", len(list()), maxTimers)
	}
	if bad := do(actionReq{Action: "timerAdd"}); bad == "" {
		t.Error("adding past the cap should say why it failed")
	}
	if bad := do(actionReq{Action: "timerStart", ID: "999"}); bad == "" {
		t.Error("a missing timer should be reported")
	}
	do(actionReq{Action: "timerDelete", ID: "1"})
	do(actionReq{Action: "timerDelete", ID: "2"})
	for _, x := range list() {
		if x.ID == "1" || x.ID == "2" {
			t.Errorf("timer %s wasn't deleted", x.ID)
		}
	}
	// deleting everything stays empty after a restart (the example timer is only for the very first run)
	for _, x := range list() {
		do(actionReq{Action: "timerDelete", ID: x.ID})
	}
	if l := NewTimerStore(filepath.Join(b.dataDir, "timers.json")).Get().List; len(l) != 0 {
		t.Errorf("an emptied list came back as %+v", l)
	}
}

func TestHotkeyClashIsFixedOnLoad(t *testing.T) {
	// 1.2 to 1.4 shipped "mark completed" and "copy ID" on the same keys
	dir := t.TempDir()
	p := filepath.Join(dir, "settings.json")
	old := `{"hotkeys":{"enabled":true,"next":"Ctrl+Alt+N","typeId":"Ctrl+Alt+T","copyId":"Ctrl+Alt+C","toggleOpen":"Ctrl+Alt+O","complete":"Ctrl+Alt+C"}}`
	if err := os.WriteFile(p, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := loadSettings(p)
	if err != nil {
		t.Fatal(err)
	}
	if s.Hotkeys.Complete != "Ctrl+Alt+C" || s.Hotkeys.CopyID != "Ctrl+Alt+I" {
		t.Errorf("complete=%q copyId=%q, want Ctrl+Alt+C and Ctrl+Alt+I", s.Hotkeys.Complete, s.Hotkeys.CopyID)
	}
	// if the new default is taken too, the later action is left without a shortcut rather than stealing one
	s.Hotkeys.Next, s.Hotkeys.CopyID, s.Hotkeys.Complete = "Ctrl+Alt+I", "ctrl+alt+c", "Ctrl+Alt+C"
	s.normalize()
	if s.Hotkeys.Next != "Ctrl+Alt+I" || s.Hotkeys.Complete != "Ctrl+Alt+C" || s.Hotkeys.CopyID != "" {
		t.Errorf("next=%q complete=%q copyId=%q", s.Hotkeys.Next, s.Hotkeys.Complete, s.Hotkeys.CopyID)
	}
	// every pair of defaults is distinct
	d := defaultSettings().Hotkeys
	seen := map[string]string{}
	for name, combo := range map[string]string{"next": d.Next, "typeId": d.TypeID, "copyId": d.CopyID, "toggleOpen": d.ToggleOpen, "complete": d.Complete} {
		if other, dup := seen[combo]; dup {
			t.Errorf("default hotkeys for %s and %s are both %s", name, other, combo)
		}
		seen[combo] = name
	}
	// an old file keeps working for everything new: style, difficulty names, effects
	if s2, _ := loadSettings(p); s2.Overlay.Style != "arcade" || !s2.Overlay.DiffNames || !s2.Effects.Sounds || len(s2.Effects.Moments) != len(fxMoments) {
		t.Errorf("new settings missing after loading an old file: %+v %+v", s2.Overlay, s2.Effects)
	}
}

func TestSkippedRequestsSayWhy(t *testing.T) {
	b, _, _ := newTestBot(t)
	b.twitch.st.CanSend = false // read-only, like a bot that was never logged in

	b.store.Update(func(q *QueueState) { q.Open = false })
	chat(b, "alice", "10565740", PermEveryone)
	skips := activityKinds(b, "skip")
	if len(skips) != 1 || !strings.Contains(skips[0], "10565740") || !strings.Contains(skips[0], "alice") || !strings.Contains(skips[0], "requests are closed") {
		t.Fatalf("closed queue: skip lines = %v", skips)
	}
	// the reply the bot wanted to give is marked as not said, not as said
	if uns := activityKinds(b, "unsent"); len(uns) == 0 {
		t.Errorf("a read-only bot should log its reply as unsent; bot lines: %v", activityKinds(b, "bot"))
	}

	b.store.Update(func(q *QueueState) { q.Open = true })
	chat(b, "alice", "10565740", PermEveryone)
	chat(b, "alice", "!req 128", PermEveryone)          // one per person
	chat(b, "bobby", "10565740", PermEveryone)          // already queued
	chat(b, "carl", "hello 99999999 lol", PermEveryone) // an in-text number that isn't a level: stay quiet
	skips = activityKinds(b, "skip")
	if len(skips) != 3 {
		t.Fatalf("skip lines = %v", skips)
	}
	if !strings.Contains(skips[1], "alice") || !strings.Contains(skips[1], "already have 1 in the queue") {
		t.Errorf("per-person limit: %q", skips[1])
	}
	if !strings.Contains(skips[2], "bobby") || !strings.Contains(skips[2], "already in the queue at #1") {
		t.Errorf("duplicate: %q", skips[2])
	}
	for _, key := range []string{"closed", "full", "userLimit", "cooldown", "notAllowed", "duplicate", "isCurrent", "recentlyPlayed", "blockedUser", "blockedLevel", "blockedCreator", "notFound", "gdDown"} {
		if skipReason(ReqResult{Key: key, Data: map[string]string{}}) == "" {
			t.Errorf("no plain reason for %q", key)
		}
	}
}

func TestStartupNotesWhenLeftClosed(t *testing.T) {
	b, _, _ := newTestBot(t)
	chat(b, "alice", "10565740", PermEveryone)
	b.store.Update(func(q *QueueState) { q.Open = false })
	// out of the box, a queue that was left closed opens again when the bot starts
	b.startupNotes()
	isOpen := func() (open bool) { b.store.View(func(q *QueueState) { open = q.Open }); return }
	info := activityKinds(b, "info")
	if !isOpen() || len(info) < 2 || !strings.Contains(info[0], "1 level(s) are still in the queue") || !strings.Contains(info[1], "open again now") {
		t.Errorf("open=%v, notes=%v", isOpen(), info)
	}
	chat(b, "bobby", "ID: 128", PermEveryone)
	if ids := queueIDs(b); len(ids) != 2 {
		t.Errorf("after the restart a viewer's ID should be picked up again, queue = %v", ids)
	}
	// with that switched off it stays closed, and says so loudly
	_ = b.UpdateSettings(func(s *Settings) { s.Requests.OpenOnStart = false })
	b.store.Update(func(q *QueueState) { q.Open = false })
	b.startupNotes()
	errs := activityKinds(b, "error")
	if isOpen() || len(errs) == 0 || !strings.Contains(errs[len(errs)-1], "Requests are CLOSED") {
		t.Errorf("open=%v, no loud note about the closed queue: %v", isOpen(), errs)
	}
	// an old settings file has no such switch: it is on
	p := filepath.Join(t.TempDir(), "settings.json")
	_ = os.WriteFile(p, []byte(`{"requests":{"maxPerUser":2}}`), 0o644)
	if s, err := loadSettings(p); err != nil || !s.Requests.OpenOnStart || s.Requests.MaxPerUser != 2 {
		t.Errorf("old settings: %v %+v", err, s.Requests)
	}
}

// do sends one request through the real HTTP guard and router.
func doHTTP(t *testing.T, s *Server, method, path string, body []byte, hdr bool) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "http://localhost:7272"+path, bytes.NewReader(body))
	if hdr {
		r.Header.Set("X-GDRB", "1")
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func okJSON(w *httptest.ResponseRecorder) bool {
	var v struct {
		OK bool `json:"ok"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &v)
	return w.Code == 200 && v.OK
}

var tinyPNG = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\xf8\xcf\xc0\xf0\x1f\x00\x05\x00\x01\xff\x89\x99=\x1d\x00\x00\x00\x00IEND\xaeB`\x82")

func TestDifficultyIcons(t *testing.T) {
	b, _, _ := newTestBot(t)
	s := NewServer(b)

	// built in by default
	w := doHTTP(t, s, "GET", "/difficulty/hard_demon", nil, false)
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("built-in icon: %d %s", w.Code, w.Header().Get("Content-Type"))
	}
	if w := doHTTP(t, s, "GET", "/difficulty/whatever", nil, false); w.Code != 200 || !bytes.Contains(w.Body.Bytes(), []byte("<svg")) {
		t.Errorf("an unknown difficulty should fall back to the N/A icon, got %d", w.Code)
	}

	// your own image
	if w := doHTTP(t, s, "POST", "/api/difficulty/hard_demon", tinyPNG, false); w.Code != http.StatusForbidden {
		t.Errorf("an upload without the X-GDRB header got %d, want 403", w.Code)
	}
	v0 := b.facesInfo().Version
	time.Sleep(2 * time.Millisecond)
	if w := doHTTP(t, s, "POST", "/api/difficulty/hard_demon", tinyPNG, true); !okJSON(w) {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	}
	info := b.facesInfo()
	if strings.Join(info.Custom, ",") != "hard_demon" || info.Version == v0 {
		t.Errorf("faces after upload: %+v (version before %d)", info, v0)
	}
	w = doHTTP(t, s, "GET", "/difficulty/hard_demon", nil, false)
	if w.Header().Get("Content-Type") != "image/png" || !bytes.Equal(w.Body.Bytes(), tinyPNG) {
		t.Errorf("custom icon not served: %s, %d bytes", w.Header().Get("Content-Type"), w.Body.Len())
	}
	if w := doHTTP(t, s, "GET", "/difficulty/hard_demon?builtin=1", nil, false); w.Header().Get("Content-Type") != "image/svg+xml" {
		t.Errorf("?builtin=1 should still give the bot's own icon")
	}
	if _, err := os.Stat(filepath.Join(b.dataDir, "faces", "hard_demon.png")); err != nil {
		t.Errorf("the image should be kept in data/faces: %v", err)
	}

	// refused: not an image, an SVG (could carry script), an unknown difficulty, too big
	for name, body := range map[string][]byte{
		"text": []byte("hello"), "svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"></svg>`), "html": []byte("<html><script>1</script>"),
		"huge": append(append([]byte{}, tinyPNG...), make([]byte, maxFaceBytes)...),
	} {
		if w := doHTTP(t, s, "POST", "/api/difficulty/easy", body, true); okJSON(w) {
			t.Errorf("%s was accepted as a difficulty icon", name)
		}
	}
	if w := doHTTP(t, s, "POST", "/api/difficulty/..%2F..%2Fsettings", tinyPNG, true); okJSON(w) {
		t.Error("an unknown difficulty key was accepted")
	}
	if len(b.facesInfo().Custom) != 1 {
		t.Errorf("faces after refused uploads: %+v", b.facesInfo())
	}

	// reset one, reset all
	doHTTP(t, s, "POST", "/api/difficulty/easy", tinyPNG, true)
	if w := doHTTP(t, s, "DELETE", "/api/difficulty/easy", nil, true); !okJSON(w) || strings.Join(b.facesInfo().Custom, ",") != "hard_demon" {
		t.Errorf("reset one: %s %+v", w.Body.String(), b.facesInfo())
	}
	if w := doHTTP(t, s, "DELETE", "/api/difficulty/all", nil, true); !okJSON(w) || len(b.facesInfo().Custom) != 0 {
		t.Errorf("reset all: %s %+v", w.Body.String(), b.facesInfo())
	}
}

func TestCustomSounds(t *testing.T) {
	b, _, _ := newTestBot(t)
	s := NewServer(b)
	wav, err := webFS.ReadFile("web/assets/sfx/click.wav")
	if err != nil {
		t.Fatal(err)
	}

	for in, want := range map[string]string{
		"laugh.MP3": "laugh.mp3", `C:\Users\me\My Sound (2).wav`: "My Sound (2).wav", "../../etc/passwd.ogg": "passwd.ogg", "a.b.c.wav": "a-b-c.wav",
		"notes.txt": "", ".wav": "", "héllo wörld.ogg": "hllo wrld.ogg", "<script>.mp3": "script.mp3",
	} {
		if got := cleanSoundName(in); got != want {
			t.Errorf("cleanSoundName(%q) = %q, want %q", in, got, want)
		}
	}

	if w := doHTTP(t, s, "POST", "/api/sounds/haha.wav", wav, false); w.Code != http.StatusForbidden {
		t.Errorf("an upload without the X-GDRB header got %d, want 403", w.Code)
	}
	if w := doHTTP(t, s, "POST", "/api/sounds/My%20Laugh.wav", wav, true); !okJSON(w) {
		t.Fatalf("upload: %s", w.Body.String())
	}
	cs := b.customSounds()
	if len(cs) != 1 || cs[0].ID != "c:My Laugh.wav" || cs[0].Name != "My Laugh" || cs[0].URL != "/sounds/My%20Laugh.wav" {
		t.Fatalf("custom sounds = %+v", cs)
	}
	w := doHTTP(t, s, "GET", cs[0].URL, nil, false)
	if w.Code != 200 || w.Header().Get("Content-Type") != "audio/wav" || !bytes.Equal(w.Body.Bytes(), wav) {
		t.Errorf("the sound isn't served back: %d %s %d bytes", w.Code, w.Header().Get("Content-Type"), w.Body.Len())
	}
	for _, p := range []string{"/sounds/..%2Fsettings.json", "/sounds/settings.json", "/sounds/missing.wav", "/sounds/..%2F..%2Fauth.json"} {
		if w := doHTTP(t, s, "GET", p, nil, false); w.Code != 404 {
			t.Errorf("GET %s = %d, want 404", p, w.Code)
		}
	}
	for name, body := range map[string][]byte{"not audio": []byte("just some text, not sound"), "empty": {}, "an exe": []byte("MZ\x90\x00\x03\x00\x00\x00")} {
		if w := doHTTP(t, s, "POST", "/api/sounds/x.wav", body, true); okJSON(w) {
			t.Errorf("%s was accepted as a sound", name)
		}
	}
	if w := doHTTP(t, s, "POST", "/api/sounds/x.exe", wav, true); okJSON(w) {
		t.Error("a .exe name was accepted")
	}

	// a moment uses it; fired events point at it; deleting it quiets the moment
	events := fxEvents(t, b)
	fx := b.Settings().Effects
	fx.Moments["complete"].Sound = "c:My Laugh.wav"
	body, _ := json.Marshal(fx)
	if w := doHTTP(t, s, "POST", "/api/effects", body, true); !okJSON(w) {
		t.Fatalf("saving effects: %s", w.Body.String())
	}
	b.sessionAction(actionReq{Action: "completedAdd", To: 1})
	if evs := events(); len(evs) != 1 || evs[0].Sound == nil || evs[0].Sound.URL != "/sounds/My%20Laugh.wav" {
		t.Errorf("fx with a custom sound = %+v", evs)
	}
	if w := doHTTP(t, s, "DELETE", "/api/sounds/My%20Laugh.wav", nil, true); !okJSON(w) {
		t.Fatalf("delete: %s", w.Body.String())
	}
	if len(b.customSounds()) != 0 || b.Settings().Effects.Moments["complete"].Sound != "" {
		t.Errorf("after delete: sounds %+v, moment sound %q", b.customSounds(), b.Settings().Effects.Moments["complete"].Sound)
	}
	if b.soundURL("c:My Laugh.wav") != "" || b.soundURL("b:pop") == "" || b.soundURL("b:../../x") != "" {
		t.Error("soundURL should know built-in sounds and forget removed ones")
	}
}

func TestSettingsSaveKeepsEffectsAndStyle(t *testing.T) {
	b, _, _ := newTestBot(t)
	s := NewServer(b)

	// the Effects page saves a change...
	fx := b.Settings().Effects
	fx.Volume = 33
	fx.Moments["next"].Scale = 1.5
	body, _ := json.Marshal(fx)
	if w := doHTTP(t, s, "POST", "/api/effects", body, true); !okJSON(w) {
		t.Fatalf("saving effects: %s", w.Body.String())
	}
	// ...then the Settings page saves a draft that was loaded before it (and still holds the old effects)
	draft := defaultSettings()
	draft.normalize()
	draft.Overlay.Style = "neon"
	draft.Overlay.DiffNames = false
	body, _ = json.Marshal(map[string]any{"settings": draft})
	if w := doHTTP(t, s, "POST", "/api/settings", body, true); !okJSON(w) {
		t.Fatalf("saving settings: %s", w.Body.String())
	}
	got := b.Settings()
	if got.Effects.Volume != 33 || got.Effects.Moments["next"].Scale != 1.5 {
		t.Errorf("a Settings save overwrote the effects: %+v", got.Effects.Moments["next"])
	}
	if got.Overlay.Style != "neon" || got.Overlay.DiffNames {
		t.Errorf("style not saved: %+v", got.Overlay)
	}
	// reloading from disk gives the same thing
	re, err := loadSettings(filepath.Join(b.dataDir, "settings.json"))
	if err != nil || re.Overlay.Style != "neon" || re.Effects.Moments["next"].Scale != 1.5 {
		t.Errorf("reloaded: %v %+v", err, re.Overlay)
	}
	// an unknown style can't be saved
	draft.Overlay.Style = "comic"
	body, _ = json.Marshal(map[string]any{"settings": draft})
	doHTTP(t, s, "POST", "/api/settings", body, true)
	if st := b.Settings().Overlay.Style; st != "arcade" {
		t.Errorf("unknown style became %q, want arcade", st)
	}
	// the overlay pages are all there
	for _, p := range []string{"/overlay", "/overlay/timer", "/overlay/completed", "/overlay/lives", "/overlay/t/3", "/assets/overlay-fx.js", "/assets/effects.js", "/assets/looks.js"} {
		if w := doHTTP(t, s, "GET", p, nil, false); w.Code != 200 || w.Body.Len() < 500 {
			t.Errorf("GET %s = %d (%d bytes)", p, w.Code, w.Body.Len())
		}
	}
	// the heart rate overlay is gone: a source still pointing at it shows nothing (not an error page, not another frame)
	if w := doHTTP(t, s, "GET", "/overlay/heart", nil, false); w.Code != 200 || w.Body.Len() > 400 || bytes.Contains(w.Body.Bytes(), []byte("<script")) {
		t.Errorf("/overlay/heart = %d, %d bytes; want a small empty page", w.Code, w.Body.Len())
	}
}

func TestOverlayReports(t *testing.T) {
	b, _, _ := newTestBot(t)
	s := NewServer(b)
	send := func(v map[string]any) int {
		body, _ := json.Marshal(v)
		return doHTTP(t, s, "POST", "/api/overlay/seen", body, true).Code
	}
	if c := send(map[string]any{"page": "aaa", "el": "queue", "vw": 460, "vh": 600, "x": 11, "y": 11, "w": 432, "h": 300, "hidden": true}); c != 200 {
		t.Fatalf("report = %d", c)
	}
	if c := send(map[string]any{"page": "bbb", "el": "queue", "vw": 800, "vh": 700, "w": 432, "h": 300}); c != 200 {
		t.Fatalf("report = %d", c)
	}
	send(map[string]any{"page": "ccc", "el": "t:4", "vw": 360, "vh": 80, "w": 200, "h": 50})
	for _, bad := range []map[string]any{{"page": "x", "el": "nope"}, {"page": "", "el": "queue"}, {"page": strings.Repeat("p", 80), "el": "queue"}, {"page": "x", "el": "t:abc"}} {
		if c := send(bad); c != 400 {
			t.Errorf("a junk report %v got %d, want 400", bad, c)
		}
	}
	l := b.overlays.list()
	if len(l) != 2 || l["queue"].VW != 800 || l["queue"].Hidden || l["t:4"].VW != 360 {
		t.Errorf("overlays (the visible page should win) = %+v", l)
	}
	send(map[string]any{"page": "bbb", "el": "queue", "gone": true})
	if l = b.overlays.list(); l["queue"].VW != 460 || !l["queue"].Hidden {
		t.Errorf("after the visible page closed: %+v", l["queue"])
	}
	send(map[string]any{"page": "aaa", "el": "queue", "gone": true})
	if l = b.overlays.list(); len(l) != 1 {
		t.Errorf("after both closed: %+v", l)
	}
	if snap := b.snapshot(); snap.Overlays["t:4"].W != 200 || len(snap.Meta.Styles) != 4 || snap.Meta.FXDefaults["next"] == nil || snap.URLs["overlayCustom"] == "" {
		t.Errorf("snapshot is missing the new parts: %+v %+v", snap.Overlays, snap.Meta.Styles)
	}
}

func TestLiveFeedOverWebSocket(t *testing.T) {
	b, _, _ := newTestBot(t)
	srv := httptest.NewServer(NewServer(b))
	t.Cleanup(srv.Close)
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/ws?overlay=1"
	host := strings.TrimPrefix(srv.URL, "http://")

	// another website can't listen in
	_, resp, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Origin": {"https://evil.example"}})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a foreign origin should be refused with 403, got err=%v resp=%v", err, resp)
	}

	// the bot's own pages can: many at once (OBS runs one per Browser Source)
	type msg struct {
		Event string          `json:"event"`
		Data  json.RawMessage `json:"data"`
	}
	var conns []*websocket.Conn
	for i := 0; i < 14; i++ {
		c, _, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Origin": {"http://" + host}})
		if err != nil {
			t.Fatalf("overlay %d couldn't connect: %v", i+1, err)
		}
		t.Cleanup(func() { c.Close() })
		_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
		var m msg
		if err := c.ReadJSON(&m); err != nil || m.Event != "state" {
			t.Fatalf("overlay %d: first message = %+v, %v (want the state)", i+1, m.Event, err)
		}
		var snap struct {
			Version string `json:"version"`
			Timers  Timers `json:"timers"`
		}
		if json.Unmarshal(m.Data, &snap) != nil || snap.Version != "test" || len(snap.Timers.List) != 1 {
			t.Fatalf("overlay %d: state is missing parts: %s", i+1, m.Data[:min(len(m.Data), 120)])
		}
		conns = append(conns, c)
	}

	// a moment reaches every one of them, followed at once by the new state
	b.sessionAction(actionReq{Action: "completedAdd", To: 1})
	for i, c := range conns {
		_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
		var got []string
		for len(got) < 2 {
			var m msg
			if err := c.ReadJSON(&m); err != nil {
				t.Fatalf("overlay %d: %v after %v", i+1, err, got)
			}
			got = append(got, m.Event)
			if m.Event == "fx" {
				var ev FXEvent
				if json.Unmarshal(m.Data, &ev) != nil || ev.Moment != "complete" || ev.El != "completed" {
					t.Errorf("overlay %d: fx = %s", i+1, m.Data)
				}
			}
			if m.Event == "chat" || m.Event == "activity" {
				t.Errorf("overlay %d was sent a %q event; overlays don't get those", i+1, m.Event)
			}
		}
		if got[0] != "fx" || got[1] != "state" {
			t.Errorf("overlay %d got %v, want the effect and then the state", i+1, got)
		}
	}

	// closing a page frees its place
	for _, c := range conns {
		c.Close()
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		b.hub.mu.Lock()
		n := len(b.hub.clients)
		b.hub.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Error("closed overlays are still registered with the hub")
}

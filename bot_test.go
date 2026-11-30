package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

var fakeGDLevels = map[string]string{
	"10565740":  sampleBloodbath,
	"128":       `1:128:2:1st level:5:1:6:4170:8:10:9:20:10:3283234:12:0:13:1:14:2400:17::43:0:25::18:0:19:0:42:0:45:0:15:0:30:0:31:0:37:0:38:0:35:0#4170:RobTop:71#:#1:0:10#h`,
	"333":       `1:333:2:Plat Thing:5:1:6:55:8:10:9:30:10:10:12:0:13:22:14:5:17::43:0:25::18:0:19:0:42:0:15:5:35:0#55:Platty:56#:#1:0:10#h`,
	"444":       `1:444:2:Easy One:5:1:6:55:8:10:9:10:10:10:12:1:13:22:14:5:17::43:0:25::18:2:19:0:42:0:15:1:35:0#55:Platty:56#:#1:0:10#h`,
	"555":       `1:555:2:Fifth:5:1:6:55:8:10:9:10:10:10:12:1:13:22:14:5:17::43:0:25::18:2:19:0:42:0:15:1:35:0#55:Platty:56#:#1:0:10#h`,
	"bloodbath": `1:111:2:Bloodbath II:6:9:8:10:9:40:15:2:35:0|1:10565740:2:Bloodbath:6:503085:8:10:9:50:17:1:43:6:18:10:15:3:35:0#9:SomeGuy:900|503085:Riot:37415#:#2:0:10#zz`,
}

func newTestBot(t *testing.T) (*Bot, *[]string, *int) {
	t.Helper()
	// the "don't spam !queue" cooldown is shared by the whole program: start each test without it
	infoCooldown.Lock()
	infoCooldown.last = map[string]time.Time{}
	infoCooldown.Unlock()
	var mu sync.Mutex
	hits := 0
	gd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "" {
			w.WriteHeader(403)
			_, _ = w.Write([]byte("error code: 1020"))
			return
		}
		_ = r.ParseForm()
		if r.Form.Get("secret") != "Wmfd2893gb7" {
			_, _ = w.Write([]byte("-1"))
			return
		}
		mu.Lock()
		hits++
		mu.Unlock()
		if v, ok := fakeGDLevels[strings.ToLower(r.Form.Get("str"))]; ok {
			_, _ = w.Write([]byte(v))
			return
		}
		_, _ = w.Write([]byte("-1"))
	}))
	t.Cleanup(gd.Close)
	os.Setenv("GDRB_GD_URL", gd.URL)
	t.Cleanup(func() { os.Unsetenv("GDRB_GD_URL") })

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	b, err := NewBot(ctx, t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	b.gd.spacing = 0
	b.syncCommands = true
	var sent []string
	b.sendHook = func(platform, text string) {
		mu.Lock()
		sent = append(sent, platform+": "+text)
		mu.Unlock()
	}
	b.twitch.st.CanSend = true // let announcements go to the hook
	return b, &sent, &hits
}

func chat(b *Bot, user, text string, perm PermLevel) {
	m := &ChatMessage{Platform: "twitch", UserID: "id-" + user, Login: user, Name: user, Text: text}
	switch perm {
	case PermBroadcaster:
		m.Broadcaster = true
	case PermMod:
		m.Mod = true
	case PermVIP:
		m.VIP = true
	case PermSub:
		m.Sub = true
	}
	b.onChat(m)
}

func last(s *[]string) string {
	if len(*s) == 0 {
		return ""
	}
	return (*s)[len(*s)-1]
}

func queueIDs(b *Bot) []int64 {
	var ids []int64
	b.store.View(func(q *QueueState) {
		for _, r := range q.Queue {
			ids = append(ids, r.Level.ID)
		}
	})
	return ids
}

func TestRequestFlow(t *testing.T) {
	b, sent, hits := newTestBot(t)

	chat(b, "alice", "!req 10565740 pls play", PermEveryone)
	if got := last(sent); !strings.Contains(got, `@alice "Bloodbath" by Riot (10565740) is up next!`) {
		t.Fatalf("first add reply: %q", got)
	}
	chat(b, "alice", "!r 128", PermEveryone)
	if got := last(sent); !strings.Contains(got, "already have 1 level(s) in the queue (max 1)") {
		t.Errorf("user limit: %q", got)
	}
	hitsBefore := *hits
	chat(b, "bob", "!request 10565740", PermEveryone)
	if got := last(sent); !strings.Contains(got, `"Bloodbath" is already in the queue at #1`) {
		t.Errorf("duplicate: %q", got)
	}
	if *hits != hitsBefore {
		t.Errorf("duplicate ID should be caught without asking the GD servers")
	}
	chat(b, "bob", "!req 99999999", PermEveryone)
	if got := last(sent); !strings.Contains(got, `couldn't find a level matching "99999999"`) {
		t.Errorf("not found: %q", got)
	}
	chat(b, "bob", "!add https://gdbrowser.com/128", PermEveryone)
	if got := last(sent); !strings.Contains(got, `"1st level" by RobTop (128) to the queue at #2`) {
		t.Errorf("link request: %q", got)
	}
	var note string
	b.store.View(func(q *QueueState) { note = q.Queue[0].Note })
	if note != "pls play" {
		t.Errorf("note not stored: %q", note)
	}

	// positions & list
	chat(b, "bob", "!pos", PermEveryone)
	if got := last(sent); !strings.Contains(got, `@bob "1st level" is #2 of 2`) {
		t.Errorf("pos: %q", got)
	}
	chat(b, "carol", "!q", PermEveryone)
	if got := last(sent); !strings.Contains(got, "Queue (2): 1. Bloodbath (10565740), 2. 1st level (128)") {
		t.Errorf("list: %q", got)
	}

	// regular users can't skip
	n := len(*sent)
	chat(b, "carol", "!next", PermEveryone)
	if len(*sent) != n {
		t.Errorf("non-mod !next should be ignored")
	}
	chat(b, "mod1", "!next", PermMod)
	if got := last(sent); !strings.Contains(got, `Next up: "Bloodbath" by Riot (10565740), requested by @alice`) {
		t.Errorf("next announce: %q", got)
	}
	if dn, ok := b.native.(interface{ debug() map[string]any }); ok {
		if d := dn.debug(); d["clipboard"] != "10565740" {
			t.Errorf("next should copy the ID to the clipboard, got %v", d["clipboard"])
		}
	}
	chat(b, "dave", "!current", PermEveryone)
	if got := last(sent); !strings.Contains(got, `Now playing: "Bloodbath"`) {
		t.Errorf("current: %q", got)
	}
	chat(b, "dave", "!req 10565740", PermEveryone)
	if got := last(sent); !strings.Contains(got, "being played right now") {
		t.Errorf("isCurrent: %q", got)
	}
	chat(b, "mod1", "!next", PermMod)
	chat(b, "erin", "!req 10565740", PermEveryone)
	if got := last(sent); !strings.Contains(got, "was already played recently") {
		t.Errorf("recently played: %q", got)
	}

	// remove own
	chat(b, "erin", "!req 444", PermEveryone)
	chat(b, "erin", "!oops", PermEveryone)
	if got := last(sent); !strings.Contains(got, `@erin removed "Easy One" (444)`) {
		t.Errorf("remove: %q", got)
	}
	if ids := queueIDs(b); len(ids) != 0 {
		t.Errorf("queue should be empty, got %v", ids)
	}
}

func TestNameSearchPrefersExactMatch(t *testing.T) {
	b, sent, _ := newTestBot(t)
	chat(b, "alice", "!req bloodbath", PermEveryone)
	if got := last(sent); !strings.Contains(got, `"Bloodbath" by Riot (10565740)`) {
		t.Errorf("name search: %q", got)
	}
}

func TestClosedFiltersAndBans(t *testing.T) {
	b, sent, _ := newTestBot(t)
	chat(b, "mod1", "!close", PermMod)
	if got := last(sent); !strings.Contains(got, "Requests are now closed") {
		t.Errorf("close: %q", got)
	}
	chat(b, "alice", "!req 128", PermEveryone)
	if got := last(sent); !strings.Contains(got, "requests are closed") {
		t.Errorf("closed: %q", got)
	}
	chat(b, "mod1", "!req 128", PermMod) // mods bypass by default
	if got := last(sent); !strings.Contains(got, "1st level") {
		t.Errorf("mod bypass: %q", got)
	}
	chat(b, "mod1", "!open", PermMod)

	_ = b.UpdateSettings(func(s *Settings) {
		s.Requests.Difficulties = []string{"easy", "normal", "hard"}
		s.Requests.Lengths = []string{"tiny", "short", "medium", "long", "xl"}
		s.Requests.MaxPerUser = 5
	})
	chat(b, "alice", "!req 10565740", PermEveryone)
	if got := last(sent); !strings.Contains(got, "Extreme Demon levels are turned off") {
		t.Errorf("difficulty filter: %q", got)
	}
	chat(b, "alice", "!req 333", PermEveryone)
	if got := last(sent); !strings.Contains(got, "Platformer levels are turned off") {
		t.Errorf("length filter: %q", got)
	}

	_ = b.UpdateSettings(func(s *Settings) { s.Requests.WhoCanRequest = "subs" })
	chat(b, "alice", "!req 444", PermEveryone)
	if got := last(sent); !strings.Contains(got, "only subs/members can request") {
		t.Errorf("sub only: %q", got)
	}
	chat(b, "subby", "!req 444", PermSub)
	if got := last(sent); !strings.Contains(got, `"Easy One"`) || !strings.Contains(got, "#2") {
		t.Errorf("sub request: %q", got)
	}
	_ = b.UpdateSettings(func(s *Settings) { s.Requests.WhoCanRequest = "everyone" })

	chat(b, "mod1", "!ban @alice", PermMod)
	chat(b, "alice", "!req 555", PermEveryone)
	if got := last(sent); !strings.Contains(got, "can't request levels here") {
		t.Errorf("ban: %q", got)
	}
	chat(b, "mod1", "!unban alice", PermMod)
	chat(b, "alice", "!req 555", PermEveryone)
	if got := last(sent); !strings.Contains(got, `"Fifth"`) {
		t.Errorf("unban: %q", got)
	}

	chat(b, "mod1", "!banlevel 444", PermMod)
	if ids := queueIDs(b); len(ids) != 2 || ids[0] != 128 || ids[1] != 555 {
		t.Errorf("banlevel should drop it from the queue, got %v", ids)
	}
	chat(b, "bob", "!req 444", PermEveryone)
	if got := last(sent); !strings.Contains(got, "can't be requested") {
		t.Errorf("blocked level: %q", got)
	}

	chat(b, "mod1", "!swap 1 2", PermMod)
	if ids := queueIDs(b); ids[0] != 555 {
		t.Errorf("swap: %v", ids)
	}
	chat(b, "mod1", "!top 128", PermMod)
	if ids := queueIDs(b); ids[0] != 128 {
		t.Errorf("top: %v", ids)
	}
	chat(b, "mod1", "!clear", PermMod)
	if ids := queueIDs(b); len(ids) != 0 {
		t.Errorf("clear: %v", ids)
	}
}

func TestCooldownMaxQueueAndRandom(t *testing.T) {
	b, sent, _ := newTestBot(t)
	_ = b.UpdateSettings(func(s *Settings) {
		s.Requests.MaxPerUser = 0
		s.Requests.CooldownSec = 60
		s.Requests.MaxQueue = 2
	})
	chat(b, "alice", "!req 128", PermEveryone)
	chat(b, "alice", "!req 444", PermEveryone)
	if got := last(sent); !strings.Contains(got, "you can request again in") {
		t.Errorf("cooldown: %q", got)
	}
	chat(b, "bob", "!req 444", PermEveryone)
	chat(b, "carl", "!req 555", PermEveryone)
	if got := last(sent); !strings.Contains(got, "the queue is full (2 levels)") {
		t.Errorf("full: %q", got)
	}
	chat(b, "mod1", "!random", PermMod)
	if !b.isRandom() {
		t.Errorf("random should be on")
	}
	chat(b, "mod1", "!silent", PermMod)
	n := len(*sent)
	chat(b, "dave", "!q", PermEveryone)
	if len(*sent) != n {
		t.Errorf("silent mode should stop replies")
	}
}

func TestDashboardAddAndPrev(t *testing.T) {
	b, _, _ := newTestBot(t)
	res := b.submitRequest(context.Background(), ReqInput{Platform: "local", UserID: "streamer", Perm: PermBroadcaster, Query: "10565740"})
	if !res.OK {
		t.Fatalf("local add failed: %+v", res)
	}
	b.submitRequest(context.Background(), ReqInput{Platform: "local", UserID: "streamer", Perm: PermBroadcaster, Query: "128"})
	b.actNext("local", "You")
	b.actNext("local", "You")
	if cur := b.currentRequest(); cur == nil || cur.Level.ID != 128 {
		t.Fatalf("current should be 128: %+v", cur)
	}
	b.actPrev("You")
	cur := b.currentRequest()
	if cur == nil || cur.Level.ID != 10565740 {
		t.Fatalf("prev should restore 10565740: %+v", cur)
	}
	if ids := queueIDs(b); len(ids) != 1 || ids[0] != 128 {
		t.Errorf("128 should be back at the front: %v", ids)
	}
	// persisted?
	time.Sleep(400 * time.Millisecond)
	st := NewStore(b.store.path)
	var n int
	st.View(func(q *QueueState) { n = len(q.Queue) })
	if n != 1 {
		t.Errorf("queue not persisted, got %d", n)
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	p := dir + "/settings.json"
	s := defaultSettings()
	s.Twitch.Channel = "Nater"
	s.Commands["req"].Aliases = []string{"!LevelReq", "r", "r", "bad alias"}
	s.Messages["added"] = "custom {level}"
	delete(s.Messages, "full")
	s.Requests.Difficulties = []string{"bogus"}
	_ = saveJSONAtomic(p, s)
	got, err := loadSettings(p)
	if err != nil {
		t.Fatal(err)
	}
	if got.Twitch.Channel != "nater" {
		t.Errorf("channel normalize: %q", got.Twitch.Channel)
	}
	if a := got.Commands["req"].Aliases; len(a) != 2 || a[0] != "levelreq" || a[1] != "r" {
		t.Errorf("aliases: %v", a)
	}
	if got.Messages["added"] != "custom {level}" || got.Messages["full"] == "" {
		t.Errorf("messages merge failed")
	}
	if len(got.Requests.Difficulties) != len(allDifficultyKeys) {
		t.Errorf("empty/invalid difficulty list must reset to all")
	}
	pub := got.public()
	if pub.Settings.Twitch.ClientSecret != "" {
		t.Errorf("secret leaked")
	}
}

func TestAutoDetectID(t *testing.T) {
	yes := map[string]int64{
		"10565740": 10565740, " 10565740 ": 10565740, "#10565740": 10565740, "10565740!": 10565740,
		"ID: 10565740": 10565740, "id 128": 128, "ID:128": 128, "level id 5555": 5555, "Id#44062068": 44062068,
		"https://gdbrowser.com/10565740": 10565740, "gdbrowser.com/level/128": 128,
	}
	for in, want := range yes {
		if got := autoDetectID(in); got != want {
			t.Errorf("autoDetectID(%q) = %d, want %d", in, got, want)
		}
	}
	for _, no := range []string{"100", "2026", "#1", "12345", "pls play 10565740", "10565740 pls", "I got 1234567 points",
		"12345678901", "", "!req 10565740", "10 565 740", "https://example.com/10565740"} {
		if got := autoDetectID(no); got != 0 {
			t.Errorf("autoDetectID(%q) = %d, want 0", no, got)
		}
	}
}

func TestPastedIDRequests(t *testing.T) {
	b, sent, hits := newTestBot(t)
	if !b.Settings().AutoDetectIDs {
		t.Fatal("pasting IDs should be on by default")
	}
	chat(b, "alice", "10565740", PermEveryone)
	if got := last(sent); !strings.Contains(got, `@alice "Bloodbath" by Riot (10565740) is up next!`) {
		t.Fatalf("pasted ID: %q", got)
	}
	chat(b, "bob", "ID: 128", PermEveryone)
	if ids := queueIDs(b); len(ids) != 2 || ids[1] != 128 {
		t.Fatalf("ID: form: %v", ids)
	}
	before, n := *hits, len(*sent)
	chat(b, "carl", "100", PermEveryone)
	chat(b, "carl", "gg 10565740 was hard", PermEveryone)
	if *hits != before || len(*sent) != n {
		t.Errorf("ordinary chat with numbers must not trigger requests")
	}
	_ = b.UpdateSettings(func(s *Settings) { s.AutoDetectIDs = false })
	chat(b, "dave", "5555", PermEveryone)
	chat(b, "dave", "86407629", PermEveryone)
	if ids := queueIDs(b); len(ids) != 2 {
		t.Errorf("with the option off, pasted IDs are ignored: %v", ids)
	}
	chat(b, "mod1", "!close", PermMod)
	chat(b, "mod1", "!open", PermMod)
	if got := last(sent); got != "twitch: Requests are OPEN! Use !req <level ID>" {
		t.Errorf("opened (paste off): %q", got)
	}
	_ = b.UpdateSettings(func(s *Settings) { s.AutoDetectIDs = true })
	chat(b, "mod1", "!open", PermMod)
	if got := last(sent); got != "twitch: Requests are OPEN! Just type a level ID in chat!" {
		t.Errorf("opened (paste on): %q", got)
	}
}

func TestLegacyMessagesUpgrade(t *testing.T) {
	dir := t.TempDir()
	p := dir + "/settings.json"
	s := defaultSettings()
	s.AutoDetectIDs = false
	s.Messages["opened"] = `Requests are OPEN! Use {prefix}req <level ID>` // old untouched default
	s.Messages["listEmpty"] = `Queue's empty, go request!`                 // customized
	_ = saveJSONAtomic(p, s)
	got, _ := loadSettings(p)
	if got.Messages["opened"] != defaultMessages["opened"] {
		t.Errorf("untouched old default should upgrade, got %q", got.Messages["opened"])
	}
	if got.Messages["listEmpty"] != `Queue's empty, go request!` {
		t.Errorf("custom reply must be kept, got %q", got.Messages["listEmpty"])
	}
	if got.AutoDetectIDs {
		t.Errorf("a saved choice of off must be respected")
	}
}

func TestDetectLevelIDInText(t *testing.T) {
	yes := map[string]int64{
		"10565740": 10565740, "pls play 10565740": 10565740, "10565740 pls": 10565740, "can you play 10565740? its my level": 10565740,
		"hi @nater_real 44062068 :D": 44062068, "(10565740) next pls": 10565740, "ID: 128 is my fav": 128, "my id is 128 thx": 128,
		"try this https://gdbrowser.com/10565740 thx": 10565740, "idk 2026 lol 44062068": 44062068, "play #10565740!": 10565740,
	}
	for in, want := range yes {
		if got, _ := detectLevelID(in); got != want {
			t.Errorf("detectLevelID(%q) = %d, want %d", in, got, want)
		}
	}
	for _, no := range []string{"I got 1234567 points", "this level has 2500000 downloads", "1,000,000 attempts lol", "it costs $1000000",
		"stuck at 1234567%", "watch https://youtube.com/watch?v=12345678", "https://example.com/10565740 here", "12345 is hard",
		"1.234567 seconds", "call 1234567890 now", "idk man", "gg 2026", "10 565 740"} {
		if got, _ := detectLevelID(no); got != 0 {
			t.Errorf("detectLevelID(%q) = %d, want 0", no, got)
		}
	}
	if _, inText := detectLevelID("10565740"); inText {
		t.Error("a bare ID message should not be quiet on misses")
	}
}

func TestInTextRequests(t *testing.T) {
	b, sent, _ := newTestBot(t)
	chat(b, "erin", "hey can you play 10565740 pls", PermEveryone)
	if got := last(sent); !strings.Contains(got, `"Bloodbath" by Riot (10565740)`) {
		t.Fatalf("in-text ID: %q", got)
	}
	n := len(*sent)
	chat(b, "finn", "gg 10565740 is so hard", PermEveryone)
	if len(*sent) != n || len(queueIDs(b)) != 1 {
		t.Errorf("talking about a queued level must stay quiet")
	}
}

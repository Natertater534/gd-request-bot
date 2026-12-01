package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Activity struct {
	Time     time.Time `json:"time"`
	Kind     string    `json:"kind"` // request | bot | action | info | error
	Platform string    `json:"platform,omitempty"`
	Text     string    `json:"text"`
}

type Toast struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"` // request
	Level    Level  `json:"level"`
	User     string `json:"user"`
	Platform string `json:"platform"`
	Pos      int    `json:"pos"`
}

type Bot struct {
	session  *SessionStore
	timers   *TimerStore
	overlays overlayRegistry
	version  string
	dataDir  string
	ctx      context.Context

	setMu sync.RWMutex
	set   Settings

	authMu sync.Mutex
	auth   AuthData

	store  *Store
	gd     *GDClient
	twitch *TwitchClient
	yt     *YouTubeReader
	ytSend *YouTubeSender
	hub    *Hub
	native Native
	upd    *Updater

	actMu    sync.Mutex
	activity []Activity
	chat     []ChatMessage

	limMu    sync.Mutex
	pendingN map[string]int
	lastReq  map[string]time.Time

	oauthMu     sync.Mutex
	oauthStates map[string]oauthPending

	hkMu     sync.Mutex
	hkStatus map[string]string

	stateDebounce *time.Timer
	debounceMu    sync.Mutex

	sentMu     sync.Mutex
	recentSent []sentMsg

	sendHook     func(platform, text string) // tests capture outgoing chat here
	syncCommands bool                        // tests run commands inline
}

type sentMsg struct {
	text string
	at   time.Time
}

// isEcho reports whether a chat line is one of the bot's own recent messages
// (YouTube shows the bot's replies in the chat it reads).
func (b *Bot) isEcho(text string) bool {
	b.sentMu.Lock()
	defer b.sentMu.Unlock()
	for _, s := range b.recentSent {
		if time.Since(s.at) < 3*time.Minute && s.text == text {
			return true
		}
	}
	return false
}

func (b *Bot) rememberSent(text string) {
	b.sentMu.Lock()
	b.recentSent = append(b.recentSent, sentMsg{strings.TrimSpace(text), time.Now()})
	if len(b.recentSent) > 60 {
		b.recentSent = b.recentSent[len(b.recentSent)-60:]
	}
	b.sentMu.Unlock()
}

type oauthPending struct {
	Provider string
	Verifier string
	Created  time.Time
}

func NewBot(ctx context.Context, dataDir, version string) (*Bot, error) {
	set, err := loadSettings(filepath.Join(dataDir, "settings.json"))
	b := &Bot{
		version:     version,
		dataDir:     dataDir,
		ctx:         ctx,
		set:         set,
		auth:        loadAuth(filepath.Join(dataDir, "auth.json")),
		store:       NewStore(filepath.Join(dataDir, "queue.json")),
		session:     NewSessionStore(filepath.Join(dataDir, "session.json")),
		timers:      NewTimerStore(filepath.Join(dataDir, "timers.json")),
		gd:          NewGDClient(),
		hub:         NewHub(),
		native:      newNative(),
		pendingN:    map[string]int{},
		lastReq:     map[string]time.Time{},
		oauthStates: map[string]oauthPending{},
		hkStatus:    map[string]string{},
	}
	if err != nil {
		b.logActivity("error", "", "settings.json couldn't be read, so defaults are in use: "+err.Error())
	}
	b.store.onChange = b.stateChanged
	b.gd.onStatus = b.stateChanged
	b.twitch = NewTwitchClient(b)
	b.yt = NewYouTubeReader(b)
	b.ytSend = NewYouTubeSender(b)
	b.upd = newUpdater(b)
	// save once so the file exists with every option spelled out
	_ = saveJSONAtomic(filepath.Join(dataDir, "settings.json"), set)
	return b, nil
}

func (b *Bot) Start() {
	go b.twitch.Run(b.ctx)
	go b.yt.Run(b.ctx)
	go b.ytSend.Run(b.ctx)
	go b.runTimers(b.ctx)
	go b.upd.run(b.ctx)
	b.applyHotkeys()
	b.startupNotes()
}

// startupNotes says out loud what was carried over from the last run. A queue
// left closed is the usual reason "the bot stopped taking IDs" the next day.
// startupNotes deals with what the last run left behind. A queue that was closed
// when the bot stopped is the classic "it worked yesterday": everything looks
// fine, but every ID in chat is ignored. So requests open again at every start
// (Settings > Requests can turn that off, and then the bot says so loudly).
func (b *Bot) startupNotes() {
	open, waiting := true, 0
	b.store.View(func(q *QueueState) { open, waiting = q.Open, len(q.Queue) })
	if waiting > 0 {
		b.logActivity("info", "", fmt.Sprintf("%d level(s) are still in the queue from last time.", waiting))
	}
	if open {
		return
	}
	if b.Settings().Requests.OpenOnStart {
		b.store.Update(func(q *QueueState) { q.Open = true })
		b.logActivity("info", "", "Requests were closed when the bot last stopped. They are open again now. "+
			"(To keep them how you left them, turn off \"Open requests when the bot starts\" in Settings.)")
		return
	}
	b.logActivity("error", "", "Requests are CLOSED (they were left closed last time), so IDs in chat are ignored. "+
		"Open them with the switch at the top of the dashboard"+b.openHint()+".")
}

// openHint lists the other ways to open requests, for messages about a closed queue.
func (b *Bot) openHint() string {
	set := b.Settings()
	hint := ""
	if set.Hotkeys.Enabled && set.Hotkeys.ToggleOpen != "" && nativePlatform == "windows" {
		hint += ", " + set.Hotkeys.ToggleOpen
	}
	if cc := set.Commands["open"]; cc != nil && cc.Enabled {
		hint += " or " + set.Prefix + "open in chat"
	}
	return hint
}

// ---------------------------------------------------------------------------
// Settings
// ---------------------------------------------------------------------------

func (b *Bot) Settings() Settings {
	b.setMu.RLock()
	defer b.setMu.RUnlock()
	return b.set.clone()
}

func (b *Bot) UpdateSettings(fn func(s *Settings)) error {
	b.setMu.Lock()
	old := b.set.clone()
	next := b.set.clone()
	fn(&next)
	next.normalize()
	b.set = next
	err := saveJSONAtomic(filepath.Join(b.dataDir, "settings.json"), next)
	b.setMu.Unlock()

	if old.Twitch.Enabled != next.Twitch.Enabled || old.Twitch.Channel != next.Twitch.Channel ||
		old.Twitch.ClientID != next.Twitch.ClientID || old.Twitch.ClientSecret != next.Twitch.ClientSecret {
		b.twitch.Reconfigure()
	}
	if old.YouTube.Enabled != next.YouTube.Enabled || old.YouTube.Channel != next.YouTube.Channel {
		b.yt.Reconfigure()
	}
	if old.YouTube.Replies != next.YouTube.Replies || old.YouTube.ClientID != next.YouTube.ClientID {
		b.ytSend.Reconfigure()
	}
	if old.Hotkeys != next.Hotkeys {
		b.applyHotkeys()
	}
	if next.Updates.Check && !old.Updates.Check {
		b.upd.poke() // "look for new versions" was just switched on: look now
	}
	b.stateChanged()
	return err
}

func (b *Bot) Auth() AuthData {
	b.authMu.Lock()
	defer b.authMu.Unlock()
	return b.auth
}

func (b *Bot) UpdateAuth(fn func(a *AuthData)) {
	b.authMu.Lock()
	fn(&b.auth)
	a := b.auth
	b.authMu.Unlock()
	if err := saveJSONAtomic(filepath.Join(b.dataDir, "auth.json"), a); err != nil {
		b.logActivity("error", "", "Couldn't save login info: "+err.Error())
	}
	b.stateChanged()
}

// ---------------------------------------------------------------------------
// Activity, chat feed, toasts
// ---------------------------------------------------------------------------

func (b *Bot) logActivity(kind, platform, text string) {
	a := Activity{Time: time.Now(), Kind: kind, Platform: platform, Text: text}
	b.actMu.Lock()
	b.activity = append(b.activity, a)
	if len(b.activity) > 200 {
		b.activity = b.activity[len(b.activity)-200:]
	}
	b.actMu.Unlock()
	logLine(kind, platform, text)
	if b.hub != nil {
		b.hub.Broadcast("activity", a)
	}
}

func (b *Bot) toast(r *Request) {
	if r == nil {
		return
	}
	pos := 0
	b.store.View(func(q *QueueState) {
		if i := q.indexOf(r.ID); i >= 0 {
			pos = i + 1
		}
	})
	b.hub.Broadcast("toast", Toast{ID: r.ID, Kind: "request", Level: r.Level, User: r.UserName, Platform: r.Platform, Pos: pos})
}

// onChat receives every chat line from Twitch/YouTube.
func (b *Bot) onChat(m *ChatMessage) {
	if m.Time.IsZero() {
		m.Time = time.Now()
	}
	b.actMu.Lock()
	b.chat = append(b.chat, *m)
	if len(b.chat) > 150 {
		b.chat = b.chat[len(b.chat)-150:]
	}
	b.actMu.Unlock()
	b.hub.Broadcast("chat", m)

	set := b.Settings()
	text := strings.TrimSpace(m.Text)
	if b.isEcho(text) {
		return
	}
	if strings.HasPrefix(text, set.Prefix) {
		body := strings.TrimSpace(text[len(set.Prefix):])
		word, rest := body, ""
		if i := strings.IndexAny(body, " \t"); i >= 0 {
			word, rest = body[:i], strings.TrimSpace(body[i+1:])
		}
		def := resolveCommand(&set, word)
		if def == nil || m.Perm() < def.Perm {
			return
		}
		b.runCommand(def, &cmdCtx{b: b, m: m, args: strings.Fields(rest), rest: rest, name: strings.ToLower(word)})
		return
	}
	if set.AutoDetectIDs && !chatBots[strings.ToLower(m.Login)] {
		if id, inText := detectLevelID(text); id > 0 {
			if def := resolveCommand(&set, "req"); def != nil {
				q := strconv.FormatInt(id, 10)
				b.runCommand(def, &cmdCtx{b: b, m: m, args: []string{q}, rest: q, name: "req", quietMiss: inText})
			}
		}
	}
}

func (b *Bot) runCommand(def *CommandDef, c *cmdCtx) {
	run := func() {
		defer func() {
			if r := recover(); r != nil {
				b.logActivity("error", c.m.Platform, fmt.Sprintf("Command %s crashed: %v", def.Name, r))
			}
		}()
		def.Run(c)
	}
	if b.syncCommands {
		run()
		return
	}
	go run()
}

// ---------------------------------------------------------------------------
// Sending to chat
// ---------------------------------------------------------------------------

func (b *Bot) render(key string, data map[string]string) string {
	set := b.Settings()
	tpl, ok := set.Messages[key]
	if !ok {
		tpl = defaultMessages[key]
	}
	if strings.TrimSpace(tpl) == "" {
		return ""
	}
	if data == nil {
		data = map[string]string{}
	}
	if _, ok := data["prefix"]; !ok {
		data["prefix"] = set.Prefix
	}
	if _, ok := data["howto"]; !ok {
		data["howto"] = howToRequest(&set)
	}
	return renderTemplate(tpl, data)
}

// replyTo answers a chat message on the platform it came from.
func (b *Bot) replyTo(m *ChatMessage, key string, data map[string]string) {
	if data == nil {
		data = map[string]string{}
	}
	data["user"] = m.Mention()
	text := b.render(key, data)
	if text == "" {
		return
	}
	if m.Platform == "local" {
		b.logActivity("bot", "local", text)
		return
	}
	b.sendChat(m.Platform, text)
}

// announce posts to every chat the bot can talk in.
func (b *Bot) announce(key string, data map[string]string) {
	text := b.render(key, data)
	if text == "" {
		return
	}
	sent := false
	if b.twitch.CanSend() {
		b.sendChat("twitch", text)
		sent = true
	}
	if b.ytSend.CanSend() {
		b.sendChat("youtube", text)
		sent = true
	}
	if !sent {
		b.logActivity("unsent", "", text)
	}
}

// announceRaw posts custom text (from the dashboard) to every chat.
func (b *Bot) announceRaw(text string) {
	sent := false
	if b.twitch.CanSend() {
		b.sendChat("twitch", text)
		sent = true
	}
	if b.ytSend.CanSend() {
		b.sendChat("youtube", text)
		sent = true
	}
	if !sent {
		b.logActivity("error", "", "Nowhere to send that: log in on Twitch and/or YouTube in Settings so the bot can talk")
	}
}

// canSendOn reports whether the bot can actually talk in that platform's chat.
func (b *Bot) canSendOn(platform string) bool {
	switch platform {
	case "twitch":
		return b.twitch.CanSend()
	case "youtube":
		return b.ytSend.CanSend()
	}
	return false
}

func (b *Bot) sendChat(platform, text string) {
	if b.isSilent() {
		b.logActivity("bot", platform, "(silent) "+text)
		return
	}
	if !b.canSendOn(platform) { // read-only there: say so instead of logging it as said
		b.logActivity("unsent", platform, text)
		return
	}
	b.logActivity("bot", platform, text)
	b.rememberSent(truncateRunes(text, chatLimit(platform)))
	if b.sendHook != nil {
		b.sendHook(platform, text)
		return
	}
	switch platform {
	case "twitch":
		b.twitch.Send(truncateRunes(text, chatLimit("twitch")))
	case "youtube":
		b.ytSend.Send(truncateRunes(text, chatLimit("youtube")))
	}
}

// ---------------------------------------------------------------------------
// Queue actions (chat commands, dashboard and hotkeys all land here)
// ---------------------------------------------------------------------------

func (b *Bot) isOpen() bool { v := false; b.store.View(func(q *QueueState) { v = q.Open }); return v }
func (b *Bot) isRandom() bool {
	v := false
	b.store.View(func(q *QueueState) { v = q.Random })
	return v
}
func (b *Bot) isSilent() bool {
	v := false
	b.store.View(func(q *QueueState) { v = q.Silent })
	return v
}

func (b *Bot) currentRequest() *Request {
	var r *Request
	b.store.View(func(q *QueueState) {
		if q.Current != nil {
			cp := *q.Current
			r = &cp
		}
	})
	return r
}

func (b *Bot) actNext(source, who string) *Request {
	var next *Request
	b.store.Update(func(q *QueueState) {
		if r := q.advance(); r != nil {
			cp := *r
			next = &cp
		}
	})
	set := b.Settings()
	if next == nil {
		b.logActivity("action", source, who+": next level, but the queue is empty")
		if set.AnnounceNext {
			b.announce("queueDone", nil)
		}
		return nil
	}
	b.logActivity("action", source, fmt.Sprintf("%s: now playing \"%s\" (%d)", who, next.Level.Name, next.Level.ID))
	b.fireFX("next", "queue")
	if set.Hotkeys.CopyOnNext {
		b.copyToClipboard(strconv.FormatInt(next.Level.ID, 10))
	}
	if set.AnnounceNext {
		b.announce("next", requestData(next, nil))
	}
	return next
}

func (b *Bot) actPrev(who string) *Request {
	var cur *Request
	b.store.Update(func(q *QueueState) {
		if r := q.back(); r != nil {
			cp := *r
			cur = &cp
		}
	})
	if cur != nil {
		b.logActivity("action", "local", fmt.Sprintf("%s: back to \"%s\" (%d)", who, cur.Level.Name, cur.Level.ID))
		if b.Settings().Hotkeys.CopyOnNext {
			b.copyToClipboard(strconv.FormatInt(cur.Level.ID, 10))
		}
	}
	return cur
}

func (b *Bot) actPlay(id, who string) *Request {
	var cur *Request
	b.store.UpdateIf(func(q *QueueState) bool {
		if r := q.playNow(id); r != nil {
			cp := *r
			cur = &cp
			return true
		}
		return false
	})
	if cur != nil {
		b.logActivity("action", "local", fmt.Sprintf("%s: now playing \"%s\" (%d)", who, cur.Level.Name, cur.Level.ID))
		b.fireFX("next", "queue")
		set := b.Settings()
		if set.Hotkeys.CopyOnNext {
			b.copyToClipboard(strconv.FormatInt(cur.Level.ID, 10))
		}
		if set.AnnounceNext {
			b.announce("next", requestData(cur, nil))
		}
	}
	return cur
}

func (b *Bot) actRemove(id, who string) *Request {
	var r *Request
	b.store.UpdateIf(func(q *QueueState) bool {
		r = q.remove(id)
		return r != nil
	})
	if r != nil {
		b.logActivity("action", "local", fmt.Sprintf("%s removed \"%s\" (%d)", who, r.Level.Name, r.Level.ID))
	}
	return r
}

func (b *Bot) actClear(who string) int {
	n := 0
	b.store.UpdateIf(func(q *QueueState) bool {
		n = len(q.Queue)
		q.Queue = nil
		return n > 0
	})
	b.logActivity("action", "", fmt.Sprintf("%s cleared the queue (%d levels)", who, n))
	b.announce("cleared", map[string]string{"count": strconv.Itoa(n)})
	return n
}

func (b *Bot) setOpen(open bool, who string) {
	b.store.Update(func(q *QueueState) { q.Open = open })
	if open {
		b.logActivity("action", "", who+" opened requests")
		b.announce("opened", nil)
	} else {
		b.logActivity("action", "", who+" closed requests")
		b.announce("closedNow", nil)
	}
}

func (b *Bot) setRandom(on bool, who string) {
	b.store.Update(func(q *QueueState) { q.Random = on })
	if on {
		b.logActivity("action", "", who+" turned random order on")
		b.announce("randomOn", nil)
	} else {
		b.logActivity("action", "", who+" turned random order off")
		b.announce("randomOff", nil)
	}
}

func (b *Bot) setSilent(on bool, who string) {
	if on {
		b.announce("silentOn", nil) // say it before going quiet
		b.store.Update(func(q *QueueState) { q.Silent = true })
		b.logActivity("action", "", who+" turned silent mode on")
	} else {
		b.store.Update(func(q *QueueState) { q.Silent = false })
		b.logActivity("action", "", who+" turned silent mode off")
		b.announce("silentOff", nil)
	}
}

func (b *Bot) blockUser(platform, id, name, who string) BlockedUser {
	name = strings.TrimPrefix(strings.TrimSpace(name), "@")
	// Learn the stable user ID from recent chat when we can (survives renames).
	if id == "" {
		b.actMu.Lock()
		for i := len(b.chat) - 1; i >= 0; i-- {
			c := b.chat[i]
			if c.Platform == platform && (strings.EqualFold(c.Login, name) || strings.EqualFold(c.Name, name)) {
				id = c.UserID
				break
			}
		}
		b.actMu.Unlock()
	}
	u := BlockedUser{Platform: platform, ID: id, Name: name}
	_ = b.UpdateSettings(func(s *Settings) {
		for _, x := range s.Requests.BlockedUsers {
			if x.matches(platform, id, name, name) {
				return
			}
		}
		s.Requests.BlockedUsers = append(s.Requests.BlockedUsers, u)
	})
	b.logActivity("action", platform, fmt.Sprintf("%s banned %s (%s) from requesting", who, name, platformLabel(platform)))
	return u
}

func (b *Bot) unblockUser(platform, name, who string) {
	name = strings.TrimPrefix(strings.TrimSpace(name), "@")
	_ = b.UpdateSettings(func(s *Settings) {
		var keep []BlockedUser
		for _, x := range s.Requests.BlockedUsers {
			if x.Platform == platform && (strings.EqualFold(x.Name, name) || strings.EqualFold(x.ID, name)) {
				continue
			}
			keep = append(keep, x)
		}
		s.Requests.BlockedUsers = keep
	})
	b.logActivity("action", platform, fmt.Sprintf("%s unbanned %s", who, name))
}

func (b *Bot) blockLevel(id int64, who string) {
	_ = b.UpdateSettings(func(s *Settings) {
		if !levelBlocked(&s.Requests, id) {
			s.Requests.BlockedLevels = append(s.Requests.BlockedLevels, id)
		}
	})
	removed := 0
	b.store.UpdateIf(func(q *QueueState) bool {
		var keep []*Request
		for _, r := range q.Queue {
			if r.Level.ID == id {
				removed++
				continue
			}
			keep = append(keep, r)
		}
		q.Queue = keep
		return removed > 0
	})
	b.logActivity("action", "", fmt.Sprintf("%s blocked level %d (removed %d from the queue)", who, id, removed))
}

func (b *Bot) unblockLevel(id int64, who string) {
	_ = b.UpdateSettings(func(s *Settings) {
		var keep []int64
		for _, x := range s.Requests.BlockedLevels {
			if x != id {
				keep = append(keep, x)
			}
		}
		s.Requests.BlockedLevels = keep
	})
	b.logActivity("action", "", fmt.Sprintf("%s unblocked level %d", who, id))
}

func (b *Bot) blockCreator(name, who string) {
	name = strings.TrimSpace(name)
	if name == "" || name == "-" {
		return
	}
	_ = b.UpdateSettings(func(s *Settings) {
		if !creatorBlocked(&s.Requests, name) {
			s.Requests.BlockedCreators = append(s.Requests.BlockedCreators, name)
		}
	})
	removed := 0
	b.store.UpdateIf(func(q *QueueState) bool {
		var keep []*Request
		for _, r := range q.Queue {
			if strings.EqualFold(r.Level.Creator, name) {
				removed++
				continue
			}
			keep = append(keep, r)
		}
		q.Queue = keep
		return removed > 0
	})
	b.logActivity("action", "", fmt.Sprintf("%s blocked levels by %s (removed %d from the queue)", who, name, removed))
}

// ---------------------------------------------------------------------------
// Clipboard / typing into GD
// ---------------------------------------------------------------------------

func (b *Bot) copyToClipboard(text string) bool {
	if err := b.native.SetClipboard(text); err != nil {
		b.logActivity("error", "", "Couldn't copy to the clipboard: "+err.Error())
		return false
	}
	return true
}

func (b *Bot) typeCurrentID(delay time.Duration) error {
	cur := b.currentRequest()
	if cur == nil {
		return fmt.Errorf("nothing is being played right now")
	}
	set := b.Settings()
	if delay > 0 {
		time.Sleep(delay)
	}
	err := b.native.TypeText(strconv.FormatInt(cur.Level.ID, 10), TypeOptions{
		ClearFirst: set.Hotkeys.ClearBeforeType,
		PressEnter: set.Hotkeys.EnterAfterType,
	})
	if err != nil {
		b.logActivity("error", "", "Couldn't type the level ID: "+err.Error())
	}
	return err
}

func (b *Bot) applyHotkeys() {
	set := b.Settings()
	binds := map[string]string{}
	if set.Hotkeys.Enabled {
		binds["next"] = set.Hotkeys.Next
		binds["typeId"] = set.Hotkeys.TypeID
		binds["copyId"] = set.Hotkeys.CopyID
		binds["toggleOpen"] = set.Hotkeys.ToggleOpen
		binds["complete"] = set.Hotkeys.Complete
	}
	status := b.native.ApplyHotkeys(binds, b.onHotkey)
	b.hkMu.Lock()
	b.hkStatus = status
	b.hkMu.Unlock()
	for action, st := range status {
		if nativePlatform == "windows" && st != "" && st != "ok" && st != "off" {
			b.logActivity("error", "", fmt.Sprintf("Hotkey for %s: %s", action, st))
		}
	}
	b.stateChanged()
}

func (b *Bot) onHotkey(action string) {
	set := b.Settings()
	switch action {
	case "next":
		if r := b.actNext("local", "Hotkey"); r != nil && set.Hotkeys.TypeOnNext {
			_ = b.typeCurrentID(0)
		}
	case "complete":
		b.markCurrentDone()
	case "typeId":
		_ = b.typeCurrentID(0)
	case "copyId":
		if cur := b.currentRequest(); cur != nil {
			if b.copyToClipboard(strconv.FormatInt(cur.Level.ID, 10)) {
				b.logActivity("action", "local", fmt.Sprintf("Copied %d to the clipboard", cur.Level.ID))
			}
		}
	case "toggleOpen":
		b.setOpen(!b.isOpen(), "Hotkey")
	}
}

// ---------------------------------------------------------------------------
// Dashboard snapshot
// ---------------------------------------------------------------------------

type Snapshot struct {
	Version  string                 `json:"version"`
	Settings PublicSettings         `json:"settings"`
	Queue    QueueState             `json:"queue"`
	Status   map[string]any         `json:"status"`
	URLs     map[string]string      `json:"urls"`
	Messages map[string]string      `json:"messageInfo"`
	Defaults map[string]string      `json:"defaultMessages"`
	Commands []map[string]any       `json:"commands"`
	Session  Session                `json:"session"`
	Timers   Timers                 `json:"timers"`
	Faces    FacesInfo              `json:"faces"`
	Overlays map[string]OverlayInfo `json:"overlays"`
	Update   UpdateInfo             `json:"update"`
	Meta     SnapshotMeta           `json:"meta"`
}

// SnapshotMeta is the fixed lists the dashboard builds its pickers from.
type SnapshotMeta struct {
	Styles       []string             `json:"styles"`
	FXMoments    []FXMomentInfo       `json:"fxMoments"`
	FXEases      []string             `json:"fxEases"`
	Sounds       []SoundInfo          `json:"sounds"`       // built in
	CustomSounds []SoundInfo          `json:"customSounds"` // from data/sounds
	TimerIcons   []string             `json:"timerIcons"`
	TimerColors  []string             `json:"timerColors"`
	BigIcons     []string             `json:"bigIcons"` // icons that also have a sharper -256 version
	FXDefaults   map[string]*FXMoment `json:"fxDefaults"`
}

func (b *Bot) baseURL() string {
	return "http://localhost:" + strconv.Itoa(b.Settings().Port)
}

func (b *Bot) snapshot() Snapshot {
	set := b.Settings()
	q := b.store.snapshot()
	if len(q.History) > 100 {
		q.History = q.History[:100]
	}
	b.hkMu.Lock()
	hk := map[string]string{}
	for k, v := range b.hkStatus {
		hk[k] = v
	}
	b.hkMu.Unlock()
	var cmds []map[string]any
	for _, d := range commandDefs {
		cmds = append(cmds, map[string]any{"name": d.Name, "aliases": d.Aliases, "perm": d.Perm.String(), "usage": d.Usage, "desc": d.Desc})
	}
	base := b.baseURL()
	return Snapshot{
		Version:  b.version,
		Settings: set.public(),
		Queue:    q,
		Status: map[string]any{
			"twitch":   b.twitch.Status(),
			"youtube":  b.yt.Status(),
			"ytSend":   b.ytSend.Status(),
			"gd":       b.gd.Status(),
			"hotkeys":  hk,
			"platform": nativePlatform,
		},
		URLs: map[string]string{
			"dashboard":        base + "/",
			"overlay":          base + "/overlay",
			"overlayTimer":     base + "/overlay/timer",
			"overlayCompleted": base + "/overlay/completed",
			"overlayLives":     base + "/overlay/lives",
			"overlayCustom":    base + "/overlay/t/",
			"twitchRedirect":   base + "/auth/twitch/callback",
			"youtubeRedirect":  b.youtubeRedirectURI(),
			"dataDir":          b.dataDir,
		},
		Messages: messageInfo,
		Defaults: defaultMessages,
		Commands: cmds,
		Session:  b.session.Get(),
		Timers:   b.timers.Get(),
		Faces:    b.facesInfo(),
		Overlays: b.overlays.list(),
		Update:   b.upd.Info(),
		Meta: SnapshotMeta{
			Styles: overlayStyles, FXMoments: fxMoments, FXEases: fxEases,
			Sounds: builtinSounds(), CustomSounds: b.customSounds(),
			TimerIcons: timerIcons(), TimerColors: timerColors, BigIcons: bigIcons(), FXDefaults: defaultEffects().Moments,
		},
	}
}

func (b *Bot) recentFeeds() ([]Activity, []ChatMessage) {
	b.actMu.Lock()
	defer b.actMu.Unlock()
	return append([]Activity(nil), b.activity...), append([]ChatMessage(nil), b.chat...)
}

// flushState sends the snapshot right now instead of waiting out the debounce.
func (b *Bot) flushState() {
	if b.hub == nil {
		return
	}
	b.debounceMu.Lock()
	if b.stateDebounce != nil {
		b.stateDebounce.Stop()
		b.stateDebounce = nil
	}
	b.debounceMu.Unlock()
	b.hub.Broadcast("state", b.snapshot())
}

// stateChanged pushes a fresh snapshot to dashboards/overlays (debounced).
func (b *Bot) stateChanged() {
	if b.hub == nil {
		return
	}
	b.debounceMu.Lock()
	defer b.debounceMu.Unlock()
	if b.stateDebounce != nil {
		return
	}
	b.stateDebounce = time.AfterFunc(80*time.Millisecond, func() {
		b.debounceMu.Lock()
		b.stateDebounce = nil
		b.debounceMu.Unlock()
		b.hub.Broadcast("state", b.snapshot())
	})
}

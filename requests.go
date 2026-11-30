package main

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type ReqInput struct {
	Platform string
	UserID   string
	Login    string
	Name     string
	Perm     PermLevel
	Query    string
}

type ReqResult struct {
	OK   bool
	Key  string
	Data map[string]string
	Req  *Request
}

// extractLevelID understands "12345", "#12345", "id:12345", "(12345)" and links
// that end in the ID (gdbrowser.com/12345 and similar).
func extractLevelID(tok string) int64 {
	t := strings.ToLower(strings.TrimSpace(tok))
	t = strings.TrimRight(t, "/")
	if strings.Contains(t, "/") {
		t = t[strings.LastIndex(t, "/")+1:]
	}
	if i := strings.IndexAny(t, "?&"); i >= 0 {
		t = t[:i]
	}
	t = strings.TrimPrefix(t, "id:")
	t = strings.TrimPrefix(t, "id")
	t = strings.Trim(t, "#()[]{}<>.,:;!?'\"`*")
	if t == "" || len(t) > 10 {
		return 0
	}
	for _, r := range t {
		if r < '0' || r > '9' {
			return 0
		}
	}
	id, err := strconv.ParseInt(t, 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

var (
	reAutoBare = regexp.MustCompile(`^#?(\d{6,10})[.!]?$`)
	reAutoTag  = regexp.MustCompile(`(?i)^(?:level\s*)?id\s*[:#=]?\s*(\d{3,10})[.!]?$`)
	reAutoLink = regexp.MustCompile(`(?i)^(?:https?://)?(?:www\.)?gdbrowser\.com/(?:level/)?(\d{3,10})/?$`)
)

// autoDetectID returns the level ID when a whole chat message is just an ID, so
// viewers can request without !req: "12345678", "#12345678", "ID: 128", "id 128"
// or a GDBrowser link. Shorter bare numbers (<6 digits) are ignored because chat
// is full of those ("100", "2024"…).
func autoDetectID(text string) int64 {
	t := strings.TrimSpace(text)
	if len(t) > 80 {
		return 0
	}
	for _, re := range []*regexp.Regexp{reAutoBare, reAutoTag, reAutoLink} {
		if m := re.FindStringSubmatch(t); m != nil {
			id, err := strconv.ParseInt(m[1], 10, 64)
			if err == nil && id > 0 {
				return id
			}
		}
	}
	return 0
}

var reInLink = regexp.MustCompile(`(?i)gdbrowser\.com/(?:level/)?(\d{3,10})(?:\D|$)`)

// Chat bots post IDs in timers and examples; their messages never request.
var chatBots = map[string]bool{"nightbot": true, "streamelements": true, "streamlabs": true, "fossabot": true, "moobot": true,
	"wizebot": true, "botisimo": true, "sery_bot": true, "soundalerts": true, "kofistreambot": true, "pretzelrocks": true}

// Words that make the number before them a count, not a level ID ("2500000 downloads").
var countWords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields("download downloads dl dls views likes subs subscribers followers members viewers attempt attempts att atts " +
		"points pts coins stars moons orbs diamonds objects objs dollars usd robux bucks vbucks times years days hours hrs mins minutes " +
		"secs seconds ms fps hz percent people players k m mil million millions thousand billion") {
		m[w] = true
	}
	return m
}()

// detectLevelID finds a level ID in a chat message: a message that is only an ID
// (autoDetectID), a GDBrowser link or an "ID: 128" tag anywhere in the text, or a
// 6 to 9 digit number on its own inside other text ("pls play 12345678 its my
// level"). inText is true for in-text finds, so a "not found" for them stays quiet.
func detectLevelID(text string) (id int64, inText bool) {
	if id := autoDetectID(text); id > 0 {
		return id, false
	}
	if len(text) > 500 {
		return 0, false
	}
	if m := reInLink.FindStringSubmatch(text); m != nil {
		if id, err := strconv.ParseInt(m[1], 10, 64); err == nil && id > 0 {
			return id, true
		}
	}
	words := strings.Fields(text)
	for i, w := range words {
		if t := strings.TrimLeft(strings.ToLower(w), "(["); strings.HasPrefix(t, "id") {
			rest := strings.TrimLeft(t[2:], ":#=")
			if rest == "" { // "ID: 128", "id is 128"
				j := i + 1
				if j < len(words) && (words[j] == ":" || strings.EqualFold(words[j], "is")) {
					j++
				}
				if j < len(words) {
					rest = words[j]
				}
			}
			if n := bareNum(rest); n >= 100 {
				return n, true
			}
		}
		n := bareNum(w)
		if n < 100000 || n > 999999999 {
			continue
		}
		if i+1 < len(words) && countWords[strings.Trim(strings.ToLower(words[i+1]), ".,!?:;)]}>\"'")] {
			continue
		}
		return n, true
	}
	return 0, false
}

// bareNum reads a word that is only digits (a # in front and sentence punctuation
// around it are fine). "1,000,000", "1.5", "$100", "50%" and links aren't numbers.
func bareNum(w string) int64 {
	t := strings.TrimLeft(w, "#([{<\"'")
	t = strings.TrimRight(t, ".,!?:;)]}>\"'")
	if t == "" || len(t) > 10 {
		return 0
	}
	for _, r := range t {
		if r < '0' || r > '9' {
			return 0
		}
	}
	n, _ := strconv.ParseInt(t, 10, 64)
	return n
}

// howToRequest is the {howto} placeholder: the simplest way to request.
func howToRequest(set *Settings) string {
	if set.AutoDetectIDs {
		return "Just type a level ID in chat!"
	}
	return "Use " + set.Prefix + "req <level ID>"
}

// parseRequestArgs splits "!req" arguments into an ID or a name, plus an optional note.
//
//	12345678 pls play        -> id 12345678, note "pls play"
//	bloodbath                -> name "bloodbath"
//	"sonic wave" first try?  -> name "sonic wave", note "first try?"
func parseRequestArgs(raw string) (id int64, name, note string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, "", ""
	}
	for _, q := range [][2]string{{`"`, `"`}, {"“", "”"}, {"'", "'"}} {
		if strings.HasPrefix(raw, q[0]) {
			rest := raw[len(q[0]):]
			if end := strings.Index(rest, q[1]); end > 0 {
				return 0, strings.TrimSpace(rest[:end]), strings.TrimSpace(rest[end+len(q[1]):])
			}
		}
	}
	fields := strings.Fields(raw)
	if id := extractLevelID(fields[0]); id > 0 {
		return id, "", strings.TrimSpace(strings.Join(fields[1:], " "))
	}
	return 0, raw, ""
}

func canRequest(who string, p PermLevel) bool {
	switch who {
	case "subs":
		return p >= PermSub
	case "vips":
		return p >= PermVIP
	case "mods":
		return p >= PermMod
	}
	return true
}

func whoLabel(who string) string {
	switch who {
	case "subs":
		return "subs/members"
	case "vips":
		return "VIPs"
	case "mods":
		return "mods"
	}
	return "everyone"
}

func containsStr(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// filterReason explains why a level fails the streamer's filters ("" = allowed).
func filterReason(rs *RequestSettings, lv *Level) string {
	if rs.Rated == "rated" && !lv.Rated() {
		return "only rated levels are allowed"
	}
	if rs.Rated == "unrated" && lv.Rated() {
		return "only unrated levels are allowed"
	}
	if len(rs.Difficulties) > 0 && !containsStr(rs.Difficulties, lv.DiffKey) {
		return lv.Difficulty + " levels are turned off"
	}
	if len(rs.Lengths) > 0 && !containsStr(rs.Lengths, lv.LengthKey) {
		return lv.Length + " levels are turned off"
	}
	return ""
}

func levelBlocked(rs *RequestSettings, id int64) bool {
	for _, b := range rs.BlockedLevels {
		if b == id {
			return true
		}
	}
	return false
}

func creatorBlocked(rs *RequestSettings, creator string) bool {
	for _, c := range rs.BlockedCreators {
		if strings.EqualFold(strings.TrimSpace(c), strings.TrimSpace(creator)) {
			return true
		}
	}
	return false
}

func userBlocked(rs *RequestSettings, platform, userID, login, name string) bool {
	for _, u := range rs.BlockedUsers {
		if u.matches(platform, userID, login, name) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Per-user bookkeeping (cooldowns, lookups in flight)
// ---------------------------------------------------------------------------

func (b *Bot) cooldownLeft(userKey string, secs int) int {
	b.limMu.Lock()
	defer b.limMu.Unlock()
	t, ok := b.lastReq[userKey]
	if !ok {
		return 0
	}
	left := time.Duration(secs)*time.Second - time.Since(t)
	if left <= 0 {
		return 0
	}
	return int(left.Seconds()) + 1
}

func (b *Bot) markRequested(userKey string) {
	b.limMu.Lock()
	b.lastReq[userKey] = time.Now()
	b.limMu.Unlock()
}

func (b *Bot) pending(userKey string, delta int) (user, total int) {
	b.limMu.Lock()
	defer b.limMu.Unlock()
	if delta != 0 {
		b.pendingN[userKey] += delta
		if b.pendingN[userKey] <= 0 {
			delete(b.pendingN, userKey)
		}
	}
	for _, n := range b.pendingN {
		total += n
	}
	return b.pendingN[userKey], total
}

// ---------------------------------------------------------------------------
// The request pipeline, shared by chat (!req) and the dashboard's "Add level".
// ---------------------------------------------------------------------------

func (b *Bot) submitRequest(ctx context.Context, in ReqInput) ReqResult {
	set := b.Settings()
	rs := &set.Requests
	data := map[string]string{"prefix": set.Prefix}
	fail := func(key string) ReqResult { return ReqResult{Key: key, Data: data} }

	id, name, note := parseRequestArgs(in.Query)
	if id == 0 && name == "" {
		return fail("usage")
	}
	if id > 0 {
		data["query"] = strconv.FormatInt(id, 10)
	} else {
		data["query"] = truncateRunes(name, 40)
	}
	if !rs.AllowNotes {
		note = ""
	}
	note = truncateRunes(note, 120)

	privileged := in.Perm == PermBroadcaster || (rs.ModsBypass && in.Perm >= PermMod)
	userKey := in.Platform + ":" + strings.ToLower(firstNonEmpty(in.UserID, in.Login, in.Name))
	repeatWindow := time.Duration(rs.RepeatHours) * time.Hour

	if in.Perm < PermBroadcaster && userBlocked(rs, in.Platform, in.UserID, in.Login, in.Name) {
		return fail("blockedUser")
	}

	// Cheap checks before touching the network.
	key := ""
	userPending, totalPending := b.pending(userKey, 0)
	b.store.View(func(q *QueueState) {
		switch {
		case !q.Open && !privileged:
			key = "closed"
		case !privileged && !canRequest(rs.WhoCanRequest, in.Perm):
			data["who"] = whoLabel(rs.WhoCanRequest)
			key = "notAllowed"
		case !privileged && rs.MaxPerUser > 0 && len(q.userRequests(userKey))+userPending >= rs.MaxPerUser:
			data["count"] = strconv.Itoa(len(q.userRequests(userKey)) + userPending)
			data["max"] = strconv.Itoa(rs.MaxPerUser)
			key = "userLimit"
		case !privileged && rs.MaxQueue > 0 && len(q.Queue)+totalPending >= rs.MaxQueue:
			data["max"] = strconv.Itoa(rs.MaxQueue)
			key = "full"
		}
		if key != "" || id == 0 {
			return
		}
		if pos := q.findLevel(id); pos >= 0 {
			if pos == 0 {
				levelData(&q.Current.Level, data)
				key = "isCurrent"
			} else {
				levelData(&q.Queue[pos-1].Level, data)
				data["pos"] = strconv.Itoa(pos)
				key = "duplicate"
			}
			return
		}
		if !privileged && q.playedWithin(id, repeatWindow) {
			for _, r := range q.History {
				if r.Level.ID == id {
					levelData(&r.Level, data)
					break
				}
			}
			key = "recentlyPlayed"
		}
	})
	if key != "" {
		return fail(key)
	}
	if !privileged && rs.CooldownSec > 0 {
		if left := b.cooldownLeft(userKey, rs.CooldownSec); left > 0 {
			data["seconds"] = strconv.Itoa(left)
			return fail("cooldown")
		}
	}

	b.pending(userKey, +1)
	defer b.pending(userKey, -1)

	lctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	var lv *Level
	var err error
	if id > 0 {
		lv, err = b.gd.LookupID(lctx, id)
	} else {
		lv, err = b.gd.LookupName(lctx, name)
	}
	if err != nil {
		if errors.Is(err, ErrLevelNotFound) {
			return fail("notFound")
		}
		b.logActivity("error", in.Platform, "Level lookup failed: "+err.Error())
		return fail("gdDown")
	}
	levelData(lv, data)

	if in.Perm < PermBroadcaster {
		if levelBlocked(rs, lv.ID) {
			return fail("blockedLevel")
		}
		if creatorBlocked(rs, lv.Creator) {
			return fail("blockedCreator")
		}
	}
	if !privileged {
		if reason := filterReason(rs, lv); reason != "" {
			data["reason"] = reason
			return fail("filtered")
		}
	}

	var res ReqResult
	b.store.UpdateIf(func(q *QueueState) bool {
		if pos := q.findLevel(lv.ID); pos >= 0 {
			if pos == 0 {
				res = fail("isCurrent")
			} else {
				data["pos"] = strconv.Itoa(pos)
				res = fail("duplicate")
			}
			return false
		}
		if !privileged {
			switch {
			case !q.Open:
				res = fail("closed")
				return false
			case q.playedWithin(lv.ID, repeatWindow):
				res = fail("recentlyPlayed")
				return false
			case rs.MaxPerUser > 0 && len(q.userRequests(userKey)) >= rs.MaxPerUser:
				data["count"] = strconv.Itoa(len(q.userRequests(userKey)))
				data["max"] = strconv.Itoa(rs.MaxPerUser)
				res = fail("userLimit")
				return false
			case rs.MaxQueue > 0 && len(q.Queue) >= rs.MaxQueue:
				data["max"] = strconv.Itoa(rs.MaxQueue)
				res = fail("full")
				return false
			}
		}
		r := &Request{
			ID: newID(), Level: *lv, Platform: in.Platform, UserID: in.UserID,
			UserName: firstNonEmpty(in.Name, in.Login), Note: note, AddedAt: time.Now(),
		}
		q.Queue = append(q.Queue, r)
		pos := len(q.Queue)
		data["pos"] = strconv.Itoa(pos)
		res = ReqResult{OK: true, Key: "added", Data: data, Req: r}
		if pos == 1 && q.Current == nil {
			res.Key = "addedFirst"
		}
		return true
	})
	if res.OK {
		b.markRequested(userKey)
		who := firstNonEmpty(in.Name, in.Login, "Streamer")
		if in.Platform == "local" {
			who = "You"
		}
		msg := fmt.Sprintf("%s added \"%s\" by %s (%d) at #%s", who, lv.Name, lv.Creator, lv.ID, data["pos"])
		if note != "" {
			msg += " · note: " + note
		}
		b.logActivity("request", in.Platform, msg)
		b.toast(res.Req)
		b.fireFX("request", "queue")
	}
	return res
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

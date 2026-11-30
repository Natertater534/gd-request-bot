package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

type cmdCtx struct {
	b         *Bot
	m         *ChatMessage
	args      []string
	rest      string
	name      string
	quietMiss bool // an ID spotted inside other text: chat about a level (not found, queued, just played) stays quiet
}

func (c *cmdCtx) reply(key string, data map[string]string) { c.b.replyTo(c.m, key, data) }

func (c *cmdCtx) badArgs(def *CommandDef) {
	c.reply("badArgs", map[string]string{"usage": c.b.Settings().Prefix + def.Name + " " + def.Usage})
}

type CommandDef struct {
	Name    string
	Aliases []string
	Perm    PermLevel
	Usage   string
	Desc    string
	Info    bool // informational: shares a short per-platform cooldown to avoid spam
	Run     func(c *cmdCtx)
}

var commandDefs []*CommandDef

func init() {
	commandDefs = []*CommandDef{
		{Name: "req", Aliases: []string{"r", "request", "add", "join"}, Usage: "<level ID or name> [note]", Desc: "Request a level", Run: cmdReq},
		{Name: "list", Aliases: []string{"l", "q", "queue"}, Usage: "[page]", Desc: "Show the queue", Info: true, Run: cmdList},
		{Name: "pos", Aliases: []string{"p", "position"}, Usage: "[level ID]", Desc: "Your place in the queue", Run: cmdPos},
		{Name: "remove", Aliases: []string{"rm", "oops", "wrongid", "leave"}, Usage: "(mods: #position, level ID or @user)", Desc: "Remove your last request", Run: cmdRemove},
		{Name: "current", Aliases: []string{"np", "level", "nowplaying", "cur"}, Desc: "Show the level being played", Info: true, Run: cmdCurrent},
		{Name: "info", Aliases: []string{"i"}, Usage: "[#position or level ID]", Desc: "Level details", Info: true, Run: cmdInfo},
		{Name: "help", Aliases: []string{"h", "commands", "cmds"}, Desc: "List commands", Info: true, Run: cmdHelp},
		{Name: "next", Aliases: []string{"n", "skip"}, Perm: PermMod, Desc: "Go to the next level", Run: cmdNext},
		{Name: "open", Aliases: []string{}, Perm: PermMod, Desc: "Open requests", Run: cmdOpen},
		{Name: "close", Aliases: []string{}, Perm: PermMod, Desc: "Close requests", Run: cmdClose},
		{Name: "toggle", Aliases: []string{"t"}, Perm: PermMod, Desc: "Open/close requests", Run: cmdToggle},
		{Name: "random", Aliases: []string{"rndm", "randomqueue"}, Perm: PermMod, Desc: "Turn random order on/off", Run: cmdRandom},
		{Name: "clear", Aliases: []string{"purge"}, Perm: PermMod, Desc: "Empty the queue", Run: cmdClear},
		{Name: "swap", Aliases: []string{"sw", "switch"}, Perm: PermMod, Usage: "<#a> <#b>", Desc: "Swap two queue spots", Run: cmdSwap},
		{Name: "move", Aliases: []string{"mv"}, Perm: PermMod, Usage: "<#from> <#to>", Desc: "Move a level to another spot", Run: cmdMove},
		{Name: "top", Aliases: []string{"bump"}, Perm: PermMod, Usage: "<#position or level ID>", Desc: "Move a level to the front", Run: cmdTop},
		{Name: "silent", Aliases: []string{}, Perm: PermMod, Desc: "Stop/start chat replies", Run: cmdSilent},
		{Name: "ban", Aliases: []string{"block"}, Perm: PermMod, Usage: "@user", Desc: "Stop a user from requesting", Run: cmdBan},
		{Name: "unban", Aliases: []string{"unblock"}, Perm: PermMod, Usage: "@user", Desc: "Let a user request again", Run: cmdUnban},
		{Name: "banlevel", Aliases: []string{"blocklevel"}, Perm: PermMod, Usage: "<level ID>", Desc: "Block a level", Run: cmdBanLevel},
		{Name: "unbanlevel", Aliases: []string{"unblocklevel"}, Perm: PermMod, Usage: "<level ID>", Desc: "Unblock a level", Run: cmdUnbanLevel},
	}
}

func findCommandDef(name string) *CommandDef {
	for _, c := range commandDefs {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// resolveCommand finds an enabled command by name or alias using the live settings.
func resolveCommand(set *Settings, word string) *CommandDef {
	word = strings.ToLower(word)
	for _, c := range commandDefs {
		cc := set.Commands[c.Name]
		if cc == nil || !cc.Enabled {
			continue
		}
		if c.Name == word {
			return c
		}
		for _, a := range cc.Aliases {
			if a == word {
				return c
			}
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Info-command spam guard
// ---------------------------------------------------------------------------

var infoCooldown = struct {
	sync.Mutex
	last map[string]time.Time
}{last: map[string]time.Time{}}

func infoAllowed(platform, cmd string) bool {
	infoCooldown.Lock()
	defer infoCooldown.Unlock()
	k := platform + ":" + cmd
	if t, ok := infoCooldown.last[k]; ok && time.Since(t) < 4*time.Second {
		return false
	}
	infoCooldown.last[k] = time.Now()
	return true
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func fmtCount(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	var out []byte
	for i := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, s[i])
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}

func levelData(lv *Level, data map[string]string) map[string]string {
	if data == nil {
		data = map[string]string{}
	}
	data["level"] = lv.Name
	data["creator"] = lv.Creator
	data["id"] = strconv.FormatInt(lv.ID, 10)
	data["difficulty"] = lv.Difficulty
	if lv.Stars > 0 {
		data["stars"] = fmt.Sprintf(" %d★", lv.Stars)
	} else {
		data["stars"] = ""
	}
	data["length"] = lv.Length
	if lv.SongAuthor != "" {
		data["song"] = lv.Song + " by " + lv.SongAuthor
	} else {
		data["song"] = lv.Song
	}
	data["downloads"] = fmtCount(lv.Downloads)
	data["likes"] = fmtCount(lv.Likes)
	return data
}

func requesterLabel(r *Request) string {
	if r.Platform == "local" || r.UserName == "" {
		return "the streamer"
	}
	return "@" + strings.TrimPrefix(r.UserName, "@")
}

func requestData(r *Request, data map[string]string) map[string]string {
	data = levelData(&r.Level, data)
	data["requester"] = requesterLabel(r)
	data["note"] = r.Note
	return data
}

// parsePosition reads "#3" or "3" (1-based). ok=false when it isn't a position.
func parsePosition(s string) (int, bool) {
	s = strings.TrimSpace(s)
	explicit := strings.HasPrefix(s, "#")
	s = strings.TrimPrefix(s, "#")
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return 0, false
	}
	if !explicit && n >= 1000 { // big numbers are level IDs
		return 0, false
	}
	return n, true
}

// queueIndex resolves "#3", "3" (a position that exists) or a level ID to a
// 0-based queue index. Returns -1 when nothing matches.
func queueIndex(q *QueueState, arg string) int {
	if p, ok := parsePosition(arg); ok && (strings.HasPrefix(strings.TrimSpace(arg), "#") || p <= len(q.Queue)) {
		if p <= len(q.Queue) {
			return p - 1
		}
		return -1
	}
	if id := extractLevelID(arg); id > 0 {
		for i, r := range q.Queue {
			if r.Level.ID == id {
				return i
			}
		}
	}
	return -1
}

func chatLimit(platform string) int {
	if platform == "youtube" {
		return 195
	}
	return 480
}

// fitList joins items until the rendered text would exceed budget.
func fitList(items []string, budget int) string {
	var b strings.Builder
	for i, it := range items {
		sep := ""
		if i > 0 {
			sep = ", "
		}
		more := fmt.Sprintf(" … +%d more", len(items)-i)
		if b.Len()+len(sep)+len(it)+len(more) > budget && i > 0 {
			b.WriteString(more)
			return b.String()
		}
		b.WriteString(sep + it)
	}
	return b.String()
}

// ---------------------------------------------------------------------------
// Everyone
// ---------------------------------------------------------------------------

func cmdReq(c *cmdCtx) {
	if strings.TrimSpace(c.rest) == "" {
		c.reply("usage", nil)
		return
	}
	res := c.b.submitRequest(context.Background(), ReqInput{
		Platform: c.m.Platform, UserID: c.m.UserID, Login: c.m.Login, Name: c.m.Name,
		Perm: c.m.Perm(), Query: c.rest,
	})
	if !res.OK && c.m.Platform != "local" && !(c.quietMiss && res.Key == "notFound") {
		if why := skipReason(res); why != "" {
			c.b.logActivity("skip", c.m.Platform, fmt.Sprintf("Not added: %s from %s. Reason: %s.", res.Data["query"], firstNonEmpty(c.m.Name, c.m.Login), why))
		}
	}
	if c.quietMiss && (res.Key == "notFound" || res.Key == "isCurrent" || res.Key == "duplicate" || res.Key == "recentlyPlayed") {
		return
	}
	c.reply(res.Key, res.Data)
}

// skipReason puts a refused request in plain words for the dashboard's Activity
// box, so "why didn't that ID go in?" always has an answer on screen, even when
// the bot can't reply in chat.
func skipReason(res ReqResult) string {
	d := res.Data
	switch res.Key {
	case "closed":
		return "requests are closed"
	case "full":
		return "the queue is full (max " + d["max"] + ")"
	case "userLimit":
		return "they already have " + d["count"] + " in the queue (max " + d["max"] + " per person)"
	case "cooldown":
		return "they have to wait " + d["seconds"] + "s before requesting again"
	case "notAllowed":
		return "only " + d["who"] + " can request right now"
	case "duplicate":
		return "it's already in the queue at #" + d["pos"]
	case "isCurrent":
		return "it's the level being played right now"
	case "recentlyPlayed":
		return "it was already played recently"
	case "blockedUser":
		return "they are banned from requesting"
	case "blockedLevel":
		return "that level is blocked"
	case "blockedCreator":
		return "levels by " + d["creator"] + " are blocked"
	case "filtered":
		return d["reason"]
	case "notFound":
		return "no level matches it"
	case "gdDown":
		return "the GD servers didn't answer"
	}
	return ""
}

func cmdList(c *cmdCtx) {
	if c.m.Perm() < PermMod && !infoAllowed(c.m.Platform, "list") {
		return
	}
	page := 1
	if len(c.args) > 0 {
		if n, err := strconv.Atoi(strings.TrimPrefix(c.args[0], "#")); err == nil && n > 0 {
			page = n
		}
	}
	var items []string
	var count int
	random := false
	c.b.store.View(func(q *QueueState) {
		count = len(q.Queue)
		random = q.Random
		const per = 10
		start := (page - 1) * per
		for i := start; i < len(q.Queue) && i < start+per; i++ {
			r := q.Queue[i]
			items = append(items, fmt.Sprintf("%d. %s (%d)", i+1, r.Level.Name, r.Level.ID))
		}
	})
	if count == 0 {
		c.reply("listEmpty", nil)
		return
	}
	if len(items) == 0 {
		c.reply("badArgs", map[string]string{"usage": fmt.Sprintf("%slist [page], there are %d levels", c.b.Settings().Prefix, count)})
		return
	}
	tpl := c.b.Settings().Messages["list"]
	overhead := len(renderTemplate(tpl, map[string]string{"count": strconv.Itoa(count), "list": ""}))
	list := fitList(items, chatLimit(c.m.Platform)-overhead-12)
	if random {
		list += " (random order)"
	}
	c.reply("list", map[string]string{"count": strconv.Itoa(count), "list": list})
}

func cmdCurrent(c *cmdCtx) {
	if c.m.Perm() < PermMod && !infoAllowed(c.m.Platform, "current") {
		return
	}
	var cur *Request
	c.b.store.View(func(q *QueueState) {
		if q.Current != nil {
			cp := *q.Current
			cur = &cp
		}
	})
	if cur == nil {
		c.reply("noCurrent", nil)
		return
	}
	c.reply("current", requestData(cur, nil))
}

func cmdPos(c *cmdCtx) {
	key := c.m.userKey()
	data := map[string]string{}
	var found []string
	var single *Request
	var singlePos, count int
	byLevel := int64(0)
	if len(c.args) > 0 {
		byLevel = extractLevelID(c.args[0])
	}
	c.b.store.View(func(q *QueueState) {
		count = len(q.Queue)
		for i, r := range q.Queue {
			match := r.userKey() == key
			if byLevel > 0 {
				match = r.Level.ID == byLevel
			}
			if match {
				found = append(found, fmt.Sprintf("\"%s\" #%d", r.Level.Name, i+1))
				if single == nil {
					cp := *r
					single = &cp
					singlePos = i + 1
				}
			}
		}
	})
	switch {
	case len(found) == 0 && byLevel > 0:
		c.reply("notInQueue", nil)
	case len(found) == 0:
		c.reply("posNone", nil)
	case len(found) == 1:
		data = requestData(single, data)
		data["pos"] = strconv.Itoa(singlePos)
		data["count"] = strconv.Itoa(count)
		c.reply("pos", data)
	default:
		data["list"] = fitList(found, chatLimit(c.m.Platform)-60)
		c.reply("posMany", data)
	}
}

func cmdRemove(c *cmdCtx) {
	var removed *Request
	privileged := c.m.Perm() >= PermMod
	arg := ""
	if len(c.args) > 0 {
		arg = c.args[0]
	}
	notFound := false
	c.b.store.UpdateIf(func(q *QueueState) bool {
		target := -1
		switch {
		case privileged && strings.HasPrefix(arg, "@"):
			name := strings.ToLower(strings.TrimPrefix(arg, "@"))
			for i := len(q.Queue) - 1; i >= 0; i-- {
				r := q.Queue[i]
				if strings.EqualFold(strings.TrimPrefix(r.UserName, "@"), name) {
					target = i
					break
				}
			}
		case privileged && arg != "":
			target = queueIndex(q, arg)
		default:
			idx := q.userRequests(c.m.userKey())
			if len(idx) > 0 {
				// "last" = most recently added of theirs
				best := idx[0]
				for _, i := range idx {
					if q.Queue[i].AddedAt.After(q.Queue[best].AddedAt) {
						best = i
					}
				}
				target = best
			}
		}
		if target < 0 {
			notFound = true
			return false
		}
		removed = q.Queue[target]
		q.Queue = append(q.Queue[:target], q.Queue[target+1:]...)
		return true
	})
	if notFound || removed == nil {
		if privileged && arg != "" {
			c.reply("notInQueue", nil)
		} else {
			c.reply("posNone", nil)
		}
		return
	}
	c.b.logActivity("action", c.m.Platform, fmt.Sprintf("%s removed \"%s\" (%d)", c.m.Name, removed.Level.Name, removed.Level.ID))
	c.reply("removed", levelData(&removed.Level, nil))
}

func cmdInfo(c *cmdCtx) {
	if c.m.Perm() < PermMod && !infoAllowed(c.m.Platform, "info") {
		return
	}
	var lv *Level
	if len(c.args) == 0 {
		c.b.store.View(func(q *QueueState) {
			if q.Current != nil {
				l := q.Current.Level
				lv = &l
			}
		})
		if lv == nil {
			c.reply("noCurrent", nil)
			return
		}
	} else {
		c.b.store.View(func(q *QueueState) {
			if i := queueIndex(q, c.args[0]); i >= 0 {
				l := q.Queue[i].Level
				lv = &l
			}
		})
	}
	if lv != nil {
		c.reply("info", levelData(lv, nil))
		return
	}
	if strings.HasPrefix(c.args[0], "#") {
		c.reply("notInQueue", nil)
		return
	}
	if id := extractLevelID(c.args[0]); id > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		l, err := c.b.gd.LookupID(ctx, id)
		if err != nil {
			if err == ErrLevelNotFound {
				c.reply("notFound", map[string]string{"query": c.args[0]})
			} else {
				c.reply("gdDown", nil)
			}
			return
		}
		c.reply("info", levelData(l, nil))
		return
	}
	c.badArgs(findCommandDef("info"))
}

func cmdHelp(c *cmdCtx) {
	if c.m.Perm() < PermMod && !infoAllowed(c.m.Platform, "help") {
		return
	}
	set := c.b.Settings()
	var parts []string
	for _, d := range commandDefs {
		cc := set.Commands[d.Name]
		if cc == nil || !cc.Enabled || d.Perm > c.m.Perm() {
			continue
		}
		if d.Perm >= PermMod && c.m.Perm() < PermMod {
			continue
		}
		s := set.Prefix + d.Name
		if d.Name == "req" {
			s += " <ID or name>"
			if set.AutoDetectIDs {
				s = "type a level ID (or " + s + ")"
			}
		}
		parts = append(parts, s)
	}
	c.reply("help", map[string]string{"commands": fitList(parts, chatLimit(c.m.Platform)-30)})
}

// ---------------------------------------------------------------------------
// Mods
// ---------------------------------------------------------------------------

func cmdNext(c *cmdCtx)   { c.b.actNext(c.m.Platform, c.m.Name) }
func cmdOpen(c *cmdCtx)   { c.b.setOpen(true, c.m.Name) }
func cmdClose(c *cmdCtx)  { c.b.setOpen(false, c.m.Name) }
func cmdToggle(c *cmdCtx) { c.b.setOpen(!c.b.isOpen(), c.m.Name) }
func cmdRandom(c *cmdCtx) { c.b.setRandom(!c.b.isRandom(), c.m.Name) }
func cmdSilent(c *cmdCtx) { c.b.setSilent(!c.b.isSilent(), c.m.Name) }
func cmdClear(c *cmdCtx)  { c.b.actClear(c.m.Name) }

func cmdSwap(c *cmdCtx) {
	def := findCommandDef("swap")
	if len(c.args) < 2 {
		c.badArgs(def)
		return
	}
	a, ok1 := parsePosition(c.args[0])
	b, ok2 := parsePosition(c.args[1])
	if !ok1 || !ok2 {
		c.badArgs(def)
		return
	}
	ok := false
	c.b.store.UpdateIf(func(q *QueueState) bool {
		ok = q.swap(a-1, b-1)
		return ok
	})
	if !ok {
		c.reply("notInQueue", nil)
		return
	}
	c.reply("swapped", map[string]string{"a": strconv.Itoa(a), "b": strconv.Itoa(b)})
}

func cmdMove(c *cmdCtx) {
	def := findCommandDef("move")
	if len(c.args) < 2 {
		c.badArgs(def)
		return
	}
	from, ok1 := parsePosition(c.args[0])
	to, ok2 := parsePosition(c.args[1])
	if !ok1 || !ok2 {
		c.badArgs(def)
		return
	}
	c.moveTo(from, to)
}

func cmdTop(c *cmdCtx) {
	def := findCommandDef("top")
	if len(c.args) < 1 {
		c.badArgs(def)
		return
	}
	pos := -1
	c.b.store.View(func(q *QueueState) { pos = queueIndex(q, c.args[0]) + 1 })
	if pos <= 0 {
		c.reply("notInQueue", nil)
		return
	}
	c.moveTo(pos, 1)
}

func (c *cmdCtx) moveTo(from, to int) {
	var moved *Request
	c.b.store.UpdateIf(func(q *QueueState) bool {
		if from < 1 || from > len(q.Queue) {
			return false
		}
		r := q.Queue[from-1]
		if !q.move(r.ID, to-1) {
			return false
		}
		cp := *r
		moved = &cp
		if to > len(q.Queue) {
			to = len(q.Queue)
		}
		return true
	})
	if moved == nil {
		c.reply("notInQueue", nil)
		return
	}
	data := levelData(&moved.Level, nil)
	data["pos"] = strconv.Itoa(to)
	c.reply("moved", data)
}

func cmdBan(c *cmdCtx) {
	if len(c.args) < 1 {
		c.badArgs(findCommandDef("ban"))
		return
	}
	name := strings.TrimPrefix(c.args[0], "@")
	u := c.b.blockUser(c.m.Platform, "", name, c.m.Name)
	c.reply("banned", map[string]string{"target": "@" + u.Name})
}

func cmdUnban(c *cmdCtx) {
	if len(c.args) < 1 {
		c.badArgs(findCommandDef("unban"))
		return
	}
	name := strings.TrimPrefix(c.args[0], "@")
	c.b.unblockUser(c.m.Platform, name, c.m.Name)
	c.reply("unbanned", map[string]string{"target": "@" + name})
}

func cmdBanLevel(c *cmdCtx) {
	id := int64(0)
	if len(c.args) > 0 {
		id = extractLevelID(c.args[0])
	}
	if id <= 0 {
		c.badArgs(findCommandDef("banlevel"))
		return
	}
	c.b.blockLevel(id, c.m.Name)
	c.reply("levelBanned", map[string]string{"id": strconv.FormatInt(id, 10)})
}

func cmdUnbanLevel(c *cmdCtx) {
	id := int64(0)
	if len(c.args) > 0 {
		id = extractLevelID(c.args[0])
	}
	if id <= 0 {
		c.badArgs(findCommandDef("unbanlevel"))
		return
	}
	c.b.unblockLevel(id, c.m.Name)
	c.reply("levelUnbanned", map[string]string{"id": strconv.FormatInt(id, 10)})
}

package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

//go:embed web
var webFS embed.FS

// ---------------------------------------------------------------------------
// Server-sent events hub
// ---------------------------------------------------------------------------

// hubMsg is one event on its way to the pages: its name and its JSON.
type hubMsg struct {
	event string
	data  []byte
}

type sseClient struct {
	ch      chan hubMsg
	overlay bool
}

type Hub struct {
	mu      sync.Mutex
	clients map[*sseClient]struct{}
}

func NewHub() *Hub { return &Hub{clients: map[*sseClient]struct{}{}} }

func (h *Hub) Broadcast(event string, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	msg := hubMsg{event, b}
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		if c.overlay && (event == "chat" || event == "activity") {
			continue
		}
		select {
		case c.ch <- msg:
		default: // slow client; it'll catch up on the next state event
		}
	}
}

func (h *Hub) add(overlay bool) *sseClient {
	c := &sseClient{ch: make(chan hubMsg, 256), overlay: overlay}
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
	return c
}

func (h *Hub) remove(c *sseClient) {
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
}

// ---------------------------------------------------------------------------
// HTTP server
// ---------------------------------------------------------------------------

type Server struct {
	b   *Bot
	mux *http.ServeMux
}

func NewServer(b *Bot) *Server {
	s := &Server{b: b, mux: http.NewServeMux()}
	static, _ := fs.Sub(webFS, "web")
	fileServer := http.FileServer(http.FS(static))

	s.mux.HandleFunc("GET /{$}", s.handleIndex)
	s.mux.HandleFunc("GET /overlay", s.serveFile("overlay.html"))
	s.mux.HandleFunc("GET /overlay/{el}", s.handleSessionOverlay)
	s.mux.HandleFunc("GET /overlay/t/{id}", s.serveFile("session.html")) // a custom timer frame
	s.mux.HandleFunc("GET /difficulty/{key}", s.handleFace)
	s.mux.HandleFunc("GET /sounds/{name}", s.handleSoundFile)
	s.mux.HandleFunc("POST /api/sounds/{name}", s.handleSoundUpload)
	s.mux.HandleFunc("DELETE /api/sounds/{name}", s.handleSoundDelete)
	s.mux.HandleFunc("POST /api/difficulty/{key}", s.handleFaceUpload)
	s.mux.HandleFunc("DELETE /api/difficulty/{key}", s.handleFaceDelete)
	s.mux.HandleFunc("POST /api/effects", s.handleEffects)
	s.mux.HandleFunc("POST /api/overlay/seen", s.handleOverlaySeen)
	s.mux.Handle("GET /assets/", noCache(fileServer))
	s.mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/assets/icon.svg", http.StatusFound)
	})
	s.mux.HandleFunc("GET /api/ping", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]string{"app": "gdrequestbot", "version": b.version})
	})
	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/events", s.handleEvents)
	s.mux.HandleFunc("GET /api/ws", s.handleWS)
	s.mux.HandleFunc("POST /api/action", s.handleAction)
	s.mux.HandleFunc("POST /api/settings", s.handleSettings)
	s.mux.HandleFunc("POST /api/check-gd", s.handleCheckGD)
	s.mux.HandleFunc("POST /api/update/check", s.handleUpdateCheck)
	s.mux.HandleFunc("POST /api/update/install", s.handleUpdateInstall)
	s.mux.HandleFunc("POST /api/update/dismiss", s.handleUpdateDismiss)
	s.mux.HandleFunc("GET /auth/twitch/start", s.handleTwitchStart)
	s.mux.HandleFunc("GET /auth/twitch/callback", s.handleTwitchCallback)
	s.mux.HandleFunc("POST /api/twitch/logout", func(w http.ResponseWriter, r *http.Request) {
		b.twitchLogout()
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	s.mux.HandleFunc("GET /auth/youtube/start", s.handleYouTubeStart)
	s.mux.HandleFunc("POST /api/youtube/logout", func(w http.ResponseWriter, r *http.Request) {
		b.youtubeLogout()
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	if os.Getenv("GDRB_TEST") == "1" {
		s.mux.HandleFunc("GET /api/test/native", func(w http.ResponseWriter, r *http.Request) {
			if d, ok := b.native.(interface{ debug() map[string]any }); ok {
				writeJSON(w, 200, d.debug())
				return
			}
			writeJSON(w, 404, nil)
		})
		s.mux.HandleFunc("POST /api/test/chat", func(w http.ResponseWriter, r *http.Request) {
			var m ChatMessage
			if json.NewDecoder(r.Body).Decode(&m) == nil {
				b.onChat(&m)
			}
			writeJSON(w, 200, map[string]any{"ok": true})
		})
	}
	return s
}

func noCache(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		h.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// ServeHTTP adds the local-only protections in front of every route.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !s.hostAllowed(r.Host) {
		http.Error(w, "Forbidden host", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		// Custom header forces a CORS preflight, which we never approve, so other
		// websites can't drive the bot from your browser.
		if r.Header.Get("X-GDRB") != "1" {
			http.Error(w, "Missing header", http.StatusForbidden)
			return
		}
		if o := r.Header.Get("Origin"); o != "" {
			u, err := url.Parse(o)
			if err != nil || !s.hostAllowed(u.Host) {
				http.Error(w, "Forbidden origin", http.StatusForbidden)
				return
			}
		}
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	s.mux.ServeHTTP(w, r)
}

func (s *Server) hostAllowed(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(strings.ToLower(host), "[]")
	switch host {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	if strings.HasSuffix(host, ".localhost") {
		return true
	}
	// LAN mode: allow IP-literal hosts (DNS rebinding needs a hostname, so this stays safe).
	if s.b.Settings().AllowLAN && net.ParseIP(host) != nil {
		return true
	}
	return false
}

func (s *Server) serveFile(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b, err := webFS.ReadFile("web/" + name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(b)
	}
}

// handleSessionOverlay serves the session frames. An overlay that no longer
// exists (an OBS source still pointing at one from an older version) gets an
// empty see-through page: an error page would show up as text on stream.
func (s *Server) handleSessionOverlay(w http.ResponseWriter, r *http.Request) {
	switch r.PathValue("el") {
	case "timer", "completed", "lives":
		s.serveFile("session.html")(w, r)
	default:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write([]byte("<!doctype html><title>GD Request Bot</title><!-- There is no overlay at this address (anymore). The ones that exist are listed on the dashboard. --><body style=\"background:transparent\"></body>"))
	}
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	// Google sends the YouTube sign-in result back to "/".
	if q.Get("state") != "" && (q.Get("code") != "" || q.Get("error") != "") {
		s.handleYouTubeCallback(w, r)
		return
	}
	s.serveFile("index.html")(w, r)
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	act, chat := s.b.recentFeeds()
	writeJSON(w, 200, map[string]any{"snapshot": s.b.snapshot(), "activity": act, "chat": chat})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	c := s.b.hub.add(r.URL.Query().Get("overlay") == "1")
	defer s.b.hub.remove(c)
	snap, _ := json.Marshal(s.b.snapshot())
	fmt.Fprintf(w, "retry: 2000\nevent: state\ndata: %s\n\n", snap)
	fl.Flush()
	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.b.ctx.Done(): // the bot is stopping (or restarting into a new version)
			return
		case msg := <-c.ch:
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", msg.event, msg.data); err != nil {
				return
			}
			fl.Flush()
		case <-heartbeat.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			fl.Flush()
		}
	}
}

// handleWS is the same live feed as handleEvents, over a WebSocket. Overlays use
// this one: a browser (and OBS, for all its Browser Sources together) allows only
// six ordinary connections to the bot at a time, and a page streaming events
// holds one for good, so a seventh overlay would never even load. WebSockets
// are counted separately. Each message is {"event": "...", "data": ...}.
func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	up := websocket.Upgrader{
		// A WebSocket isn't covered by the browser's same-origin rule, so check
		// who is asking: only the bot's own pages may listen in.
		CheckOrigin: func(r *http.Request) bool {
			o := r.Header.Get("Origin")
			if o == "" {
				return true // not a web page (a script, a test)
			}
			u, err := url.Parse(o)
			return err == nil && s.hostAllowed(u.Host)
		},
	}
	conn, err := up.Upgrade(w, r, nil)
	if err != nil {
		return // Upgrade already answered
	}
	defer conn.Close()
	c := s.b.hub.add(r.URL.Query().Get("overlay") == "1")
	defer s.b.hub.remove(c)
	send := func(m hubMsg) error {
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		buf := make([]byte, 0, len(m.data)+len(m.event)+24)
		buf = append(buf, `{"event":"`...)
		buf = append(buf, m.event...)
		buf = append(buf, `","data":`...)
		buf = append(buf, m.data...)
		buf = append(buf, '}')
		return conn.WriteMessage(websocket.TextMessage, buf)
	}
	snap, _ := json.Marshal(s.b.snapshot())
	if send(hubMsg{"state", snap}) != nil {
		return
	}
	gone := make(chan struct{})
	go func() { // pages never send anything; reading is how a closed connection is noticed
		defer close(gone)
		conn.SetReadLimit(4096)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-gone:
			return
		case <-s.b.ctx.Done():
			return
		case msg := <-c.ch:
			if send(msg) != nil {
				return
			}
		case <-ping.C:
			if conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)) != nil {
				return
			}
		}
	}
}

type actionReq struct {
	Action   string `json:"action"`
	ID       string `json:"id"`
	Query    string `json:"query"`
	To       int    `json:"to"`
	Value    bool   `json:"value"`
	Platform string `json:"platform"`
	Name     string `json:"name"`
	UserID   string `json:"userId"`
	LevelID  int64  `json:"levelId"`
	Text     string `json:"text"`
	Delay    int    `json:"delay"`
}

func (s *Server) handleAction(w http.ResponseWriter, r *http.Request) {
	var a actionReq
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&a); err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "message": "bad request"})
		return
	}
	b := s.b
	ok := func(msg string) { writeJSON(w, 200, map[string]any{"ok": true, "message": msg}) }
	fail := func(msg string) { writeJSON(w, 200, map[string]any{"ok": false, "message": msg}) }

	switch a.Action {
	case "sessionStart", "sessionPause", "sessionResetTimer", "sessionNew", "completedAdd", "completedSet", "livesAdd", "livesSet", "markDone":
		ok(b.sessionAction(a))
	case "timerAdd", "timerDelete", "timerStart", "timerPause", "timerReset", "timerAddTime", "timerSet":
		if msg, bad := b.timerAction(a); bad != "" {
			fail(bad)
		} else {
			ok(msg)
		}
	case "fxFire": // Effects page: ID = the moment, Name = the element to pop, Text = settings to try (optional)
		ok(b.fxFire(a))
	case "next":
		if n := b.actNext("local", "You"); n != nil {
			ok(fmt.Sprintf("Now playing %s (%d)", n.Level.Name, n.Level.ID))
		} else {
			ok("The queue is empty")
		}
	case "prev":
		if p := b.actPrev("You"); p != nil {
			ok(fmt.Sprintf("Back to %s (%d)", p.Level.Name, p.Level.ID))
		} else {
			fail("Nothing has been played yet")
		}
	case "play":
		if p := b.actPlay(a.ID, "You"); p != nil {
			ok(fmt.Sprintf("Now playing %s (%d)", p.Level.Name, p.Level.ID))
		} else {
			fail("That level isn't in the queue anymore")
		}
	case "remove":
		if rm := b.actRemove(a.ID, "You"); rm != nil {
			ok("Removed " + rm.Level.Name)
		} else {
			fail("That level isn't in the queue anymore")
		}
	case "move":
		moved := b.store.UpdateIf(func(q *QueueState) bool { return q.move(a.ID, a.To) })
		if moved {
			ok("")
		} else {
			fail("That level isn't in the queue anymore")
		}
	case "requeue":
		var found *Request
		b.store.UpdateIf(func(q *QueueState) bool {
			for _, h := range q.History {
				if h.ID == a.ID {
					if q.findLevel(h.Level.ID) >= 0 {
						return false
					}
					cp := *h
					cp.ID = newID()
					cp.AddedAt = time.Now()
					cp.StartedAt = time.Time{}
					q.Queue = append(q.Queue, &cp)
					found = &cp
					return true
				}
			}
			return false
		})
		if found != nil {
			ok("Added " + found.Level.Name + " back to the queue")
		} else {
			fail("It's already queued or no longer in history")
		}
	case "clear":
		n := b.actClear("You")
		ok(fmt.Sprintf("Cleared %d levels", n))
	case "clearHistory":
		b.store.Update(func(q *QueueState) { q.History = nil })
		b.logActivity("action", "local", "You cleared the play history")
		ok("History cleared")
	case "shuffle":
		b.store.Update(func(q *QueueState) { q.shuffle() })
		b.logActivity("action", "local", "You shuffled the queue")
		ok("Shuffled")
	case "open":
		b.setOpen(a.Value, "You")
		ok("")
	case "random":
		b.setRandom(a.Value, "You")
		ok("")
	case "silent":
		b.setSilent(a.Value, "You")
		ok("")
	case "add":
		if strings.TrimSpace(a.Query) == "" {
			fail("Type a level ID or name")
			return
		}
		res := b.submitRequest(r.Context(), ReqInput{Platform: "local", UserID: "streamer", Name: "", Perm: PermBroadcaster, Query: a.Query})
		res.Data["user"] = ""
		msg := strings.TrimSpace(b.render(res.Key, res.Data))
		if res.OK {
			ok(fmt.Sprintf("Added %s by %s (%d) at #%s", res.Req.Level.Name, res.Req.Level.Creator, res.Req.Level.ID, res.Data["pos"]))
		} else {
			fail(msg)
		}
	case "blockUser":
		if strings.TrimSpace(a.Name) == "" && a.UserID == "" {
			fail("No user given")
			return
		}
		pl := a.Platform
		if pl != "youtube" {
			pl = "twitch"
		}
		u := b.blockUser(pl, a.UserID, a.Name, "You")
		removed := 0
		b.store.UpdateIf(func(q *QueueState) bool {
			var keep []*Request
			for _, r := range q.Queue {
				if u.matches(r.Platform, r.UserID, r.UserName, r.UserName) {
					removed++
					continue
				}
				keep = append(keep, r)
			}
			q.Queue = keep
			return removed > 0
		})
		ok(fmt.Sprintf("%s can't request anymore (removed %d of their levels)", u.Name, removed))
	case "unblockUser":
		b.unblockUser(a.Platform, a.Name, "You")
		ok("")
	case "blockLevel":
		if a.LevelID <= 0 {
			fail("No level ID")
			return
		}
		b.blockLevel(a.LevelID, "You")
		ok(fmt.Sprintf("Blocked level %d", a.LevelID))
	case "unblockLevel":
		b.unblockLevel(a.LevelID, "You")
		ok("")
	case "blockCreator":
		b.blockCreator(a.Name, "You")
		ok("Blocked levels by " + a.Name)
	case "unblockCreator":
		_ = b.UpdateSettings(func(st *Settings) {
			var keep []string
			for _, c := range st.Requests.BlockedCreators {
				if !strings.EqualFold(c, a.Name) {
					keep = append(keep, c)
				}
			}
			st.Requests.BlockedCreators = keep
		})
		ok("")
	case "copy":
		if b.copyToClipboard(a.Text) {
			ok("Copied " + a.Text)
		} else {
			fail("Couldn't copy to the clipboard")
		}
	case "typeId":
		cur := b.currentRequest()
		if cur == nil {
			fail("Nothing is being played right now")
			return
		}
		delay := a.Delay
		if delay < 0 || delay > 10 {
			delay = 3
		}
		go func() { _ = b.typeCurrentID(time.Duration(delay) * time.Second) }()
		ok(fmt.Sprintf("Typing %d in %d seconds: click GD's search box now", cur.Level.ID, delay))
	case "say":
		text := strings.TrimSpace(a.Text)
		if text == "" {
			fail("Nothing to say")
			return
		}
		b.announceRaw(text)
		ok("Sent")
	default:
		fail("Unknown action")
	}
}

type settingsReq struct {
	Settings           Settings `json:"settings"`
	TwitchClientSecret string   `json:"twitchClientSecret"`
	YouTubeSecret      string   `json:"youtubeClientSecret"`
	ClearTwitchSecret  bool     `json:"clearTwitchSecret"`
	ClearYouTubeSecret bool     `json:"clearYoutubeSecret"`
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	var req settingsReq
	// What the page doesn't mention stays as it is. After an update a dashboard that was
	// left open still runs the old version's page, which has never heard of the newer
	// settings: saving from it must not switch them all off.
	req.Settings = s.b.Settings()
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "message": "Couldn't read the settings: " + err.Error()})
		return
	}
	old := s.b.Settings()
	err := s.b.UpdateSettings(func(st *Settings) {
		twSecret, ytSecret := st.Twitch.ClientSecret, st.YouTube.ClientSecret
		effects := st.Effects
		*st = req.Settings
		st.Effects = effects // the Effects page saves itself (POST /api/effects); a Settings draft may hold an older copy
		st.Twitch.ClientSecret, st.YouTube.ClientSecret = twSecret, ytSecret
		if v := strings.TrimSpace(req.TwitchClientSecret); v != "" {
			st.Twitch.ClientSecret = v
		}
		if v := strings.TrimSpace(req.YouTubeSecret); v != "" {
			st.YouTube.ClientSecret = v
		}
		if req.ClearTwitchSecret {
			st.Twitch.ClientSecret = ""
		}
		if req.ClearYouTubeSecret {
			st.YouTube.ClientSecret = ""
		}
	})
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "message": "Saved, but writing settings.json failed: " + err.Error()})
		return
	}
	nw := s.b.Settings()
	restart := old.Port != nw.Port || old.AllowLAN != nw.AllowLAN
	msg := "Settings saved"
	if restart {
		msg = "Saved. Restart the bot for the new port/network setting to apply."
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": msg, "restartNeeded": restart})
}

func (s *Server) handleCheckGD(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Query string `json:"query"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body)
	q := strings.TrimSpace(body.Query)
	if q == "" {
		q = "128"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	var lv *Level
	var err error
	if id := extractLevelID(q); id > 0 {
		lv, err = s.b.gd.LookupID(ctx, id)
	} else {
		lv, err = s.b.gd.LookupName(ctx, q)
	}
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "message": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "level": lv})
}

func redirectWithMsg(w http.ResponseWriter, r *http.Request, ok bool, msg string) {
	q := url.Values{"auth": {map[bool]string{true: "ok", false: "error"}[ok]}, "msg": {msg}}
	http.Redirect(w, r, "/?"+q.Encode()+"#settings", http.StatusFound)
}

func (s *Server) handleTwitchStart(w http.ResponseWriter, r *http.Request) {
	u, err := s.b.twitchAuthURL()
	if err != nil {
		redirectWithMsg(w, r, false, err.Error())
		return
	}
	http.Redirect(w, r, u, http.StatusFound)
}

func (s *Server) handleTwitchCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		desc := q.Get("error_description")
		if e == "access_denied" {
			desc = "You cancelled the Twitch login."
		}
		redirectWithMsg(w, r, false, firstNonEmpty(desc, e))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	login, err := s.b.twitchFinishAuth(ctx, q.Get("code"), q.Get("state"))
	if err != nil {
		redirectWithMsg(w, r, false, err.Error())
		return
	}
	redirectWithMsg(w, r, true, "Logged in to Twitch as "+login+". The bot can reply in chat now.")
}

func (s *Server) handleYouTubeStart(w http.ResponseWriter, r *http.Request) {
	u, err := s.b.youtubeAuthURL()
	if err != nil {
		redirectWithMsg(w, r, false, err.Error())
		return
	}
	http.Redirect(w, r, u, http.StatusFound)
}

func (s *Server) handleYouTubeCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		msg := e
		if e == "access_denied" {
			msg = "You cancelled the Google sign-in."
		}
		redirectWithMsg(w, r, false, msg)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	title, err := s.b.youtubeFinishAuth(ctx, q.Get("code"), q.Get("state"))
	if err != nil {
		redirectWithMsg(w, r, false, err.Error())
		return
	}
	who := ""
	if title != "" {
		who = " as " + title
	}
	redirectWithMsg(w, r, true, "Signed in to YouTube"+who+". The bot can reply in YouTube chat while you're live.")
}

// listen opens the dashboard port on loopback (or all interfaces in LAN mode).
func listen(set Settings) ([]net.Listener, error) {
	port := strconv.Itoa(set.Port)
	if set.AllowLAN {
		ln, err := net.Listen("tcp", ":"+port)
		if err != nil {
			return nil, err
		}
		return []net.Listener{ln}, nil
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:"+port)
	if err != nil {
		return nil, err
	}
	lns := []net.Listener{ln}
	if ln6, err := net.Listen("tcp6", "[::1]:"+port); err == nil {
		lns = append(lns, ln6)
	}
	return lns, nil
}

func isAddrInUse(err error) bool {
	var op *net.OpError
	if errors.As(err, &op) {
		msg := strings.ToLower(op.Err.Error())
		return strings.Contains(msg, "address already in use") || strings.Contains(msg, "only one usage of each socket address") || strings.Contains(msg, "bind")
	}
	return false
}

// Command mock fakes the GD servers, Twitch IRC + OAuth, YouTube live chat,
// Google OAuth/YouTube API and the bot's GitHub releases, so the bot can be
// tested end to end offline.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

var levels = map[string]string{
	"10565740":  `1:10565740:2:Bloodbath:5:3:6:503085:8:10:9:50:10:43712345:12:0:13:21:14:1612345:17:1:43:6:25::18:10:19:1:42:1:45:24785:3:V2hhdHMgdXAgZ3V5cyBpdHMgUmlvdA==:15:3:30:0:31:0:37:3:38:1:39:10:35:467339:57:0#503085:Riot:37415#1~|~467339~|~2~|~At the Speed of Light~|~3~|~1234~|~4~|~Dimrain47~|~5~|~9.56~|~6~|~~|~10~|~https%3A%2F%2Faudio.ngfiles.com%2F467000%2F467339.mp3~|~7~|~~|~8~|~1#1:0:10#abc`,
	"128":       `1:128:2:1st level:5:1:6:4170:8:10:9:20:10:3283234:12:0:13:1:14:2400:17::43:0:25::18:0:19:0:42:0:45:0:15:0:30:0:31:0:37:0:38:0:35:0#4170:RobTop:71#:#1:0:10#h`,
	"44062068":  `1:44062068:2:Acu:5:4:6:9002:8:10:9:50:10:9123456:12:0:13:21:14:612345:17:1:43:6:25::18:10:19:1:42:2:15:3:35:0:12:19#9002:neigefeu:9003#:#1:0:10#h`,
	"86407629":  `1:86407629:2:Tidal Wave:5:2:6:7001:8:10:9:50:10:7123456:12:0:13:22:14:512345:17:1:43:6:25::18:10:19:1:42:3:15:3:35:0:12:20#7001:OniLink:7002#:#1:0:10#h`,
	"5555":      `1:5555:2:Cozy Steps:5:1:6:42:8:10:9:10:10:1500:12:4:13:22:14:120:17::43:0:25::18:2:19:0:42:0:15:1:35:0#42:Sunny:43#:#1:0:10#h`,
	"6666":      `1:6666:2:Platform Party:5:1:6:42:8:10:9:30:10:900:12:6:13:22:14:70:17::43:0:25::18:0:19:0:42:0:15:5:35:0#42:Sunny:43#:#1:0:10#h`,
	"bloodbath": `1:111:2:Bloodbath II:6:9:8:10:9:40:15:2:35:0|1:10565740:2:Bloodbath:6:503085:8:10:9:50:17:1:43:6:18:10:15:3:35:0#9:SomeGuy:900|503085:Riot:37415#:#2:0:10#zz`,
}

type state struct {
	mu       sync.Mutex
	conns    map[*websocket.Conn]*ircConn
	sent     map[string][]string
	ytLive   bool
	ytQueue  []map[string]any
	contN    int
	twTokens map[string]bool
	gdHits   int
	ytPolls  int
	ghMode   string // ok | noexe | badsum | slow | down | trickle
	ghHits   int
}

type ircConn struct {
	mu      sync.Mutex
	nick    string
	channel string
	authed  bool
}

var st = &state{conns: map[*websocket.Conn]*ircConn{}, sent: map[string][]string{}, ytLive: true, twTokens: map[string]bool{"tok1": true, "tok2": true}}
var up = websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

func main() {
	addr := flag.String("addr", "127.0.0.1:9100", "listen address")
	release := flag.String("release", "", "folder with GDRequestBot.exe and version.txt: served as the bot's newest GitHub release")
	flag.Parse()
	mux := http.NewServeMux()

	// ---- GitHub releases, for the bot's self-update ----
	// Start the bot with GDRB_UPDATE_API=http://<addr>/github. version.txt holds the
	// version on its first line and the release notes after it; both files are read
	// again on every request, so a "release" can be published while the bot runs.
	// /ctl/github?mode=noexe|badsum|slow|down|trickle|ok makes it misbehave.
	mux.HandleFunc("/github/repos/", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		mode := st.ghMode
		st.ghHits++
		st.mu.Unlock()
		if !strings.HasSuffix(r.URL.Path, "/releases/latest") {
			http.NotFound(w, r)
			return
		}
		switch mode {
		case "slow":
			w.WriteHeader(403)
			fmt.Fprint(w, `{"message":"API rate limit exceeded"}`)
			return
		case "down":
			w.WriteHeader(500)
			return
		}
		raw, err := os.ReadFile(filepath.Join(*release, "version.txt"))
		if *release == "" || err != nil {
			w.WriteHeader(404)
			fmt.Fprint(w, `{"message":"Not Found","status":"404"}`)
			return
		}
		ver, notes, _ := strings.Cut(strings.TrimSpace(string(raw)), "\n")
		ver = strings.TrimPrefix(strings.TrimSpace(ver), "v")
		assets := []map[string]any{}
		if exe, err := os.ReadFile(filepath.Join(*release, "GDRequestBot.exe")); err == nil && mode != "noexe" {
			sum := sha256.Sum256(exe)
			digest := hex.EncodeToString(sum[:])
			if mode == "badsum" {
				digest = strings.Repeat("0", 64)
			}
			assets = append(assets, map[string]any{"name": "GDRequestBot.exe", "state": "uploaded", "size": len(exe), "digest": "sha256:" + digest,
				"content_type": "application/x-msdownload", "browser_download_url": "http://" + r.Host + "/github/dl/v" + ver + "/GDRequestBot.exe"})
		}
		json.NewEncoder(w).Encode(map[string]any{"tag_name": "v" + ver, "name": "v" + ver, "draft": false, "prerelease": false,
			"html_url": "https://github.com/Natertater534/gd-request-bot/releases/tag/v" + ver, "body": strings.TrimSpace(notes), "assets": assets})
	})
	mux.HandleFunc("/github/dl/", func(w http.ResponseWriter, r *http.Request) {
		if *release == "" {
			http.NotFound(w, r)
			return
		}
		st.mu.Lock()
		mode := st.ghMode
		st.mu.Unlock()
		if mode == "trickle" { // a slow connection: about 10 seconds for the exe
			b, err := os.ReadFile(filepath.Join(*release, filepath.Base(r.URL.Path)))
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Length", fmt.Sprint(len(b)))
			step := len(b)/100 + 1
			for len(b) > 0 {
				n := min(step, len(b))
				if _, err := w.Write(b[:n]); err != nil {
					return
				}
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
				b = b[n:]
				time.Sleep(100 * time.Millisecond)
			}
			return
		}
		http.ServeFile(w, r, filepath.Join(*release, filepath.Base(r.URL.Path)))
	})
	mux.HandleFunc("/ctl/github", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		if m := r.URL.Query().Get("mode"); m != "" {
			st.ghMode = m
		}
		mode, hits := st.ghMode, st.ghHits
		st.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"mode": mode, "hits": hits})
	})

	// ---- GD ----
	mux.HandleFunc("/gd/getGJLevels21.php", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "" {
			w.WriteHeader(403)
			fmt.Fprint(w, "error code: 1020")
			return
		}
		_ = r.ParseForm()
		st.mu.Lock()
		st.gdHits++
		st.mu.Unlock()
		if v, ok := levels[strings.ToLower(r.Form.Get("str"))]; ok && r.Form.Get("secret") == "Wmfd2893gb7" {
			fmt.Fprint(w, v)
			return
		}
		fmt.Fprint(w, "-1")
	})

	// ---- Twitch IRC over WebSocket ----
	mux.HandleFunc("/twitch", func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		ic := &ircConn{}
		st.mu.Lock()
		st.conns[c] = ic
		st.mu.Unlock()
		defer func() {
			st.mu.Lock()
			delete(st.conns, c)
			st.mu.Unlock()
			c.Close()
		}()
		send := func(s string) {
			ic.mu.Lock()
			_ = c.WriteMessage(websocket.TextMessage, []byte(s+"\r\n"))
			ic.mu.Unlock()
		}
		pass := ""
		for {
			_, data, err := c.ReadMessage()
			if err != nil {
				return
			}
			for _, line := range strings.Split(strings.TrimSpace(string(data)), "\r\n") {
				switch {
				case strings.HasPrefix(line, "CAP REQ"):
					send(":tmi.twitch.tv CAP * ACK :twitch.tv/tags twitch.tv/commands")
				case strings.HasPrefix(line, "PASS "):
					pass = strings.TrimPrefix(line, "PASS ")
				case strings.HasPrefix(line, "NICK "):
					ic.nick = strings.TrimPrefix(line, "NICK ")
					if strings.HasPrefix(pass, "oauth:") {
						st.mu.Lock()
						ok := st.twTokens[strings.TrimPrefix(pass, "oauth:")]
						st.mu.Unlock()
						if !ok {
							send(":tmi.twitch.tv NOTICE * :Login authentication failed")
							return
						}
						ic.authed = true
					}
					send(":tmi.twitch.tv 001 " + ic.nick + " :Welcome, GLHF!")
				case strings.HasPrefix(line, "JOIN #"):
					ic.channel = strings.TrimPrefix(line, "JOIN #")
					send(fmt.Sprintf(":%s!%s@%s.tmi.twitch.tv JOIN #%s", ic.nick, ic.nick, ic.nick, ic.channel))
					send("@emote-only=0;followers-only=-1;r9k=0;room-id=1;slow=0;subs-only=0 :tmi.twitch.tv ROOMSTATE #" + ic.channel)
					if ic.authed {
						send("@badge-info=;badges=moderator/1;color=;display-name=" + ic.nick + ";mod=1;subscriber=0;user-type=mod :tmi.twitch.tv USERSTATE #" + ic.channel)
					}
				case strings.HasPrefix(line, "PING"):
					send("PONG :tmi.twitch.tv")
				case strings.HasPrefix(line, "PRIVMSG #"):
					_, msg, _ := strings.Cut(line, " :")
					st.mu.Lock()
					st.sent["twitch"] = append(st.sent["twitch"], msg)
					st.mu.Unlock()
				}
			}
		}
	})
	mux.HandleFunc("/ctl/twitch/say", func(w http.ResponseWriter, r *http.Request) {
		var m struct{ User, Text, Badges, ID string }
		_ = json.NewDecoder(r.Body).Decode(&m)
		if m.ID == "" {
			m.ID = fmt.Sprint(time.Now().UnixNano())
		}
		mod := "0"
		if strings.Contains(m.Badges, "moderator") || strings.Contains(m.Badges, "broadcaster") {
			mod = "1"
		}
		uid := fmt.Sprint(len(m.User)*7919 + int(m.User[0]))
		st.mu.Lock()
		n := 0
		for c, ic := range st.conns {
			line := fmt.Sprintf("@badge-info=;badges=%s;color=#1E90FF;display-name=%s;emotes=;first-msg=0;flags=;id=%s;mod=%s;room-id=1;subscriber=0;tmi-sent-ts=%d;turbo=0;user-id=%s;user-type= :%s!%s@%s.tmi.twitch.tv PRIVMSG #%s :%s",
				m.Badges, m.User, m.ID, mod, time.Now().UnixMilli(), uid, strings.ToLower(m.User), strings.ToLower(m.User), strings.ToLower(m.User), ic.channel, m.Text)
			ic.mu.Lock()
			_ = c.WriteMessage(websocket.TextMessage, []byte(line+"\r\n"))
			ic.mu.Unlock()
			n++
		}
		st.mu.Unlock()
		fmt.Fprintf(w, `{"delivered":%d}`, n)
	})

	// ---- Twitch OAuth ----
	mux.HandleFunc("/twitchid/oauth2/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		u, _ := url.Parse(q.Get("redirect_uri"))
		v := url.Values{"code": {"TESTCODE"}, "state": {q.Get("state")}, "scope": {q.Get("scope")}}
		u.RawQuery = v.Encode()
		http.Redirect(w, r, u.String(), http.StatusFound)
	})
	mux.HandleFunc("/twitchid/oauth2/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		if r.Form.Get("client_secret") != "SECRET" {
			w.WriteHeader(403)
			fmt.Fprint(w, `{"status":403,"message":"invalid client secret"}`)
			return
		}
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			if r.Form.Get("code") == "TESTCODE" {
				fmt.Fprint(w, `{"access_token":"tok1","refresh_token":"ref1","expires_in":14400,"scope":["chat:read","chat:edit"],"token_type":"bearer"}`)
				return
			}
		case "refresh_token":
			fmt.Fprint(w, `{"access_token":"tok2","refresh_token":"ref2","expires_in":14400,"scope":["chat:read","chat:edit"],"token_type":"bearer"}`)
			return
		}
		w.WriteHeader(400)
		fmt.Fprint(w, `{"status":400,"message":"Invalid authorization code"}`)
	})
	mux.HandleFunc("/twitchid/oauth2/validate", func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "OAuth ")
		st.mu.Lock()
		ok := st.twTokens[tok]
		st.mu.Unlock()
		if !ok {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"status":401,"message":"invalid access token"}`)
			return
		}
		fmt.Fprint(w, `{"client_id":"cid","login":"gdbotacct","scopes":["chat:read","chat:edit"],"user_id":"999","expires_in":14000}`)
	})
	mux.HandleFunc("/twitchid/oauth2/revoke", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })

	// ---- YouTube (InnerTube) ----
	mux.HandleFunc("/yt/", func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/yt")
		switch {
		case strings.HasSuffix(path, "/live"):
			st.mu.Lock()
			live := st.ytLive
			st.mu.Unlock()
			canon := "https://www.youtube.com/channel/UCtest0000000000000000001"
			if live {
				canon = "https://www.youtube.com/watch?v=LIVEVIDEO01"
			}
			fmt.Fprintf(w, `<!DOCTYPE html><html><head><title>x</title><meta name="title" content="Geometry Dash level requests! | !req"><link rel="canonical" href="%s"></head><body>%s</body></html>`, canon, strings.Repeat("<div>filler</div>", 500))
		case path == "/live_chat":
			fmt.Fprint(w, `<html><body><script>ytcfg.set({"INNERTUBE_API_KEY":"AIzaMOCK","INNERTUBE_CLIENT_VERSION":"2.20261105.05.01"});</script><script>window["ytInitialData"] = {"contents":{"liveChatRenderer":{"continuations":[{"invalidationContinuationData":{"timeoutMs":10000,"continuation":"TOP"}}],"actions":[],"header":{"liveChatHeaderRenderer":{"viewSelector":{"sortFilterSubMenuRenderer":{"subMenuItems":[{"title":"Top chat","selected":true,"continuation":{"reloadContinuationData":{"continuation":"TOPR"}}},{"title":"Live chat","selected":false,"continuation":{"reloadContinuationData":{"continuation":"LIVER"}}}]}}}}}}};</script></body></html>`)
		case path == "/youtubei/v1/live_chat/get_live_chat":
			st.mu.Lock()
			st.ytPolls++
			live := st.ytLive
			acts := []any{}
			for _, m := range st.ytQueue {
				acts = append(acts, map[string]any{"addChatItemAction": map[string]any{"item": map[string]any{"liveChatTextMessageRenderer": m}}})
			}
			st.ytQueue = nil
			st.contN++
			n := st.contN
			st.mu.Unlock()
			if !live {
				fmt.Fprint(w, `{"responseContext":{}}`)
				return
			}
			b, _ := json.Marshal(map[string]any{"continuationContents": map[string]any{"liveChatContinuation": map[string]any{
				"continuations": []any{map[string]any{"invalidationContinuationData": map[string]any{"timeoutMs": 10000, "continuation": fmt.Sprintf("C%d", n)}}},
				"actions":       acts,
			}}})
			w.Write(b)
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc("/ctl/yt/say", func(w http.ResponseWriter, r *http.Request) {
		var m struct{ Name, Channel, Text, Badge string }
		_ = json.NewDecoder(r.Body).Decode(&m)
		ytSay(m.Name, m.Channel, m.Text, m.Badge)
		fmt.Fprint(w, `{"ok":true}`)
	})
	mux.HandleFunc("/ctl/yt/live", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		st.ytLive = r.URL.Query().Get("on") == "1"
		st.mu.Unlock()
		fmt.Fprint(w, `{"ok":true}`)
	})

	// ---- Google OAuth + YouTube Data API ----
	mux.HandleFunc("/google/auth", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("code_challenge") == "" || q.Get("access_type") != "offline" {
			http.Error(w, "missing pkce/offline", 400)
			return
		}
		u, _ := url.Parse(q.Get("redirect_uri"))
		u.RawQuery = url.Values{"code": {"GCODE"}, "state": {q.Get("state")}, "scope": {q.Get("scope")}}.Encode()
		http.Redirect(w, r, u.String(), http.StatusFound)
	})
	mux.HandleFunc("/google/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		if r.Form.Get("client_secret") != "GSECRET" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"error":"invalid_client","error_description":"Unauthorized"}`)
			return
		}
		if r.Form.Get("grant_type") == "authorization_code" && r.Form.Get("code") == "GCODE" && r.Form.Get("code_verifier") != "" {
			fmt.Fprint(w, `{"access_token":"gtok","refresh_token":"grefresh","expires_in":3599,"token_type":"Bearer"}`)
			return
		}
		if r.Form.Get("grant_type") == "refresh_token" && r.Form.Get("refresh_token") == "grefresh" {
			fmt.Fprint(w, `{"access_token":"gtok2","expires_in":3599,"token_type":"Bearer"}`)
			return
		}
		w.WriteHeader(400)
		fmt.Fprint(w, `{"error":"invalid_grant"}`)
	})
	mux.HandleFunc("/ytapi/channels", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"items":[{"id":"UCbot000000000000000001","snippet":{"title":"GD Bot Channel"}}]}`)
	})
	mux.HandleFunc("/ytapi/videos", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"items":[{"id":"%s","liveStreamingDetails":{"activeLiveChatId":"LC123"}}]}`, r.URL.Query().Get("id"))
	})
	mux.HandleFunc("/ytapi/liveChat/messages", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer gtok") {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"error":{"code":401,"message":"bad token"}}`)
			return
		}
		var body struct {
			Snippet struct {
				LiveChatID string `json:"liveChatId"`
				Details    struct {
					Text string `json:"messageText"`
				} `json:"textMessageDetails"`
			} `json:"snippet"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		st.mu.Lock()
		st.sent["youtube"] = append(st.sent["youtube"], body.Snippet.Details.Text)
		st.mu.Unlock()
		ytSay("GD Bot Channel", "UCbot000000000000000001", body.Snippet.Details.Text, "")
		fmt.Fprint(w, `{"kind":"youtube#liveChatMessage"}`)
	})

	mux.HandleFunc("/ctl/sent", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		defer st.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"sent": st.sent, "gdHits": st.gdHits, "ytPolls": st.ytPolls, "twitchConns": len(st.conns)})
	})
	mux.HandleFunc("/ctl/twitch/revoke", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		st.twTokens = map[string]bool{"tok2": true}
		st.mu.Unlock()
		fmt.Fprint(w, `{"ok":true}`)
	})

	log.Printf("mock listening on %s", *addr)
	log.Fatal(http.ListenAndServe(*addr, mux))
}

func ytSay(name, channel, text, badge string) {
	m := map[string]any{
		"message":                 map[string]any{"runs": []any{map[string]any{"text": text}}},
		"authorName":              map[string]any{"simpleText": "@" + strings.TrimPrefix(name, "@")},
		"authorExternalChannelId": channel,
		"id":                      fmt.Sprintf("yt%d", time.Now().UnixNano()),
		"timestampUsec":           fmt.Sprint(time.Now().UnixMicro()),
	}
	switch badge {
	case "owner":
		m["authorBadges"] = []any{map[string]any{"liveChatAuthorBadgeRenderer": map[string]any{"icon": map[string]any{"iconType": "OWNER"}, "tooltip": "Owner"}}}
	case "mod":
		m["authorBadges"] = []any{map[string]any{"liveChatAuthorBadgeRenderer": map[string]any{"icon": map[string]any{"iconType": "MODERATOR"}, "tooltip": "Moderator"}}}
	case "member":
		m["authorBadges"] = []any{map[string]any{"liveChatAuthorBadgeRenderer": map[string]any{"customThumbnail": map[string]any{"thumbnails": []any{}}, "tooltip": "Member (1 month)"}}}
	}
	st.mu.Lock()
	st.ytQueue = append(st.ytQueue, m)
	st.mu.Unlock()
}

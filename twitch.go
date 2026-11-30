package main

import (
	"context"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// ---------------------------------------------------------------------------
// IRC parsing
// ---------------------------------------------------------------------------

type ircMessage struct {
	Tags    map[string]string
	Prefix  string
	Command string
	Params  []string
}

func (m ircMessage) Trailing() string {
	if len(m.Params) == 0 {
		return ""
	}
	return m.Params[len(m.Params)-1]
}

func (m ircMessage) Nick() string {
	p := m.Prefix
	if i := strings.IndexByte(p, '!'); i >= 0 {
		return p[:i]
	}
	return p
}

func unescapeTag(v string) string {
	if !strings.Contains(v, `\`) {
		return v
	}
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c != '\\' || i+1 >= len(v) {
			if c != '\\' {
				b.WriteByte(c)
			}
			continue
		}
		i++
		switch v[i] {
		case ':':
			b.WriteByte(';')
		case 's':
			b.WriteByte(' ')
		case '\\':
			b.WriteByte('\\')
		case 'r':
			b.WriteByte('\r')
		case 'n':
			b.WriteByte('\n')
		default:
			b.WriteByte(v[i])
		}
	}
	return b.String()
}

func parseIRC(line string) ircMessage {
	var m ircMessage
	line = strings.TrimRight(line, "\r\n")
	if strings.HasPrefix(line, "@") {
		sp := strings.IndexByte(line, ' ')
		if sp < 0 {
			return m
		}
		m.Tags = map[string]string{}
		for _, kv := range strings.Split(line[1:sp], ";") {
			k, v, _ := strings.Cut(kv, "=")
			m.Tags[k] = unescapeTag(v)
		}
		line = strings.TrimLeft(line[sp+1:], " ")
	}
	if strings.HasPrefix(line, ":") {
		sp := strings.IndexByte(line, ' ')
		if sp < 0 {
			m.Prefix = line[1:]
			return m
		}
		m.Prefix = line[1:sp]
		line = strings.TrimLeft(line[sp+1:], " ")
	}
	sp := strings.IndexByte(line, ' ')
	if sp < 0 {
		m.Command = line
		return m
	}
	m.Command = line[:sp]
	line = line[sp+1:]
	for line != "" {
		if line[0] == ':' {
			m.Params = append(m.Params, line[1:])
			break
		}
		sp := strings.IndexByte(line, ' ')
		if sp < 0 {
			m.Params = append(m.Params, line)
			break
		}
		if sp > 0 {
			m.Params = append(m.Params, line[:sp])
		}
		line = line[sp+1:]
	}
	return m
}

func badgeSet(s string) map[string]string {
	out := map[string]string{}
	for _, b := range strings.Split(s, ",") {
		if b == "" {
			continue
		}
		k, v, _ := strings.Cut(b, "/")
		out[k] = v
	}
	return out
}

// twitchChatMessage converts a PRIVMSG into a ChatMessage.
func twitchChatMessage(m ircMessage) *ChatMessage {
	text := m.Trailing()
	if strings.HasPrefix(text, "\x01ACTION ") && strings.HasSuffix(text, "\x01") {
		text = strings.TrimSuffix(strings.TrimPrefix(text, "\x01ACTION "), "\x01")
	}
	login := m.Nick()
	badges := badgeSet(m.Tags["badges"])
	_, isB := badges["broadcaster"]
	_, isMod := badges["moderator"]
	_, isVIP := badges["vip"]
	_, isSub := badges["subscriber"]
	_, isFounder := badges["founder"]
	name := m.Tags["display-name"]
	if name == "" || !strings.EqualFold(strings.ReplaceAll(name, " ", ""), login) {
		// Display names can be CJK etc.; keep it but fall back to login when empty.
		if name == "" {
			name = login
		}
	}
	return &ChatMessage{
		Platform:    "twitch",
		ID:          m.Tags["id"],
		UserID:      m.Tags["user-id"],
		Login:       login,
		Name:        name,
		Text:        text,
		Broadcaster: isB,
		Mod:         isMod || m.Tags["mod"] == "1",
		VIP:         isVIP || m.Tags["vip"] == "1",
		Sub:         isSub || isFounder || m.Tags["subscriber"] == "1",
		Color:       m.Tags["color"],
		Time:        time.Now(),
	}
}

// ---------------------------------------------------------------------------
// Client
// ---------------------------------------------------------------------------

type TwitchStatus struct {
	Enabled   bool      `json:"enabled"`
	Channel   string    `json:"channel"`
	State     string    `json:"state"` // off | connecting | connected | error
	Error     string    `json:"error,omitempty"`
	Warning   string    `json:"warning,omitempty"`
	Account   string    `json:"account,omitempty"`
	LoggedIn  bool      `json:"loggedIn"`
	CanSend   bool      `json:"canSend"`
	HasApp    bool      `json:"hasApp"`
	AuthError string    `json:"authError,omitempty"`
	Since     time.Time `json:"since"`
}

var (
	errRestart     = errors.New("restart")
	errReconnect   = errors.New("twitch asked us to reconnect")
	errAuthFailed  = errors.New("twitch rejected the login")
	errStaleSocket = errors.New("connection went quiet")
)

type TwitchClient struct {
	b       *Bot
	mu      sync.Mutex
	st      TwitchStatus
	restart chan struct{}
	sendQ   chan string
	wsURL   string

	rateMu     sync.Mutex
	sentTimes  []time.Time
	lastSent   string
	lastSentAt time.Time
	isMod      bool
}

func NewTwitchClient(b *Bot) *TwitchClient {
	u := os.Getenv("GDRB_TWITCH_WS")
	if u == "" {
		u = "wss://irc-ws.chat.twitch.tv:443"
	}
	return &TwitchClient{b: b, restart: make(chan struct{}, 1), sendQ: make(chan string, 60), wsURL: u, st: TwitchStatus{State: "off"}}
}

func (t *TwitchClient) Status() TwitchStatus {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.st
	set := t.b.Settings()
	s.HasApp = set.Twitch.ClientID != "" && set.Twitch.ClientSecret != ""
	s.Enabled = set.Twitch.Enabled
	return s
}

func (t *TwitchClient) update(fn func(s *TwitchStatus)) {
	t.mu.Lock()
	fn(&t.st)
	t.mu.Unlock()
	t.b.stateChanged()
}

func (t *TwitchClient) Reconfigure() {
	select {
	case t.restart <- struct{}{}:
	default:
	}
}

func (t *TwitchClient) CanSend() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.st.CanSend
}

func (t *TwitchClient) Send(text string) {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r", " "), "\n", " ")
	select {
	case t.sendQ <- text:
	default:
		t.b.logActivity("error", "twitch", "Too many chat replies queued; dropped one")
	}
}

func (t *TwitchClient) Run(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		set := t.b.Settings()
		if !set.Twitch.Enabled || set.Twitch.Channel == "" {
			t.update(func(s *TwitchStatus) {
				*s = TwitchStatus{State: "off", Channel: set.Twitch.Channel, AuthError: s.AuthError}
			})
			t.drainSend()
			select {
			case <-ctx.Done():
				return
			case <-t.restart:
				continue
			}
		}

		login, token, authErr := t.b.twitchCredentials(ctx)
		t.update(func(s *TwitchStatus) {
			s.Channel = set.Twitch.Channel
			s.State = "connecting"
			s.Error = ""
			s.Warning = ""
			s.CanSend = false
			s.LoggedIn = token != ""
			s.Account = login
			if authErr != nil {
				s.AuthError = authErr.Error()
			} else if token != "" {
				s.AuthError = ""
			}
		})

		start := time.Now()
		err := t.session(ctx, set.Twitch.Channel, login, token)
		t.update(func(s *TwitchStatus) { s.CanSend = false })
		switch {
		case ctx.Err() != nil:
			return
		case errors.Is(err, errRestart):
			backoff = time.Second
			continue
		case errors.Is(err, errAuthFailed):
			t.b.twitchAuthRejected()
			backoff = time.Second
		}
		if time.Since(start) > 2*time.Minute {
			backoff = time.Second
		}
		msg := "disconnected"
		if err != nil {
			msg = err.Error()
		}
		t.update(func(s *TwitchStatus) {
			s.State = "error"
			s.Error = fmt.Sprintf("%s (retrying in %ds)", msg, int(backoff.Seconds()))
		})
		t.b.logActivity("error", "twitch", "Twitch chat: "+msg)
		select {
		case <-ctx.Done():
			return
		case <-t.restart:
		case <-time.After(backoff):
		}
		backoff *= 2
		if backoff > time.Minute {
			backoff = time.Minute
		}
	}
}

func (t *TwitchClient) drainSend() {
	for {
		select {
		case <-t.sendQ:
		default:
			return
		}
	}
}

func (t *TwitchClient) session(ctx context.Context, channel, login, token string) error {
	dialer := websocket.Dialer{HandshakeTimeout: 15 * time.Second, Proxy: http.ProxyFromEnvironment}
	dctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	conn, _, err := dialer.DialContext(dctx, t.wsURL, nil)
	cancel()
	if err != nil {
		return fmt.Errorf("couldn't connect to Twitch chat: %w", err)
	}
	defer conn.Close()

	var writeMu sync.Mutex
	write := func(line string) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return conn.WriteMessage(websocket.TextMessage, []byte(line))
	}

	anonymous := token == ""
	nick := strings.ToLower(login)
	if anonymous {
		nick = fmt.Sprintf("justinfan%d", 10000+mrand.IntN(89999))
	}
	if err := write("CAP REQ :twitch.tv/tags twitch.tv/commands"); err != nil {
		return err
	}
	if anonymous {
		_ = write("PASS SCHMOOPIIE")
	} else {
		_ = write("PASS oauth:" + token)
	}
	_ = write("NICK " + nick)
	_ = write("JOIN #" + channel)

	t.rateMu.Lock()
	t.isMod = false
	t.rateMu.Unlock()

	errCh := make(chan error, 2)
	gotRoom := make(chan struct{}, 1)
	go func() {
		for {
			_ = conn.SetReadDeadline(time.Now().Add(7 * time.Minute))
			_, data, err := conn.ReadMessage()
			if err != nil {
				if ne, ok := err.(interface{ Timeout() bool }); ok && ne.Timeout() {
					err = errStaleSocket
				}
				errCh <- err
				return
			}
			for _, line := range strings.Split(string(data), "\r\n") {
				if line == "" {
					continue
				}
				if err := t.handleLine(parseIRC(line), write, channel, nick, anonymous, gotRoom); err != nil {
					errCh <- err
					return
				}
			}
		}
	}()

	ping := time.NewTicker(4 * time.Minute)
	defer ping.Stop()
	revalidate := time.NewTicker(55 * time.Minute)
	defer revalidate.Stop()
	roomTimer := time.NewTimer(12 * time.Second)
	defer roomTimer.Stop()

	for {
		select {
		case <-ctx.Done():
			_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
			return ctx.Err()
		case <-t.restart:
			return errRestart
		case err := <-errCh:
			return err
		case <-gotRoom:
			roomTimer.Stop()
		case <-roomTimer.C:
			t.update(func(s *TwitchStatus) {
				s.Warning = "Joined #" + channel + " but Twitch sent no room info. Check the channel name is spelled right."
			})
		case <-ping.C:
			if err := write("PING :tmi.twitch.tv"); err != nil {
				return err
			}
		case <-revalidate.C:
			if !anonymous {
				go func() { _, _, _ = t.b.twitchCredentials(ctx) }() // Twitch asks apps to validate tokens hourly
			}
		case msg := <-t.sendQ:
			if anonymous {
				continue
			}
			msg = t.dedupe(msg)
			if err := t.waitRate(ctx); err != nil {
				return err
			}
			if err := write("PRIVMSG #" + channel + " :" + msg); err != nil {
				return err
			}
		}
	}
}

func (t *TwitchClient) handleLine(m ircMessage, write func(string) error, channel, nick string, anonymous bool, gotRoom chan struct{}) error {
	switch m.Command {
	case "PING":
		return write("PONG :" + m.Trailing())
	case "RECONNECT":
		return errReconnect
	case "NOTICE":
		txt := strings.ToLower(m.Trailing())
		if strings.Contains(txt, "login authentication failed") || strings.Contains(txt, "improperly formatted auth") || strings.Contains(txt, "invalid nick") {
			return errAuthFailed
		}
		if strings.Contains(txt, "suspended") || strings.Contains(txt, "banned") || strings.Contains(txt, "does not exist") {
			t.update(func(s *TwitchStatus) { s.Warning = m.Trailing() })
		}
		t.b.logActivity("info", "twitch", "Twitch: "+m.Trailing())
	case "JOIN":
		if strings.EqualFold(m.Nick(), nick) {
			t.update(func(s *TwitchStatus) {
				s.State = "connected"
				s.Since = time.Now()
				s.Error = ""
				s.CanSend = !anonymous
			})
			mode := "reading chat (log in to let the bot reply)"
			if !anonymous {
				mode = "reading and replying as " + nick
			}
			t.b.logActivity("info", "twitch", fmt.Sprintf("Connected to #%s, %s", channel, mode))
		}
	case "ROOMSTATE":
		select {
		case gotRoom <- struct{}{}:
		default:
		}
		t.update(func(s *TwitchStatus) { s.Warning = "" })
	case "USERSTATE":
		badges := badgeSet(m.Tags["badges"])
		_, b := badges["broadcaster"]
		_, mo := badges["moderator"]
		t.rateMu.Lock()
		t.isMod = b || mo || m.Tags["mod"] == "1"
		t.rateMu.Unlock()
	case "PRIVMSG":
		if len(m.Params) < 2 {
			return nil
		}
		// Twitch never echoes our own messages back to this connection, so even
		// when the bot uses the streamer's account, their typed commands still count.
		t.b.onChat(twitchChatMessage(m))
	}
	return nil
}

// dedupe stops Twitch from dropping a message identical to our previous one.
func (t *TwitchClient) dedupe(msg string) string {
	t.rateMu.Lock()
	defer t.rateMu.Unlock()
	if msg == t.lastSent && time.Since(t.lastSentAt) < 35*time.Second {
		msg += " \U000E0000"
	}
	t.lastSent = msg
	t.lastSentAt = time.Now()
	return msg
}

// waitRate keeps under Twitch's limits: 20 msgs / 30s normally, 100 as a mod.
func (t *TwitchClient) waitRate(ctx context.Context) error {
	for {
		t.rateMu.Lock()
		limit := 18
		if t.isMod {
			limit = 90
		}
		cut := time.Now().Add(-30 * time.Second)
		kept := t.sentTimes[:0]
		for _, ts := range t.sentTimes {
			if ts.After(cut) {
				kept = append(kept, ts)
			}
		}
		t.sentTimes = kept
		if len(t.sentTimes) < limit {
			t.sentTimes = append(t.sentTimes, time.Now())
			t.rateMu.Unlock()
			return nil
		}
		wait := time.Until(t.sentTimes[0].Add(30 * time.Second))
		t.rateMu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

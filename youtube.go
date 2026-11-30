package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

// YouTube live chat is read through the same InnerTube endpoints the YouTube
// web page uses, so no API key, quota or Google sign-in is needed to read.

const ytUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Safari/537.36"
const ytFallbackClientVersion = "2.20261105.05.01"

var (
	errChatEnded = errors.New("live chat ended")
	errNoChat    = errors.New("live chat isn't available for this stream")
	reVideoID    = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
	reChannelID  = regexp.MustCompile(`^UC[A-Za-z0-9_-]{22}$`)
	reHandle     = regexp.MustCompile(`^@?[A-Za-z0-9._-]{3,30}$`)
	reCanonical  = regexp.MustCompile(`<link rel="canonical" href="([^"]+)"`)
	reMetaTitle  = regexp.MustCompile(`<meta name="title" content="([^"]*)"`)
	reAPIKey     = regexp.MustCompile(`"INNERTUBE_API_KEY"\s*:\s*"([^"]+)"`)
	reClientVer  = regexp.MustCompile(`"INNERTUBE_CLIENT_VERSION"\s*:\s*"([^"]+)"`)
	reClientVer2 = regexp.MustCompile(`"clientVersion"\s*:\s*"([0-9.]+)"`)
)

type ytTarget struct {
	Kind  string // video | handle | channel | custom
	Value string
}

func (t ytTarget) livePath() string {
	switch t.Kind {
	case "handle":
		return "/@" + url.PathEscape(strings.TrimPrefix(t.Value, "@")) + "/live"
	case "channel":
		return "/channel/" + t.Value + "/live"
	case "custom":
		return "/" + t.Value + "/live"
	}
	return ""
}

// parseYouTubeTarget accepts @handles, channel IDs/links and live video IDs/links.
func parseYouTubeTarget(s string) (ytTarget, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return ytTarget{}, errors.New("enter your YouTube channel (like @yourname) or a live stream link")
	}
	low := strings.ToLower(s)
	if strings.Contains(low, "youtube.com") || strings.Contains(low, "youtu.be") {
		if !strings.Contains(s, "://") {
			s = "https://" + s
		}
		u, err := url.Parse(s)
		if err != nil {
			return ytTarget{}, errors.New("that YouTube link couldn't be read")
		}
		host := strings.ToLower(u.Host)
		segs := strings.Split(strings.Trim(u.Path, "/"), "/")
		switch {
		case strings.HasSuffix(host, "youtu.be") && len(segs) > 0 && reVideoID.MatchString(segs[0]):
			return ytTarget{"video", segs[0]}, nil
		case reVideoID.MatchString(u.Query().Get("v")):
			return ytTarget{"video", u.Query().Get("v")}, nil
		case len(segs) >= 2 && (segs[0] == "live" || segs[0] == "embed" || segs[0] == "video") && reVideoID.MatchString(segs[1]):
			return ytTarget{"video", segs[1]}, nil
		case len(segs) >= 1 && strings.HasPrefix(segs[0], "@"):
			return ytTarget{"handle", segs[0]}, nil
		case len(segs) >= 2 && segs[0] == "channel" && reChannelID.MatchString(segs[1]):
			return ytTarget{"channel", segs[1]}, nil
		case len(segs) >= 2 && (segs[0] == "c" || segs[0] == "user"):
			return ytTarget{"custom", segs[0] + "/" + segs[1]}, nil
		}
		return ytTarget{}, errors.New("use your channel link (youtube.com/@name) or a live stream link")
	}
	switch {
	case strings.HasPrefix(s, "@") && reHandle.MatchString(s):
		return ytTarget{"handle", s}, nil
	case reChannelID.MatchString(s):
		return ytTarget{"channel", s}, nil
	case reVideoID.MatchString(s) && !strings.Contains(s, ".") && (strings.ContainsAny(s, "0123456789_-") || s != strings.ToLower(s)):
		return ytTarget{"video", s}, nil
	case reHandle.MatchString(s):
		return ytTarget{"handle", "@" + s}, nil
	}
	return ytTarget{}, errors.New("that doesn't look like a YouTube channel or live link")
}

// ---------------------------------------------------------------------------
// InnerTube JSON shapes (only the parts we use)
// ---------------------------------------------------------------------------

type ytRuns struct {
	SimpleText string `json:"simpleText"`
	Runs       []struct {
		Text  string `json:"text"`
		Emoji *struct {
			EmojiID       string   `json:"emojiId"`
			Shortcuts     []string `json:"shortcuts"`
			IsCustomEmoji bool     `json:"isCustomEmoji"`
		} `json:"emoji"`
	} `json:"runs"`
}

func (r ytRuns) String() string {
	if r.SimpleText != "" {
		return r.SimpleText
	}
	var b strings.Builder
	for _, run := range r.Runs {
		switch {
		case run.Emoji != nil && run.Emoji.IsCustomEmoji && len(run.Emoji.Shortcuts) > 0:
			b.WriteString(run.Emoji.Shortcuts[0])
		case run.Emoji != nil:
			b.WriteString(run.Emoji.EmojiID)
		default:
			b.WriteString(run.Text)
		}
	}
	return b.String()
}

type ytBadge struct {
	R struct {
		Icon *struct {
			IconType string `json:"iconType"`
		} `json:"icon"`
		Tooltip         string          `json:"tooltip"`
		CustomThumbnail json.RawMessage `json:"customThumbnail"`
	} `json:"liveChatAuthorBadgeRenderer"`
}

type ytTextMessage struct {
	ID            string    `json:"id"`
	Message       ytRuns    `json:"message"`
	AuthorName    ytRuns    `json:"authorName"`
	AuthorID      string    `json:"authorExternalChannelId"`
	AuthorBadges  []ytBadge `json:"authorBadges"`
	TimestampUsec string    `json:"timestampUsec"`
}

type ytAction struct {
	AddChatItemAction *struct {
		Item struct {
			Text *ytTextMessage `json:"liveChatTextMessageRenderer"`
			Paid *ytTextMessage `json:"liveChatPaidMessageRenderer"`
		} `json:"item"`
	} `json:"addChatItemAction"`
}

type ytContData struct {
	Continuation string `json:"continuation"`
	TimeoutMs    int    `json:"timeoutMs"`
}

type ytContinuation struct {
	Invalidation *ytContData `json:"invalidationContinuationData"`
	Timed        *ytContData `json:"timedContinuationData"`
	Reload       *ytContData `json:"reloadContinuationData"`
}

func (c ytContinuation) get() (*ytContData, string) {
	switch {
	case c.Invalidation != nil && c.Invalidation.Continuation != "":
		return c.Invalidation, "invalidation"
	case c.Timed != nil && c.Timed.Continuation != "":
		return c.Timed, "timed"
	case c.Reload != nil && c.Reload.Continuation != "":
		return c.Reload, "reload"
	}
	return nil, ""
}

type ytInitialData struct {
	Contents struct {
		LiveChatRenderer *struct {
			Continuations []ytContinuation `json:"continuations"`
			Header        struct {
				R struct {
					ViewSelector struct {
						Sort struct {
							Items []struct {
								Title        string         `json:"title"`
								Selected     bool           `json:"selected"`
								Continuation ytContinuation `json:"continuation"`
							} `json:"subMenuItems"`
						} `json:"sortFilterSubMenuRenderer"`
					} `json:"viewSelector"`
				} `json:"liveChatHeaderRenderer"`
			} `json:"header"`
		} `json:"liveChatRenderer"`
		MessageRenderer *struct {
			Text ytRuns `json:"text"`
		} `json:"messageRenderer"`
	} `json:"contents"`
}

type ytChatResponse struct {
	ContinuationContents *struct {
		LiveChatContinuation *struct {
			Continuations []ytContinuation `json:"continuations"`
			Actions       []ytAction       `json:"actions"`
		} `json:"liveChatContinuation"`
	} `json:"continuationContents"`
}

func ytToChat(r *ytTextMessage, paid bool) *ChatMessage {
	name := strings.TrimPrefix(strings.TrimSpace(r.AuthorName.String()), "@")
	m := &ChatMessage{
		Platform: "youtube",
		ID:       r.ID,
		UserID:   r.AuthorID,
		Login:    name,
		Name:     name,
		Text:     r.Message.String(),
		Paid:     paid,
		Time:     time.Now(),
	}
	if us := atoi64(r.TimestampUsec); us > 0 {
		m.Time = time.UnixMicro(us)
	}
	for _, b := range r.AuthorBadges {
		icon := ""
		if b.R.Icon != nil {
			icon = strings.ToUpper(b.R.Icon.IconType)
		}
		tip := strings.ToLower(b.R.Tooltip)
		switch {
		case icon == "OWNER" || tip == "owner":
			m.Broadcaster = true
		case icon == "MODERATOR" || tip == "moderator":
			m.Mod = true
		case len(b.R.CustomThumbnail) > 0 && string(b.R.CustomThumbnail) != "null", strings.Contains(tip, "member"):
			m.Sub = true
		}
	}
	return m
}

// extractInitialData pulls the ytInitialData JSON object out of a YouTube page.
func extractInitialData(page string) (*ytInitialData, error) {
	idx := -1
	for _, marker := range []string{`window["ytInitialData"] = `, `var ytInitialData = `, `window["ytInitialData"]=`, `ytInitialData = `} {
		if i := strings.Index(page, marker); i >= 0 {
			idx = i + len(marker)
			break
		}
	}
	if idx < 0 {
		return nil, errors.New("couldn't find chat data on the YouTube page")
	}
	var d ytInitialData
	if err := json.NewDecoder(strings.NewReader(page[idx:])).Decode(&d); err != nil {
		return nil, fmt.Errorf("couldn't read YouTube chat data: %w", err)
	}
	return &d, nil
}

// pickContinuation prefers the unfiltered "Live chat" view over "Top chat",
// because Top chat hides messages YouTube thinks are spammy (like repeated !req).
func pickContinuation(d *ytInitialData) string {
	lcr := d.Contents.LiveChatRenderer
	if lcr == nil {
		return ""
	}
	items := lcr.Header.R.ViewSelector.Sort.Items
	for _, it := range items {
		t := strings.ToLower(it.Title)
		if strings.Contains(t, "live chat") || (strings.Contains(t, "live") && !strings.Contains(t, "top")) {
			if c, _ := it.Continuation.get(); c != nil {
				return c.Continuation
			}
		}
	}
	if len(items) >= 2 {
		if c, _ := items[1].Continuation.get(); c != nil {
			return c.Continuation
		}
	}
	for _, c := range lcr.Continuations {
		if cd, _ := c.get(); cd != nil {
			return cd.Continuation
		}
	}
	return ""
}

// parseChatResponse turns one get_live_chat response into messages + next token.
func parseChatResponse(body []byte) (msgs []*ChatMessage, next string, wait time.Duration, err error) {
	var r ytChatResponse
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, "", 0, fmt.Errorf("bad chat response: %w", err)
	}
	if r.ContinuationContents == nil || r.ContinuationContents.LiveChatContinuation == nil {
		return nil, "", 0, errChatEnded
	}
	lcc := r.ContinuationContents.LiveChatContinuation
	for _, a := range lcc.Actions {
		if a.AddChatItemAction == nil {
			continue
		}
		it := a.AddChatItemAction.Item
		switch {
		case it.Text != nil:
			msgs = append(msgs, ytToChat(it.Text, false))
		case it.Paid != nil:
			msgs = append(msgs, ytToChat(it.Paid, true))
		}
	}
	for _, c := range lcc.Continuations {
		cd, kind := c.get()
		if cd == nil {
			continue
		}
		next = cd.Continuation
		switch kind {
		case "timed":
			wait = time.Duration(cd.TimeoutMs) * time.Millisecond
			if wait < time.Second {
				wait = time.Second
			}
			if wait > 5*time.Second {
				wait = 5 * time.Second
			}
		default:
			wait = 2 * time.Second
		}
		break
	}
	if next == "" {
		return msgs, "", 0, errChatEnded
	}
	return msgs, next, wait, nil
}

// ---------------------------------------------------------------------------
// Reader
// ---------------------------------------------------------------------------

type YouTubeStatus struct {
	Enabled bool      `json:"enabled"`
	Input   string    `json:"input"`
	State   string    `json:"state"` // off | checking | waiting | connecting | live | error
	VideoID string    `json:"videoId,omitempty"`
	Title   string    `json:"title,omitempty"`
	Error   string    `json:"error,omitempty"`
	Note    string    `json:"note,omitempty"`
	Since   time.Time `json:"since"`
}

type YouTubeReader struct {
	b       *Bot
	mu      sync.Mutex
	st      YouTubeStatus
	restart chan struct{}
	hc      *http.Client
	base    string
	seen    map[string]time.Time
}

func NewYouTubeReader(b *Bot) *YouTubeReader {
	base := strings.TrimRight(os.Getenv("GDRB_YT_BASE"), "/")
	if base == "" {
		base = "https://www.youtube.com"
	}
	return &YouTubeReader{b: b, restart: make(chan struct{}, 1), hc: &http.Client{Timeout: 25 * time.Second}, base: base,
		st: YouTubeStatus{State: "off"}, seen: map[string]time.Time{}}
}

func (y *YouTubeReader) Status() YouTubeStatus {
	y.mu.Lock()
	defer y.mu.Unlock()
	s := y.st
	s.Enabled = y.b.Settings().YouTube.Enabled
	return s
}

func (y *YouTubeReader) LiveVideo() string {
	y.mu.Lock()
	defer y.mu.Unlock()
	if y.st.State != "live" {
		return ""
	}
	return y.st.VideoID
}

func (y *YouTubeReader) update(fn func(s *YouTubeStatus)) {
	y.mu.Lock()
	fn(&y.st)
	y.mu.Unlock()
	y.b.stateChanged()
}

func (y *YouTubeReader) Reconfigure() {
	select {
	case y.restart <- struct{}{}:
	default:
	}
}

// sleep waits d, returning false if a restart or shutdown came first.
func (y *YouTubeReader) sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-y.restart:
		return false
	case <-t.C:
		return true
	}
}

func (y *YouTubeReader) newRequest(ctx context.Context, method, u string, body io.Reader) *http.Request {
	req, _ := http.NewRequestWithContext(ctx, method, u, body)
	req.Header.Set("User-Agent", ytUserAgent)
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	// Skip the EU cookie-consent interstitial; harmless elsewhere.
	req.Header.Set("Cookie", "SOCS=CAI; CONSENT=YES+cb")
	return req
}

func (y *YouTubeReader) Run(ctx context.Context) {
	backoff := 5 * time.Second
	lastWaitLog := time.Time{}
	for ctx.Err() == nil {
		set := y.b.Settings()
		input := set.YouTube.Channel
		if !set.YouTube.Enabled || input == "" {
			y.update(func(s *YouTubeStatus) { *s = YouTubeStatus{State: "off", Input: input} })
			select {
			case <-ctx.Done():
				return
			case <-y.restart:
				continue
			}
		}
		target, err := parseYouTubeTarget(input)
		if err != nil {
			y.update(func(s *YouTubeStatus) { *s = YouTubeStatus{State: "error", Input: input, Error: err.Error()} })
			select {
			case <-ctx.Done():
				return
			case <-y.restart:
				continue
			}
		}

		y.update(func(s *YouTubeStatus) {
			if s.State != "waiting" {
				s.State = "checking"
			}
			s.Input = input
			s.Error = ""
		})
		videoID, title := "", ""
		if target.Kind == "video" {
			videoID = target.Value
		} else {
			videoID, title, err = y.resolveLive(ctx, target)
			if err != nil {
				y.update(func(s *YouTubeStatus) { s.State = "error"; s.Error = err.Error(); s.VideoID = "" })
				if !y.sleep(ctx, backoff) {
					continue
				}
				backoff = min(backoff*2, 2*time.Minute)
				continue
			}
		}
		if videoID == "" {
			y.update(func(s *YouTubeStatus) {
				s.State = "waiting"
				s.VideoID = ""
				s.Title = ""
				s.Note = "Not live right now. Checking again every 45 seconds."
			})
			if time.Since(lastWaitLog) > 30*time.Minute {
				y.b.logActivity("info", "youtube", "YouTube: waiting for "+input+" to go live")
				lastWaitLog = time.Now()
			}
			y.sleep(ctx, 45*time.Second)
			continue
		}

		err = y.readChat(ctx, videoID, title)
		switch {
		case ctx.Err() != nil:
			return
		case errors.Is(err, errRestart):
			backoff = 5 * time.Second
			continue
		case errors.Is(err, errChatEnded):
			backoff = 5 * time.Second
			y.b.logActivity("info", "youtube", "YouTube chat ended")
			y.update(func(s *YouTubeStatus) {
				s.State = "waiting"
				s.Note = "The stream ended. Waiting for the next one."
			})
			wait := 30 * time.Second
			if target.Kind == "video" {
				wait = 90 * time.Second
			}
			y.sleep(ctx, wait)
		case errors.Is(err, errNoChat):
			y.update(func(s *YouTubeStatus) {
				s.State = "waiting"
				s.Note = "Live chat isn't on for this stream yet (or chat is turned off). Retrying."
			})
			y.sleep(ctx, 45*time.Second)
		default:
			msg := "connection problem"
			if err != nil {
				msg = err.Error()
			}
			y.update(func(s *YouTubeStatus) { s.State = "error"; s.Error = msg })
			y.b.logActivity("error", "youtube", "YouTube chat: "+msg)
			if !y.sleep(ctx, backoff) {
				continue
			}
			backoff = min(backoff*2, 2*time.Minute)
		}
	}
}

// resolveLive finds the channel's current live video (empty if not live).
// It stops downloading as soon as the canonical link shows up in <head>.
func (y *YouTubeReader) resolveLive(ctx context.Context, t ytTarget) (videoID, title string, err error) {
	req := y.newRequest(ctx, "GET", y.base+t.livePath(), nil)
	resp, err := y.hc.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("couldn't reach YouTube: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return "", "", fmt.Errorf("YouTube says channel %q doesn't exist; check the spelling", t.Value)
	}
	if resp.StatusCode != 200 {
		return "", "", fmt.Errorf("YouTube answered HTTP %d", resp.StatusCode)
	}
	var buf bytes.Buffer
	chunk := make([]byte, 32<<10)
	scanned := 0
	for buf.Len() < 4<<20 {
		n, rerr := resp.Body.Read(chunk)
		buf.Write(chunk[:n])
		from := max(0, scanned-512) // only look at new bytes (plus overlap for a split tag)
		scanned = buf.Len()
		if m := reCanonical.FindSubmatch(buf.Bytes()[from:]); m != nil {
			if mt := reMetaTitle.FindSubmatch(buf.Bytes()); mt != nil {
				title = html.UnescapeString(string(mt[1]))
			}
			canon := html.UnescapeString(string(m[1]))
			if u, perr := url.Parse(canon); perr == nil && strings.HasSuffix(u.Path, "/watch") {
				return u.Query().Get("v"), title, nil
			}
			return "", "", nil
		}
		if rerr != nil {
			break
		}
	}
	return "", "", errors.New("couldn't tell whether the channel is live (unexpected YouTube page)")
}

func (y *YouTubeReader) readChat(ctx context.Context, videoID, title string) error {
	y.update(func(s *YouTubeStatus) {
		s.State = "connecting"
		s.VideoID = videoID
		s.Title = title
		s.Error = ""
		s.Note = ""
	})
	req := y.newRequest(ctx, "GET", y.base+"/live_chat?is_popout=1&v="+url.QueryEscape(videoID), nil)
	resp, err := y.hc.Do(req)
	if err != nil {
		return fmt.Errorf("couldn't open live chat: %w", err)
	}
	pageBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("live chat page answered HTTP %d", resp.StatusCode)
	}
	page := string(pageBytes)
	apiKey := ""
	if m := reAPIKey.FindStringSubmatch(page); m != nil {
		apiKey = m[1]
	}
	ver := ytFallbackClientVersion
	if m := reClientVer.FindStringSubmatch(page); m != nil {
		ver = m[1]
	} else if m := reClientVer2.FindStringSubmatch(page); m != nil {
		ver = m[1]
	}
	data, err := extractInitialData(page)
	if err != nil {
		return err
	}
	if data.Contents.LiveChatRenderer == nil {
		if data.Contents.MessageRenderer != nil {
			y.update(func(s *YouTubeStatus) { s.Note = data.Contents.MessageRenderer.Text.String() })
		}
		return errNoChat
	}
	cont := pickContinuation(data)
	if cont == "" {
		return errNoChat
	}

	y.update(func(s *YouTubeStatus) { s.State = "live"; s.Since = time.Now(); s.Note = "" })
	y.b.logActivity("info", "youtube", fmt.Sprintf("Connected to YouTube live chat (%s)", firstNonEmpty(title, videoID)))
	y.b.ytSend.Reconfigure()

	endpoint := y.base + "/youtubei/v1/live_chat/get_live_chat?prettyPrint=false"
	if apiKey != "" {
		endpoint += "&key=" + url.QueryEscape(apiKey)
	}
	failures := 0
	first := true
	for {
		body, _ := json.Marshal(map[string]any{
			"context": map[string]any{"client": map[string]any{
				"clientName": "WEB", "clientVersion": ver, "hl": "en", "gl": "US",
			}},
			"continuation": cont,
		})
		req := y.newRequest(ctx, "POST", endpoint, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Youtube-Client-Name", "1")
		req.Header.Set("X-Youtube-Client-Version", ver)
		req.Header.Set("Origin", "https://www.youtube.com")
		resp, err := y.hc.Do(req)
		var raw []byte
		status := 0
		if err == nil {
			raw, _ = io.ReadAll(io.LimitReader(resp.Body, 8<<20))
			resp.Body.Close()
			status = resp.StatusCode
		}
		if err != nil || status != 200 {
			failures++
			if failures >= 4 {
				if err != nil {
					return fmt.Errorf("lost YouTube chat: %v", err)
				}
				if status == 404 || status == 410 {
					return errChatEnded
				}
				return fmt.Errorf("YouTube chat answered HTTP %d", status)
			}
			if !y.sleep(ctx, time.Duration(failures*3)*time.Second) {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return errRestart
			}
			continue
		}
		failures = 0
		msgs, next, wait, perr := parseChatResponse(raw)
		for _, m := range y.newMessages(msgs, first) {
			y.b.onChat(m)
		}
		first = false
		if len(y.seen) > 4000 {
			for k, t := range y.seen {
				if time.Since(t) > 15*time.Minute {
					delete(y.seen, k)
				}
			}
		}
		if perr != nil {
			return perr
		}
		cont = next
		if !y.sleep(ctx, wait) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errRestart
		}
	}
}

// newMessages picks which messages of a batch to act on. The first batch after
// connecting is YouTube's recent chat history: skip it on a fresh start (those
// requests are from before the bot was running), but on a reconnect catch up on
// the last two minutes that may have been missed. Uses YouTube's own timestamps,
// so a wrong PC clock doesn't matter.
func (y *YouTubeReader) newMessages(msgs []*ChatMessage, first bool) []*ChatMessage {
	hadHistory := len(y.seen) > 0
	var newest time.Time
	for _, m := range msgs {
		if m.Time.After(newest) {
			newest = m.Time
		}
	}
	var out []*ChatMessage
	for _, m := range msgs {
		if m.ID != "" {
			if _, dup := y.seen[m.ID]; dup {
				continue
			}
			y.seen[m.ID] = time.Now()
		}
		if first && (!hadHistory || newest.Sub(m.Time) > 2*time.Minute) {
			continue
		}
		out = append(out, m)
	}
	return out
}

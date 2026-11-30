package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Optional: replying in YouTube chat. Reading never needs this; sending a chat
// message does, through the official YouTube Data API with the streamer's own
// Google OAuth app (Desktop app type).

func googleAuthBase() string {
	if v := os.Getenv("GDRB_GOOGLE_AUTH_URL"); v != "" {
		return v
	}
	return "https://accounts.google.com/o/oauth2/v2/auth"
}

func googleTokenURL() string {
	if v := os.Getenv("GDRB_GOOGLE_TOKEN_URL"); v != "" {
		return v
	}
	return "https://oauth2.googleapis.com/token"
}

func ytAPIBase() string {
	if v := strings.TrimRight(os.Getenv("GDRB_YT_API_URL"), "/"); v != "" {
		return v
	}
	return "https://www.googleapis.com/youtube/v3"
}

const ytScope = "https://www.googleapis.com/auth/youtube.force-ssl"

type YouTubeSendStatus struct {
	Enabled    bool       `json:"enabled"`
	HasApp     bool       `json:"hasApp"`
	LoggedIn   bool       `json:"loggedIn"`
	Channel    string     `json:"channel,omitempty"`
	CanSend    bool       `json:"canSend"`
	Error      string     `json:"error,omitempty"`
	QuotaUntil *time.Time `json:"quotaUntil,omitempty"`
	Sent       int        `json:"sent"`
}

type YouTubeSender struct {
	b          *Bot
	mu         sync.Mutex
	errMsg     string
	quotaUntil time.Time
	sent       int
	liveChatID string
	chatFor    string // video ID liveChatID belongs to
	sendQ      chan string
	restart    chan struct{}
	hc         *http.Client
}

func NewYouTubeSender(b *Bot) *YouTubeSender {
	return &YouTubeSender{b: b, sendQ: make(chan string, 40), restart: make(chan struct{}, 1), hc: &http.Client{Timeout: 20 * time.Second}}
}

func (s *YouTubeSender) Reconfigure() {
	select {
	case s.restart <- struct{}{}:
	default:
	}
}

func (s *YouTubeSender) Status() YouTubeSendStatus {
	set := s.b.Settings()
	a := s.b.Auth().YouTube
	s.mu.Lock()
	defer s.mu.Unlock()
	st := YouTubeSendStatus{
		Enabled:  set.YouTube.Replies,
		HasApp:   set.YouTube.ClientID != "" && set.YouTube.ClientSecret != "",
		LoggedIn: a.RefreshToken != "",
		Channel:  a.ChannelTitle,
		Error:    s.errMsg,
		Sent:     s.sent,
	}
	if time.Now().Before(s.quotaUntil) {
		q := s.quotaUntil
		st.QuotaUntil = &q
	}
	st.CanSend = s.canSendLocked(set, a)
	return st
}

func (s *YouTubeSender) canSendLocked(set Settings, a YouTubeAuth) bool {
	return set.YouTube.Replies && a.RefreshToken != "" && set.YouTube.ClientID != "" &&
		time.Now().After(s.quotaUntil) && s.b.yt.LiveVideo() != ""
}

func (s *YouTubeSender) CanSend() bool {
	set := s.b.Settings()
	a := s.b.Auth().YouTube
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.canSendLocked(set, a)
}

func (s *YouTubeSender) Send(text string) {
	if !s.CanSend() {
		return
	}
	select {
	case s.sendQ <- text:
	default:
		s.b.logActivity("error", "youtube", "Too many YouTube replies queued; dropped one")
	}
}

func (s *YouTubeSender) setErr(msg string) {
	s.mu.Lock()
	changed := s.errMsg != msg
	s.errMsg = msg
	s.mu.Unlock()
	if changed {
		s.b.stateChanged()
	}
}

func (s *YouTubeSender) Run(ctx context.Context) {
	var lastSend time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.restart:
			s.mu.Lock()
			if s.chatFor != s.b.yt.LiveVideo() {
				s.liveChatID, s.chatFor = "", ""
			}
			s.mu.Unlock()
			s.b.stateChanged()
		case text := <-s.sendQ:
			if d := time.Until(lastSend.Add(1500 * time.Millisecond)); d > 0 {
				time.Sleep(d)
			}
			lastSend = time.Now()
			if err := s.send(ctx, text); err != nil {
				s.setErr(err.Error())
				s.b.logActivity("error", "youtube", "YouTube reply failed: "+err.Error())
			} else {
				s.mu.Lock()
				s.sent++
				s.mu.Unlock()
				s.setErr("")
			}
		}
	}
}

type googleAPIError struct {
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Errors  []struct {
			Reason string `json:"reason"`
		} `json:"errors"`
	} `json:"error"`
}

func (e googleAPIError) reason() string {
	if len(e.Error.Errors) > 0 {
		return e.Error.Errors[0].Reason
	}
	return ""
}

func (s *YouTubeSender) apiCall(ctx context.Context, method, path string, body any) ([]byte, int, error) {
	tok, err := s.b.youtubeAccessToken(ctx)
	if err != nil {
		return nil, 0, err
	}
	do := func(token string) ([]byte, int, error) {
		var rdr io.Reader
		if body != nil {
			bb, _ := json.Marshal(body)
			rdr = bytes.NewReader(bb)
		}
		req, _ := http.NewRequestWithContext(ctx, method, ytAPIBase()+path, rdr)
		req.Header.Set("Authorization", "Bearer "+token)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := s.hc.Do(req)
		if err != nil {
			return nil, 0, err
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		return raw, resp.StatusCode, nil
	}
	raw, code, err := do(tok)
	if err == nil && code == 401 {
		s.b.UpdateAuth(func(a *AuthData) { a.YouTube.ExpiresAt = time.Time{} })
		if tok, err = s.b.youtubeAccessToken(ctx); err != nil {
			return nil, 0, err
		}
		raw, code, err = do(tok)
	}
	return raw, code, err
}

func (s *YouTubeSender) send(ctx context.Context, text string) error {
	video := s.b.yt.LiveVideo()
	if video == "" {
		return errors.New("not connected to a live stream")
	}
	s.mu.Lock()
	chatID := ""
	if s.chatFor == video {
		chatID = s.liveChatID
	}
	s.mu.Unlock()
	if chatID == "" {
		raw, code, err := s.apiCall(ctx, "GET", "/videos?part=liveStreamingDetails&id="+url.QueryEscape(video), nil)
		if err != nil {
			return err
		}
		if code != 200 {
			return s.apiErr(raw, code)
		}
		var v struct {
			Items []struct {
				Live struct {
					ActiveLiveChatID string `json:"activeLiveChatId"`
				} `json:"liveStreamingDetails"`
			} `json:"items"`
		}
		_ = json.Unmarshal(raw, &v)
		if len(v.Items) == 0 || v.Items[0].Live.ActiveLiveChatID == "" {
			return errors.New("YouTube didn't return a live chat for this stream")
		}
		chatID = v.Items[0].Live.ActiveLiveChatID
		s.mu.Lock()
		s.liveChatID, s.chatFor = chatID, video
		s.mu.Unlock()
	}
	payload := map[string]any{"snippet": map[string]any{
		"liveChatId":         chatID,
		"type":               "textMessageEvent",
		"textMessageDetails": map[string]any{"messageText": text},
	}}
	raw, code, err := s.apiCall(ctx, "POST", "/liveChat/messages?part=snippet", payload)
	if err != nil {
		return err
	}
	if code != 200 {
		if code == 403 || code == 404 {
			s.mu.Lock()
			s.liveChatID, s.chatFor = "", "" // chat may have changed
			s.mu.Unlock()
		}
		return s.apiErr(raw, code)
	}
	return nil
}

func (s *YouTubeSender) apiErr(raw []byte, code int) error {
	var e googleAPIError
	_ = json.Unmarshal(raw, &e)
	switch e.reason() {
	case "quotaExceeded", "rateLimitExceeded", "dailyLimitExceeded":
		// YouTube quotas reset at midnight Pacific time (~08:00 UTC).
		now := time.Now().UTC()
		reset := time.Date(now.Year(), now.Month(), now.Day(), 8, 0, 0, 0, time.UTC)
		if !reset.After(now) {
			reset = reset.Add(24 * time.Hour)
		}
		s.mu.Lock()
		s.quotaUntil = reset
		s.mu.Unlock()
		return fmt.Errorf("YouTube API quota used up; replies pause until %s", reset.Local().Format("3:04 PM"))
	case "liveChatEnded":
		return errors.New("the live chat has ended")
	case "forbidden", "insufficientPermissions":
		return errors.New("YouTube won't let this account post in the chat (is it banned or is chat limited?)")
	}
	if e.Error.Message != "" {
		return fmt.Errorf("YouTube API: %s", e.Error.Message)
	}
	return fmt.Errorf("YouTube API: HTTP %d", code)
}

// ---------------------------------------------------------------------------
// Google OAuth (loopback redirect + PKCE)
// ---------------------------------------------------------------------------

// Google "Desktop app" clients accept any loopback port; the root path is the
// form Google's own tools use, so the dashboard's "/" handles the callback.
func (b *Bot) youtubeRedirectURI() string {
	return "http://127.0.0.1:" + strconv.Itoa(b.Settings().Port) + "/"
}

func (b *Bot) youtubeAuthURL() (string, error) {
	set := b.Settings()
	if set.YouTube.ClientID == "" || set.YouTube.ClientSecret == "" {
		return "", errors.New("add your Google OAuth Client ID and Client Secret first (Settings → YouTube replies)")
	}
	vb := make([]byte, 48)
	_, _ = rand.Read(vb)
	verifier := base64.RawURLEncoding.EncodeToString(vb)
	sum := sha256.Sum256([]byte(verifier))
	state := newID() + newID()
	b.oauthMu.Lock()
	b.oauthStates[state] = oauthPending{Provider: "youtube", Verifier: verifier, Created: time.Now()}
	b.oauthMu.Unlock()
	q := url.Values{
		"client_id":             {set.YouTube.ClientID},
		"redirect_uri":          {b.youtubeRedirectURI()},
		"response_type":         {"code"},
		"scope":                 {ytScope},
		"access_type":           {"offline"},
		"prompt":                {"consent select_account"},
		"state":                 {state},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
	}
	return googleAuthBase() + "?" + q.Encode(), nil
}

type googleTokenResp struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	ExpiresIn        int    `json:"expires_in"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

func googleToken(ctx context.Context, form url.Values) (*googleTokenResp, error) {
	req, _ := http.NewRequestWithContext(ctx, "POST", googleTokenURL(), strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := authHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var t googleTokenResp
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = json.Unmarshal(raw, &t)
	if resp.StatusCode != 200 || t.AccessToken == "" {
		msg := firstNonEmpty(t.ErrorDescription, t.Error, fmt.Sprintf("HTTP %d", resp.StatusCode))
		if t.Error == "invalid_grant" || resp.StatusCode == 400 || resp.StatusCode == 401 {
			return nil, fmt.Errorf("%w: %s", errUnauthorized, msg)
		}
		return nil, errors.New(msg)
	}
	return &t, nil
}

func (b *Bot) youtubeFinishAuth(ctx context.Context, code, state string) (string, error) {
	p, ok := b.takeOAuthState(state, "youtube")
	if !ok {
		return "", errors.New("this sign-in link expired or was already used; click Sign in with Google again")
	}
	set := b.Settings()
	tok, err := googleToken(ctx, url.Values{
		"code":          {code},
		"client_id":     {set.YouTube.ClientID},
		"client_secret": {set.YouTube.ClientSecret},
		"redirect_uri":  {b.youtubeRedirectURI()},
		"grant_type":    {"authorization_code"},
		"code_verifier": {p.Verifier},
	})
	if err != nil {
		return "", fmt.Errorf("Google didn't accept the sign-in: %v", err)
	}
	if tok.RefreshToken == "" {
		return "", errors.New("Google didn't return a refresh token; remove the app's access at myaccount.google.com/permissions and sign in again")
	}
	b.UpdateAuth(func(a *AuthData) {
		a.YouTube = YouTubeAuth{AccessToken: tok.AccessToken, RefreshToken: tok.RefreshToken,
			ExpiresAt: time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second), ClientID: set.YouTube.ClientID}
	})
	// Which channel did they sign in as?
	title := ""
	raw, code2, err := b.ytSend.apiCall(ctx, "GET", "/channels?part=snippet&mine=true", nil)
	if err == nil && code2 == 200 {
		var v struct {
			Items []struct {
				ID      string `json:"id"`
				Snippet struct {
					Title string `json:"title"`
				} `json:"snippet"`
			} `json:"items"`
		}
		_ = json.Unmarshal(raw, &v)
		if len(v.Items) > 0 {
			title = v.Items[0].Snippet.Title
			b.UpdateAuth(func(a *AuthData) {
				a.YouTube.ChannelID = v.Items[0].ID
				a.YouTube.ChannelTitle = title
			})
		}
	}
	b.logActivity("info", "youtube", "Signed in to YouTube"+map[bool]string{true: " as " + title, false: ""}[title != ""])
	if !set.YouTube.Replies {
		_ = b.UpdateSettings(func(s *Settings) { s.YouTube.Replies = true })
	}
	b.ytSend.Reconfigure()
	return title, nil
}

func (b *Bot) youtubeAccessToken(ctx context.Context) (string, error) {
	a := b.Auth().YouTube
	if a.RefreshToken == "" {
		return "", errors.New("not signed in to YouTube")
	}
	if a.AccessToken != "" && time.Until(a.ExpiresAt) > 2*time.Minute {
		return a.AccessToken, nil
	}
	set := b.Settings()
	tok, err := googleToken(ctx, url.Values{
		"client_id":     {set.YouTube.ClientID},
		"client_secret": {set.YouTube.ClientSecret},
		"refresh_token": {a.RefreshToken},
		"grant_type":    {"refresh_token"},
	})
	if err != nil {
		if errors.Is(err, errUnauthorized) {
			b.UpdateAuth(func(x *AuthData) { x.YouTube = YouTubeAuth{} })
			return "", errors.New("YouTube sign-in expired; sign in again in Settings")
		}
		return "", err
	}
	b.UpdateAuth(func(x *AuthData) {
		x.YouTube.AccessToken = tok.AccessToken
		x.YouTube.ExpiresAt = time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second)
		if tok.RefreshToken != "" {
			x.YouTube.RefreshToken = tok.RefreshToken
		}
	})
	return tok.AccessToken, nil
}

func (b *Bot) youtubeLogout() {
	a := b.Auth().YouTube
	if a.RefreshToken != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		req, _ := http.NewRequestWithContext(ctx, "POST", "https://oauth2.googleapis.com/revoke",
			strings.NewReader(url.Values{"token": {a.RefreshToken}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if os.Getenv("GDRB_GOOGLE_TOKEN_URL") == "" { // don't call Google during tests
			if resp, err := authHTTP.Do(req); err == nil {
				resp.Body.Close()
			}
		}
		cancel()
	}
	b.UpdateAuth(func(x *AuthData) { x.YouTube = YouTubeAuth{} })
	b.ytSend.setErr("")
	b.logActivity("info", "youtube", "Signed out of YouTube replies")
	b.ytSend.Reconfigure()
}

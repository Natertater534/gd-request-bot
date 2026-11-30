package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

var errUnauthorized = errors.New("unauthorized")

func twitchIDBase() string {
	if v := strings.TrimRight(os.Getenv("GDRB_TWITCH_ID_URL"), "/"); v != "" {
		return v
	}
	return "https://id.twitch.tv"
}

var authHTTP = &http.Client{Timeout: 20 * time.Second}

type twitchTokenResp struct {
	AccessToken  string   `json:"access_token"`
	RefreshToken string   `json:"refresh_token"`
	ExpiresIn    int      `json:"expires_in"`
	Scope        []string `json:"scope"`
	Message      string   `json:"message"`
}

type twitchValidateResp struct {
	ClientID  string   `json:"client_id"`
	Login     string   `json:"login"`
	UserID    string   `json:"user_id"`
	Scopes    []string `json:"scopes"`
	ExpiresIn int      `json:"expires_in"`
}

func twitchValidate(ctx context.Context, token string) (*twitchValidateResp, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", twitchIDBase()+"/oauth2/validate", nil)
	req.Header.Set("Authorization", "OAuth "+token)
	resp, err := authHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 {
		return nil, errUnauthorized
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("validate: HTTP %d", resp.StatusCode)
	}
	var v twitchValidateResp
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		return nil, err
	}
	return &v, nil
}

func twitchTokenRequest(ctx context.Context, form url.Values) (*twitchTokenResp, error) {
	req, _ := http.NewRequestWithContext(ctx, "POST", twitchIDBase()+"/oauth2/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := authHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var t twitchTokenResp
	_ = json.Unmarshal(body, &t)
	if resp.StatusCode == 400 || resp.StatusCode == 401 || resp.StatusCode == 403 {
		msg := t.Message
		if msg == "" {
			msg = strings.TrimSpace(string(body))
		}
		return nil, fmt.Errorf("%w: %s", errUnauthorized, msg)
	}
	if resp.StatusCode != 200 || t.AccessToken == "" {
		return nil, fmt.Errorf("token request failed: HTTP %d", resp.StatusCode)
	}
	return &t, nil
}

// twitchAuthURL builds the "Log in with Twitch" link (authorization code flow).
func (b *Bot) twitchAuthURL() (string, error) {
	set := b.Settings()
	if set.Twitch.ClientID == "" || set.Twitch.ClientSecret == "" {
		return "", errors.New("add your Twitch app's Client ID and Client Secret first (Settings → Twitch)")
	}
	state := newID() + newID()
	b.oauthMu.Lock()
	b.oauthStates[state] = oauthPending{Provider: "twitch", Created: time.Now()}
	b.oauthMu.Unlock()
	q := url.Values{
		"response_type": {"code"},
		"client_id":     {set.Twitch.ClientID},
		"redirect_uri":  {b.baseURL() + "/auth/twitch/callback"},
		"scope":         {"chat:read chat:edit"},
		"state":         {state},
		"force_verify":  {"true"}, // lets you pick a separate bot account
	}
	return twitchIDBase() + "/oauth2/authorize?" + q.Encode(), nil
}

func (b *Bot) takeOAuthState(state, provider string) (oauthPending, bool) {
	b.oauthMu.Lock()
	defer b.oauthMu.Unlock()
	for k, v := range b.oauthStates {
		if time.Since(v.Created) > 20*time.Minute {
			delete(b.oauthStates, k)
		}
	}
	p, ok := b.oauthStates[state]
	if !ok || p.Provider != provider {
		return p, false
	}
	delete(b.oauthStates, state)
	return p, true
}

func (b *Bot) twitchFinishAuth(ctx context.Context, code, state string) (string, error) {
	if _, ok := b.takeOAuthState(state, "twitch"); !ok {
		return "", errors.New("this login link expired or was already used; click Log in with Twitch again")
	}
	set := b.Settings()
	tok, err := twitchTokenRequest(ctx, url.Values{
		"client_id":     {set.Twitch.ClientID},
		"client_secret": {set.Twitch.ClientSecret},
		"code":          {code},
		"grant_type":    {"authorization_code"},
		"redirect_uri":  {b.baseURL() + "/auth/twitch/callback"},
	})
	if err != nil {
		return "", fmt.Errorf("Twitch didn't accept the login: %v (double-check the Client Secret)", err)
	}
	v, err := twitchValidate(ctx, tok.AccessToken)
	if err != nil {
		return "", fmt.Errorf("couldn't check the new Twitch login: %v", err)
	}
	b.UpdateAuth(func(a *AuthData) {
		a.Twitch = TwitchAuth{
			AccessToken: tok.AccessToken, RefreshToken: tok.RefreshToken,
			ExpiresAt: time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second),
			Login:     v.Login, UserID: v.UserID, ValidatedAt: time.Now(), ClientID: set.Twitch.ClientID,
		}
	})
	b.logActivity("info", "twitch", "Logged in to Twitch as "+v.Login)
	b.twitch.Reconfigure()
	return v.Login, nil
}

// twitchCredentials returns the login + token for IRC, validating hourly and
// refreshing when needed. Empty token = read chat anonymously.
func (b *Bot) twitchCredentials(ctx context.Context) (login, token string, err error) {
	a := b.Auth().Twitch
	if a.AccessToken == "" {
		return "", "", nil
	}
	set := b.Settings()
	needCheck := time.Since(a.ValidatedAt) > 50*time.Minute || (!a.ExpiresAt.IsZero() && time.Until(a.ExpiresAt) < 10*time.Minute)
	if !needCheck {
		return a.Login, a.AccessToken, nil
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	v, verr := twitchValidate(cctx, a.AccessToken)
	if verr == nil && v.ExpiresIn > 600 {
		b.UpdateAuth(func(x *AuthData) {
			x.Twitch.ValidatedAt = time.Now()
			x.Twitch.Login = v.Login
			x.Twitch.UserID = v.UserID
			x.Twitch.ExpiresAt = time.Now().Add(time.Duration(v.ExpiresIn) * time.Second)
		})
		return v.Login, a.AccessToken, nil
	}
	if verr != nil && !errors.Is(verr, errUnauthorized) {
		// Network trouble: keep using what we have.
		return a.Login, a.AccessToken, nil
	}
	// Expired or expiring: refresh.
	if a.RefreshToken == "" || set.Twitch.ClientID == "" || set.Twitch.ClientSecret == "" {
		b.UpdateAuth(func(x *AuthData) { x.Twitch.AccessToken = "" })
		return "", "", errors.New("Twitch login expired; log in again so the bot can reply")
	}
	tok, rerr := twitchTokenRequest(cctx, url.Values{
		"client_id":     {set.Twitch.ClientID},
		"client_secret": {set.Twitch.ClientSecret},
		"grant_type":    {"refresh_token"},
		"refresh_token": {a.RefreshToken},
	})
	if rerr != nil {
		if errors.Is(rerr, errUnauthorized) {
			b.UpdateAuth(func(x *AuthData) { x.Twitch = TwitchAuth{} })
			return "", "", errors.New("Twitch login expired; log in again so the bot can reply")
		}
		return a.Login, a.AccessToken, nil
	}
	b.UpdateAuth(func(x *AuthData) {
		x.Twitch.AccessToken = tok.AccessToken
		if tok.RefreshToken != "" {
			x.Twitch.RefreshToken = tok.RefreshToken
		}
		x.Twitch.ExpiresAt = time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second)
		x.Twitch.ValidatedAt = time.Now()
	})
	return a.Login, tok.AccessToken, nil
}

// twitchAuthRejected runs when IRC refuses our token mid-session.
func (b *Bot) twitchAuthRejected() {
	b.UpdateAuth(func(x *AuthData) { x.Twitch.ValidatedAt = time.Time{} }) // force a check/refresh next connect
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, tok, err := b.twitchCredentials(ctx); err != nil || tok == "" {
		b.logActivity("error", "twitch", "Twitch login stopped working, so the bot is reading chat only. Log in again in Settings.")
		b.UpdateAuth(func(x *AuthData) { x.Twitch.AccessToken = "" })
	}
}

func (b *Bot) twitchLogout() {
	a := b.Auth().Twitch
	set := b.Settings()
	if a.AccessToken != "" && set.Twitch.ClientID != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		req, _ := http.NewRequestWithContext(ctx, "POST", twitchIDBase()+"/oauth2/revoke",
			strings.NewReader(url.Values{"client_id": {set.Twitch.ClientID}, "token": {a.AccessToken}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if resp, err := authHTTP.Do(req); err == nil {
			resp.Body.Close()
		}
		cancel()
	}
	b.UpdateAuth(func(x *AuthData) { x.Twitch = TwitchAuth{} })
	b.twitch.update(func(s *TwitchStatus) { s.AuthError = "" })
	b.logActivity("info", "twitch", "Logged out of Twitch; reading chat only")
	b.twitch.Reconfigure()
}

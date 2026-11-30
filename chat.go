package main

import (
	"strings"
	"time"
)

type PermLevel int

const (
	PermEveryone PermLevel = iota
	PermSub
	PermVIP
	PermMod
	PermBroadcaster
)

func (p PermLevel) String() string {
	switch p {
	case PermSub:
		return "subs"
	case PermVIP:
		return "vips"
	case PermMod:
		return "mods"
	case PermBroadcaster:
		return "broadcaster"
	}
	return "everyone"
}

// ChatMessage is a chat line from any platform, normalized.
type ChatMessage struct {
	Platform    string    `json:"platform"` // twitch | youtube | local
	ID          string    `json:"id"`
	UserID      string    `json:"userId"` // twitch user-id / youtube channel id
	Login       string    `json:"login"`  // twitch login / youtube handle (without @)
	Name        string    `json:"name"`   // display name
	Text        string    `json:"text"`
	Broadcaster bool      `json:"broadcaster,omitempty"`
	Mod         bool      `json:"mod,omitempty"`
	VIP         bool      `json:"vip,omitempty"`
	Sub         bool      `json:"sub,omitempty"`
	Paid        bool      `json:"paid,omitempty"` // YouTube Super Chat
	Color       string    `json:"color,omitempty"`
	Time        time.Time `json:"time"`
}

func (m *ChatMessage) Perm() PermLevel {
	switch {
	case m.Broadcaster || m.Platform == "local":
		return PermBroadcaster
	case m.Mod:
		return PermMod
	case m.VIP:
		return PermVIP
	case m.Sub:
		return PermSub
	}
	return PermEveryone
}

func (m *ChatMessage) Mention() string {
	n := m.Name
	if n == "" {
		n = m.Login
	}
	if m.Platform == "local" {
		return ""
	}
	return "@" + strings.TrimPrefix(n, "@")
}

func (m *ChatMessage) userKey() string {
	id := m.UserID
	if id == "" {
		id = m.Login
	}
	return m.Platform + ":" + strings.ToLower(id)
}

// matchesBlocked reports whether a blocked-user entry refers to this chatter.
func (u BlockedUser) matches(platform, userID, login, name string) bool {
	if u.Platform != platform {
		return false
	}
	if u.ID != "" && strings.EqualFold(u.ID, userID) {
		return true
	}
	n := strings.TrimPrefix(u.Name, "@")
	if n == "" {
		return false
	}
	return strings.EqualFold(n, strings.TrimPrefix(login, "@")) || strings.EqualFold(n, strings.TrimPrefix(name, "@"))
}

func platformLabel(p string) string {
	switch p {
	case "twitch":
		return "Twitch"
	case "youtube":
		return "YouTube"
	}
	return "Dashboard"
}

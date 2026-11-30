package main

import "testing"

func TestParseIRCPrivmsg(t *testing.T) {
	line := `@badge-info=subscriber/14;badges=moderator/1,subscriber/12;client-nonce=abc;color=#FF0000;display-name=Cool\sGuy;emotes=;first-msg=0;flags=;id=af79572d-ac90-47a3-aeee-f629ae86ffd5;mod=1;returning-chatter=0;room-id=641972806;subscriber=1;tmi-sent-ts=1794247652482;turbo=0;user-id=1140909787;user-type=mod :coolguy!coolguy@coolguy.tmi.twitch.tv PRIVMSG #nater :!req 10565740 pls`
	m := parseIRC(line)
	if m.Command != "PRIVMSG" || m.Nick() != "coolguy" || len(m.Params) != 2 || m.Params[0] != "#nater" {
		t.Fatalf("bad parse: %+v", m)
	}
	if m.Tags["display-name"] != "Cool Guy" {
		t.Errorf("tag unescape: %q", m.Tags["display-name"])
	}
	cm := twitchChatMessage(m)
	if cm.Text != "!req 10565740 pls" || !cm.Mod || !cm.Sub || cm.Broadcaster || cm.VIP {
		t.Errorf("bad chat message: %+v", cm)
	}
	if cm.UserID != "1140909787" || cm.ID != "af79572d-ac90-47a3-aeee-f629ae86ffd5" || cm.Perm() != PermMod {
		t.Errorf("ids/perm wrong: %+v", cm)
	}
}

func TestParseIRCBadges(t *testing.T) {
	for line, want := range map[string]PermLevel{
		`@badges=broadcaster/1;user-id=1 :a!a@a.tmi.twitch.tv PRIVMSG #a :hi`:     PermBroadcaster,
		`@badges=vip/1;vip=1;user-id=2 :b!b@b.tmi.twitch.tv PRIVMSG #a :hi`:       PermVIP,
		`@badges=founder/0;user-id=3 :c!c@c.tmi.twitch.tv PRIVMSG #a :hi`:         PermSub,
		`@badges=premium/1;user-id=4 :d!d@d.tmi.twitch.tv PRIVMSG #a :hi`:         PermEveryone,
		`@badges=;mod=0;subscriber=0;user-id=5 :e!e@e.tmi.twitch.tv PRIVMSG #a :`: PermEveryone,
	} {
		if got := twitchChatMessage(parseIRC(line)).Perm(); got != want {
			t.Errorf("%s: perm %v want %v", line, got, want)
		}
	}
}

func TestParseIRCMisc(t *testing.T) {
	m := parseIRC("PING :tmi.twitch.tv")
	if m.Command != "PING" || m.Trailing() != "tmi.twitch.tv" {
		t.Errorf("ping: %+v", m)
	}
	m = parseIRC(":tmi.twitch.tv 001 justinfan123 :Welcome, GLHF!")
	if m.Command != "001" || m.Params[0] != "justinfan123" || m.Trailing() != "Welcome, GLHF!" {
		t.Errorf("001: %+v", m)
	}
	m = parseIRC("@emote-only=0;followers-only=1440;r9k=0;room-id=71092938;slow=0;subs-only=0 :tmi.twitch.tv ROOMSTATE #xqc")
	if m.Command != "ROOMSTATE" || m.Tags["room-id"] != "71092938" || m.Params[0] != "#xqc" {
		t.Errorf("roomstate: %+v", m)
	}
	m = parseIRC("@id=1;user-id=9 :x!x@x.tmi.twitch.tv PRIVMSG #a :\x01ACTION waves\x01")
	if twitchChatMessage(m).Text != "waves" {
		t.Errorf("action: %q", twitchChatMessage(m).Text)
	}
	if got := unescapeTag(`a\:b\sc\\d\ne`); got != "a;b c\\d\ne" {
		t.Errorf("unescape: %q", got)
	}
}

func TestNormalizeTwitchChannel(t *testing.T) {
	for in, want := range map[string]string{
		"Nater": "nater", "#nater": "nater", "@nater": "nater", "https://www.twitch.tv/Nater_GD": "nater_gd",
		"twitch.tv/nater/videos": "nater", "bad name!": "",
	} {
		if got := normalizeTwitchChannel(in); got != want {
			t.Errorf("normalizeTwitchChannel(%q) = %q want %q", in, got, want)
		}
	}
}

func TestHotkeyParse(t *testing.T) {
	ok := map[string]string{"ctrl+alt+n": "Ctrl+Alt+N", "F8": "F8", "Ctrl+Shift+F9": "Ctrl+Shift+F9", "alt+num5": "Alt+Num5", "Pause": "Pause"}
	for in, want := range ok {
		h, err := ParseHotkey(in)
		if err != nil || h.String() != want {
			t.Errorf("ParseHotkey(%q) = %q, %v; want %q", in, h.String(), err, want)
		}
	}
	for _, bad := range []string{"N", "Shift+N", "Ctrl+", "Ctrl+Alt", "Ctrl+Q+W", "Ctrl+Banana", ""} {
		if _, err := ParseHotkey(bad); err == nil {
			t.Errorf("ParseHotkey(%q) should fail", bad)
		}
	}
	h, _ := ParseHotkey("Ctrl+Alt+N")
	if h.winMods() != 0x3 || h.VK != 'N' {
		t.Errorf("mods/vk: %x %x", h.winMods(), h.VK)
	}
}

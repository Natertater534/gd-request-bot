package main

import (
	"strings"
	"testing"
	"time"
)

// Shapes copied from a real live_chat page / get_live_chat response (Nov 2026),
// trimmed and with made-up names.
const samplePopoutPage = `<!DOCTYPE html><html><head><title>Live chat</title></head><body>
<script nonce="abc">ytcfg.set({"INNERTUBE_API_KEY":"AIzaTESTKEY123","INNERTUBE_CLIENT_VERSION":"2.20261105.05.01","INNERTUBE_CONTEXT":{"client":{"clientVersion":"2.20261105.05.01"}}});</script>
<script nonce="abc">window["ytInitialData"] = {"responseContext":{"serviceTrackingParams":[]},"contents":{"liveChatRenderer":{"continuations":[{"invalidationContinuationData":{"invalidationId":{"objectSource":1056},"timeoutMs":10000,"continuation":"TOPCONT","clickTrackingParams":"x"}}],"actions":[{"clickTrackingParams":"x","addChatItemAction":{"item":{"liveChatTextMessageRenderer":{"message":{"runs":[{"text":"old message } with brace"}]},"authorName":{"simpleText":"@old"},"id":"OLD1","timestampUsec":"1000"}}}}],"header":{"liveChatHeaderRenderer":{"overflowMenu":{},"viewSelector":{"sortFilterSubMenuRenderer":{"subMenuItems":[{"title":"Top chat","selected":true,"continuation":{"reloadContinuationData":{"continuation":"TOP_RELOAD","clickTrackingParams":"x"}}},{"title":"Live chat","selected":false,"continuation":{"reloadContinuationData":{"continuation":"LIVE_RELOAD","clickTrackingParams":"x"}}}]}}}},"trackingParams":"x"}},"trackingParams":"x"};</script>
</body></html>`

const sampleChatResponse = `{"responseContext":{},"continuationContents":{"liveChatContinuation":{"continuations":[{"invalidationContinuationData":{"invalidationId":{"objectSource":1056},"timeoutMs":10000,"continuation":"NEXT_TOKEN","clickTrackingParams":"x"}}],"actions":[
{"clickTrackingParams":"x","addChatItemAction":{"item":{"liveChatTextMessageRenderer":{"message":{"runs":[{"text":"!req 10565740 "},{"emoji":{"emojiId":"UCx/abc","shortcuts":[":cat-orange-whistling:"],"searchTerms":["cat"],"isCustomEmoji":true}},{"text":" pls"}]},"authorName":{"simpleText":"@ModPerson"},"authorPhoto":{},"authorExternalChannelId":"UCmod00000000000000000001","authorBadges":[{"liveChatAuthorBadgeRenderer":{"icon":{"iconType":"MODERATOR"},"tooltip":"Moderator","accessibility":{"accessibilityData":{"label":"Moderator"}}}}],"id":"MSG1","timestampUsec":"1794247363043344"}},"clientId":"c1"}},
{"clickTrackingParams":"x","removeChatItemAction":{"targetItemId":"MSG0"}},
{"clickTrackingParams":"x","addChatItemAction":{"item":{"liveChatTextMessageRenderer":{"message":{"runs":[{"text":"!next"}]},"authorName":{"simpleText":"@TheStreamer"},"authorExternalChannelId":"UCown00000000000000000001","authorBadges":[{"liveChatAuthorBadgeRenderer":{"icon":{"iconType":"OWNER"},"tooltip":"Owner"}}],"id":"MSG2","timestampUsec":"1794247364000000"}}}},
{"clickTrackingParams":"x","addChatItemAction":{"item":{"liveChatTextMessageRenderer":{"message":{"runs":[{"text":"hi "},{"emoji":{"emojiId":"😂","shortcuts":[":joy:"],"isCustomEmoji":false}}]},"authorName":{"simpleText":"@Member1"},"authorExternalChannelId":"UCmem00000000000000000001","authorBadges":[{"liveChatAuthorBadgeRenderer":{"customThumbnail":{"thumbnails":[{"url":"https://x"}]},"tooltip":"Member (6 months)"}}],"id":"MSG3","timestampUsec":"1794247365000000"}}}},
{"clickTrackingParams":"x","addChatItemAction":{"item":{"liveChatPaidMessageRenderer":{"message":{"runs":[{"text":"!req 128"}]},"authorName":{"simpleText":"@Donor"},"authorExternalChannelId":"UCdon00000000000000000001","purchaseAmountText":{"simpleText":"$5.00"},"id":"MSG4","timestampUsec":"1794247366000000"}}}},
{"clickTrackingParams":"x","addChatItemAction":{"item":{"liveChatViewerEngagementMessageRenderer":{"id":"SYS","message":{"runs":[{"text":"Welcome to live chat!"}]}}}}}
]}}}`

func TestExtractInitialDataAndContinuation(t *testing.T) {
	d, err := extractInitialData(samplePopoutPage)
	if err != nil {
		t.Fatal(err)
	}
	if d.Contents.LiveChatRenderer == nil {
		t.Fatal("no liveChatRenderer")
	}
	if got := pickContinuation(d); got != "LIVE_RELOAD" {
		t.Errorf("want LIVE_RELOAD (unfiltered live chat), got %q", got)
	}
	if m := reAPIKey.FindStringSubmatch(samplePopoutPage); m == nil || m[1] != "AIzaTESTKEY123" {
		t.Errorf("api key not found")
	}
	if m := reClientVer.FindStringSubmatch(samplePopoutPage); m == nil || m[1] != "2.20261105.05.01" {
		t.Errorf("client version not found")
	}
}

func TestPickContinuationFallback(t *testing.T) {
	page := strings.Replace(samplePopoutPage, `"subMenuItems"`, `"otherItems"`, 1)
	d, err := extractInitialData(page)
	if err != nil {
		t.Fatal(err)
	}
	if got := pickContinuation(d); got != "TOPCONT" {
		t.Errorf("fallback continuation: got %q", got)
	}
}

func TestNoChatPage(t *testing.T) {
	page := `<script>var ytInitialData = {"contents":{"messageRenderer":{"text":{"runs":[{"text":"Chat is disabled for this live stream."}]}}}};</script>`
	d, err := extractInitialData(page)
	if err != nil {
		t.Fatal(err)
	}
	if d.Contents.LiveChatRenderer != nil || d.Contents.MessageRenderer == nil ||
		d.Contents.MessageRenderer.Text.String() != "Chat is disabled for this live stream." {
		t.Errorf("unexpected: %+v", d.Contents)
	}
}

func TestParseChatResponse(t *testing.T) {
	msgs, next, wait, err := parseChatResponse([]byte(sampleChatResponse))
	if err != nil {
		t.Fatal(err)
	}
	if next != "NEXT_TOKEN" || wait != 2*time.Second {
		t.Errorf("next=%q wait=%v", next, wait)
	}
	if len(msgs) != 4 {
		t.Fatalf("want 4 messages, got %d", len(msgs))
	}
	m := msgs[0]
	if m.Text != "!req 10565740 :cat-orange-whistling: pls" || m.Name != "ModPerson" || !m.Mod || m.UserID != "UCmod00000000000000000001" {
		t.Errorf("msg0: %+v", m)
	}
	if m.Time.UnixMicro() != 1794247363043344 {
		t.Errorf("timestamp: %v", m.Time)
	}
	if !msgs[1].Broadcaster || msgs[1].Perm() != PermBroadcaster {
		t.Errorf("owner badge not detected: %+v", msgs[1])
	}
	if !msgs[2].Sub || msgs[2].Text != "hi 😂" || msgs[2].Perm() != PermSub {
		t.Errorf("member: %+v", msgs[2])
	}
	if !msgs[3].Paid || msgs[3].Text != "!req 128" {
		t.Errorf("paid: %+v", msgs[3])
	}
}

func TestParseChatEnded(t *testing.T) {
	if _, _, _, err := parseChatResponse([]byte(`{"responseContext":{}}`)); err != errChatEnded {
		t.Errorf("want errChatEnded, got %v", err)
	}
	if _, _, _, err := parseChatResponse([]byte(`{"continuationContents":{"liveChatContinuation":{"actions":[]}}}`)); err != errChatEnded {
		t.Errorf("no continuation should end chat, got %v", err)
	}
	_, _, wait, err := parseChatResponse([]byte(`{"continuationContents":{"liveChatContinuation":{"continuations":[{"timedContinuationData":{"timeoutMs":8000,"continuation":"T"}}]}}}`))
	if err != nil || wait != 5*time.Second {
		t.Errorf("timed: wait=%v err=%v", wait, err)
	}
}

func TestParseYouTubeTarget(t *testing.T) {
	cases := map[string]ytTarget{
		"@NaterGD":                         {"handle", "@NaterGD"},
		"natergd":                          {"handle", "@natergd"},
		"https://www.youtube.com/@NaterGD": {"handle", "@NaterGD"},
		"youtube.com/@NaterGD/streams":     {"handle", "@NaterGD"},
		"https://www.youtube.com/watch?v=4t4AQ15yj1M": {"video", "4t4AQ15yj1M"},
		"https://youtu.be/4t4AQ15yj1M?si=abc":         {"video", "4t4AQ15yj1M"},
		"https://www.youtube.com/live/4t4AQ15yj1M":    {"video", "4t4AQ15yj1M"},
		"4t4AQ15yj1M":              {"video", "4t4AQ15yj1M"},
		"UCSJ4gkVC6NrvII8umztf0Ow": {"channel", "UCSJ4gkVC6NrvII8umztf0Ow"},
		"https://www.youtube.com/channel/UCSJ4gkVC6NrvII8umztf0Ow":   {"channel", "UCSJ4gkVC6NrvII8umztf0Ow"},
		"https://studio.youtube.com/video/4t4AQ15yj1M/livestreaming": {"video", "4t4AQ15yj1M"},
		"https://www.youtube.com/c/SomeName":                         {"custom", "c/SomeName"},
	}
	for in, want := range cases {
		got, err := parseYouTubeTarget(in)
		if err != nil || got != want {
			t.Errorf("parseYouTubeTarget(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "https://example.com/x", "a b c"} {
		if _, err := parseYouTubeTarget(bad); err == nil {
			t.Errorf("parseYouTubeTarget(%q) should fail", bad)
		}
	}
	if p := (ytTarget{"handle", "@NaterGD"}).livePath(); p != "/@NaterGD/live" {
		t.Errorf("livePath: %s", p)
	}
}

func TestYouTubeBacklogHandling(t *testing.T) {
	y := &YouTubeReader{seen: map[string]time.Time{}}
	base := time.Unix(1794247000, 0)
	mk := func(id string, secs int) *ChatMessage {
		return &ChatMessage{ID: id, Text: "!req 1", Time: base.Add(time.Duration(secs) * time.Second)}
	}
	// fresh start: whole history skipped, even if the PC clock is way off
	if got := y.newMessages([]*ChatMessage{mk("a", 0), mk("b", 30)}, true); len(got) != 0 {
		t.Fatalf("fresh start should skip history, got %d", len(got))
	}
	if got := y.newMessages([]*ChatMessage{mk("b", 30), mk("c", 40)}, false); len(got) != 1 || got[0].ID != "c" {
		t.Fatalf("later batches: want only c, got %+v", got)
	}
	// reconnect: unseen messages from the last 2 minutes are caught up, old ones skipped
	got := y.newMessages([]*ChatMessage{mk("old", -500), mk("c", 40), mk("d", 100), mk("e", 110)}, true)
	if len(got) != 2 || got[0].ID != "d" || got[1].ID != "e" {
		t.Fatalf("reconnect catch-up: got %+v", got)
	}
}

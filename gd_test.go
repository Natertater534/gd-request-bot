package main

import (
	"errors"
	"testing"
)

const sampleBloodbath = `1:10565740:2:Bloodbath:5:3:6:503085:8:10:9:50:10:43712345:12:0:13:21:14:1612345:17:1:43:6:25::18:10:19:1:42:1:45:24785:3:V2hhdHMgdXAgZ3V5cyBpdHMgUmlvdA==:15:3:30:0:31:0:37:3:38:1:39:10:46:1:47:2:40:0:35:467339:57:0#503085:Riot:37415#1~|~467339~|~2~|~At the Speed of Light~|~3~|~1234~|~4~|~Dimrain47~|~5~|~9.56~|~6~|~~|~10~|~https%3A%2F%2Faudio.ngfiles.com%2F467000%2F467339_At_the_Speed_of_Light_FINA.mp3~|~7~|~~|~8~|~1#1:0:10#abcdef0123`

func TestParseSingleLevel(t *testing.T) {
	lv, err := parseLevelsResponse(sampleBloodbath)
	if err != nil {
		t.Fatal(err)
	}
	if len(lv) != 1 {
		t.Fatalf("want 1 level, got %d", len(lv))
	}
	l := lv[0]
	checks := map[string][2]any{
		"id":         {l.ID, int64(10565740)},
		"name":       {l.Name, "Bloodbath"},
		"creator":    {l.Creator, "Riot"},
		"diff":       {l.DiffKey, "extreme_demon"},
		"diffLabel":  {l.Difficulty, "Extreme Demon"},
		"stars":      {l.Stars, 10},
		"rating":     {l.Rating, "epic"},
		"length":     {l.LengthKey, "long"},
		"song":       {l.Song, "At the Speed of Light"},
		"songAuthor": {l.SongAuthor, "Dimrain47"},
		"coins":      {l.Coins, 3},
		"verified":   {l.CoinsVerified, true},
		"desc":       {l.Description, "Whats up guys its Riot"},
		"downloads":  {l.Downloads, int64(43712345)},
	}
	for k, v := range checks {
		if v[0] != v[1] {
			t.Errorf("%s: got %v want %v", k, v[0], v[1])
		}
	}
}

func TestParseSearchResultsAndUnregisteredCreator(t *testing.T) {
	resp := `1:111:2:Bloodbath II:5:1:6:9:8:10:9:40:10:5:12:3:13:22:14:1:17::43:0:25::18:0:19:0:42:0:45:0:15:5:30:0:31:1:37:0:38:0:35:0|1:222:2:bloodbath:5:1:6:77:8:10:9:20:10:9:12:0:13:22:14:2:17::43:0:25::18:2:19:0:42:0:15:0:35:0#9:SomeGuy:900#:#2:0:10#zz`
	lv, err := parseLevelsResponse(resp)
	if err != nil {
		t.Fatal(err)
	}
	if len(lv) != 2 {
		t.Fatalf("want 2 levels, got %d", len(lv))
	}
	if lv[0].Creator != "SomeGuy" || lv[0].DiffKey != "harder" || lv[0].LengthKey != "platformer" || !lv[0].TwoPlayer {
		t.Errorf("level 0 wrong: %+v", lv[0])
	}
	if lv[0].Song != "Dry Out" || lv[0].SongAuthor != "DJVI" {
		t.Errorf("official song wrong: %q by %q", lv[0].Song, lv[0].SongAuthor)
	}
	if lv[1].Creator != "-" {
		t.Errorf("unregistered creator should be '-', got %q", lv[1].Creator)
	}
	if lv[1].DiffKey != "normal" || lv[1].Stars != 2 || lv[1].LengthKey != "tiny" || lv[1].Song != "Stereo Madness" {
		t.Errorf("level 1 wrong: %+v", lv[1])
	}
}

func TestParseDifficulties(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{`1:5:2:A:6:1:8:0:9:0:17::25:#1:x:1#`, "na"},
		{`1:5:2:A:6:1:8:10:9:10:17::25:1#1:x:1#`, "auto"},
		{`1:5:2:A:6:1:8:10:9:10:17::25:#1:x:1#`, "easy"},
		{`1:5:2:A:6:1:8:10:9:30:17::25:#1:x:1#`, "hard"},
		{`1:5:2:A:6:1:8:10:9:50:17::25:#1:x:1#`, "insane"},
		{`1:5:2:A:6:1:8:10:9:50:17:1:43:3:25:#1:x:1#`, "easy_demon"},
		{`1:5:2:A:6:1:8:10:9:50:17:1:43:4:25:#1:x:1#`, "medium_demon"},
		{`1:5:2:A:6:1:8:10:9:50:17:1:43:0:25:#1:x:1#`, "hard_demon"},
		{`1:5:2:A:6:1:8:10:9:50:17:1:43:5:25:#1:x:1#`, "insane_demon"},
		{`1:5:2:A:6:1:8:10:9:50:17:1:43:6:25:#1:x:1#`, "extreme_demon"},
	}
	for _, c := range cases {
		lv, err := parseLevelsResponse(c.raw)
		if err != nil || len(lv) != 1 {
			t.Fatalf("%s: err=%v n=%d", c.raw, err, len(lv))
		}
		if lv[0].DiffKey != c.want {
			t.Errorf("%s: got %s want %s", c.raw, lv[0].DiffKey, c.want)
		}
	}
}

func TestParseRatings(t *testing.T) {
	for raw, want := range map[string]string{
		`1:5:2:A:6:1:19:0:42:0#1:x:1#`:  "",
		`1:5:2:A:6:1:19:12:42:0#1:x:1#`: "featured",
		`1:5:2:A:6:1:19:12:42:1#1:x:1#`: "epic",
		`1:5:2:A:6:1:19:12:42:2#1:x:1#`: "legendary",
		`1:5:2:A:6:1:19:12:42:3#1:x:1#`: "mythic",
	} {
		lv, _ := parseLevelsResponse(raw)
		if len(lv) != 1 || lv[0].Rating != want {
			t.Errorf("%s: got %+v want %q", raw, lv, want)
		}
	}
}

func TestParseSongTitleWithHash(t *testing.T) {
	raw := `1:7:2:Hashy:6:4:35:99:12:0#4:Maker:44#1~|~99~|~2~|~Track #2~|~4~|~Artist#3:0:10#hh`
	lv, err := parseLevelsResponse(raw)
	if err != nil || len(lv) != 1 {
		t.Fatalf("err=%v n=%d", err, len(lv))
	}
	if lv[0].Song != "Track #2" || lv[0].SongAuthor != "Artist" || lv[0].Creator != "Maker" {
		t.Errorf("got %+v", lv[0])
	}
}

func TestParseErrorsAndEmpty(t *testing.T) {
	if lv, err := parseLevelsResponse("-1"); err != nil || len(lv) != 0 {
		t.Errorf("-1 should be empty, got %v %v", lv, err)
	}
	if _, err := parseLevelsResponse("error code: 1005"); !errors.Is(err, ErrGDBlocked) {
		t.Errorf("want ErrGDBlocked, got %v", err)
	}
	if _, err := parseLevelsResponse("<!DOCTYPE html><html>cloudflare</html>"); !errors.Is(err, ErrGDBlocked) {
		t.Errorf("want ErrGDBlocked for html, got %v", err)
	}
}

func TestExtractLevelID(t *testing.T) {
	cases := map[string]int64{
		"10565740": 10565740, "#10565740": 10565740, "id:128": 128, "(128)": 128,
		"https://gdbrowser.com/10565740": 10565740, "gdbrowser.com/10565740/": 10565740,
		"bloodbath": 0, "12345678901": 0, "0": 0, "": 0, "ID10565740": 10565740,
	}
	for in, want := range cases {
		if got := extractLevelID(in); got != want {
			t.Errorf("extractLevelID(%q) = %d want %d", in, got, want)
		}
	}
}

func TestParseRequestArgs(t *testing.T) {
	type r struct {
		id         int64
		name, note string
	}
	cases := map[string]r{
		"10565740":                 {10565740, "", ""},
		"10565740 pls play it":     {10565740, "", "pls play it"},
		"bloodbath":                {0, "bloodbath", ""},
		"sonic wave":               {0, "sonic wave", ""},
		`"sonic wave" first try?`:  {0, "sonic wave", "first try?"},
		"“the golden” 2nd attempt": {0, "the golden", "2nd attempt"},
		"":                         {0, "", ""},
	}
	for in, want := range cases {
		id, name, note := parseRequestArgs(in)
		if id != want.id || name != want.name || note != want.note {
			t.Errorf("parseRequestArgs(%q) = %d %q %q, want %+v", in, id, name, note, want)
		}
	}
}

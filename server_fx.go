package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Routes behind the Effects page, the difficulty-icon importer and the overlays'
// size reports. Like every other write, they only answer requests that carry
// the X-GDRB header (see Server.ServeHTTP), so other websites can't use them.

const maxSoundBytes = 5 << 20

// handleSoundFile serves a sound the streamer added (data/sounds).
func (s *Server) handleSoundFile(w http.ResponseWriter, r *http.Request) {
	name := filepath.Base(r.PathValue("name"))
	ctype := soundExts[strings.ToLower(filepath.Ext(name))]
	if ctype == "" || !reSoundID.MatchString("c:"+name) {
		http.NotFound(w, r)
		return
	}
	p := filepath.Join(s.b.soundsDir(), name)
	if fi, err := os.Stat(p); err != nil || fi.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, p)
}

// looksLikeAudio checks the first bytes really are MP3, WAV or OGG audio.
func looksLikeAudio(data []byte, ext string) bool {
	switch http.DetectContentType(data) {
	case "audio/mpeg":
		return ext == ".mp3"
	case "audio/wave":
		return ext == ".wav"
	case "application/ogg":
		return ext == ".ogg"
	}
	// an MP3 with no ID3 tag starts straight at a frame header
	return ext == ".mp3" && len(data) > 2 && data[0] == 0xFF && data[1]&0xE0 == 0xE0
}

func (s *Server) handleSoundUpload(w http.ResponseWriter, r *http.Request) {
	fail := func(msg string) { writeJSON(w, 200, map[string]any{"ok": false, "message": msg}) }
	name := cleanSoundName(r.PathValue("name"))
	if name == "" {
		fail("Use an MP3, WAV or OGG file.")
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxSoundBytes+1))
	if err != nil || len(data) == 0 {
		fail("That file couldn't be read.")
		return
	}
	if len(data) > maxSoundBytes {
		fail("That sound is over 5 MB. Short effects work best; trim it and try again.")
		return
	}
	if !looksLikeAudio(data, strings.ToLower(filepath.Ext(name))) {
		fail("That doesn't look like an MP3, WAV or OGG sound.")
		return
	}
	if len(s.b.customSounds()) >= 200 {
		fail("That's a lot of sounds. Remove a few first.")
		return
	}
	if err := os.MkdirAll(s.b.soundsDir(), 0o755); err != nil {
		fail("Couldn't create the sounds folder: " + err.Error())
		return
	}
	if err := os.WriteFile(filepath.Join(s.b.soundsDir(), name), data, 0o644); err != nil {
		fail("Couldn't save the sound: " + err.Error())
		return
	}
	s.b.logActivity("action", "local", "Added the sound \""+soundLabel(name)+"\"")
	s.b.stateChanged()
	writeJSON(w, 200, map[string]any{"ok": true, "id": "c:" + name, "message": "Added " + soundLabel(name)})
}

func (s *Server) handleSoundDelete(w http.ResponseWriter, r *http.Request) {
	name := filepath.Base(r.PathValue("name"))
	if soundExts[strings.ToLower(filepath.Ext(name))] == "" || !reSoundID.MatchString("c:"+name) {
		writeJSON(w, 200, map[string]any{"ok": false, "message": "No such sound"})
		return
	}
	_ = os.Remove(filepath.Join(s.b.soundsDir(), name))
	// moments that used it go quiet rather than pointing at a missing file
	_ = s.b.UpdateSettings(func(set *Settings) {
		for _, m := range set.Effects.Moments {
			if m.Sound == "c:"+name {
				m.Sound = ""
			}
		}
	})
	writeJSON(w, 200, map[string]any{"ok": true, "message": "Removed " + soundLabel(name)})
}

func (s *Server) handleFaceUpload(w http.ResponseWriter, r *http.Request) {
	if err := s.b.saveFace(r.PathValue("key"), r.Body); err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "message": "Couldn't use that image: " + err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleFaceDelete(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	switch {
	case key == "all":
		for _, k := range allDifficultyKeys {
			s.b.removeFace(k)
		}
	case slices.Contains(allDifficultyKeys, key):
		s.b.removeFace(key)
	default:
		writeJSON(w, 200, map[string]any{"ok": false, "message": "Unknown difficulty"})
		return
	}
	facesVersion.Store(time.Now().UnixMilli())
	s.b.stateChanged()
	writeJSON(w, 200, map[string]any{"ok": true})
}

// handleEffects saves the Effects page (it saves as you change things).
func (s *Server) handleEffects(w http.ResponseWriter, r *http.Request) {
	var e EffectsSettings
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&e); err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "message": "Couldn't read the effects: " + err.Error()})
		return
	}
	if err := s.b.UpdateSettings(func(set *Settings) { set.Effects = e }); err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "message": "Couldn't save settings.json: " + err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

var reFXElement = regexp.MustCompile(`^(queue|timer|completed|lives|t:[0-9]{1,4})$`)

// fxFire plays one moment on one overlay element right now: the Effects page's
// "Try it on stream" and Spotlight buttons. Text may carry settings that aren't
// saved yet, so a change can be tried before it is kept.
func (b *Bot) fxFire(a actionReq) string {
	set := b.Settings()
	m := set.Effects.Moments[a.ID]
	if m == nil || !reFXElement.MatchString(a.Name) {
		return ""
	}
	if a.Text != "" {
		var try FXMoment
		if json.Unmarshal([]byte(a.Text), &try) == nil {
			try.normalize(defaultEffects().Moments[a.ID])
			m = &try
		}
	}
	if ev := b.fxEvent(a.ID, a.Name, m, &set.Effects); ev != nil {
		b.hub.Broadcast("fx", ev)
	}
	return ""
}

// handleOverlaySeen records an overlay page's size report.
func (s *Server) handleOverlaySeen(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Page string `json:"page"`
		Gone bool   `json:"gone"` // the page is closing
		OverlayInfo
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in); err != nil || len(in.Page) == 0 || len(in.Page) > 40 || !reFXElement.MatchString(in.El) {
		writeJSON(w, 400, map[string]any{"ok": false})
		return
	}
	if in.Gone {
		if s.b.overlays.forget(in.Page) {
			s.b.stateChanged()
		}
	} else if s.b.overlays.report(in.Page, in.OverlayInfo) {
		s.b.stateChanged()
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

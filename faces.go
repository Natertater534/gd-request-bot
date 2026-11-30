package main

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

// Difficulty icons. The bot ships its own set (web/assets/difficulty/<key>.svg).
// A streamer can replace any of them with their own image from Settings; those
// live in data/faces/<key>.<ext> on their PC and are never part of the exe or
// the source.

var faceExts = map[string]string{"image/png": ".png", "image/webp": ".webp", "image/gif": ".gif", "image/jpeg": ".jpg"}

const maxFaceBytes = 2 << 20

// facesVersion changes whenever a custom icon is added or removed, so pages
// can reload the images (it is part of the image URL).
var facesVersion atomic.Int64

func init() { facesVersion.Store(time.Now().UnixMilli()) }

func (b *Bot) facesDir() string { return filepath.Join(b.dataDir, "faces") }

// customFace returns the path of the streamer's own icon for a difficulty ("" if none).
func (b *Bot) customFace(key string) string {
	if !slices.Contains(allDifficultyKeys, key) {
		return ""
	}
	for _, ext := range faceExts {
		p := filepath.Join(b.facesDir(), key+ext)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	return ""
}

type FacesInfo struct {
	Custom  []string `json:"custom"` // difficulty keys that have the streamer's own image
	Version int64    `json:"v"`
}

func (b *Bot) facesInfo() FacesInfo {
	info := FacesInfo{Custom: []string{}, Version: facesVersion.Load()}
	for _, k := range allDifficultyKeys {
		if b.customFace(k) != "" {
			info.Custom = append(info.Custom, k)
		}
	}
	sort.Strings(info.Custom)
	return info
}

func (b *Bot) removeFace(key string) {
	for _, ext := range faceExts {
		_ = os.Remove(filepath.Join(b.facesDir(), key+ext))
	}
}

// saveFace stores an uploaded image as the icon for one difficulty.
func (b *Bot) saveFace(key string, body io.Reader) error {
	if !slices.Contains(allDifficultyKeys, key) {
		return errors.New("unknown difficulty")
	}
	data, err := io.ReadAll(io.LimitReader(body, maxFaceBytes+1))
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return errors.New("the image is empty")
	}
	if len(data) > maxFaceBytes {
		return errors.New("that image is over 2 MB; use a smaller one")
	}
	ext := faceExts[http.DetectContentType(data)]
	if ext == "" {
		return errors.New("use a PNG, WebP, GIF or JPG image")
	}
	if err := os.MkdirAll(b.facesDir(), 0o755); err != nil {
		return err
	}
	b.removeFace(key)
	if err := os.WriteFile(filepath.Join(b.facesDir(), key+ext), data, 0o644); err != nil {
		return err
	}
	facesVersion.Store(time.Now().UnixMilli())
	b.stateChanged()
	return nil
}

// handleFace serves GET /difficulty/{key}: the streamer's image if there is one,
// otherwise the built-in icon.
func (s *Server) handleFace(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSuffix(r.PathValue("key"), ".svg")
	if !slices.Contains(allDifficultyKeys, key) {
		key = "na"
	}
	w.Header().Set("Cache-Control", "no-cache")
	if p := s.b.customFace(key); p != "" && r.URL.Query().Get("builtin") != "1" {
		http.ServeFile(w, r, p)
		return
	}
	data, err := webFS.ReadFile("web/assets/difficulty/" + key + ".svg")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	_, _ = w.Write(data)
}

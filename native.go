package main

import (
	"errors"
	"fmt"
	"strings"
)

// Native wraps the OS-specific bits: clipboard, typing into GD, global hotkeys.
type Native interface {
	SetClipboard(text string) error
	TypeText(text string, opt TypeOptions) error
	OpenURL(u string) error
	SetConsoleTitle(t string)
	// ApplyHotkeys replaces all global hotkeys. Returns per-action status
	// ("ok", "off" or an error message).
	ApplyHotkeys(binds map[string]string, cb func(action string)) map[string]string
}

type TypeOptions struct {
	ClearFirst bool
	PressEnter bool
}

// Hotkey is a parsed shortcut like "Ctrl+Alt+N".
type Hotkey struct {
	Ctrl, Alt, Shift, Win bool
	Key                   string
	VK                    uint32
}

var hotkeyKeys = func() map[string]uint32 {
	m := map[string]uint32{
		"Space": 0x20, "Tab": 0x09, "Enter": 0x0D, "Insert": 0x2D, "Delete": 0x2E, "Home": 0x24, "End": 0x23,
		"PageUp": 0x21, "PageDown": 0x22, "Up": 0x26, "Down": 0x28, "Left": 0x25, "Right": 0x27,
		"Pause": 0x13, "ScrollLock": 0x91, "PrintScreen": 0x2C,
		"NumMultiply": 0x6A, "NumAdd": 0x6B, "NumSubtract": 0x6D, "NumDecimal": 0x6E, "NumDivide": 0x6F,
		"Minus": 0xBD, "Equals": 0xBB, "Comma": 0xBC, "Period": 0xBE, "Slash": 0xBF, "Semicolon": 0xBA,
		"Quote": 0xDE, "Backquote": 0xC0, "BracketLeft": 0xDB, "BracketRight": 0xDD, "Backslash": 0xDC,
		"MediaNext": 0xB0, "MediaPrev": 0xB1, "MediaStop": 0xB2, "MediaPlayPause": 0xB3,
	}
	for c := 'A'; c <= 'Z'; c++ {
		m[string(c)] = uint32(c)
	}
	for c := '0'; c <= '9'; c++ {
		m[string(c)] = uint32(c)
		m["Num"+string(c)] = 0x60 + uint32(c-'0')
	}
	for i := 1; i <= 24; i++ {
		m[fmt.Sprintf("F%d", i)] = 0x6F + uint32(i)
	}
	return m
}()

// keys that are fine to bind with no modifier (they don't type anything)
var bareOK = map[string]bool{"Pause": true, "ScrollLock": true, "Insert": true,
	"MediaNext": true, "MediaPrev": true, "MediaStop": true, "MediaPlayPause": true}

func ParseHotkey(s string) (Hotkey, error) {
	var h Hotkey
	s = strings.TrimSpace(s)
	if s == "" {
		return h, errors.New("empty")
	}
	for _, part := range strings.Split(s, "+") {
		p := strings.TrimSpace(part)
		switch strings.ToLower(p) {
		case "ctrl", "control":
			h.Ctrl = true
			continue
		case "alt":
			h.Alt = true
			continue
		case "shift":
			h.Shift = true
			continue
		case "win", "windows", "meta", "super", "cmd":
			h.Win = true
			continue
		case "":
			return h, fmt.Errorf("%q isn't a valid shortcut", s)
		}
		if h.Key != "" {
			return h, fmt.Errorf("%q has more than one key", s)
		}
		found := false
		for name, vk := range hotkeyKeys {
			if strings.EqualFold(name, p) {
				h.Key, h.VK, found = name, vk, true
				break
			}
		}
		if !found {
			return h, fmt.Errorf("unknown key %q", p)
		}
	}
	if h.Key == "" {
		return h, fmt.Errorf("%q needs a key, not just modifiers", s)
	}
	hasMod := h.Ctrl || h.Alt || h.Shift || h.Win
	isF := len(h.Key) >= 2 && h.Key[0] == 'F' && h.Key[1] >= '0' && h.Key[1] <= '9'
	if !hasMod && !isF && !bareOK[h.Key] {
		return h, fmt.Errorf("%s on its own would block normal typing; add Ctrl/Alt/Shift", h.Key)
	}
	if h.Shift && !h.Ctrl && !h.Alt && !h.Win && !isF && !bareOK[h.Key] {
		return h, fmt.Errorf("Shift+%s would block typing capital letters/symbols; add Ctrl or Alt", h.Key)
	}
	return h, nil
}

func (h Hotkey) String() string {
	var p []string
	if h.Ctrl {
		p = append(p, "Ctrl")
	}
	if h.Alt {
		p = append(p, "Alt")
	}
	if h.Shift {
		p = append(p, "Shift")
	}
	if h.Win {
		p = append(p, "Win")
	}
	return strings.Join(append(p, h.Key), "+")
}

// winMods returns the RegisterHotKey modifier flags.
func (h Hotkey) winMods() uint32 {
	var m uint32
	if h.Alt {
		m |= 0x1
	}
	if h.Ctrl {
		m |= 0x2
	}
	if h.Shift {
		m |= 0x4
	}
	if h.Win {
		m |= 0x8
	}
	return m
}

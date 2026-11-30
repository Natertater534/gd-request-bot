//go:build !windows

package main

import (
	"os/exec"
	"runtime"
	"strings"
	"sync"
)

const nativePlatform = runtime.GOOS

// On non-Windows builds (used for development and tests) clipboard/typing are
// recorded in memory so tests can check them.
type otherNative struct {
	mu        sync.Mutex
	clipboard string
	typed     []string
}

var testNative = &otherNative{}

func newNative() Native { return testNative }

func (o *otherNative) SetClipboard(text string) error {
	o.mu.Lock()
	o.clipboard = text
	o.mu.Unlock()
	return nil
}

func (o *otherNative) TypeText(text string, opt TypeOptions) error {
	o.mu.Lock()
	o.typed = append(o.typed, text)
	o.mu.Unlock()
	return nil
}

func (o *otherNative) OpenURL(u string) error {
	if path, err := exec.LookPath("xdg-open"); err == nil {
		return exec.Command(path, u).Start()
	}
	return nil
}

func (o *otherNative) SetConsoleTitle(string) {}

func (o *otherNative) ApplyHotkeys(binds map[string]string, cb func(string)) map[string]string {
	st := map[string]string{}
	for k, v := range binds {
		if strings.TrimSpace(v) == "" {
			st[k] = "off"
		} else if _, err := ParseHotkey(v); err != nil {
			st[k] = err.Error()
		} else {
			st[k] = "only available on Windows"
		}
	}
	return st
}

func (o *otherNative) debug() map[string]any {
	o.mu.Lock()
	defer o.mu.Unlock()
	return map[string]any{"clipboard": o.clipboard, "typed": append([]string(nil), o.typed...)}
}

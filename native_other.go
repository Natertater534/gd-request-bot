//go:build !windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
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

// launchDetached starts a program that keeps running after this one stops. (On
// Windows this opens a console window of its own; here it is only used by tests.)
func launchDetached(exe string, args []string) error {
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// waitForExit returns once the program with this process id has stopped, or after max.
func waitForExit(pid int, max time.Duration) {
	deadline := time.Now().Add(max)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) == syscall.ESRCH {
			return
		}
		// stopped, but whoever started it hasn't asked how it went yet: it keeps its
		// number until then (Linux says so in /proc)
		if stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil {
			if i := strings.LastIndexByte(string(stat), ')'); i >= 0 && strings.HasPrefix(strings.TrimSpace(string(stat[i+1:])), "Z") {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func quietWindow(*exec.Cmd) {}

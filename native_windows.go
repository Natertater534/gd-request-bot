//go:build windows

package main

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const nativePlatform = "windows"

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")

	pRegisterHotKey     = user32.NewProc("RegisterHotKey")
	pUnregisterHotKey   = user32.NewProc("UnregisterHotKey")
	pGetMessageW        = user32.NewProc("GetMessageW")
	pPeekMessageW       = user32.NewProc("PeekMessageW")
	pPostThreadMessageW = user32.NewProc("PostThreadMessageW")
	pGetAsyncKeyState   = user32.NewProc("GetAsyncKeyState")
	pSendInput          = user32.NewProc("SendInput")
	pMapVirtualKeyW     = user32.NewProc("MapVirtualKeyW")
	pOpenClipboard      = user32.NewProc("OpenClipboard")
	pCloseClipboard     = user32.NewProc("CloseClipboard")
	pEmptyClipboard     = user32.NewProc("EmptyClipboard")
	pSetClipboardData   = user32.NewProc("SetClipboardData")

	pGlobalAlloc        = kernel32.NewProc("GlobalAlloc")
	pGlobalLock         = kernel32.NewProc("GlobalLock")
	pGlobalUnlock       = kernel32.NewProc("GlobalUnlock")
	pGlobalFree         = kernel32.NewProc("GlobalFree")
	pGetCurrentThreadId = kernel32.NewProc("GetCurrentThreadId")
	pSetConsoleTitleW   = kernel32.NewProc("SetConsoleTitleW")

	pShellExecuteW = shell32.NewProc("ShellExecuteW")
)

const (
	wmHotkey    = 0x0312
	wmQuit      = 0x0012
	modNoRepeat = 0x4000

	inputKeyboard  = 1
	keyeventfKeyUp = 0x0002

	vkBack   = 0x08
	vkReturn = 0x0D
)

type winMSG struct {
	Hwnd     uintptr
	Message  uint32
	_        uint32
	WParam   uintptr
	LParam   uintptr
	Time     uint32
	PtX      int32
	PtY      int32
	LPrivate uint32
}

// keyInput mirrors INPUT{type=INPUT_KEYBOARD, ki=KEYBDINPUT} on 64-bit Windows (40 bytes).
type keyInput struct {
	Type      uint32
	_         uint32
	Vk        uint16
	Scan      uint16
	Flags     uint32
	Time      uint32
	_         uint32
	ExtraInfo uintptr
	_         [8]byte
}

type winNative struct {
	mu       sync.Mutex
	threadID uintptr
	done     chan struct{}
	typeMu   sync.Mutex
}

func newNative() Native { return &winNative{} }

func (w *winNative) SetConsoleTitle(t string) {
	p, err := syscall.UTF16PtrFromString(t)
	if err == nil {
		pSetConsoleTitleW.Call(uintptr(unsafe.Pointer(p)))
	}
}

func (w *winNative) OpenURL(u string) error {
	verb, _ := syscall.UTF16PtrFromString("open")
	target, err := syscall.UTF16PtrFromString(u)
	if err != nil {
		return err
	}
	r, _, _ := pShellExecuteW.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(target)), 0, 0, 1)
	if r <= 32 {
		return fmt.Errorf("ShellExecute failed (%d)", r)
	}
	return nil
}

func (w *winNative) SetClipboard(text string) error {
	var ok uintptr
	for i := 0; i < 15; i++ {
		ok, _, _ = pOpenClipboard.Call(0)
		if ok != 0 {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if ok == 0 {
		return errors.New("another program is holding the clipboard")
	}
	defer pCloseClipboard.Call()
	pEmptyClipboard.Call()
	u16, err := syscall.UTF16FromString(text)
	if err != nil {
		return err
	}
	h, _, _ := pGlobalAlloc.Call(0x0002, uintptr(len(u16)*2)) // GMEM_MOVEABLE
	if h == 0 {
		return errors.New("out of memory")
	}
	p, _, _ := pGlobalLock.Call(h)
	if p == 0 {
		pGlobalFree.Call(h)
		return errors.New("couldn't lock clipboard memory")
	}
	copy(unsafe.Slice((*uint16)(unsafe.Pointer(p)), len(u16)), u16)
	pGlobalUnlock.Call(h)
	if r, _, _ := pSetClipboardData.Call(13, h); r == 0 { // CF_UNICODETEXT
		pGlobalFree.Call(h)
		return errors.New("SetClipboardData failed")
	}
	return nil
}

func keyDown(vk uint16) bool {
	r, _, _ := pGetAsyncKeyState.Call(uintptr(vk))
	return r&0x8000 != 0
}

func sendKey(vk uint16, up bool) error {
	scan, _, _ := pMapVirtualKeyW.Call(uintptr(vk), 0) // MAPVK_VK_TO_VSC
	in := keyInput{Type: inputKeyboard, Vk: vk, Scan: uint16(scan)}
	if up {
		in.Flags = keyeventfKeyUp
	}
	n, _, err := pSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	if n != 1 {
		return fmt.Errorf("SendInput was blocked: %v", err)
	}
	return nil
}

func tapKey(vk uint16, gap time.Duration) error {
	if err := sendKey(vk, false); err != nil {
		return err
	}
	time.Sleep(gap)
	if err := sendKey(vk, true); err != nil {
		return err
	}
	time.Sleep(gap)
	return nil
}

// TypeText types digits into whatever window has focus (GD's search box).
func (w *winNative) TypeText(text string, opt TypeOptions) error {
	if unsafe.Sizeof(keyInput{}) != 40 {
		return errors.New("typing isn't supported on this Windows build")
	}
	w.typeMu.Lock()
	defer w.typeMu.Unlock()
	// The hotkey's modifiers are probably still held; typing now would send
	// Ctrl+digits. Wait (up to 3s) for them to be released.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !keyDown(0x10) && !keyDown(0x11) && !keyDown(0x12) && !keyDown(0x5B) && !keyDown(0x5C) {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	time.Sleep(60 * time.Millisecond)
	if opt.ClearFirst {
		for i := 0; i < 25; i++ {
			if err := tapKey(vkBack, 6*time.Millisecond); err != nil {
				return err
			}
		}
	}
	for _, c := range text {
		if c < '0' || c > '9' {
			continue
		}
		if err := tapKey(uint16(c), 14*time.Millisecond); err != nil {
			return err
		}
	}
	if opt.PressEnter {
		time.Sleep(40 * time.Millisecond)
		return tapKey(vkReturn, 20*time.Millisecond)
	}
	return nil
}

func (w *winNative) ApplyHotkeys(binds map[string]string, cb func(action string)) map[string]string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.done != nil {
		pPostThreadMessageW.Call(w.threadID, wmQuit, 0, 0)
		select {
		case <-w.done:
		case <-time.After(2 * time.Second):
		}
		w.done = nil
	}
	status := map[string]string{}
	type reg struct {
		action string
		hk     Hotkey
	}
	var regs []reg
	actions := make([]string, 0, len(binds))
	for a := range binds {
		actions = append(actions, a)
	}
	sort.Strings(actions)
	seen := map[string]string{}
	for _, action := range actions {
		s := strings.TrimSpace(binds[action])
		if s == "" {
			status[action] = "off"
			continue
		}
		hk, err := ParseHotkey(s)
		if err != nil {
			status[action] = err.Error()
			continue
		}
		if other, dup := seen[hk.String()]; dup {
			status[action] = hk.String() + " is already used for " + other
			continue
		}
		seen[hk.String()] = action
		regs = append(regs, reg{action, hk})
	}
	if len(regs) == 0 {
		return status
	}

	type readyMsg struct {
		tid uintptr
		res map[string]string
	}
	ready := make(chan readyMsg, 1)
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(done)
		tid, _, _ := pGetCurrentThreadId.Call()
		var msg winMSG
		pPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 0) // create the message queue
		res := map[string]string{}
		ids := map[uintptr]string{}
		for i, r := range regs {
			id := uintptr(i + 1)
			ok, _, _ := pRegisterHotKey.Call(0, id, uintptr(r.hk.winMods()|modNoRepeat), uintptr(r.hk.VK))
			if ok == 0 {
				res[r.action] = r.hk.String() + " is taken by another program; pick a different shortcut"
				continue
			}
			ids[id] = r.action
			res[r.action] = "ok"
		}
		ready <- readyMsg{tid, res}
		for {
			r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
			if msg.Message == wmHotkey {
				if action, ok := ids[msg.WParam]; ok {
					go cb(action)
				}
			}
		}
		for id := range ids {
			pUnregisterHotKey.Call(0, id)
		}
	}()
	rm := <-ready
	w.threadID = rm.tid
	w.done = done
	for k, v := range rm.res {
		status[k] = v
	}
	return status
}

// launchDetached starts the bot's exe the way a double-click would: in a console
// window of its own, not tied to this program. (An update uses it to start the new
// version before this one stops.)
func launchDetached(exe string, args []string) error {
	verb, _ := syscall.UTF16PtrFromString("open")
	file, err := syscall.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = syscall.EscapeArg(a)
	}
	params, err := syscall.UTF16PtrFromString(strings.Join(quoted, " "))
	if err != nil {
		return err
	}
	dir, err := syscall.UTF16PtrFromString(filepath.Dir(exe))
	if err != nil {
		return err
	}
	const swShowNormal = 1
	r, _, _ := pShellExecuteW.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(file)),
		uintptr(unsafe.Pointer(params)), uintptr(unsafe.Pointer(dir)), swShowNormal)
	if r <= 32 {
		return fmt.Errorf("Windows wouldn't start it (code %d)", r)
	}
	return nil
}

// waitForExit returns once the program with this process id has stopped, or after max.
// The new version uses it after an update: the old one is still running when it starts
// this one, and saves its queue as it stops.
func waitForExit(pid int, max time.Duration) {
	h, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return // gone already
	}
	defer syscall.CloseHandle(h)
	_, _ = syscall.WaitForSingleObject(h, uint32(max/time.Millisecond))
}

// quietWindow keeps a helper program from flashing a console window.
func quietWindow(cmd *exec.Cmd) {
	const createNoWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

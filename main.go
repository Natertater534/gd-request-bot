package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// version is this build's version. A release build gets it from the release's tag
// (-ldflags "-X main.version=..." in .github/workflows/release.yml), so the number
// here only matters for builds made by hand: keep it at the newest release.
var version = "1.6.0"

var (
	logMu   sync.Mutex
	logFile *os.File
)

func logLine(kind, platform, text string) {
	ts := time.Now().Format("15:04:05")
	tag := ""
	switch platform {
	case "twitch":
		tag = "[Twitch] "
	case "youtube":
		tag = "[YouTube] "
	}
	prefix := map[string]string{"request": "+ ", "bot": "> ", "action": "* ", "error": "! ", "info": "  "}[kind]
	line := fmt.Sprintf("%s %s%s%s", ts, prefix, tag, text)
	logMu.Lock()
	defer logMu.Unlock()
	fmt.Println(line)
	if logFile != nil {
		fmt.Fprintln(logFile, time.Now().Format("2006-01-02 ")+line)
	}
}

func openLogFile(dataDir string) {
	p := filepath.Join(dataDir, "bot.log")
	if fi, err := os.Stat(p); err == nil && fi.Size() > 2<<20 {
		_ = os.Rename(p, p+".old")
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err == nil {
		logFile = f
	}
}

// resolveDataDir keeps everything in a "data" folder next to the exe, so the
// whole bot can be moved or backed up as one folder.
func resolveDataDir() string {
	if d := os.Getenv("GDRB_DATA_DIR"); d != "" {
		_ = os.MkdirAll(d, 0o755)
		return d
	}
	if exe, err := os.Executable(); err == nil {
		d := filepath.Join(filepath.Dir(exe), "data")
		if os.MkdirAll(d, 0o755) == nil {
			probe := filepath.Join(d, ".write-test")
			if os.WriteFile(probe, []byte("ok"), 0o600) == nil {
				_ = os.Remove(probe)
				return d
			}
		}
	}
	if cfg, err := os.UserConfigDir(); err == nil {
		d := filepath.Join(cfg, "GDRequestBot")
		_ = os.MkdirAll(d, 0o755)
		return d
	}
	return "."
}

func waitForEnter(msg string) {
	fmt.Println()
	fmt.Println(msg)
	done := make(chan struct{})
	go func() {
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
	}
}

func alreadyRunning(port int) bool {
	c := &http.Client{Timeout: 2 * time.Second}
	resp, err := c.Get("http://127.0.0.1:" + strconv.Itoa(port) + "/api/ping")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var v map[string]string
	_ = json.NewDecoder(resp.Body).Decode(&v)
	return v["app"] == "gdrequestbot"
}

func main() {
	// "--version" is how an update makes sure a freshly downloaded exe starts on this
	// PC before it replaces the one that works, so it must not touch anything.
	// "--after-update <old version> --wait-for <its process id>" is how the new exe is
	// started by the old one.
	updatedFrom, atStart, oldPid := "", false, 0
	for i := 1; i < len(os.Args); i++ {
		switch os.Args[i] {
		case "--version", "-version":
			fmt.Println(version)
			return
		case "--after-update":
			if i+1 < len(os.Args) {
				i++
				updatedFrom = os.Args[i]
			}
		case "--wait-for":
			if i+1 < len(os.Args) {
				i++
				oldPid, _ = strconv.Atoi(os.Args[i])
			}
		case "--at-start":
			atStart = true
		}
	}

	// The version that started this one is still running: it saves its queue as it
	// stops, and it holds the port and the keyboard shortcuts until it is gone. Nothing
	// is read or taken before that. (It stops within a second, four at the most; if it
	// somehow doesn't, this one carries on and finds the port taken.)
	if updatedFrom != "" && oldPid > 0 {
		fmt.Printf("GD Request Bot %s: waiting for the old version to close...\n", version)
		waitForExit(oldPid, 10*time.Second)
	}

	dataDir := resolveDataDir()
	openLogFile(dataDir)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	b, _ := NewBot(ctx, dataDir, version)
	b.upd.quit = stop
	b.native.SetConsoleTitle("GD Request Bot")
	set := b.Settings()
	dash := fmt.Sprintf("http://localhost:%d", set.Port)
	// after an update from the dashboard, that dashboard is still open and finds the new bot by itself
	noBrowser := os.Getenv("GDRB_NO_BROWSER") != "" || (updatedFrom != "" && !atStart)

	// "Install new versions when the bot starts": before the dashboard is up and chat is read
	if updatedFrom == "" && b.upd.atStart(ctx) {
		time.Sleep(300 * time.Millisecond)
		return
	}

	lns, err := listen(set)
	// right after an update the program that started this one is still letting go of the port
	for tries := 0; err != nil && updatedFrom != "" && !atStart && isAddrInUse(err) && tries < 100; tries++ {
		time.Sleep(200 * time.Millisecond)
		lns, err = listen(set)
	}
	if err != nil {
		if alreadyRunning(set.Port) {
			fmt.Println("GD Request Bot is already running, opening the dashboard instead.")
			if !noBrowser {
				_ = b.native.OpenURL(dash)
			}
			time.Sleep(2 * time.Second)
			return
		}
		fmt.Printf("Couldn't start the dashboard on port %d: %v\n", set.Port, err)
		if isAddrInUse(err) {
			fmt.Printf("Another program is using port %d. Open %s in Notepad,\nchange \"port\" to another number (like 7373) and start the bot again.\n",
				set.Port, filepath.Join(dataDir, "settings.json"))
		}
		waitForEnter("Press Enter to close.")
		os.Exit(1)
	}

	srv := &http.Server{Handler: NewServer(b), ReadHeaderTimeout: 10 * time.Second}
	for _, ln := range lns {
		go func() { _ = srv.Serve(ln) }()
	}
	b.Start()

	fmt.Println(strings.Repeat("=", 64))
	fmt.Printf(" GD Request Bot %s\n", version)
	fmt.Printf(" Dashboard:    %s\n", dash)
	fmt.Printf(" OBS overlay:  %s/overlay\n", dash)
	fmt.Printf(" Data folder:  %s\n", dataDir)
	fmt.Println(" Keep this window open while you stream. Close it to stop the bot.")
	fmt.Println(strings.Repeat("=", 64))
	if set.Twitch.Channel == "" && set.YouTube.Channel == "" {
		logLine("info", "", "First run: add your Twitch and/or YouTube channel in the dashboard.")
	}
	if updatedFrom != "" {
		b.upd.afterUpdate(updatedFrom)
	}
	if set.OpenBrowser && !noBrowser {
		go func() {
			time.Sleep(400 * time.Millisecond)
			if err := b.native.OpenURL(dash); err != nil {
				logLine("error", "", "Couldn't open your browser, go to "+dash)
			}
		}()
	}

	<-ctx.Done()
	logLine("info", "", "Shutting down…")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	_ = b.store.Flush()
}

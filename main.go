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

var version = "1.5.0"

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
	dataDir := resolveDataDir()
	openLogFile(dataDir)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	b, _ := NewBot(ctx, dataDir, version)
	b.native.SetConsoleTitle("GD Request Bot")
	set := b.Settings()
	dash := fmt.Sprintf("http://localhost:%d", set.Port)
	noBrowser := os.Getenv("GDRB_NO_BROWSER") != ""

	lns, err := listen(set)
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

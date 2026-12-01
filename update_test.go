package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// how an update starts the new exe: it is told which version it replaces, and which
// program to wait for before it reads anything
func startedWith(from string, more ...string) string {
	return strings.Join(append([]string{"--after-update", from, "--wait-for", strconv.Itoa(os.Getpid())}, more...), " ")
}

// TestMain lets this test program stand in for the bot's exe in the update tests:
// copied to a folder, it is both the old version that keeps running while it is
// replaced and the new version that gets downloaded, checked, swapped in and started.
func TestMain(m *testing.M) {
	if os.Getenv("GDRB_TEST_AS_BOT") == "1" {
		for i := 1; i < len(os.Args); i++ {
			switch os.Args[i] {
			case "--version":
				fmt.Println(os.Getenv("GDRB_TEST_VERSION"))
				os.Exit(0)
			case "--after-update":
				from := ""
				if i+1 < len(os.Args) {
					from = os.Args[i+1]
				}
				_ = os.WriteFile(os.Getenv("GDRB_TEST_MARK"), []byte("started after "+from+" with "+strings.Join(os.Args[1:], " ")), 0o644)
				os.Exit(0)
			}
		}
		// the old version: it just keeps running, the way the bot does
		fmt.Println("running")
		run := 60 * time.Second
		if ms, err := strconv.Atoi(os.Getenv("GDRB_TEST_RUN_MS")); err == nil {
			run = time.Duration(ms) * time.Millisecond
		}
		time.Sleep(run)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestVersionOrder(t *testing.T) {
	newer := [][2]string{
		{"1.6.0", "1.5.0"}, {"v1.6.0", "1.5.9"}, {"1.10.0", "1.9.9"}, {"2.0.0", "1.99.99"}, {"1.5.1", "1.5.0"},
		{"1.6", "1.5.9"}, {"1.6.0", "1.6.0-rc1"}, {"1.6.0-rc2", "1.6.0-rc1"}, {"1.6.0-rc10", "1.6.0-rc9"},
		{"1.6.1-rc1", "1.6.0"}, {"V2.0.0", "1.0.0"}, {"1.6.0+build7", "1.5.0"},
	}
	for _, c := range newer {
		if !versionNewer(c[0], c[1]) {
			t.Errorf("%s should be newer than %s", c[0], c[1])
		}
		if versionNewer(c[1], c[0]) {
			t.Errorf("%s should not be newer than %s", c[1], c[0])
		}
	}
	for _, c := range [][2]string{{"1.5.0", "1.5.0"}, {"v1.5.0", "1.5.0"}, {"1.5", "1.5.0"}, {"1.6.0-rc1", "1.6.0-rc1"}, {"1.5.0+a", "1.5.0+b"}} {
		if versionNewer(c[0], c[1]) || versionNewer(c[1], c[0]) {
			t.Errorf("%s and %s are the same version", c[0], c[1])
		}
	}
	// anything that isn't a version number is never an update
	for _, bad := range []string{"", "latest", "nightly", "1.x", "1.2.3.4", "v", "1..2", "-1.0.0", "1.6.0-", "9999999.0.0", "har har har"} {
		if versionNewer(bad, "1.0.0") {
			t.Errorf("%q must not count as newer", bad)
		}
		if versionNewer("9.9.9", bad) {
			t.Errorf("nothing is newer than the unreadable %q", bad)
		}
	}
}

func TestUpdateOnlyFromGitHub(t *testing.T) {
	ok := []string{
		"https://api.github.com/repos/Natertater534/gd-request-bot/releases/latest",
		"https://github.com/Natertater534/gd-request-bot/releases/download/v1.6.0/GDRequestBot.exe",
		"https://release-assets.githubusercontent.com/github-production-release-asset/1/abc?sig=x",
		"https://objects.githubusercontent.com/github-production-release-asset-2e65be/1/abc",
	}
	bad := []string{
		"http://github.com/Natertater534/gd-request-bot/releases/download/v1.6.0/GDRequestBot.exe", // not https
		"https://github.com.evil.example/x.exe", "https://evilgithubusercontent.com/x.exe", "https://githubusercontent.com.evil.example/x",
		"https://example.com/GDRequestBot.exe", "https://gist.github.com/x", "https://raw.github.com/x", "ftp://github.com/x", "https://127.0.0.1/x",
		"https://github.com@evil.example/x.exe",
	}
	for _, s := range ok {
		if u, err := url.Parse(s); err != nil || !updateHostOK(u) {
			t.Errorf("%s should be allowed", s)
		}
	}
	for _, s := range bad {
		if u, err := url.Parse(s); err == nil && updateHostOK(u) {
			t.Errorf("%s must not be allowed", s)
		}
	}
}

// fakeGitHub answers like api.github.com does for /releases/latest (the shape was
// copied from the real answer for this repository) and hands out the release's files.
type fakeGitHub struct {
	t   *testing.T
	srv *httptest.Server
	mu  sync.Mutex

	status     int    // answer of the release lookup (0 = 200)
	tag        string // "v1.6.0"
	body       string // release notes
	prerelease bool
	draft      bool
	files      map[string][]byte // asset name -> content
	noDigest   bool              // leave "digest" out, like an older GitHub
	lieSize    int64             // report this size for the exe instead of the real one
	lieDigest  string            // report this checksum for the exe
	redirectTo string            // send downloads on to this address
	truncate   bool              // cut the exe download short
	hits       map[string]int
}

func newFakeGitHub(t *testing.T) *fakeGitHub {
	g := &fakeGitHub{t: t, files: map[string][]byte{}, hits: map[string]int{}}
	g.srv = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.srv.Close)
	t.Setenv("GDRB_UPDATE_API", g.srv.URL+"/api")
	return g
}

func sumHex(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func (g *fakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.hits[r.URL.Path]++
	switch {
	case r.URL.Path == "/api/repos/"+updateRepo+"/releases/latest":
		if r.Header.Get("User-Agent") == "" {
			http.Error(w, "Request forbidden by administrative rules. Please make sure your request has a User-Agent header", 403)
			return
		}
		if g.status != 0 && g.status != 200 {
			w.WriteHeader(g.status)
			_, _ = io.WriteString(w, `{"message":"Not Found","status":"404"}`)
			return
		}
		var assets []map[string]any
		for name, content := range g.files {
			a := map[string]any{
				"url": g.srv.URL + "/api/repos/" + updateRepo + "/releases/assets/811031052", "id": 811031052, "node_id": "RA_kwDOWA0w8M4wV1oM",
				"name": name, "label": nil, "content_type": "application/x-msdownload", "state": "uploaded", "size": len(content),
				"digest": "sha256:" + sumHex(content), "download_count": 5, "created_at": "2026-11-30T04:01:02Z", "updated_at": "2026-11-30T04:01:04Z",
				"browser_download_url": g.srv.URL + "/dl/" + g.tag + "/" + name,
				"uploader":             map[string]any{"login": "Natertater534", "id": 113183670, "type": "User", "site_admin": false},
			}
			if name == updateAsset {
				if g.lieSize != 0 {
					a["size"] = g.lieSize
				}
				if g.lieDigest != "" {
					a["digest"] = "sha256:" + g.lieDigest
				}
			}
			if g.noDigest {
				delete(a, "digest")
			}
			assets = append(assets, a)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"url": g.srv.URL + "/api/repos/" + updateRepo + "/releases/462899364", "html_url": "https://github.com/" + updateRepo + "/releases/tag/" + g.tag,
			"id": 462899364, "node_id": "RE_kwDOWA0w8M4bl0ik", "tag_name": g.tag, "target_commitish": "main", "name": g.tag,
			"draft": g.draft, "immutable": false, "prerelease": g.prerelease,
			"created_at": "2026-11-30T03:58:41Z", "updated_at": "2026-11-30T04:01:04Z", "published_at": "2026-11-30T04:00:14Z",
			"author": map[string]any{"login": "Natertater534", "id": 113183670, "type": "User"},
			"assets": assets, "body": g.body,
			"tarball_url": "https://api.github.com/repos/" + updateRepo + "/tarball/" + g.tag,
			"reactions":   map[string]any{"total_count": 1, "eyes": 1},
		})
	case strings.HasPrefix(r.URL.Path, "/dl/"):
		name := r.URL.Path[strings.LastIndexByte(r.URL.Path, '/')+1:]
		content, ok := g.files[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if g.redirectTo != "" {
			http.Redirect(w, r, g.redirectTo, http.StatusFound)
			return
		}
		if g.truncate && name == updateAsset {
			w.Header().Set("Content-Length", fmt.Sprint(len(content)))
			_, _ = w.Write(content[:len(content)/2])
			if hj, ok := w.(http.Hijacker); ok { // drop the connection halfway
				if c, _, err := hj.Hijack(); err == nil {
					c.Close()
				}
			}
			return
		}
		_, _ = w.Write(content)
	default:
		http.NotFound(w, r)
	}
}

func (g *fakeGitHub) release(tag string, exe []byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.tag = tag
	if exe != nil {
		g.files[updateAsset] = exe
	}
	g.files["README.txt"] = []byte("GD Request Bot\n")
}

// updBot is a bot at `version` whose "exe" is a file in a scratch folder, with the
// parts of an update that touch the machine recorded instead of done.
type updBot struct {
	b        *Bot
	u        *Updater
	dir, exe string
	launched [][]string
	quits    atomic.Int32
	answer   string // what the downloaded exe says its version is ("" = whatever was released)
	preErr   error
	launchEr error
}

func newUpdBot(t *testing.T, g *fakeGitHub, version string) *updBot {
	t.Helper()
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	b, _ := NewBot(ctx, filepath.Join(dir, "data"), version)
	x := &updBot{b: b, u: b.upd, dir: dir, exe: filepath.Join(dir, "GDRequestBot.exe")}
	if err := os.WriteFile(x.exe, []byte("the old bot "+version), 0o755); err != nil {
		t.Fatal(err)
	}
	x.u.exePath = func() (string, error) { return x.exe, nil }
	x.u.preflight = func(ctx context.Context, exe string) (string, error) {
		if x.preErr != nil {
			return "", x.preErr
		}
		if x.answer != "" {
			return x.answer, nil
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		return strings.TrimPrefix(g.tag, "v"), nil
	}
	x.u.launch = func(exe string, args []string) error {
		if x.launchEr != nil {
			return x.launchEr
		}
		x.launched = append(x.launched, append([]string{exe}, args...))
		return nil
	}
	x.u.quit = func() { x.quits.Add(1) }
	return x
}

func (x *updBot) files(t *testing.T) []string {
	t.Helper()
	var out []string
	_ = filepath.WalkDir(x.dir, func(p string, d os.DirEntry, err error) error {
		rel, _ := filepath.Rel(x.dir, p)
		if err == nil && !d.IsDir() && !strings.HasPrefix(rel, "data") {
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	return out
}

func mustRead(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("reading %s: %v", p, err)
	}
	return string(b)
}

func TestUpdateCheck(t *testing.T) {
	g := newFakeGitHub(t)
	exe := []byte("MZ the new bot 1.6.0")
	g.release("v1.6.0", exe)
	g.body = "- Updates itself\r\n- Fixes"

	x := newUpdBot(t, g, "1.5.0")
	if i := x.u.Info(); !i.Supported || i.Available || i.Latest != "" || i.State != "idle" || i.Current != "1.5.0" {
		t.Fatalf("before any check: %+v", i)
	}
	if err := x.u.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	i := x.u.Info()
	if !i.Available || i.Latest != "1.6.0" || i.Size != int64(len(exe)) || i.CheckedAt == 0 || i.State != "idle" ||
		i.Notes != "- Updates itself\n- Fixes" || i.URL != "https://github.com/"+updateRepo+"/releases/tag/v1.6.0" {
		t.Fatalf("a newer release should be offered: %+v", i)
	}
	if x.u.sum != sumHex(exe) {
		t.Fatalf("the checksum should come from GitHub's answer, got %q", x.u.sum)
	}

	// a failed install stays on the dashboard when the bot looks again by itself
	x.u.set(func(i *UpdateInfo) { i.State, i.Error = "failed", "it broke" })
	_ = x.u.Check(context.Background())
	if i := x.u.Info(); i.State != "failed" || i.Error != "it broke" || !i.Available {
		t.Fatalf("looking again must not hide a failed install: %+v", i)
	}
	x.u.set(func(i *UpdateInfo) { i.State, i.Error = "idle", "" })
	// the tag's capital V is still a version
	g.release("V1.6.0", exe)
	_ = x.u.Check(context.Background())
	if i := x.u.Info(); !i.Available || i.Latest != "1.6.0" {
		t.Fatalf("V1.6.0 is version 1.6.0: %+v", i)
	}

	// the same version, and an older one, are not updates
	for _, tag := range []string{"v1.5.0", "v1.4.9", "1.5.0"} {
		g.release(tag, exe)
		if err := x.u.Check(context.Background()); err != nil {
			t.Fatal(err)
		}
		if i := x.u.Info(); i.Available || i.Pending || i.Latest != strings.TrimPrefix(tag, "v") {
			t.Fatalf("%s is not newer than 1.5.0: %+v", tag, i)
		}
	}

	// released, but the exe hasn't been attached yet (GitHub is still building it)
	g.release("v1.7.0", nil)
	g.mu.Lock()
	delete(g.files, updateAsset)
	g.mu.Unlock()
	_ = x.u.Check(context.Background())
	if i := x.u.Info(); i.Available || !i.Pending || i.Latest != "1.7.0" {
		t.Fatalf("a release without its exe is not installable yet: %+v", i)
	}

	// no checksum anywhere: never installable
	g.release("v1.7.0", exe)
	g.mu.Lock()
	g.noDigest = true
	g.mu.Unlock()
	_ = x.u.Check(context.Background())
	if i := x.u.Info(); i.Available || !i.Pending {
		t.Fatalf("without a checksum nothing may be offered: %+v", i)
	}
	// ...unless the checksum travels as a small file next to the exe
	g.mu.Lock()
	g.files[updateAsset+".sha256"] = []byte(sumHex(exe) + "  GDRequestBot.exe\n")
	g.mu.Unlock()
	_ = x.u.Check(context.Background())
	if i := x.u.Info(); !i.Available || x.u.sum != sumHex(exe) {
		t.Fatalf("the .sha256 file should do: %+v (sum %q)", i, x.u.sum)
	}
	g.mu.Lock()
	g.noDigest = false
	delete(g.files, updateAsset+".sha256")
	g.mu.Unlock()

	// drafts and pre-releases are not for everyone
	for _, set := range []func(){func() { g.prerelease = true }, func() { g.prerelease = false; g.draft = true }} {
		g.mu.Lock()
		set()
		g.mu.Unlock()
		_ = x.u.Check(context.Background())
		if i := x.u.Info(); i.Available || i.Latest != "" {
			t.Fatalf("a draft or pre-release must not be offered: %+v", i)
		}
	}
	g.mu.Lock()
	g.draft = false
	g.mu.Unlock()

	// a release that isn't named like a version
	g.release("har-har-har", exe)
	if err := x.u.Check(context.Background()); err == nil || x.u.Info().Available {
		t.Fatalf("an unreadable version name must not be offered (err %v)", err)
	}

	// no release at all is not an error
	g.mu.Lock()
	g.status = 404
	g.mu.Unlock()
	if err := x.u.Check(context.Background()); err != nil || x.u.Info().Available || x.u.Info().CheckError != "" {
		t.Fatalf("no releases yet: err %v, %+v", err, x.u.Info())
	}
	// being told to slow down, and GitHub being down, are said in plain words and keep what was known
	g.mu.Lock()
	g.status = 0
	g.mu.Unlock()
	g.release("v1.6.0", exe)
	_ = x.u.Check(context.Background())
	for status, want := range map[int]string{403: "slow down", 429: "slow down", 500: "error (500)"} {
		g.mu.Lock()
		g.status = status
		g.mu.Unlock()
		err := x.u.Check(context.Background())
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(x.u.Info().CheckError, want) {
			t.Fatalf("status %d should say %q, got %v", status, want, err)
		}
		if i := x.u.Info(); !i.Available || i.Latest != "1.6.0" {
			t.Fatalf("a check that got no answer must not forget the last good one: %+v", i)
		}
	}
	// offline
	g.srv.Close()
	if err := x.u.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "GitHub") {
		t.Fatalf("offline should be an error in plain words, got %v", err)
	}
}

func TestUpdateInstall(t *testing.T) {
	g := newFakeGitHub(t)
	exe := []byte("MZ the new bot 1.6.0 " + strings.Repeat("x", 300_000))
	g.release("v1.6.0", exe)
	x := newUpdBot(t, g, "1.5.0")

	if err := x.u.Install(context.Background(), false); err == nil {
		t.Fatal("nothing has been found yet, so there is nothing to install")
	}
	if err := x.u.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := x.u.Install(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if got := mustRead(t, x.exe); got != string(exe) {
		t.Fatalf("the exe should now be the new version (%d bytes, want %d)", len(got), len(exe))
	}
	if got := mustRead(t, filepath.Join(x.dir, "backup", "GDRequestBot-1.5.0.exe")); got != "the old bot 1.5.0" {
		t.Fatalf("the old version should be in backup, got %q", got)
	}
	if want := x.exe + " " + startedWith("1.5.0"); len(x.launched) != 1 || strings.Join(x.launched[0], " ") != want {
		t.Fatalf("the new exe should have been started once with %q, got %v", want, x.launched)
	}
	if i := x.u.Info(); i.State != "restarting" || i.Progress != 100 || i.Error != "" {
		t.Fatalf("after installing: %+v", i)
	}
	if f := x.files(t); strings.Join(f, ",") != "GDRequestBot.exe,backup/GDRequestBot-1.5.0.exe" {
		t.Fatalf("no leftovers expected, got %v", f)
	}
	time.Sleep(700 * time.Millisecond)
	if n := x.quits.Load(); n != 1 {
		t.Fatalf("the old program should stop itself once, got %d", n)
	}
	// a second click while it restarts does nothing
	if err := x.u.Install(context.Background(), false); err == nil || len(x.launched) != 1 {
		t.Fatalf("installing twice: err %v, started %d times", err, len(x.launched))
	}

	// The exe on the release was replaced after this bot looked (GitHub's own build took the
	// place of one attached by hand): the click installs what is there now, not what was seen.
	r := newUpdBot(t, g, "1.5.0")
	_ = r.u.Check(context.Background())
	rebuilt := []byte("MZ the new bot 1.6.0, built again")
	g.release("v1.6.0", rebuilt)
	if err := r.u.Install(context.Background(), false); err != nil || mustRead(t, r.exe) != string(rebuilt) {
		t.Fatalf("a replaced exe should install cleanly: %v", err)
	}
	// ...and when GitHub can't be asked again right then, what was seen is used
	o := newUpdBot(t, g, "1.5.0")
	_ = o.u.Check(context.Background())
	g.mu.Lock()
	g.status = 403
	g.mu.Unlock()
	if err := o.u.Install(context.Background(), false); err != nil || mustRead(t, o.exe) != string(rebuilt) {
		t.Fatalf("no second answer should not stop an install: %v", err)
	}
	g.mu.Lock()
	g.status = 0
	g.mu.Unlock()

	// at start the new exe is told so (it then opens the dashboard like a normal start)
	y := newUpdBot(t, g, "1.5.0")
	_ = y.u.Check(context.Background())
	if err := y.u.Install(context.Background(), true); err != nil || strings.Join(y.launched[0][1:], " ") != startedWith("1.5.0", "--at-start") {
		t.Fatalf("install at start: err %v, args %v", err, y.launched)
	}
}

// Whatever goes wrong, the exe that works must still be there, unchanged, with no
// leftovers next to it.
func TestUpdateFailuresChangeNothing(t *testing.T) {
	exe := []byte("MZ the new bot 1.6.0 " + strings.Repeat("y", 200_000))
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(exe) }))
	defer other.Close()

	cases := []struct {
		name   string
		break_ func(g *fakeGitHub, x *updBot)
		want   string
	}{
		{"the download doesn't match GitHub's checksum", func(g *fakeGitHub, x *updBot) { g.lieDigest = sumHex([]byte("something else")) }, "doesn't match"},
		{"the download is cut short", func(g *fakeGitHub, x *updBot) { g.truncate = true }, "Nothing was changed"},
		{"the file is bigger than GitHub said", func(g *fakeGitHub, x *updBot) { g.lieSize = int64(len(exe) - 10) }, "bigger than GitHub said"},
		{"the file is smaller than GitHub said", func(g *fakeGitHub, x *updBot) { g.lieSize = int64(len(exe) + 10) }, "incomplete"},
		{"the size is absurd", func(g *fakeGitHub, x *updBot) { g.lieSize = updateMaxSize + 1 }, "odd size"},
		{"the download is sent on to a server that isn't GitHub", func(g *fakeGitHub, x *updBot) { g.redirectTo = other.URL + "/GDRequestBot.exe" }, "isn't GitHub"},
		{"the new exe doesn't start here", func(g *fakeGitHub, x *updBot) { x.preErr = errors.New("access is denied") }, "wouldn't start on this PC"},
		{"the new exe is another version than the release says", func(g *fakeGitHub, x *updBot) { x.answer = "1.5.0" }, "not 1.6.0"},
		{"the new exe is in place but can't be started", func(g *fakeGitHub, x *updBot) { x.launchEr = errors.New("code 5") }, "the old one was put back"},
		{"the bot's folder is read-only", func(g *fakeGitHub, x *updBot) { x.exe = filepath.Join(x.dir, "nope", "GDRequestBot.exe") }, "Couldn't write next to the bot"},
		{"the release was taken down after it was offered", func(g *fakeGitHub, x *updBot) { g.tag = "v1.5.0" }, "isn't offered on GitHub any more"},
		{"the release lost its exe after it was offered", func(g *fakeGitHub, x *updBot) { delete(g.files, updateAsset) }, "isn't offered on GitHub any more"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := newFakeGitHub(t)
			g.release("v1.6.0", exe)
			x := newUpdBot(t, g, "1.5.0")
			if err := x.u.Check(context.Background()); err != nil {
				t.Fatal(err)
			}
			realExe := x.exe
			g.mu.Lock()
			c.break_(g, x)
			g.mu.Unlock()
			err := x.u.Install(context.Background(), false)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want an error with %q, got %v", c.want, err)
			}
			if i := x.u.Info(); i.State != "failed" || i.Error != err.Error() {
				t.Fatalf("the dashboard should be told: %+v", i)
			}
			if got := mustRead(t, realExe); got != "the old bot 1.5.0" {
				t.Fatalf("the working exe was touched: %q", got)
			}
			if f := x.files(t); strings.Join(f, ",") != "GDRequestBot.exe" {
				t.Fatalf("leftovers: %v", f)
			}
			if len(x.launched) != 0 || x.quits.Load() != 0 {
				t.Fatalf("nothing should have been started or stopped (%v, %d)", x.launched, x.quits.Load())
			}
			// and after the problem is gone, trying again works
			g.mu.Lock()
			g.lieDigest, g.lieSize, g.truncate, g.redirectTo, g.tag = "", 0, false, "", "v1.6.0"
			g.files[updateAsset] = exe
			g.mu.Unlock()
			x.preErr, x.answer, x.launchEr, x.exe = nil, "", nil, realExe
			_ = x.u.Check(context.Background())
			if err := x.u.Install(context.Background(), false); err != nil || mustRead(t, realExe) != string(exe) {
				t.Fatalf("a second try should work: %v", err)
			}
		})
	}
}

func TestUpdateKeepsThreeBackups(t *testing.T) {
	g := newFakeGitHub(t)
	x := newUpdBot(t, g, "1.9.0")
	bk := filepath.Join(x.dir, "backup")
	_ = os.MkdirAll(bk, 0o755)
	base := time.Now().Add(-time.Hour)
	for i, name := range []string{"GDRequestBot-1.1.0.exe", "GDRequestBot-1.2.0.exe", "GDRequestBot-1.3.0.exe", "GDRequestBot-1.4.0-rc1.exe",
		"GDRequestBot-before.exe", "my copy.exe", "GDRequestBot-1.0.0.txt", "notes.txt"} {
		p := filepath.Join(bk, name)
		_ = os.WriteFile(p, []byte(name), 0o644)
		_ = os.Chtimes(p, base.Add(time.Duration(i)*time.Minute), base.Add(time.Duration(i)*time.Minute))
	}
	g.release("v2.0.0", []byte("MZ two"))
	_ = x.u.Check(context.Background())
	if err := x.u.Install(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(bk)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	// the three newest the updater made (1.9.0 just now, 1.4.0-rc1, 1.3.0); everything else is somebody's own file
	want := "GDRequestBot-1.0.0.txt,GDRequestBot-1.3.0.exe,GDRequestBot-1.4.0-rc1.exe,GDRequestBot-1.9.0.exe,GDRequestBot-before.exe,my copy.exe,notes.txt"
	if strings.Join(names, ",") != want {
		t.Fatalf("backup folder:\n got %v\nwant %v", strings.Join(names, ","), want)
	}
}

func TestUpdateSettingsAndAPI(t *testing.T) {
	g := newFakeGitHub(t)
	exe := []byte("MZ the new bot")
	g.release("v1.6.0", exe)
	x := newUpdBot(t, g, "1.5.0")
	srv := NewServer(x.b)
	into := func(w *httptest.ResponseRecorder, v any) {
		t.Helper()
		if w.Code != 200 {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		if err := json.Unmarshal(w.Body.Bytes(), v); err != nil {
			t.Fatalf("answer isn't JSON: %v (%s)", err, w.Body.String())
		}
	}

	// defaults: look, but never install unasked
	if u := x.b.Settings().Updates; !u.Check || u.AutoAtStart {
		t.Fatalf("defaults: %+v", u)
	}
	// a settings file from before updates existed keeps looking switched on
	old := filepath.Join(t.TempDir(), "settings.json")
	_ = os.WriteFile(old, []byte(`{"port":7272,"prefix":"!","twitch":{"channel":"someone"}}`), 0o600)
	if s, err := loadSettings(old); err != nil || !s.Updates.Check || s.Updates.AutoAtStart || s.Twitch.Channel != "someone" {
		t.Fatalf("an older settings file: %+v (%v)", s.Updates, err)
	}

	// the snapshot every page gets says where things stand
	var st struct {
		Snapshot struct {
			Version string     `json:"version"`
			Update  UpdateInfo `json:"update"`
		} `json:"snapshot"`
	}
	into(doHTTP(t, srv, "GET", "/api/state", nil, false), &st)
	if u := st.Snapshot.Update; st.Snapshot.Version != "1.5.0" || u.Current != "1.5.0" || !u.Supported || u.Available || u.State != "idle" {
		t.Fatalf("snapshot before a check: %+v", u)
	}

	// another website can't make the bot update (no X-GDRB header, or a foreign Origin)
	for _, path := range []string{"/api/update/check", "/api/update/install", "/api/update/dismiss"} {
		if w := doHTTP(t, srv, "POST", path, nil, false); w.Code != 403 {
			t.Fatalf("%s without the header: %d", path, w.Code)
		}
		req := httptest.NewRequest("POST", "http://localhost:7272"+path, nil)
		req.Header.Set("X-GDRB", "1")
		req.Header.Set("Origin", "https://evil.example")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != 403 {
			t.Fatalf("%s from another site: %d", path, w.Code)
		}
	}
	if len(x.launched) != 0 {
		t.Fatal("nothing may have been installed")
	}

	var res struct {
		OK      bool       `json:"ok"`
		Message string     `json:"message"`
		Update  UpdateInfo `json:"update"`
	}
	// installing before anything was found
	into(doHTTP(t, srv, "POST", "/api/update/install", nil, true), &res)
	if res.OK {
		t.Fatalf("nothing to install yet: %+v", res)
	}
	into(doHTTP(t, srv, "POST", "/api/update/check", nil, true), &res)
	if !res.OK || !res.Update.Available || res.Message != "Version 1.6.0 is out." {
		t.Fatalf("check: %+v", res)
	}
	into(doHTTP(t, srv, "POST", "/api/update/install", nil, true), &res)
	if !res.OK {
		t.Fatalf("install: %+v", res)
	}
	deadline := time.Now().Add(5 * time.Second)
	for x.u.Info().State != "restarting" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if x.u.Info().State != "restarting" || mustRead(t, x.exe) != string(exe) {
		t.Fatalf("the install started from the dashboard should finish: %+v", x.u.Info())
	}
	res.OK = true
	into(doHTTP(t, srv, "POST", "/api/update/install", nil, true), &res)
	if res.OK || len(x.launched) != 1 {
		t.Fatalf("a second click while restarting: %+v", res)
	}

	// the new program says where it came from, until that is dismissed
	y := newUpdBot(t, g, "1.6.0")
	y.u.afterUpdate("1.5.0")
	if y.u.Info().UpdatedFrom != "1.5.0" {
		t.Fatalf("after an update: %+v", y.u.Info())
	}
	y.u.afterUpdate("nonsense; rm -rf")
	if y.u.Info().UpdatedFrom != "1.5.0" {
		t.Fatal("only a version number is taken from the command line")
	}
	srv2 := NewServer(y.b)
	into(doHTTP(t, srv2, "POST", "/api/update/dismiss", nil, true), &res)
	if y.u.Info().UpdatedFrom != "" {
		t.Fatal("dismiss should clear it")
	}
	into(doHTTP(t, srv2, "POST", "/api/update/check", nil, true), &res)
	if !res.OK || res.Update.Available || res.Message != "You have the newest version (1.6.0)." {
		t.Fatalf("up to date: %+v", res)
	}

	// A dashboard left open across an update is still the old version's page. It posts the
	// settings it knows, and what it has never heard of must stay as it was.
	raw, _ := json.Marshal(y.b.Settings())
	var asOldPage map[string]any
	_ = json.Unmarshal(raw, &asOldPage)
	delete(asOldPage, "updates")
	asOldPage["prefix"] = "?"
	delete(asOldPage["overlay"].(map[string]any), "style")
	_ = y.b.UpdateSettings(func(s *Settings) { s.Overlay.Style = "neon" })
	oldBody, _ := json.Marshal(map[string]any{"settings": asOldPage})
	into(doHTTP(t, srv2, "POST", "/api/settings", oldBody, true), &res)
	if got := y.b.Settings(); !res.OK || got.Prefix != "?" || !got.Updates.Check || got.Overlay.Style != "neon" {
		t.Fatalf("an old page saving: prefix %q, updates %+v, style %q", got.Prefix, got.Updates, got.Overlay.Style)
	}

	// saving Settings from the dashboard keeps the two switches
	set := y.b.Settings()
	set.Updates.AutoAtStart = true
	body, _ := json.Marshal(map[string]any{"settings": set})
	into(doHTTP(t, srv2, "POST", "/api/settings", body, true), &res)
	if u := y.b.Settings().Updates; !u.AutoAtStart || !u.Check {
		t.Fatalf("after saving: %+v", u)
	}
}

func TestUpdateAtStart(t *testing.T) {
	g := newFakeGitHub(t)
	g.release("v1.6.0", []byte("MZ new"))

	// the switch is off (the default): GitHub isn't even asked
	x := newUpdBot(t, g, "1.5.0")
	if x.u.atStart(context.Background()) || len(g.hits) != 0 {
		t.Fatalf("off by default: hits %v", g.hits)
	}
	// on: the new version is installed and this program is told to end
	_ = x.b.UpdateSettings(func(s *Settings) { s.Updates.AutoAtStart = true })
	if !x.u.atStart(context.Background()) || len(x.launched) != 1 || strings.Join(x.launched[0][1:], " ") != startedWith("1.5.0", "--at-start") {
		t.Fatalf("on: started %v", x.launched)
	}
	// on, nothing newer: start as usual
	y := newUpdBot(t, g, "1.6.0")
	_ = y.b.UpdateSettings(func(s *Settings) { s.Updates.AutoAtStart = true })
	if y.u.atStart(context.Background()) || len(y.launched) != 0 {
		t.Fatal("nothing newer: carry on")
	}
	// on, but looking is switched off: nothing happens
	z := newUpdBot(t, g, "1.5.0")
	_ = z.b.UpdateSettings(func(s *Settings) { s.Updates.AutoAtStart = true; s.Updates.Check = false })
	before := g.hits["/api/repos/"+updateRepo+"/releases/latest"]
	if z.u.atStart(context.Background()) || g.hits["/api/repos/"+updateRepo+"/releases/latest"] != before {
		t.Fatal("looking is off: GitHub must not be asked")
	}
	// on, offline: start as usual, quickly
	g.srv.Close()
	w := newUpdBot(t, g, "1.5.0")
	_ = w.b.UpdateSettings(func(s *Settings) { s.Updates.AutoAtStart = true })
	t0 := time.Now()
	if w.u.atStart(context.Background()) || time.Since(t0) > 9*time.Second {
		t.Fatalf("offline should not hold up the start (%s)", time.Since(t0))
	}
}

// A dev build has no version to compare, and only the Windows program can swap itself.
func TestUpdateUnsupportedBuilds(t *testing.T) {
	g := newFakeGitHub(t)
	g.release("v9.0.0", []byte("MZ"))
	x := newUpdBot(t, g, "dev")
	if x.u.Info().Supported {
		t.Fatal("a build without a version number can't update itself")
	}
	if err := x.u.Install(context.Background(), false); err == nil {
		t.Fatal("install must refuse")
	}
	t.Setenv("GDRB_NO_UPDATE", "1")
	if newUpdBot(t, g, "1.0.0").u.Info().Supported {
		t.Fatal("GDRB_NO_UPDATE switches it off")
	}
}

// The real thing, with real programs: this test program is copied to a folder as the
// bot's exe and started there. While it runs, an update downloads a second copy,
// checks its checksum, runs it with --version, moves the running exe to backup, puts
// the new one in its place and starts it. On Windows this is the proof that a running
// exe can be moved out of the way and that the new one starts in its own window.
func TestUpdateWithRealPrograms(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skip("can't find the test program:", err)
	}
	program, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	newer := append(append([]byte{}, program...), []byte("\n-- version 1.6.0 --")...) // a different file that still runs

	g := newFakeGitHub(t)
	g.release("v1.6.0", newer)
	dir := t.TempDir()
	exe := filepath.Join(dir, "GDRequestBot.exe")
	if err := os.WriteFile(exe, program, 0o755); err != nil {
		t.Fatal(err)
	}
	mark := filepath.Join(dir, "started.txt")
	t.Setenv("GDRB_TEST_AS_BOT", "1")
	t.Setenv("GDRB_TEST_VERSION", "1.6.0")
	t.Setenv("GDRB_TEST_MARK", mark)

	// the old version, running from the file that is about to be replaced
	oldBot := exec.Command(exe)
	out, _ := oldBot.StdoutPipe()
	if err := oldBot.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = oldBot.Process.Kill(); _, _ = oldBot.Process.Wait() }()
	buf := make([]byte, 16)
	if n, _ := out.Read(buf); !strings.HasPrefix(string(buf[:n]), "running") {
		t.Fatalf("the old version didn't start: %q", buf[:n])
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b, _ := NewBot(ctx, filepath.Join(dir, "data"), "1.5.0")
	b.upd.exePath = func() (string, error) { return exe, nil }
	quit := make(chan struct{}, 1)
	b.upd.quit = func() { quit <- struct{}{} }
	// preflight and launch stay the real ones

	if err := b.upd.Check(ctx); err != nil || !b.upd.Info().Available {
		t.Fatalf("check: %v %+v", err, b.upd.Info())
	}
	if err := b.upd.Install(ctx, false); err != nil {
		t.Fatalf("install: %v", err)
	}
	if got, _ := os.ReadFile(exe); sumHex(got) != sumHex(newer) {
		t.Fatal("the exe isn't the downloaded one")
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "backup", "GDRequestBot-1.5.0.exe")); sumHex(got) != sumHex(program) {
		t.Fatal("the running exe should have been moved to backup intact")
	}
	if oldBot.ProcessState != nil {
		t.Fatal("the old version should still be running: it stops itself, it isn't killed")
	}
	select {
	case <-quit:
	case <-time.After(5 * time.Second):
		t.Fatal("the old version was never told to stop")
	}
	// the new version was started, on its own, with the right arguments
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if got, err := os.ReadFile(mark); err == nil && len(got) > 0 {
			if string(got) != "started after 1.5.0 with "+startedWith("1.5.0") {
				t.Fatalf("the new version was started wrongly: %q", got)
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("the new version never started")
}

// The new version is started while the old one is still running, and the old one saves
// its queue as it stops. So the new one waits until that program is really gone before
// it reads anything, and it must not sit there when there is nothing to wait for.
func TestUpdateWaitsForTheOldProgram(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skip("can't find the test program:", err)
	}
	old := exec.Command(self)
	old.Env = append(os.Environ(), "GDRB_TEST_AS_BOT=1", "GDRB_TEST_RUN_MS=2500")
	out, _ := old.StdoutPipe()
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 16)
	if n, _ := out.Read(buf); !strings.HasPrefix(string(buf[:n]), "running") {
		t.Fatalf("the stand-in for the old version didn't start: %q", buf[:n])
	}
	gone := make(chan struct{})
	go func() { _ = old.Wait(); close(gone) }()

	t0 := time.Now()
	waitForExit(old.Process.Pid, 20*time.Second)
	took := time.Since(t0)
	if took > 12*time.Second {
		t.Fatalf("it should come back when the program stops, not when time runs out (%s)", took)
	}
	select {
	case <-gone:
	case <-time.After(time.Second):
		t.Fatalf("it came back after %s while the old program was still running", took)
	}

	// nothing to wait for: the program has stopped. (Not checked on Windows, which may
	// hand the number of a program that just stopped to the next one that starts.)
	if nativePlatform != "windows" {
		t0 = time.Now()
		waitForExit(old.Process.Pid, 20*time.Second)
		if d := time.Since(t0); d > 3*time.Second {
			t.Fatalf("waited %s for a program that is gone", d)
		}
	}
	// and when the program never stops, the wait gives up after the time it was given
	stay := exec.Command(self)
	stay.Env = append(os.Environ(), "GDRB_TEST_AS_BOT=1")
	out2, _ := stay.StdoutPipe()
	if err := stay.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stay.Process.Kill(); _, _ = stay.Process.Wait() }()
	_, _ = out2.Read(buf)
	t0 = time.Now()
	waitForExit(stay.Process.Pid, 700*time.Millisecond)
	if d := time.Since(t0); d < 600*time.Millisecond || d > 5*time.Second {
		t.Fatalf("a program that keeps running should be waited for 0.7 s, not %s", d)
	}
}

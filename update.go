package main

// Updating itself.
//
// The bot asks GitHub which release of its own repository is the newest. When that one
// is newer than this program, the dashboard offers it. Installing means: download the
// exe next to this one, check it is byte for byte the file GitHub says it is, check that
// it starts on this PC, move the running exe into the backup folder, put the new one in
// its place and start it. Until the new exe is in place nothing has changed, and after
// that the old one is still in backup.
//
// Nothing here restarts the bot unasked while it is running: either someone clicks
// "Update now", or (a switch in Settings) it happens at start, before chat is read.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	updateRepo    = "Natertater534/gd-request-bot" // releases of this repository are the only source
	updateAsset   = "GDRequestBot.exe"             // the file a release has to carry
	updateMaxSize = 300 << 20
)

// updateSource is where releases are looked up. Tests and tools/mock point it at themselves.
func updateSource() (api string, custom bool) {
	if v := strings.TrimRight(os.Getenv("GDRB_UPDATE_API"), "/"); v != "" {
		return v, true
	}
	return "https://api.github.com", false
}

// updateHostOK says whether an update may be fetched from this address. Release files
// are handed out by github.com, which passes the download on to GitHub's file servers;
// nothing else is ever followed, and never without https.
func updateHostOK(u *url.URL) bool {
	if api, custom := updateSource(); custom {
		if a, err := url.Parse(api); err == nil && strings.EqualFold(u.Host, a.Host) {
			return true
		}
	}
	if u.Scheme != "https" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "github.com" || h == "api.github.com" || strings.HasSuffix(h, ".githubusercontent.com")
}

// ---------------------------------------------------------------------------
// Version numbers
// ---------------------------------------------------------------------------

type semver struct {
	n   [3]int
	pre string // "rc1" in 1.6.0-rc1; a version with one comes before the same numbers without
}

func parseVersion(s string) (semver, bool) {
	var v semver
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if i := strings.IndexByte(s, '+'); i >= 0 { // build info doesn't count
		s = s[:i]
	}
	if i := strings.IndexByte(s, '-'); i >= 0 {
		s, v.pre = s[:i], s[i+1:]
		if v.pre == "" {
			return v, false
		}
	}
	parts := strings.Split(s, ".")
	if len(parts) < 1 || len(parts) > 3 {
		return v, false
	}
	for i, p := range parts {
		if p == "" || len(p) > 6 {
			return v, false
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, false
		}
		v.n[i] = n
	}
	return v, true
}

var rePreParts = regexp.MustCompile(`^(.*?)(\d*)$`)

// cmp is negative when a is older than b, positive when it is newer.
func (a semver) cmp(b semver) int {
	for i := range a.n {
		if a.n[i] != b.n[i] {
			return a.n[i] - b.n[i]
		}
	}
	switch {
	case a.pre == b.pre:
		return 0
	case a.pre == "":
		return 1
	case b.pre == "":
		return -1
	}
	// rc2 before rc10: compare the words, then the number at the end
	am, bm := rePreParts.FindStringSubmatch(a.pre), rePreParts.FindStringSubmatch(b.pre)
	if am[1] != bm[1] {
		return strings.Compare(am[1], bm[1])
	}
	an, _ := strconv.Atoi(am[2])
	bn, _ := strconv.Atoi(bm[2])
	return an - bn
}

// versionNewer reports whether candidate is a newer version than current.
// Anything that isn't a version number is never "newer".
func versionNewer(candidate, current string) bool {
	c, ok1 := parseVersion(candidate)
	v, ok2 := parseVersion(current)
	return ok1 && ok2 && c.cmp(v) > 0
}

// ---------------------------------------------------------------------------
// What GitHub says
// ---------------------------------------------------------------------------

type ghAsset struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"` // "sha256:<hex>"
	URL    string `json:"browser_download_url"`
}

type ghRelease struct {
	Tag        string    `json:"tag_name"`
	Body       string    `json:"body"`
	HTMLURL    string    `json:"html_url"`
	Draft      bool      `json:"draft"`
	Prerelease bool      `json:"prerelease"`
	Assets     []ghAsset `json:"assets"`
}

var reSHA256 = regexp.MustCompile(`(?i)^[0-9a-f]{64}$`)

func (r *ghRelease) asset(name string) *ghAsset {
	for i := range r.Assets {
		a := &r.Assets[i]
		if a.Name == name && (a.State == "" || a.State == "uploaded") && a.Size > 0 {
			return a
		}
	}
	return nil
}

// UpdateInfo is what the dashboard shows (snapshot.update).
type UpdateInfo struct {
	Current     string `json:"current"`
	Supported   bool   `json:"supported"`             // this build can replace itself
	Latest      string `json:"latest,omitempty"`      // newest version on GitHub, once a check has worked
	Available   bool   `json:"available"`             // Latest is newer than Current and its exe is ready
	Pending     bool   `json:"pending,omitempty"`     // newer, but the release has no exe (yet)
	Notes       string `json:"notes,omitempty"`       // what the release says about itself
	URL         string `json:"url,omitempty"`         // the release page
	Size        int64  `json:"size,omitempty"`        // bytes to download
	CheckedAt   int64  `json:"checkedAt,omitempty"`   // ms, last check that got an answer
	State       string `json:"state"`                 // idle | checking | downloading | installing | restarting | failed
	Progress    int    `json:"progress"`              // 0-100 while downloading
	Error       string `json:"error,omitempty"`       // plain words: why the install failed
	CheckError  string `json:"checkError,omitempty"`  // plain words: why the last check got no answer
	UpdatedFrom string `json:"updatedFrom,omitempty"` // set right after an update, until dismissed
}

// Updater finds, fetches and installs new versions.
type Updater struct {
	b      *Bot
	client *http.Client

	mu    sync.Mutex
	info  UpdateInfo
	asset *ghAsset // the exe of info.Latest
	sum   string   // its sha256, hex
	busy  bool     // a check or an install is running
	wake  chan struct{}
	told  string // the version the activity feed has already announced

	// the parts that touch the machine, replaced in tests
	exePath   func() (string, error)
	preflight func(ctx context.Context, exe string) (string, error)
	launch    func(exe string, args []string) error
	quit      func()
}

func newUpdater(b *Bot) *Updater {
	u := &Updater{b: b, wake: make(chan struct{}, 1)}
	u.info = UpdateInfo{Current: b.version, State: "idle"}
	_, okVersion := parseVersion(b.version)
	_, custom := updateSource()
	// a build without a version number (go run, a dev build) has nothing to compare, and
	// the exe on GitHub is a Windows program
	u.info.Supported = okVersion && (nativePlatform == "windows" || custom) && os.Getenv("GDRB_NO_UPDATE") == ""
	u.client = &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 6 {
				return errors.New("too many redirects")
			}
			if !updateHostOK(req.URL) {
				return fmt.Errorf("the download was sent on to %s, which isn't GitHub", req.URL.Host)
			}
			return nil
		},
	}
	u.exePath = func() (string, error) {
		exe, err := os.Executable()
		if err != nil {
			return "", err
		}
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		return exe, nil
	}
	u.preflight = runVersionCheck
	u.launch = launchDetached
	u.quit = func() {}
	return u
}

// Info is a copy for the snapshot.
func (u *Updater) Info() UpdateInfo {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.info
}

func (u *Updater) set(fn func(i *UpdateInfo)) {
	u.mu.Lock()
	fn(&u.info)
	u.mu.Unlock()
	u.b.stateChanged()
}

// get fetches one address from the update source.
func (u *Updater) get(ctx context.Context, rawURL string) (*http.Response, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil || !updateHostOK(parsed) {
		return nil, fmt.Errorf("%s isn't a GitHub address", rawURL)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "GDRequestBot/"+u.b.version)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	return u.client.Do(req)
}

// checkFailure puts a check that got no answer into words for the dashboard.
func checkFailure(err error) string {
	var ne interface{ Timeout() bool }
	switch {
	case errors.As(err, &ne) && ne.Timeout(), errors.Is(err, context.DeadlineExceeded):
		return "GitHub didn't answer in time."
	default:
		// the last part of a network error is the part that says something
		// ("no such host", "connection refused"); the rest is addresses
		why := err.Error()
		if i := strings.LastIndex(why, ": "); i >= 0 {
			why = why[i+2:]
		}
		return "Couldn't reach GitHub (" + why + "). Is this PC online?"
	}
}

// Check asks GitHub for the newest release and remembers the answer.
func (u *Updater) Check(ctx context.Context) error {
	u.mu.Lock()
	if u.busy {
		u.mu.Unlock()
		return errors.New("The bot is in the middle of an update already.")
	}
	u.busy = true
	if u.info.State == "idle" { // a failed install stays on the dashboard until someone has seen it
		u.info.State = "checking"
	}
	u.mu.Unlock()
	u.b.stateChanged()

	rel, sum, err := u.fetchLatest(ctx)

	u.mu.Lock()
	u.busy = false
	if u.info.State == "checking" {
		u.info.State = "idle"
	}
	if err != nil {
		u.info.CheckError = err.Error()
	} else {
		u.adopt(rel, sum)
	}
	u.mu.Unlock()
	u.b.stateChanged()
	return err
}

// adopt takes over an answer from GitHub (rel is nil when nothing has been released)
// and says whether it is an update that can be installed. Call it with u.mu held.
func (u *Updater) adopt(rel *ghRelease, sum string) bool {
	u.info.CheckError = ""
	u.info.CheckedAt = time.Now().UnixMilli()
	u.info.Latest, u.info.Available, u.info.Pending = "", false, false
	u.info.Notes, u.info.URL, u.info.Size = "", "", 0
	u.asset, u.sum = nil, ""
	if rel == nil {
		return false
	}
	latest := strings.TrimLeft(strings.TrimSpace(rel.Tag), "vV")
	u.info.Latest = latest
	u.info.URL = releaseURL(rel)
	u.info.Notes = tidyNotes(rel.Body)
	if !versionNewer(latest, u.info.Current) {
		return false
	}
	if a := rel.asset(updateAsset); a != nil && sum != "" {
		u.asset, u.sum = a, sum
		u.info.Available, u.info.Size = true, a.Size
		return true
	}
	u.info.Pending = true // published, but its exe isn't there (yet)
	return false
}

// fetchLatest returns the newest release (nil when there is none) and the sha256 of its exe.
func (u *Updater) fetchLatest(ctx context.Context) (*ghRelease, string, error) {
	api, _ := updateSource()
	resp, err := u.get(ctx, api+"/repos/"+updateRepo+"/releases/latest")
	if err != nil {
		return nil, "", errors.New(checkFailure(err))
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, "", nil // no release has been published
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		return nil, "", errors.New("GitHub is asking everyone on your network to slow down. It will work again within the hour.")
	case resp.StatusCode != http.StatusOK:
		return nil, "", fmt.Errorf("GitHub answered with an error (%d).", resp.StatusCode)
	}
	var rel ghRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rel); err != nil {
		return nil, "", errors.New("GitHub's answer couldn't be read.")
	}
	if rel.Draft || rel.Prerelease {
		return nil, "", nil
	}
	if _, ok := parseVersion(rel.Tag); !ok {
		return nil, "", fmt.Errorf("The newest release is called %q, which isn't a version number.", rel.Tag)
	}
	sum := ""
	if a := rel.asset(updateAsset); a != nil {
		if d := strings.TrimPrefix(strings.ToLower(a.Digest), "sha256:"); reSHA256.MatchString(d) {
			sum = d
		} else if side := rel.asset(updateAsset + ".sha256"); side != nil && side.Size < 4096 {
			// an older GitHub, or a mirror: the checksum travels as a small file next to the exe
			if r2, err := u.get(ctx, side.URL); err == nil {
				raw, _ := io.ReadAll(io.LimitReader(r2.Body, 4096))
				r2.Body.Close()
				if f := strings.Fields(string(raw)); r2.StatusCode == 200 && len(f) > 0 && reSHA256.MatchString(f[0]) {
					sum = strings.ToLower(f[0])
				}
			}
		}
	}
	return &rel, sum, nil
}

func releaseURL(rel *ghRelease) string {
	if p, err := url.Parse(rel.HTMLURL); err == nil && p.Scheme == "https" && strings.EqualFold(p.Hostname(), "github.com") {
		return rel.HTMLURL
	}
	return "https://github.com/" + updateRepo + "/releases/latest"
}

func tidyNotes(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if r := []rune(s); len(r) > 1500 {
		s = string(r[:1500]) + "…"
	}
	return s
}

// ---------------------------------------------------------------------------
// Installing
// ---------------------------------------------------------------------------

func (u *Updater) fail(msg string) error {
	u.set(func(i *UpdateInfo) { i.State, i.Error, i.Progress = "failed", msg, 0 })
	u.b.logActivity("error", "", "Update: "+msg)
	return errors.New(msg)
}

// Install downloads the newest version, swaps it in and starts it. When it returns nil
// the new program has been started and this one is about to stop. atStart says the bot
// hasn't opened its dashboard yet, so the new program should start the usual way.
func (u *Updater) Install(ctx context.Context, atStart bool) error {
	u.mu.Lock()
	switch {
	case !u.info.Supported:
		u.mu.Unlock()
		return errors.New("This copy of the bot can't update itself.")
	case u.busy || u.info.State == "restarting":
		u.mu.Unlock()
		return errors.New("An update is already on its way.")
	case !u.info.Available || u.asset == nil:
		u.mu.Unlock()
		return errors.New("There is no newer version to install.")
	}
	u.busy = true
	current := u.info.Current
	u.info.State, u.info.Progress, u.info.Error = "downloading", 0, ""
	u.mu.Unlock()
	u.b.stateChanged()
	defer func() {
		u.mu.Lock()
		u.busy = false
		u.mu.Unlock()
	}()

	// Ask once more before downloading: what was found hours ago may have been replaced
	// since (an exe attached to the release again has another checksum), or pulled.
	// No answer right now is fine: what is already known is used.
	if rel, fresh, err := u.fetchLatest(ctx); err == nil {
		u.mu.Lock()
		still := u.adopt(rel, fresh)
		u.mu.Unlock()
		if !still {
			return u.fail("That version isn't offered on GitHub any more. Nothing was changed.")
		}
	}
	u.mu.Lock()
	asset, sum, latest := *u.asset, u.sum, u.info.Latest
	u.mu.Unlock()
	u.b.logActivity("info", "", fmt.Sprintf("Downloading version %s…", latest))

	exe, err := u.exePath()
	if err != nil {
		return u.fail("Couldn't work out where the bot's own file is: " + err.Error())
	}
	dir := filepath.Dir(exe)
	fresh := filepath.Join(dir, "GDRequestBot.new.exe")
	_ = os.Remove(fresh)

	if err := u.download(ctx, asset, sum, fresh); err != nil {
		_ = os.Remove(fresh)
		return u.fail(err.Error() + " Nothing was changed.")
	}

	// does it start here, and is it the version it claims to be?
	u.set(func(i *UpdateInfo) { i.State, i.Progress = "installing", 100 })
	var got string
	for try := 0; try < 3; try++ { // an antivirus looking at the new file can make the first go fail
		pctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		got, err = u.preflight(pctx, fresh)
		cancel()
		if err == nil || ctx.Err() != nil {
			break
		}
		time.Sleep(time.Second)
	}
	if err != nil {
		_ = os.Remove(fresh)
		return u.fail("The new version wouldn't start on this PC (" + err.Error() + "), so nothing was changed. Your antivirus may have stopped it.")
	}
	if got != latest {
		_ = os.Remove(fresh)
		return u.fail(fmt.Sprintf("The download says it is version %q, not %s, so it wasn't installed. Nothing was changed.", got, latest))
	}

	// swap: this exe goes to backup (Windows lets a running program be moved, not
	// overwritten), the new one takes its name
	backupDir := filepath.Join(dir, "backup")
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		_ = os.Remove(fresh)
		return u.fail("Couldn't make the backup folder: " + err.Error() + ". Nothing was changed.")
	}
	kept := filepath.Join(backupDir, "GDRequestBot-"+current+filepath.Ext(exe))
	_ = os.Remove(kept)
	if err := renamePatiently(exe, kept); err != nil {
		_ = os.Remove(fresh)
		return u.fail("Couldn't move the running bot out of the way: " + err.Error() + ". Nothing was changed.")
	}
	if err := renamePatiently(fresh, exe); err != nil {
		_ = renamePatiently(kept, exe)
		_ = os.Remove(fresh)
		return u.fail("Couldn't put the new version in place: " + err.Error() + ". Nothing was changed.")
	}
	_ = os.Chmod(exe, 0o755)

	// the new program waits for this one to be gone before it reads the queue or takes
	// the port, so nothing that happens here in the last moments is lost
	args := []string{"--after-update", current, "--wait-for", strconv.Itoa(os.Getpid())}
	if atStart {
		args = append(args, "--at-start")
	}
	if err := u.launch(exe, args); err != nil {
		// put everything back the way it was: the new file can't replace a running one,
		// so it steps aside first
		aside := filepath.Join(dir, "GDRequestBot.failed.exe")
		_ = os.Remove(aside)
		if renamePatiently(exe, aside) == nil && renamePatiently(kept, exe) == nil {
			_ = os.Remove(aside)
			return u.fail("The new version is in place but wouldn't start (" + err.Error() + "), so the old one was put back.")
		}
		return u.fail("The new version is in place but wouldn't start (" + err.Error() + "). Close this window and start GDRequestBot yourself.")
	}

	u.pruneBackups(backupDir, filepath.Ext(exe))
	u.b.logActivity("info", "", fmt.Sprintf("Version %s is starting. This one (%s) is kept as %s.", latest, current, filepath.Join("backup", filepath.Base(kept))))
	u.set(func(i *UpdateInfo) { i.State = "restarting" })
	u.b.flushState()
	go func() {
		time.Sleep(400 * time.Millisecond) // let the pages hear "restarting"
		u.quit()
	}()
	return nil
}

// renamePatiently is os.Rename with a few more tries: Windows can keep a file busy for
// a moment (an antivirus or the indexer looking at it).
func renamePatiently(from, to string) error {
	var err error
	for i := 0; i < 6; i++ {
		if err = os.Rename(from, to); err == nil {
			return nil
		}
		time.Sleep(time.Duration(150*(i+1)) * time.Millisecond)
	}
	return err
}

// download writes the asset to path and checks it against the checksum GitHub gave.
func (u *Updater) download(ctx context.Context, a ghAsset, sum, path string) error {
	if a.Size <= 0 || a.Size > updateMaxSize {
		return fmt.Errorf("The new version's file has an odd size (%d bytes), so it wasn't downloaded.", a.Size)
	}
	resp, err := u.get(ctx, a.URL)
	if err != nil {
		return errors.New("The download didn't start: " + err.Error() + ".")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("The download didn't start (GitHub answered %d).", resp.StatusCode)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return errors.New("Couldn't write next to the bot (" + err.Error() + "). Is its folder read-only?")
	}
	h := sha256.New()
	var done int64
	lastShown := time.Now()
	buf := make([]byte, 128<<10)
	var copyErr error
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			done += int64(n)
			if done > a.Size {
				copyErr = errors.New("The download is bigger than GitHub said it would be.")
				break
			}
			h.Write(buf[:n])
			if _, werr := f.Write(buf[:n]); werr != nil {
				copyErr = errors.New("Couldn't save the download (" + werr.Error() + "). Is the disk full?")
				break
			}
			if time.Since(lastShown) > 250*time.Millisecond {
				lastShown = time.Now()
				pct := int(done * 100 / a.Size)
				u.set(func(i *UpdateInfo) { i.Progress = pct })
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			copyErr = errors.New("The download stopped halfway (" + rerr.Error() + ").")
			break
		}
	}
	if cerr := f.Close(); cerr != nil && copyErr == nil {
		copyErr = errors.New("Couldn't save the download (" + cerr.Error() + ").")
	}
	if copyErr != nil {
		return copyErr
	}
	if done != a.Size {
		return fmt.Errorf("The download is incomplete (%d of %d bytes).", done, a.Size)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sum {
		return errors.New("The download doesn't match the file on GitHub (its checksum is different), so it wasn't installed.")
	}
	return nil
}

// runVersionCheck starts an exe with --version, without showing a window, and returns
// what it prints. This is how a download proves it runs on this PC before it replaces
// the exe that works.
func runVersionCheck(ctx context.Context, exe string) (string, error) {
	cmd := exec.CommandContext(ctx, exe, "--version")
	cmd.Dir = filepath.Dir(exe)
	quietWindow(cmd)
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", errors.New("it didn't answer in time")
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

var reBackupName = regexp.MustCompile(`^GDRequestBot-\d+\.\d+\.\d+(-[0-9A-Za-z.]+)?(\.exe)?$`)

// pruneBackups keeps the three newest exes this updater put in backup. Files with
// other names (copies someone made by hand) are never touched.
func (u *Updater) pruneBackups(dir, ext string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type old struct {
		name string
		at   time.Time
	}
	var mine []old
	for _, e := range entries {
		if e.IsDir() || !reBackupName.MatchString(e.Name()) || filepath.Ext(e.Name()) != ext {
			continue
		}
		if fi, err := e.Info(); err == nil {
			mine = append(mine, old{e.Name(), fi.ModTime()})
		}
	}
	sort.Slice(mine, func(i, j int) bool { return mine[i].at.After(mine[j].at) })
	for i, o := range mine {
		if i >= 3 {
			_ = os.Remove(filepath.Join(dir, o.name))
		}
	}
}

// ---------------------------------------------------------------------------
// When it looks
// ---------------------------------------------------------------------------

// run checks shortly after start and a few times a day after that.
func (u *Updater) run(ctx context.Context) {
	wait := 6 * time.Second
	waitedForExe := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-u.wake:
		case <-time.After(wait):
		}
		wait = 6 * time.Hour
		if !u.Info().Supported || !u.b.Settings().Updates.Check {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := u.Check(cctx)
		cancel()
		info := u.Info()
		if err == nil && !info.Pending {
			waitedForExe = 0
		}
		switch {
		case err != nil:
			wait = 30 * time.Minute // no answer: try again sooner than usual
		case info.Pending && waitedForExe < 10:
			// released a moment ago, its exe is still being built. (After half an hour
			// without one the release is broken: back to the usual rhythm.)
			waitedForExe++
			wait = 3 * time.Minute
		case info.Available && info.Latest != u.told:
			u.told = info.Latest
			u.b.logActivity("info", "", fmt.Sprintf("Version %s is out (you have %s). \"Update now\" on the dashboard installs it.", info.Latest, info.Current))
		}
	}
}

// poke makes run look now (the "look for new versions" switch was just turned on).
func (u *Updater) poke() {
	select {
	case u.wake <- struct{}{}:
	default:
	}
}

// atStart is the "install new versions when the bot starts" switch: called before the
// dashboard is up and before chat is read. True means the new version has been started
// and this program should simply end.
func (u *Updater) atStart(ctx context.Context) bool {
	set := u.b.Settings()
	if !u.Info().Supported || !set.Updates.Check || !set.Updates.AutoAtStart {
		return false
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	err := u.Check(cctx)
	cancel()
	if err != nil || !u.Info().Available {
		return false // offline, or nothing new: start as usual
	}
	ictx, cancel2 := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel2()
	return u.Install(ictx, true) == nil
}

// afterUpdate is called by the new program once it is up.
func (u *Updater) afterUpdate(from string) {
	if _, ok := parseVersion(from); !ok {
		return
	}
	u.set(func(i *UpdateInfo) { i.UpdatedFrom = from })
	u.b.logActivity("info", "", fmt.Sprintf("Updated from %s to %s.", from, u.b.version))
}

// ---------------------------------------------------------------------------
// Dashboard API
// ---------------------------------------------------------------------------

func (s *Server) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	u := s.b.upd
	if !u.Info().Supported {
		writeJSON(w, 200, map[string]any{"ok": false, "message": "This copy of the bot can't update itself.", "update": u.Info()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	err := u.Check(ctx)
	info := u.Info()
	switch {
	case err != nil:
		writeJSON(w, 200, map[string]any{"ok": false, "message": err.Error(), "update": info})
	case info.Available:
		writeJSON(w, 200, map[string]any{"ok": true, "message": "Version " + info.Latest + " is out.", "update": info})
	case info.Pending:
		writeJSON(w, 200, map[string]any{"ok": true, "message": "Version " + info.Latest + " was just released. Its download isn't ready yet: look again in a few minutes.", "update": info})
	default:
		writeJSON(w, 200, map[string]any{"ok": true, "message": "You have the newest version (" + info.Current + ").", "update": info})
	}
}

func (s *Server) handleUpdateInstall(w http.ResponseWriter, r *http.Request) {
	u := s.b.upd
	info := u.Info()
	if !info.Available || info.State == "downloading" || info.State == "installing" || info.State == "restarting" {
		msg := "There is no newer version to install."
		if info.State != "idle" && info.State != "failed" {
			msg = "An update is already on its way."
		}
		writeJSON(w, 200, map[string]any{"ok": false, "message": msg})
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(s.b.ctx, 15*time.Minute)
		defer cancel()
		_ = u.Install(ctx, false)
	}()
	writeJSON(w, 200, map[string]any{"ok": true, "message": "Downloading version " + info.Latest + "…"})
}

func (s *Server) handleUpdateDismiss(w http.ResponseWriter, r *http.Request) {
	s.b.upd.set(func(i *UpdateInfo) {
		i.UpdatedFrom = ""
		if i.State == "failed" {
			i.State, i.Error = "idle", ""
		}
	})
	writeJSON(w, 200, map[string]any{"ok": true})
}

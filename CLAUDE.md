# GD Request Bot: notes for Claude

This folder is a Geometry Dash level-request bot for Twitch and YouTube streams. The person
who opened it here owns this copy and wants to make it their own: new looks, new commands,
new overlays, anything. Ask them what they want, change it, build it, and check it works.
Explain things in plain words; they may not be a programmer.

## What it is

- A single Windows program (`GDRequestBot.exe`) written in Go. It opens a console window and
  serves a dashboard at http://localhost:7272 plus OBS browser-source overlays:
  `/overlay` (level requests), `/overlay/timer`, `/overlay/completed`, `/overlay/lives`, and one
  per timer the streamer makes at `/overlay/t/<id>`.
- Nothing runs on anyone else's server. It reads Twitch chat anonymously over IRC (a login is
  only needed for the bot to reply), reads YouTube live chat through the same InnerTube
  endpoints the YouTube page uses (no API key), and looks levels up on RobTop's servers
  (boomlings.com). It never touches Geometry Dash itself; it only types IDs and uses the
  clipboard and global hotkeys through Win32.
- Everything in `web/` (dashboard and overlays: HTML, CSS, JS, icons, sounds, font) is embedded
  into the exe, so any change there needs a rebuild.

## Files

| File | What it does |
|---|---|
| main.go | start-up, the `data` folder next to the exe, single-instance check, log file |
| bot.go | the bot core: chat in, commands out, queue changes, the snapshot every page receives |
| chat.go | one chat message from any platform; blocked users |
| requests.go | finding level IDs in chat ("pls play 12345678", links, `!req name`) and the checks a request passes |
| commands.go | every chat command (`!req`, `!list`, `!next`, `!ban` ...), aliases, permissions |
| messages.go | the default chat replies; `{placeholders}` are filled in when sent |
| settings.go | `data/settings.json`: defaults, loading on top of defaults, `normalize()` |
| state.go | the queue and history (`data/queue.json`) |
| session.go | session timer, levels completed, lives (`data/session.json`) |
| timers.go | the streamer's own stopwatches and countdowns (`data/timers.json`) |
| effects.go | the Effects page: a pop and a sound per moment, the sound library, overlay size reports |
| faces.go | difficulty icons: the built-in set, or the streamer's images in `data/faces` |
| server.go, server_fx.go | the web server: dashboard API, live updates (server-sent events), overlays, uploads |
| update.go | updating itself from this repository's GitHub releases: look, download, check, swap the exe, restart |
| gd.go | GD server lookups (level info, song, difficulty) |
| twitch.go, twitch_auth.go | Twitch IRC chat; optional login so the bot can reply |
| youtube.go, youtube_api.go | YouTube chat reading; optional replies with the streamer's own Google app |
| native*.go | clipboard, typing into GD, hotkeys (Windows); in-memory fakes elsewhere for tests |
| web/index.html, web/assets/app.js, app.css | the dashboard (Queue, History, Settings, Help) |
| web/assets/effects.js | the dashboard's Effects tab |
| web/assets/looks.js | the style picker and the difficulty-icon importer in Settings |
| web/overlay.html | the level-request overlay, in four styles (`data-style` on `<html>`) |
| web/session.html | the session frames and the streamer's timers, in the same four styles |
| web/assets/overlay-fx.js | shared by every overlay and the Effects tab: easing, the pop, sounds, size reports |
| web/assets/sfx/, tools/sfx/ | the built-in sounds, and the script that makes them |
| web/assets/difficulty/, tools/icons/ | the built-in difficulty icons, and the script that draws them |
| tools/mock/ | fake GD/Twitch/YouTube servers and fake GitHub releases, for testing offline |
| .github/workflows/release.yml | builds the exe when a release is published and attaches it |

## How the live parts fit together

- Every page keeps one `/api/events` connection. The bot sends `state` (the whole snapshot,
  shortly after anything changes) and overlays redraw from it.
- A moment (next level, life lost ...) sends an `fx` event: `{moment, el, pop, sound}`. `el`
  names the frame that pops: `queue`, `timer`, `completed`, `lives` or `t:<timer id>`. Only that
  frame pops; any overlay that is on screen may play the sound, and they share a Web Lock so
  exactly one does.
- Overlays tell the bot how big their Browser Source is (`/api/overlay/seen`). A pop is held
  to the size that fits its source, and the dashboard says so when that happens.
- Anything that changes data needs the `X-GDRB: 1` header (see `Server.ServeHTTP`); that is
  what stops other websites from driving the bot through the streamer's browser.
- OBS 30 still ships Chromium 103: no `color-mix()`, no `:has()`, no `linear()` easing in
  overlay pages. Colors go through `rgba(var(--accent-rgb), .5)`, easing is done in JS.
- Pages outlive the program that served them: after an update the dashboard and the OBS
  overlays are still the old version's pages. They reload themselves when the snapshot's
  `version` changes (`versionChanged` in app.js, `live` in overlay-fx.js), and a save from an
  old Settings page only changes the settings that page knows (`handleSettings`).

## Updates and releases

- Installed bots ask `api.github.com/repos/Natertater534/gd-request-bot/releases/latest` a few
  times a day. A release newer than `version` that carries `GDRequestBot.exe` is offered on the
  dashboard. Installing downloads it next to the running exe, checks it against the checksum
  GitHub publishes, runs it with `--version`, moves the running exe to `backup\` and starts the
  new one with `--after-update <old version> --wait-for <its process id>`. Until the swap
  nothing has changed.
- The old program keeps running for a moment after it has started the new one, and saves its
  queue as it stops. So the new one waits until the old one is gone (`waitForExit`) before it
  reads the `data` folder or takes the port and the hotkeys. Keep that order: without it,
  whatever happens in the old program's last moments is lost.
- Never make the bot restart by itself while it runs. The only automatic install is the
  "when the bot starts" switch, before chat is read.
- Downloads are only followed to github.com and `*.githubusercontent.com`, over https. Keep it
  that way, and keep the checksum check: this code runs a downloaded program.
- Releasing: publish a GitHub release tagged `vX.Y.Z`. The workflow builds the exe with that
  version (`-X main.version=`) and attaches it. `version` in main.go is only what a hand-made
  build calls itself; set it to the release you are about to publish.
- A version like `1.7.0-rc1` counts as older than `1.7.0`, so a test build updates to the real
  release. GitHub's "pre-release" checkbox keeps a release away from everyone's bot.
- Testing it offline: `go run ./tools/mock -release <folder>` (the folder holds
  `GDRequestBot.exe` and `version.txt`), and start the bot with
  `GDRB_UPDATE_API=http://127.0.0.1:9100/github`. `GDRB_NO_UPDATE=1` switches updating off.
  `update_test.go` has a test that swaps a running program for real; the release workflow
  runs it on Windows.

## Build

1. Go 1.24 or newer. If `go version` fails: `winget install GoLang.Go`, then open a new terminal.
2. Close the running bot first (the black window): Windows locks the exe while it runs.
3. Keep a copy of the working exe before replacing it (for example `backup\GDRequestBot-before.exe`).
4. From this folder: `go build -trimpath -ldflags "-s -w" -o GDRequestBot.exe .`
   (`rsrc_windows_amd64.syso` adds the icon automatically. The version is `version` in main.go.)
   A build made by hand that has the same version as the newest release won't be offered an
   update; one with a lower version will, and the update replaces it.
5. Start the new exe and look at the dashboard and any overlay you changed in a browser.

## Test

- `go test ./...` runs the unit tests (they also run on non-Windows machines).
- End to end without going live: `go run ./tools/mock`, then start the bot with environment
  variables pointing at it (`GDRB_GD_URL`, `GDRB_TWITCH_WS`, `GDRB_YT_BASE`, and
  `GDRB_DATA_DIR` set to a scratch folder so the real settings stay untouched;
  `GDRB_NO_BROWSER=1` skips opening the browser). Read `tools/mock/main.go` for the ports.
- Overlays: open them in a browser. `?demo=1` fills the request overlay with sample levels,
  `?static=1` makes any overlay a still preview, `?style=glass` picks a style for one page.

## Their data

`data\` next to the exe (created on first run) holds `settings.json`, `queue.json`,
`session.json`, `timers.json`, `bot.log`, `auth.json`, and the folders `sounds\` and `faces\`
(sounds and difficulty images the streamer added). `auth.json` holds their Twitch and YouTube
logins and `settings.json` their Twitch app secret: never print them, upload them, or share
them. Don't delete the data folder, and keep it out of git (`.gitignore` already does).
New settings must get a default in `defaultSettings()` (and `normalize()` where needed), because
older settings files load on top of the defaults.

## Keep

- Credits: icons are the Gvesster Icon Pack (gvesster.itch.io); the font is Montserrat under
  the SIL Open Font License; keep `web/assets/fonts/Montserrat-OFL.txt`.
- Only original art and sound go into `web/`. The game's own difficulty faces and other
  people's sound effects are not ours to hand out: streamers add their own copies on their own
  PC (Settings > Difficulty icons, Effects > Sounds), and those stay in their `data` folder.

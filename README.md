# GD Request Bot

A Geometry Dash level-request bot for Twitch and YouTube streams.

It is one Windows program. Viewers type a level ID in chat, the level lands in your queue, and
your OBS overlay shows what you are playing and what is next. It never touches Geometry Dash
itself (no mod, nothing injected), so it keeps working on every GD version, including an older
one you roll back to.

![The four overlay styles: Arcade, Glass, Neon and Blocks](docs/styles.png)

## What it does

- **Requests from chat.** A level ID anywhere in a message counts (`12345678`,
  `pls play 12345678`, `ID: 128`, a GDBrowser link), or `!req <ID or name>`. Limits per person,
  queue size, cooldowns, difficulty and length filters, bans and blocked levels are all in
  Settings.
- **Twitch and YouTube at the same time.** Reading chat needs nothing but your channel name.
  Logging in is only for letting the bot answer in chat.
- **A dashboard** at `http://localhost:7272`: the queue (drag to reorder), now playing, history,
  every setting. It also works as an OBS dock.
- **Hotkeys that work inside GD**: next level, type the level ID into GD's search box, mark the
  level completed, open or close requests.
- **Overlays for OBS**, each its own Browser Source: the request overlay, a session timer, levels
  completed (with confetti), lives, and as many stopwatches and countdowns of your own as you
  like, each with its own label, icon and color.
- **Effects.** Pick what happens on stream when you go to the next level, complete one, lose a
  life or a timer runs out: the frame pops (size, timing, easing and the point it grows from are
  yours to set) and a sound plays. 17 sounds are built in and you can add your own.
- **Four styles**: Arcade, Glass, Neon and Blocks, each with a dark and a light theme and your
  accent color.
- **Difficulty icons.** The bot draws each difficulty with its own icon set. You can swap in
  your own images, one by one or cut from a sprite sheet.
- **Updates itself.** When a new version is released here, the dashboard offers it: one click
  downloads it, restarts the bot and keeps your queue and settings. It never restarts by itself
  while it is running.

![The dashboard](docs/dashboard.png)

## Get it

1. Download `GDRequestBot.exe` from the [Releases](../../releases) page.
2. Double-click it. A black window opens (that is the bot: keep it open while you stream) and
   your browser opens the dashboard.
3. Type your Twitch channel and/or YouTube handle. The bot starts reading chat right away.
4. In OBS, add a Browser Source with `http://localhost:7272/overlay`, width 560, height 700.

`README.txt` (also on the Releases page) is the short manual. Everything the bot saves goes into
a `data` folder next to the exe. That folder holds your logins: never send it to anyone.

From then on the bot updates itself: it asks GitHub which release is the newest and offers it
on the dashboard.

Windows may warn about an unknown publisher the first time, because the exe is not signed.

![The Effects tab](docs/effects.png)

## Build it yourself

You need [Go](https://go.dev/dl/) 1.24 or newer.

```
go test ./...
go build -trimpath -ldflags "-s -w" -o GDRequestBot.exe .
```

Everything in `web/` is embedded into the exe, so a change there needs a rebuild.

To try it without going live, `go run ./tools/mock` starts fake GD, Twitch and YouTube servers;
`CLAUDE.md` lists the environment variables that point the bot at them.

## Releasing a new version

Publish a release on GitHub with a tag like `v1.6.1`. Nothing has to be attached:
`.github/workflows/release.yml` tests the code, builds `GDRequestBot.exe` with that version
number and attaches it to the release. Every installed bot then offers the update. A tag that
doesn't look like `v1.2.3` is refused, because the bots wouldn't recognise it.

## Make it yours

The bot is meant to be changed. Open this folder in [Claude Code](https://claude.com/claude-code)
and say what you want, in your own words: "make the overlay purple", "add a !lurk command",
"only let subs request". `CLAUDE.md` tells Claude how the bot is put together, how to rebuild it
and what to leave alone.

## Credits

- Icons: [Gvesster Icon Pack](https://gvesster.itch.io). They are used here under that pack's
  license; if you reuse this code in something of your own, get the pack from its author.
- Font: Montserrat, under the SIL Open Font License (`web/assets/fonts/Montserrat-OFL.txt`).
- The difficulty icons and the sound effects were made for this bot
  (`tools/icons`, `tools/sfx`).

This is a fan-made tool. It is not affiliated with or endorsed by RobTop Games. Geometry Dash
is a trademark of RobTop Games.

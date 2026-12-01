GD Request Bot 1.6
==================

START
  Double-click GDRequestBot.exe. A black window opens: that's the bot, keep it
  open while you stream. Your browser opens the dashboard at
  http://localhost:7272

FIRST TIME
  1. Type your Twitch channel and/or YouTube handle (like @yourname) in the
     dashboard. The bot starts reading chat right away. YouTube connects by
     itself as soon as you go live.
  2. Optional: Settings > Twitch > "Bot replies" lets the bot answer in chat
     (about 2 minutes, the steps are in the app). YouTube replies are optional.
  3. OBS / Streamlabs: add a Browser Source with this URL, width 560, height 700:
     http://localhost:7272/overlay
     (The overlay is about 440 wide. The rest is room for the pop effects.)

CHAT COMMANDS
  Viewers can just type a level ID in chat, even inside a longer message
  (12345678, "pls play 12345678 its my level", ID: 128 or a GDBrowser link)
  and it gets requested. No !req needed. Turn this off in
  Settings > Requests if you'd rather require !req.
  Viewers: !req <level ID or name>   !list   !pos   !remove   !current   !info
  Mods:    !next  !open  !close  !clear  !random  !top  !swap  !ban @user ...
  The full list (and aliases like !r, !q) is under Help in the dashboard.

PLAYING THE NEXT LEVEL
  - Press "Next level" in the dashboard, or Ctrl+Alt+N from anywhere (even in GD).
    The level ID gets copied to your clipboard.
  - In GD, open the online level search, click the search box and press
    Ctrl+Alt+T: the bot types the ID in for you.
  Other shortcuts: Ctrl+Alt+C marks the level completed, Ctrl+Alt+I copies the
  ID again, Ctrl+Alt+O opens or closes requests. Change them in Settings.

IDS IN CHAT AREN'T SHOWING UP?
  - Look at the switch at the top of the dashboard. If it says "Requests
    closed", viewers' IDs are ignored (a red banner says so). The bot opens
    requests again every time it starts; Settings > Requests can turn that off.
  - The Activity box on the Queue tab says why each request wasn't added:
    "already has 1 in the queue", "it was already played recently", and so on.
  - A bare number needs 6 digits or more. Shorter IDs work as "ID: 128" or
    "!req 128".

GD VERSIONS
  The bot never touches Geometry Dash (no mod, nothing injected). It works on
  2.2091, on 2.2081 if you roll back for the Versus mod, and on future updates.

SESSION FRAMES
  The Session card on the dashboard runs the session timer (Start / Pause /
  Reset), Levels completed and Lives ("Start with" sets how many you get).
  Mark a level completed with "Mark completed" under Now playing, the check
  in History, or Ctrl+Alt+C. Confetti fires every time the count goes up.
  Add each one as its own OBS Browser Source:
    Timer             http://localhost:7272/overlay/timer       (360 x 80, top left)
    Levels completed  http://localhost:7272/overlay/completed   (600 x 400, room for confetti)
    Lives             http://localhost:7272/overlay/lives       (520 x 200)
  Add ?scale=1.5 to the end of a link to make it bigger without blur.
  "New session" resets the timer, the count and the lives.

YOUR OWN TIMERS (new in 1.5)
  The Timers card makes frames that look like the session timer, for anything
  you like. "+ Stopwatch" counts up, "+ Timer" counts down to 0:00. Click the
  pencil on one to give it a label, an icon and a color (white unless you
  pick another), set what it counts down from, and copy its link for OBS.
  Each timer is its own Browser Source (about 360 x 90). You can have 8.

EFFECTS (new in 1.5)
  The Effects tab decides what happens on stream at each moment: next level,
  new request, level completed, life lost, life gained, timer started, timer
  finished. Each moment can POP its frame (scale it up for a moment) and play
  a sound.
  - Pop: the size, how long it takes to grow, hold and settle, the easing
    (Back, Elastic, Bounce, Quad ...), the point it grows from, and a glow.
    "Preview" plays it on the page, "Try it on stream" on the real overlay.
  - A pop never grows past its Browser Source. If the page says a pop is
    "held back", open that source's Properties in OBS and raise Width and
    Height to the numbers it gives. The frame stays where it is.
  - Spotlight: buttons at the top of the tab pop any frame right now.
  - Sounds: 17 come with the bot. "Add your own" takes MP3, WAV or OGG files
    (up to 5 MB each). One switch turns every sound off; there is a main
    volume and a volume per moment. Sounds come out of your OBS overlays, so
    viewers hear them: one plays whenever any overlay is on screen.

LOOKS (new in 1.5)
  Settings > Stream overlay has four styles for everything on stream:
    Arcade   chunky and outlined, like the game (the original look)
    Glass    see-through panels and thin lines
    Neon     dark panels with lines that glow in your accent color
    Blocks   flat color blocks, with the difficulty written in a box
  Each has a dark and a light theme and uses your accent color. To give one
  source a different style than the rest, add ?style=glass (or arcade, neon,
  blocks) to the end of its link in OBS.

DIFFICULTY ICONS (new in 1.5)
  Every difficulty is drawn as an icon. The bot comes with its own set.
  Settings > Difficulty icons swaps in your own images: one at a time, several
  files at once (named like easy.png, hard-demon.png), or cut out of a single
  sprite sheet. They are kept in data\faces on your PC.

YOUR STUFF
  Settings, the queue, timers, your sounds and icons, logins and logs are in
  the "data" folder next to the exe. Keep the folder together if you move it,
  and never send that folder to anyone: it holds your logins.
  To stop the bot, close the black window. The queue is saved.

UPDATING (new in 1.6: the bot does it)
  The bot looks for new versions by itself. When one is out, a bar at the top
  of the dashboard says so: click "Update now" and it downloads the new
  version, restarts and carries on with your queue, settings and logins.
  The dashboard and your OBS overlays find the new bot by themselves.
  - It never restarts by itself while it is running. You click, or you turn
    on "Install new versions when the bot starts" in Settings > App, which
    updates before the bot begins reading chat.
  - The version you had is kept in the "backup" folder next to the exe (the
    last three). To go back: close the bot, copy that file over
    GDRequestBot.exe.
  - "Look for new versions" in Settings > App turns the looking off. The bot
    only ever asks GitHub which version is the newest; nothing about you or
    your stream is sent.
  - By hand, if you ever need to: close the bot, replace GDRequestBot.exe with
    the one from https://github.com/Natertater534/gd-request-bot/releases/latest
    and start it again. Your data folder carries over.
  Coming from 1.5 or older, that one download by hand is needed once more.
  The heart rate overlay from 1.4 is gone. If OBS still has a source for
  /overlay/heart it now shows nothing; you can delete it.

MAKE IT YOURS
  The whole source is at https://github.com/Natertater534/gd-request-bot
  Open that folder in Claude Code and say what you want changed; CLAUDE.md
  there tells Claude how the bot is built and how to rebuild the exe.

CREDITS
  Icons: Gvesster Icon Pack (gvesster.itch.io). Font: Montserrat, under the SIL
  Open Font License (web/assets/fonts in the source). Difficulty icons and
  sound effects: made for this bot.

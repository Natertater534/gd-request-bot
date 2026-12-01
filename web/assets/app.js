'use strict';
/* GD Request Bot dashboard. Talks to the local bot app over /api. */

const $ = (s, el = document) => el.querySelector(s);
const $$ = (s, el = document) => [...el.querySelectorAll(s)];
const esc = (v) => String(v ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const clone = (o) => JSON.parse(JSON.stringify(o));
const nf = new Intl.NumberFormat();

const S = {
  snap: null, activity: [], chat: [], tab: 'queue',
  dirty: false, draft: null, secrets: {}, renderedSettingsJSON: '',
  dragId: null, fresh: new Set(), connected: false,
};

const DIFF_KEYS = ['na', 'auto', 'easy', 'normal', 'hard', 'harder', 'insane', 'easy_demon', 'medium_demon', 'hard_demon', 'insane_demon', 'extreme_demon'];
const DIFF_LABELS = { na: 'N/A', auto: 'Auto', easy: 'Easy', normal: 'Normal', hard: 'Hard', harder: 'Harder', insane: 'Insane', easy_demon: 'Easy Demon', medium_demon: 'Medium Demon', hard_demon: 'Hard Demon', insane_demon: 'Insane Demon', extreme_demon: 'Extreme Demon' };
const LEN_KEYS = ['tiny', 'short', 'medium', 'long', 'xl', 'platformer'];
const LEN_LABELS = { tiny: 'Tiny', short: 'Short', medium: 'Medium', long: 'Long', xl: 'XL', platformer: 'Platformer' };
const RATING_LABELS = { featured: 'Featured', epic: 'Epic', legendary: 'Legendary', mythic: 'Mythic' };
const MSG_ORDER = ['added', 'addedFirst', 'next', 'queueDone', 'current', 'noCurrent', 'list', 'listEmpty', 'pos', 'posMany', 'posNone', 'removed', 'info', 'help',
  'usage', 'notFound', 'gdDown', 'closed', 'full', 'userLimit', 'cooldown', 'notAllowed', 'duplicate', 'isCurrent', 'recentlyPlayed', 'blockedUser', 'blockedLevel',
  'blockedCreator', 'filtered', 'notInQueue', 'badArgs', 'opened', 'closedNow', 'randomOn', 'randomOff', 'cleared', 'silentOn', 'silentOff', 'swapped', 'moved',
  'banned', 'unbanned', 'levelBanned', 'levelUnbanned'];

/* ---------------- utilities ---------------- */

function storeGet(k, d) { try { return localStorage.getItem(k) ?? d; } catch { return d; } }
function storeSet(k, v) { try { localStorage.setItem(k, v); } catch { /* private mode */ } }

function applyTheme() {
  const t = storeGet('gdrb-theme', 'dark');
  document.documentElement.dataset.theme = t === 'light' ? 'light' : 'dark';
}

function toast(msg, kind = 'info', ms = 3800) {
  if (!msg) return;
  const el = document.createElement('div');
  el.className = 'toast ' + kind;
  el.innerHTML = ic(kind === 'err' ? 'warning' : kind === 'ok' ? 'checkmark' : 'info');
  const sp = document.createElement('span');
  sp.textContent = msg;
  el.appendChild(sp);
  $('#toasts').appendChild(el);
  setTimeout(() => el.remove(), ms);
}

async function post(url, body) {
  try {
    const r = await fetch(url, { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-GDRB': '1' }, body: JSON.stringify(body || {}) });
    return await r.json();
  } catch {
    return { ok: false, message: "The bot app isn't responding. Is its window still open?" };
  }
}

async function act(action, extra = {}, quiet = false) {
  const res = await post('/api/action', { action, ...extra });
  if (!quiet && res && res.message) toast(res.message, res.ok ? 'ok' : 'err');
  return res || {};
}

async function copyText(text) {
  text = String(text);
  try {
    await navigator.clipboard.writeText(text);
    toast('Copied ' + text, 'ok', 2000);
  } catch {
    const r = await act('copy', { text }, true);
    toast(r.ok ? 'Copied ' + text : 'Couldn\'t copy', r.ok ? 'ok' : 'err', 2200);
  }
}

function hhmm(ts) {
  const d = new Date(ts);
  return isNaN(d) ? '' : d.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
}

function ago(ts) {
  const d = new Date(ts);
  if (isNaN(d) || d.getFullYear() < 2000) return '';
  const s = Math.max(0, (Date.now() - d.getTime()) / 1000);
  if (s < 45) return 'just now';
  if (s < 3600) return Math.round(s / 60) + 'm ago';
  if (s < 86400) return Math.round(s / 3600) + 'h ago';
  return Math.round(s / 86400) + 'd ago';
}

const pf = (p) => `<span class="pf pf-${esc(p || 'local')}" title="${esc(platformName(p))}"></span>`;
// icons: Gvesster Icon Pack (web/assets/icons, Outline set)
const ic = (n, c = '') => `<img class="ic${c ? ' ' + c : ''}" src="/assets/icons/${n}.png" alt="" draggable="false">`;
const RATE_IC = { featured: 'rate-1', epic: 'rate-2', legendary: 'rate-3', mythic: 'rate-3' };
const KIND_IC = { request: 'plus', bot: 'chat', error: 'warning', action: 'info', info: 'info', skip: 'minus', unsent: 'sound-off' };
const DIFF_RGB = { na: [139, 150, 168], auto: [231, 169, 59], easy: [49, 169, 245], normal: [63, 207, 77], hard: [245, 165, 36], harder: [244, 98, 58],
  insane: [240, 72, 173], easy_demon: [165, 124, 247], medium_demon: [177, 79, 240], hard_demon: [236, 51, 72], insane_demon: [208, 31, 88], extreme_demon: [179, 18, 29] };
function diffParts(L) {
  const k = L.diffKey || 'na';
  if (/_demon$/.test(k)) return { sub: k.split('_')[0].toUpperCase(), main: 'DEMON' };
  return { sub: '', main: (DIFF_LABELS[k] || L.difficulty || 'N/A').toUpperCase() };
}
function platformName(p) { return p === 'twitch' ? 'Twitch' : p === 'youtube' ? 'YouTube' : 'Added by you'; }
function requester(r) { return r.platform === 'local' || !r.userName ? 'You' : r.userName; }
function prefix() { return S.snap?.settings?.prefix || '!'; }

// The difficulty is drawn as an icon: the bot's own set, or your images (Settings > Difficulty icons).
// The Blocks style writes it in a box instead, here and on the overlay.
const boxes = () => S.snap?.settings?.overlay?.style === 'blocks';
const faceURL = (key) => `/difficulty/${DIFF_RGB[key] ? key : 'na'}?v=${S.snap?.faces?.v || 0}`;
const faceImg = (key, cls) => `<img class="${cls}" src="${faceURL(key)}" alt="" draggable="false">`;
function diffTag(L) {
  return `<span class="tag diff d-${esc(L.diffKey)}">${boxes() ? '' : faceImg(L.diffKey, 'tag-face')}${esc(L.difficulty)}${L.stars > 0 ? `<span class="st">${L.stars}${ic('star')}</span>` : ''}</span>`;
}
function levelTags(L, noDiff) {
  const t = noDiff ? [] : [diffTag(L)];
  if (L.rating) t.push(`<span class="tag r-${esc(L.rating)}">${ic(RATE_IC[L.rating] || 'rate-1')}${esc(RATING_LABELS[L.rating] || L.rating)}</span>`);
  t.push(`<span class="tag">${ic('clock')}${esc(L.length)}</span>`);
  if (L.coins > 0) t.push(`<span class="tag soft" title="${L.coinsVerified ? 'Verified coins' : 'Coins not verified yet'}">${ic('coin')}${L.coins}${L.coinsVerified ? '' : ' unverified'}</span>`);
  if (L.twoPlayer) t.push('<span class="tag soft">2-player</span>');
  if (L.copiedFrom) t.push(`<span class="tag soft" title="Copy of level ${L.copiedFrom}">copy</span>`);
  return t.join('');
}

function switchBtn(id, on, label, title, big, icon) {
  return `<button class="switch-btn ${on ? 'on' : 'off'} ${big ? 'big' : ''}" id="${id}" title="${esc(title)}" type="button">
    ${icon ? ic(icon) : ''}<span class="lbl">${esc(label)}</span><span class="knob"></span></button>`;
}
function getPath(o, path) { return path.split('.').reduce((x, k) => (x == null ? x : x[k]), o); }
function setPath(o, path, v) {
  const parts = path.split('.');
  let x = o;
  for (let i = 0; i < parts.length - 1; i++) { if (x[parts[i]] == null) x[parts[i]] = {}; x = x[parts[i]]; }
  x[parts[parts.length - 1]] = v;
}

/* ---------------- status bar ---------------- */

function twitchPill(st, set) {
  if (!set.twitch.enabled || !set.twitch.channel) return { dot: '', text: 'Twitch: off', title: 'Add your Twitch channel in Settings' };
  const ch = '#' + set.twitch.channel;
  switch (st.state) {
    case 'connected':
      if (st.warning) return { dot: 'warn', text: `Twitch <b>${esc(ch)}</b>`, title: st.warning };
      return st.canSend
        ? { dot: 'ok', text: `Twitch <b>${esc(ch)}</b>`, title: `Reading chat and replying as ${st.account}` }
        : { dot: 'ok', text: `Twitch <b>${esc(ch)}</b> · read-only`, title: 'Reading chat. Log in (Settings → Twitch) to let the bot reply.' };
    case 'connecting': return { dot: 'busy', text: `Twitch ${esc(ch)}: connecting…`, title: '' };
    case 'error': return { dot: 'bad', text: `Twitch ${esc(ch)}: problem`, title: st.error || '' };
  }
  return { dot: '', text: 'Twitch', title: '' };
}

function youtubePill(st, set, send) {
  if (!set.youtube.enabled || !set.youtube.channel) return { dot: '', text: 'YouTube: off', title: 'Add your YouTube channel in Settings' };
  switch (st.state) {
    case 'live': return { dot: 'ok', text: `YouTube <b>live</b>${send.canSend ? '' : ' · read-only'}`, title: st.title || st.videoId };
    case 'waiting': return { dot: 'warn', text: 'YouTube: not live', title: st.note || 'Waiting for your stream to start' };
    case 'checking': case 'connecting': return { dot: 'busy', text: 'YouTube: connecting…', title: '' };
    case 'error': return { dot: 'bad', text: 'YouTube: problem', title: st.error || '' };
  }
  return { dot: '', text: 'YouTube', title: '' };
}

function renderStatus() {
  const s = S.snap; if (!s) return;
  const set = s.settings, st = s.status;
  const pills = [twitchPill(st.twitch, set), youtubePill(st.youtube, set, st.ytSend)];
  const gd = st.gd;
  pills.push(gd.state === 'ok' ? { dot: 'ok', text: 'GD servers', title: 'Level lookups are working' }
    : gd.state === 'error' ? { dot: 'bad', text: 'GD servers: problem', title: gd.error }
      : { dot: '', text: 'GD servers', title: 'Not checked yet (checked on the first request)' });
  $('#statusPills').innerHTML = pills.map((p) =>
    `<a class="pill" href="#settings" title="${esc(p.title)}"><span class="dot ${p.dot}"></span><span>${p.text}</span></a>`).join('');

  const q = s.queue;
  $('#topToggles').innerHTML =
    switchBtn('tgOpen', q.open, q.open ? 'Requests open' : 'Requests closed', 'Open or close requests (mods: !open / !close)', true, q.open ? 'unlock' : 'lock') +
    switchBtn('tgRandom', q.random, 'Random', 'Pick the next level at random (!random)', false, 'dice') +
    switchBtn('tgSilent', q.silent, 'Silent', 'Stop the bot from talking in chat (!silent)', false, q.silent ? 'sound-off' : 'sound-on') +
    `<button class="btn ghost icon" id="tgTheme" title="Light/dark">${document.documentElement.dataset.theme === 'light' ? '☾' : '☀'}</button>`;
}

function setConn(ok) {
  S.connected = ok;
  const el = $('#conn');
  el.className = 'conn' + (ok ? '' : ' down');
  el.textContent = ok ? (S.snap ? 'v' + S.snap.version : '') : 'Not connected to the bot app. Is it running?';
}

/* ---------------- new versions ---------------- */

// After an update the bot that answers is a newer program than the one this page came from:
// load its pages instead of carrying on with the old ones.
function versionChanged(snap) {
  if (!snap || !snap.version) return false;
  if (!S.bootVersion) { S.bootVersion = snap.version; return false; }
  if (S.bootVersion === snap.version) return false;
  if (S.dirty) {   // don't throw away what is being typed in Settings
    if (!S.toldReload) { S.toldReload = true; toast(`The bot is now version ${snap.version}. Save or discard your changes, then reload this page.`, 'info', 12000); }
    return false;
  }
  location.reload();
  return true;
}

const updLink = (u, text) => (u.url ? `<a href="${esc(u.url)}" target="_blank" rel="noopener">${text}</a>` : '');
const updSize = (u) => (u.size ? ` (${(u.size / 1048576).toFixed(1)} MB)` : '');

// The bar under the tabs: a new version is out, an update is on its way, or one just finished.
function renderUpdate() {
  const el = $('#updateBar'), u = S.snap && S.snap.update;
  if (!el || !u) return;
  let html = '';
  if (u.state === 'downloading') {
    // only the numbers change while it downloads: redrawing the whole bar each time would restart its entrance
    const live = $('#updDown', el);
    if (live) {
      $('b', live).textContent = `Downloading version ${u.latest}… ${u.progress}%`;
      $('i', live).style.width = Math.max(2, u.progress) + '%';
      return;
    }
    html = `<div class="banner update" id="updDown">${ic('arrow-down')}<div class="grow"><b>Downloading version ${esc(u.latest)}… ${u.progress}%</b>
      <div class="upd-bar"><i style="width:${Math.max(2, u.progress)}%"></i></div></div></div>`;
  } else if (u.state === 'installing') {
    html = `<div class="banner update">${ic('settings')}<div class="grow"><b>Putting version ${esc(u.latest)} in place…</b></div></div>`;
  } else if (u.state === 'restarting') {
    html = `<div class="banner update">${ic('rebirth')}<div class="grow"><b>Restarting with version ${esc(u.latest)}.</b> This page comes back by itself in a few seconds.</div></div>`;
  } else if (u.state === 'failed') {
    html = `<div class="banner error">${ic('warning')}<div class="grow"><b>The update didn't go through.</b> ${esc(u.error)}</div>
      <div class="acts">${u.available ? '<button class="btn sm" type="button" data-update="install">Try again</button>' : ''}
      ${u.url ? `<a class="btn sm ghost" href="${esc(u.url)}" target="_blank" rel="noopener">Get it yourself</a>` : ''}
      <button class="btn sm ghost" type="button" data-update="dismiss">Dismiss</button></div></div>`;
  } else if (u.updatedFrom) {
    html = `<div class="banner ok">${ic('checkmark')}<div class="grow"><b>Updated to version ${esc(u.current)}.</b> The one you had (${esc(u.updatedFrom)}) is kept in the bot's backup folder.</div>
      <div class="acts">${u.latest === u.current && u.url ? `<a class="btn sm ghost" href="${esc(u.url)}" target="_blank" rel="noopener">What's new</a>` : ''}
      <button class="btn sm ghost" type="button" data-update="dismiss">OK</button></div></div>`;
  } else if (u.available && storeGet('gdrb-update-later', '') !== u.latest) {
    html = `<div class="banner update">${ic('arrow-up')}<div class="grow"><b>Version ${esc(u.latest)} is out.</b> You have ${esc(u.current)}. ${updLink(u, "What's new")}</div>
      <div class="acts"><button class="btn primary sm" type="button" data-update="install">Update now</button>
      <button class="btn sm ghost" type="button" data-update="later" title="Hide this until the next version. Settings > App still offers it.">Later</button></div></div>`;
  }
  if (S.updateHTML !== html) { S.updateHTML = html; el.innerHTML = html; }
}

// Settings > App: where things stand with updates.
function updateStatusHTML() {
  const u = S.snap && S.snap.update;
  if (!u) return '';
  const latestPage = 'https://github.com/Natertater534/gd-request-bot/releases/latest';
  if (!u.supported) return `This copy (version ${esc(u.current)}) can't update itself. New versions are at <a href="${latestPage}" target="_blank" rel="noopener">the download page</a>.`;
  if (u.state === 'downloading') return `Downloading version ${esc(u.latest)}… ${u.progress}%`;
  if (u.state === 'installing' || u.state === 'restarting') return `Installing version ${esc(u.latest)}…`;
  if (u.available) return `<b style="color:var(--gold)">Version ${esc(u.latest)} is out</b>${updSize(u)}. You have ${esc(u.current)}. ${updLink(u, "What's new")}
    <button class="btn primary sm" type="button" data-update="install" style="margin-left:6px">Update now</button>`;
  if (u.pending) return `Version ${esc(u.latest)} was just released. Its download isn't ready yet; the bot looks again in a few minutes.`;
  if (u.checkError) return `<span style="color:var(--bad)">Couldn't look for a new version.</span> ${esc(u.checkError)} You have ${esc(u.current)}.`;
  if (u.checkedAt) return `<span style="color:var(--good)">You have the newest version</span> (${esc(u.current)}). Looked ${esc(ago(u.checkedAt))}.`;
  return `You have version ${esc(u.current)}.${S.snap.settings.updates.check ? ' The bot looks for a newer one shortly after it starts.' : ''}`;
}

async function updateInstall() {
  const u = S.snap && S.snap.update;
  if (!u || !u.available) return;
  const notes = (u.notes || '').trim(), short = notes.length > 400 ? notes.slice(0, 400) + '…' : notes;
  if (!confirm(`Update to version ${u.latest} now?\n\nThe bot restarts and is back in a few seconds. Your queue, settings and logins stay as they are.${short ? '\n\nWhat\'s new:\n' + short : ''}`)) return;
  const res = await post('/api/update/install');
  if (!res.ok) toast(res.message, 'err', 6000);
}

/* ---------------- queue view ---------------- */

function renderSetup() {
  const s = S.snap; if (!s) return;
  const el = $('#setupCard');
  if (s.settings.twitch.channel || s.settings.youtube.channel) { el.innerHTML = ''; return; }
  el.innerHTML = `<div class="card setup">
    <h2>${ic('rocket-256')} Let's hook up your chat</h2>
    <p>Type your channel and the bot starts reading requests right away. You can set up chat replies later in Settings.</p>
    <form id="quickSetup" class="row2" autocomplete="off">
      <div class="field"><label for="qsTwitch">Twitch channel</label><input id="qsTwitch" type="text" placeholder="yourname"></div>
      <div class="field"><label for="qsYoutube">YouTube channel</label><input id="qsYoutube" type="text" placeholder="@yourhandle"></div>
      <div><button class="btn primary" type="submit">Start reading chat</button></div>
    </form></div>`;
}

// A closed queue is the usual reason "the bot stopped picking up IDs": the switch is remembered between runs,
// so say it loudly, right where the levels would appear.
function renderClosed() {
  const s = S.snap, el = $('#closedCard');
  if (!s || !el) return;
  const hk = s.settings.hotkeys, key = s.status.platform === 'windows' && hk.enabled && hk.toggleOpen && (s.status.hotkeys || {}).toggleOpen === 'ok' ? hk.toggleOpen : '';
  const html = s.queue.open ? '' : `<div class="card closed-card">${ic('lock')}
    <div><b>Requests are closed.</b> Level IDs that viewers type in chat are ignored until you open them again.
      <span class="muted">The bot remembers this switch between streams${key ? `, and <kbd>${esc(key)}</kbd> flips it from anywhere` : ''}.</span></div>
    <button class="btn primary" id="btnOpenNow" type="button">${ic('unlock')} Open requests</button></div>`;
  if (S.closedHTML !== html) { S.closedHTML = html; el.innerHTML = html; }
}

// When a pop that is switched on can't reach its size on stream (its Browser Source is too small), say so here:
// otherwise "it doesn't pop" has no visible reason.
function renderFit() {
  const el = $('#fitCard');
  if (!el || !S.snap) return;
  const held = fxHeldNow().filter((h) => storeGet('gdrb-fit-ok', '') !== `${h.key}|${h.el}|${h.vw}x${h.vh}|${h.want}`);
  const h = held[0];
  const html = !h ? '' : `<div class="card fit-card">${ic('warning')}
    <div><b>The "${esc(h.label)}" pop is held back.</b> In OBS, the Browser Source for "${esc(h.frame)}" is ${h.vw}×${h.vh}, so the pop only reaches ×${h.got.toFixed(2)} instead of ×${h.want.toFixed(2)}.
      <span class="muted">In OBS, open that source's Properties and set Width to at least <b>${h.w}</b> and Height to at least <b>${h.h}</b>. The frame stays where it is and keeps its size.${held.length > 1 ? ` (${held.length - 1} more like this on the Effects tab.)` : ''}</span></div>
    <a class="btn sm" href="#effects">Effects</a>
    <button class="btn ghost sm" type="button" id="btnFitOk" data-k="${esc(`${h.key}|${h.el}|${h.vw}x${h.vh}|${h.want}`)}" title="Hide this until something changes">It's fine</button></div>`;
  if (S.fitHTML !== html) { S.fitHTML = html; el.innerHTML = html; }
}

function hotkeyHint() {
  const s = S.snap;
  if (!s || s.status.platform !== 'windows' || !s.settings.hotkeys.enabled) return '';
  const hk = s.settings.hotkeys, st = s.status.hotkeys || {};
  const parts = [];
  if (hk.next && st.next === 'ok') parts.push(`<kbd>${esc(hk.next)}</kbd> next level`);
  if (hk.complete && st.complete === 'ok') parts.push(`<kbd>${esc(hk.complete)}</kbd> mark completed`);
  if (hk.typeId && st.typeId === 'ok') parts.push(`<kbd>${esc(hk.typeId)}</kbd> type the ID into GD`);
  if (hk.copyId && st.copyId === 'ok') parts.push(`<kbd>${esc(hk.copyId)}</kbd> copy ID`);
  return parts.length ? 'Hotkeys work while you\'re in GD: ' + parts.join(' · ') : '';
}

function renderNow() {
  const s = S.snap; if (!s) return;
  const q = s.queue, cur = q.current, el = $('#nowCard');
  const prevDisabled = (q.history || []).length ? '' : 'disabled';
  if (!cur) {
    const nextOff = q.queue && q.queue.length ? '' : 'disabled';
    const html = `<div class="now-label">Now playing</div>
      <div class="empty"><img class="big-ic" src="/assets/icons/rocket-256.png" alt="">${q.queue && q.queue.length
        ? `Nothing is playing yet. Press <b>Next level</b> to start the queue (${q.queue.length} waiting).`
        : `Nothing is playing. When viewers ${S.snap.settings.autoDetectIds ? 'type a <b>level ID</b> in chat' : `type <b>${esc(prefix())}req &lt;level ID&gt;</b>`} their levels show up below.`}</div>
      <div class="now-actions">
        <button class="btn primary xl" data-act="next" ${nextOff}>${ic('skip')} Next level</button>
        <button class="btn ghost" data-act="prev" ${prevDisabled}>${ic('arrow-left')} Previous</button>
      </div><div class="hint-keys">${hotkeyHint()}</div>`;
    S.lastNowId = null;
    if (S.nowHTML !== html) { S.nowHTML = html; el.style.removeProperty('--dc'); el.style.removeProperty('--dc-a'); el.innerHTML = html; }
    return;
  }
  const L = cur.level, rgb = DIFF_RGB[L.diffKey] || DIFF_RGB.na, dp = diffParts(L);
  const stars = L.stars > 0 ? `<span class="db-stars">${L.stars}${ic('star')}</span>` : '';
  const badge = boxes()
    ? `<div class="diff-badge" title="${esc(L.difficulty)}">${dp.sub ? `<span class="db-sub">${esc(dp.sub)}</span>` : ''}<span class="db-main">${esc(dp.main)}</span>${stars}</div>`
    : `<div class="diff-face" title="${esc(L.difficulty)}">${faceImg(L.diffKey, 'df-img')}${stars}<span class="df-name">${esc(L.difficulty)}</span></div>`;
  const body = `${badge}
      <div class="now-body">
        <div class="now-label">Now playing <span class="faint">${esc(ago(cur.startedAt))}</span></div>
        <div class="now-title">${esc(L.name)}</div>
        <div class="now-by">By <b>${esc(L.creator)}</b></div>
        <div class="now-row">
          <div class="id-chip" data-copy="${L.id}" title="Copy the level ID">${L.id} <span class="copy-hint">copy</span></div>
          <div class="tags">${levelTags(L, true)}</div>
        </div>
        <div class="meta-line">
          <span title="Song">${ic('music')}<b>${esc(L.song)}</b>${L.songAuthor ? ' by ' + esc(L.songAuthor) : ''}</span>
          <span title="Downloads">${ic('arrow-down')}<b>${nf.format(L.downloads)}</b></span>
          <span title="Likes">${ic('like')}<b>${nf.format(L.likes)}</b></span>
        </div>
        <div class="meta-line"><span class="who">${pf(cur.platform)} Requested by <b>${esc(requester(cur))}</b></span></div>
        ${cur.note ? `<div class="note">“${esc(cur.note)}”</div>` : ''}
      </div>`;
  const actions = `<div class="now-actions">
      <button class="btn primary xl" data-act="next">${ic('skip')} Next level</button>
      ${doneBtn(cur)}
      <button class="btn" data-act="typeId" title="Click this, then click GD's search box: the ID gets typed in 3 seconds">${ic('cursor')} Type ID into GD</button>
      <button class="btn ghost" data-act="prev" ${prevDisabled}>${ic('arrow-left')} Previous</button>
      <a class="btn ghost" href="https://gdbrowser.com/${L.id}" target="_blank" rel="noopener" title="Look at the level on GDBrowser">${ic('search')} GDBrowser</a>
    </div>
    <div class="hint-keys">${hotkeyHint()}</div>`;
  const swap = S.lastNowId !== cur.id;   // a one-time pop when the level changes, never on a plain refresh
  S.lastNowId = cur.id;
  const html = `<div class="now-grid${swap ? ' swap' : ''}">${body}</div>${actions}`;
  if (!swap && S.nowHTML === html.replace('now-grid swap', 'now-grid')) return;   // nothing changed: keep the DOM (and any pop in flight)
  S.nowHTML = html.replace('now-grid swap', 'now-grid');
  el.style.setProperty('--dc', `rgb(${rgb})`);
  el.style.setProperty('--dc-a', `rgba(${rgb}, .34)`);
  el.innerHTML = html;
}

function renderQueue() {
  const s = S.snap; if (!s) return;
  const list = $('#queueList');
  const q = s.queue.queue || [];
  $('#queueCount').textContent = q.length ? `(${q.length})` : '';
  if (S.dragId) return;
  if (!q.length) {
    const how = s.settings.autoDetectIds ? `by typing a <b>level ID</b> in chat (or <b>${esc(prefix())}req &lt;name&gt;</b>)` : `with <b>${esc(prefix())}req &lt;level ID or name&gt;</b>`;
    list.innerHTML = `<li class="empty"><img class="big-ic" src="/assets/icons/search-256.png" alt="">The queue is empty. Viewers request ${how}${s.queue.open ? '' : ' (requests are closed right now)'}.</li>`;
    return;
  }
  list.innerHTML = q.map((r, i) => {
    const L = r.level, dp = diffParts(L);
    return `<li class="qrow ${S.fresh.has(r.id) ? 'fresh' : ''}" draggable="true" data-id="${esc(r.id)}">
      <span class="grip" title="Drag to reorder">⋮⋮</span>
      <span class="qpos">${i + 1}</span>
      ${boxes()
    ? `<span class="qdiff d-${esc(L.diffKey)}" title="${esc(L.difficulty)}">${dp.sub ? esc(dp.sub) + '<br>' : ''}<b>${esc(dp.main)}</b>${L.stars > 0 ? `<i>${L.stars}${ic('star')}</i>` : ''}</span>`
    : `<span class="qface" title="${esc(L.difficulty)}">${faceImg(L.diffKey, 'qf-img')}${L.stars > 0 ? `<i>${L.stars}${ic('star')}</i>` : ''}</span>`}
      <div class="qmain">
        <div class="qname">${esc(L.name)}</div>
        <div class="qby">By ${esc(L.creator)}</div>
        <div class="qsub">
          <span class="qid" data-copy="${L.id}" title="Copy ID">${L.id}</span>
          ${L.rating ? `<span class="tag r-${esc(L.rating)}">${ic(RATE_IC[L.rating] || 'rate-1')}${esc(RATING_LABELS[L.rating] || '')}</span>` : ''}
          <span>${ic('clock')}${esc(L.length)}</span>
          <span class="who">${pf(r.platform)} ${esc(requester(r))}</span>
          <span class="faint" title="${esc(new Date(r.addedAt).toLocaleString())}">${esc(ago(r.addedAt))}</span>
          ${r.note ? `<span class="qnote" title="${esc(r.note)}">“${esc(r.note)}”</span>` : ''}
        </div>
      </div>
      <div class="qacts">
        <button class="btn primary icon" data-row="play" title="Play this now">${ic('arrow-right')}</button>
        <button class="btn ghost icon opt" data-row="up" title="Move up" ${i === 0 ? 'disabled' : ''}>${ic('arrow-up')}</button>
        <button class="btn ghost icon opt" data-row="down" title="Move down" ${i === q.length - 1 ? 'disabled' : ''}>${ic('arrow-down')}</button>
        <button class="btn ghost icon" data-row="menu" title="More">${ic('menu')}</button>
        <button class="btn ghost icon danger-text" data-row="remove" title="Remove">${ic('x')}</button>
      </div>
    </li>`;
  }).join('');
}

function renderActivity() {
  const el = $('#activityFeed');
  const items = S.activity.slice(-150).reverse();
  if (!items.length) { el.innerHTML = '<li class="empty-feed">Requests, bot replies and problems show up here.</li>'; return; }
  // "unsent" is a reply the bot wanted to give but couldn't: it is read-only in that chat
  el.innerHTML = items.map((a) => `<li class="k-${esc(a.kind)}"><span class="t">${esc(hhmm(a.time))}</span>
    <span class="msg">${KIND_IC[a.kind] ? ic(KIND_IC[a.kind]) : ''}${a.platform && a.platform !== 'local' ? pf(a.platform) + ' ' : ''}${a.kind === 'unsent' ? '<span class="k-tag" title="The bot is read-only in this chat. Log in under Settings to let it reply.">Not said in chat</span> ' : ''}${esc(a.text)}</span></li>`).join('');
}

function renderChat() {
  const el = $('#chatFeed');
  const s = S.snap;
  if (s) {
    const on = [];
    if (s.status.twitch.state === 'connected') on.push('Twitch');
    if (s.status.youtube.state === 'live') on.push('YouTube');
    $('#chatHint').textContent = on.length ? 'reading ' + on.join(' + ') : 'not connected';
  }
  const items = S.chat.slice(-120).reverse();
  if (!items.length) { el.innerHTML = '<li class="empty-feed">Chat messages show up here once a chat is connected.</li>'; return; }
  const p = prefix();
  el.innerHTML = items.map((m) => {
    const color = m.platform === 'twitch' && /^#[0-9a-f]{6}$/i.test(m.color || '') ? ` style="color:${m.color}"` : '';
    const role = m.broadcaster ? ' (streamer)' : m.mod ? ' (mod)' : '';
    const isCmd = (m.text || '').startsWith(p);
    return `<li><span class="t">${esc(hhmm(m.time))}</span><span class="msg">${pf(m.platform)} <span class="name"${color}>${esc(m.name)}${esc(role)}</span><span class="${isCmd ? 'cmd' : ''}">${esc(m.text)}</span></span></li>`;
  }).join('');
}

/* ---------------- history ---------------- */

function renderHistory() {
  const s = S.snap; if (!s) return;
  const h = s.queue.history || [];
  const t = $('#historyTable');
  if (!h.length) { t.innerHTML = '<tr><td class="empty">Nothing played yet.</td></tr>'; return; }
  t.innerHTML = `<thead><tr><th>Played</th><th>Level</th><th>ID</th><th>Difficulty</th><th>Requested by</th><th>Completed</th><th></th></tr></thead><tbody>` +
    h.map((r) => `<tr data-id="${esc(r.id)}">
      <td class="faint" title="${esc(new Date(r.startedAt).toLocaleString())}">${esc(hhmm(r.startedAt))} <span class="small">${esc(ago(r.startedAt))}</span></td>
      <td><b>${esc(r.level.name)}</b> <span class="muted">by ${esc(r.level.creator)}</span></td>
      <td><span class="qid" data-copy="${r.level.id}">${r.level.id}</span></td>
      <td>${diffTag(r.level)}</td>
      <td><span class="who">${pf(r.platform)} ${esc(requester(r))}</span></td>
      <td>${tickBtn(r)}</td>
      <td style="text-align:right"><button class="btn ghost sm" data-hist="requeue">${ic('plus')} Queue again</button></td>
    </tr>`).join('') + '</tbody>';
}

/* ---------------- settings ---------------- */

function statusLineTwitch() {
  const s = S.snap, st = s.status.twitch, set = s.settings;
  if (!set.twitch.enabled) return '<span class="dot"></span><span class="txt">Twitch is turned off.</span>';
  if (!set.twitch.channel) return '<span class="dot warn"></span><span class="txt">Type your channel name and save.</span>';
  let dot = '', txt = '';
  switch (st.state) {
    case 'connected':
      dot = st.warning ? 'warn' : 'ok';
      txt = `Connected to <b>#${esc(set.twitch.channel)}</b>. ` + (st.canSend ? `Replying as <b>${esc(st.account)}</b>.` : 'Reading chat only (log in below so the bot can reply).');
      if (st.warning) txt += `<br><span class="err">${esc(st.warning)}</span>`;
      break;
    case 'connecting': dot = 'busy'; txt = 'Connecting…'; break;
    case 'error': dot = 'bad'; txt = `<span class="err">${esc(st.error)}</span>`; break;
    default: txt = 'Off';
  }
  if (st.authError) txt += `<br><span class="err">${esc(st.authError)}</span>`;
  return `<span class="dot ${dot}"></span><span class="txt">${txt}</span>`;
}

function statusLineYouTube() {
  const s = S.snap, st = s.status.youtube, set = s.settings;
  if (!set.youtube.enabled) return '<span class="dot"></span><span class="txt">YouTube is turned off.</span>';
  if (!set.youtube.channel) return '<span class="dot warn"></span><span class="txt">Type your channel handle (like @yourname) and save.</span>';
  let dot = '', txt = '';
  switch (st.state) {
    case 'live': dot = 'ok'; txt = `Reading live chat${st.title ? ` for <b>${esc(st.title)}</b>` : ''}.`; break;
    case 'waiting': dot = 'warn'; txt = esc(st.note || 'Waiting for you to go live.') + ' The bot connects by itself when your stream starts.'; break;
    case 'checking': case 'connecting': dot = 'busy'; txt = 'Checking your channel…'; break;
    case 'error': dot = 'bad'; txt = `<span class="err">${esc(st.error)}</span>`; break;
    default: txt = 'Off';
  }
  return `<span class="dot ${dot}"></span><span class="txt">${txt}</span>`;
}

function statusLineYTSend() {
  const s = S.snap, st = s.status.ytSend;
  if (!st.loggedIn) return '<span class="dot"></span><span class="txt">Not signed in. YouTube viewers still get added to the queue, the bot just can\'t answer them in chat.</span>';
  let txt = `Signed in${st.channel ? ` as <b>${esc(st.channel)}</b>` : ''}. `;
  let dot = 'ok';
  if (!st.enabled) { dot = ''; txt += 'Replies are switched off.'; }
  else if (st.quotaUntil) { dot = 'warn'; txt += `YouTube's daily API quota ran out; replies resume at ${esc(hhmm(st.quotaUntil))}.`; }
  else if (st.canSend) txt += `Replying in YouTube chat (${st.sent} sent).`;
  else txt += 'Replies start when your stream is live.';
  if (st.error) { dot = 'bad'; txt += `<br><span class="err">${esc(st.error)}</span>`; }
  return `<span class="dot ${dot}"></span><span class="txt">${txt}</span>`;
}

function updateSettingsStatus() {
  if (!S.snap) return;
  const a = $('#stTwitch'), b = $('#stYouTube'), c = $('#stYTSend');
  if (a) a.innerHTML = statusLineTwitch();
  if (b) b.innerHTML = statusLineYouTube();
  if (c) c.innerHTML = statusLineYTSend();
  const hk = S.snap.status.hotkeys || {};
  $$('[data-hkstatus]').forEach((el) => {
    const v = hk[el.dataset.hkstatus];
    el.className = 'hk-status ' + (v === 'ok' ? 'ok' : v && v !== 'off' ? 'bad' : '');
    el.textContent = v === 'ok' ? 'Active' : v === 'off' || !v ? '' : v;
  });
  const up = $('#updStatus');
  if (up) { const h = updateStatusHTML(); if (up.dataset.h !== h) { up.dataset.h = h; up.innerHTML = h; } }
  const lo = $('#twLoginBox');
  if (lo) lo.innerHTML = twitchLoginHTML();
  const yl = $('#ytLoginBox');
  if (yl) yl.innerHTML = youtubeLoginHTML();
}

function twitchLoginHTML() {
  const st = S.snap.status.twitch;
  if (st.loggedIn && st.account) {
    return `<button class="btn" type="button" data-auth="twitch-login">Switch account</button>
      <button class="btn ghost danger-text" type="button" data-auth="twitch-logout">Log out ${esc(st.account)}</button>`;
  }
  return `<button class="btn primary" type="button" data-auth="twitch-login">Log in with Twitch</button>`;
}

function youtubeLoginHTML() {
  const st = S.snap.status.ytSend;
  if (st.loggedIn) return `<button class="btn ghost danger-text" type="button" data-auth="youtube-logout">Sign out${st.channel ? ' ' + esc(st.channel) : ''}</button>`;
  return `<button class="btn primary" type="button" data-auth="youtube-login">Sign in with Google</button>`;
}

const fText = (path, label, help, ph = '', type = 'text') => `<div class="field"><label>${label}</label>
  <input type="${type}" data-path="${path}" data-type="${type === 'number' ? 'num' : 'text'}" value="${esc(getPath(S.draft, path) ?? '')}" placeholder="${esc(ph)}">
  ${help ? `<div class="help">${help}</div>` : ''}</div>`;
const fNum = (path, label, help, min = 0, max = 100000, step = 1) => `<div class="field"><label>${label}</label>
  <input type="number" min="${min}" max="${max}" step="${step}" data-path="${path}" data-type="num" value="${esc(getPath(S.draft, path) ?? 0)}">
  ${help ? `<div class="help">${help}</div>` : ''}</div>`;
const fCheck = (path, label, help) => `<label class="check"><input type="checkbox" data-path="${path}" data-type="bool" ${getPath(S.draft, path) ? 'checked' : ''}>
  <span>${label}${help ? `<span class="help">${help}</span>` : ''}</span></label>`;
const fSelect = (path, label, opts, help) => `<div class="field"><label>${label}</label><select data-path="${path}" data-type="text">
  ${opts.map(([v, l]) => `<option value="${esc(v)}" ${getPath(S.draft, path) === v ? 'selected' : ''}>${esc(l)}</option>`).join('')}</select>
  ${help ? `<div class="help">${help}</div>` : ''}</div>`;

function chipsHTML(path, keys, labels) {
  const on = new Set(getPath(S.draft, path) || []);
  return `<div class="chips" data-chips="${path}">${keys.map((k) =>
    `<label class="chip ${on.has(k) ? 'on' : ''}"><input type="checkbox" value="${k}" ${on.has(k) ? 'checked' : ''}>${esc(labels[k])}</label>`).join('')}</div>`;
}

function blockedHTML() {
  const r = S.draft.requests;
  const users = (r.blockedUsers || []).map((u, i) => `<span class="item">${pf(u.platform)} ${esc(u.name || u.id)}<button type="button" data-unblock="user" data-i="${i}" title="Unban">×</button></span>`).join('');
  const levels = (r.blockedLevels || []).map((id, i) => `<span class="item">${id}<button type="button" data-unblock="level" data-i="${i}" title="Unblock">×</button></span>`).join('');
  const creators = (r.blockedCreators || []).map((c, i) => `<span class="item">${esc(c)}<button type="button" data-unblock="creator" data-i="${i}" title="Unblock">×</button></span>`).join('');
  return `
    <div class="field"><div class="label">Banned users</div><div class="list-edit">${users || '<span class="faint small">Nobody. Mods can use ' + esc(prefix()) + 'ban @name</span>'}</div>
      <div class="add-form"><select id="banPlatform" style="max-width:120px"><option value="twitch">Twitch</option><option value="youtube">YouTube</option></select>
      <input type="text" id="banName" placeholder="username"><button class="btn" type="button" data-block="user">Ban</button></div></div>
    <div class="field"><div class="label">Blocked levels</div><div class="list-edit">${levels || '<span class="faint small">None</span>'}</div>
      <div class="add-form"><input type="text" id="blockLevelId" placeholder="level ID"><button class="btn" type="button" data-block="level">Block</button></div></div>
    <div class="field"><div class="label">Blocked creators</div><div class="list-edit">${creators || '<span class="faint small">None</span>'}</div>
      <div class="add-form"><input type="text" id="blockCreatorName" placeholder="creator name"><button class="btn" type="button" data-block="creator">Block</button></div></div>`;
}

function renderSettings(force) {
  const s = S.snap; if (!s) return;
  const json = JSON.stringify(s.settings);
  if (!force && (S.dirty || json === S.renderedSettingsJSON)) { updateSettingsStatus(); return; }
  if (!force && document.activeElement && $('#settingsForm').contains(document.activeElement)) { updateSettingsStatus(); return; }
  S.draft = clone(s.settings);
  S.renderedSettingsJSON = json;
  const d = S.draft, u = s.urls, win = s.status.platform === 'windows';
  const cmdRows = s.commands.map((c) => {
    const cc = d.commands[c.name] || { enabled: true, aliases: [] };
    const perm = c.perm === 'mods' ? '<span class="badge-mod">MOD</span>' : '';
    return `<tr><td><code>${esc(d.prefix)}${esc(c.name)}</code>${perm}</td><td class="muted">${esc(c.desc)}</td>
      <td><input type="text" data-aliases="${esc(c.name)}" value="${esc((cc.aliases || []).join(', '))}" placeholder="no aliases"></td>
      <td style="text-align:center"><input type="checkbox" data-path="commands.${esc(c.name)}.enabled" data-type="bool" ${cc.enabled ? 'checked' : ''} title="Enabled"></td></tr>`;
  }).join('');
  const msgs = MSG_ORDER.filter((k) => k in d.messages).map((k) => `<div class="msg-row"><div class="label"><span><b>${esc(s.messageInfo[k] || k)}</b></span>
      <button type="button" class="linkbtn" data-resetmsg="${k}">reset</button></div>
      <textarea rows="1" data-path="messages.${k}" data-type="text" placeholder="(leave empty to stay quiet)">${esc(d.messages[k])}</textarea></div>`).join('');

  $('#settingsForm').innerHTML = `<div class="set-grid">
  <div class="card set-card">
    <h2><span class="pf pf-twitch"></span> Twitch</h2>
    <p class="desc">Reading chat needs nothing but your channel name. To let the bot answer in chat, connect a Twitch app below (one-time, about 2 minutes).</p>
    <div class="status-line" id="stTwitch"></div>
    ${fCheck('twitch.enabled', 'Use Twitch chat')}
    ${fText('twitch.channel', 'Channel name', 'Your Twitch username, like <code>nater</code>.', 'yourname')}
    <div class="sub-box">
      <h3>Bot replies in Twitch chat</h3>
      <div class="row2">
        ${fText('twitch.clientId', 'Client ID', '', 'from dev.twitch.tv')}
        <div class="field"><label>Client Secret</label><input type="password" id="twSecret" placeholder="${s.settings.twitchHasSecret ? '•••••••• saved (type to replace)' : 'from dev.twitch.tv'}"></div>
      </div>
      <div class="field" id="twLoginBox" style="display:flex;gap:8px;flex-wrap:wrap"></div>
      <details class="more"><summary>How to get a Client ID and Secret</summary>
        <ol class="steps">
          <li>Go to <a href="https://dev.twitch.tv/console/apps/create" target="_blank" rel="noopener">dev.twitch.tv/console/apps/create</a> and log in (any account works).</li>
          <li>Name: anything, like <b>MyGDRequestBot</b>. Category: <b>Chat Bot</b>. Client Type: <b>Confidential</b>.</li>
          <li>OAuth Redirect URLs: paste this exactly, then click Add:
            <div class="copybox"><input type="text" readonly value="${esc(u.twitchRedirect)}"><button class="btn sm" type="button" data-copyval="${esc(u.twitchRedirect)}">Copy</button></div></li>
          <li>Click <b>Create</b>, open the app with <b>Manage</b>, copy the <b>Client ID</b>, click <b>New Secret</b> and copy that too.</li>
          <li>Paste both here, click <b>Save changes</b>, then <b>Log in with Twitch</b>. Log in as the account that should talk: your own, or a separate bot account (make it a mod in your channel so it can reply faster).</li>
        </ol>
      </details>
    </div>
  </div>

  <div class="card set-card">
    <h2><span class="pf pf-youtube"></span> YouTube</h2>
    <p class="desc">Reading YouTube live chat needs no login. The bot checks your channel and connects when you go live.</p>
    <div class="status-line" id="stYouTube"></div>
    ${fCheck('youtube.enabled', 'Use YouTube live chat')}
    ${fText('youtube.channel', 'Channel or stream', 'Your handle (<code>@yourname</code>), channel link, or a link to a specific live stream.', '@yourhandle')}
    <div class="sub-box">
      <h3>Bot replies in YouTube chat (optional)</h3>
      <p class="muted small" style="margin:0 0 10px">YouTube only lets apps post chat messages through its official API, which needs your own free Google Cloud app. Skip this if you don't need replies on YouTube: requests still work and show on the overlay.</p>
      <div class="status-line" id="stYTSend"></div>
      ${fCheck('youtube.replies', 'Reply in YouTube chat when signed in')}
      <div class="row2">
        ${fText('youtube.clientId', 'Client ID', '', '…apps.googleusercontent.com')}
        <div class="field"><label>Client Secret</label><input type="password" id="ytSecret" placeholder="${s.settings.youtubeHasSecret ? '•••••••• saved (type to replace)' : 'GOCSPX-…'}"></div>
      </div>
      <div class="field" id="ytLoginBox"></div>
      <details class="more"><summary>How to set up YouTube replies</summary>
        <ol class="steps">
          <li>Open <a href="https://console.cloud.google.com/projectcreate" target="_blank" rel="noopener">Google Cloud Console</a> and create a project (any name).</li>
          <li>Go to <a href="https://console.cloud.google.com/apis/library/youtube.googleapis.com" target="_blank" rel="noopener">YouTube Data API v3</a> and click <b>Enable</b>.</li>
          <li>Open <a href="https://console.cloud.google.com/auth/overview" target="_blank" rel="noopener">Google Auth Platform</a> → <b>Get started</b>: app name anything, audience <b>External</b>, your email as contact.</li>
          <li>Under <b>Audience</b>, click <b>Publish app</b> (otherwise Google logs the bot out every 7 days). You'll see an "unverified app" warning when signing in. That's expected for your own app; click <b>Advanced → Go to …</b>.</li>
          <li>Under <b>Clients</b>, click <b>Create client</b>, type <b>Desktop app</b>, then copy the <b>Client ID</b> and <b>Client secret</b> here.</li>
          <li>Click <b>Save changes</b>, then <b>Sign in with Google</b> using the channel that should talk (your channel, or a bot channel you made a moderator).</li>
        </ol>
        <p class="muted small">Google gives each app 10,000 API units a day. Each reply costs about 50, so roughly 200 replies a day; the bot pauses replies if the quota runs out.</p>
      </details>
    </div>
  </div>

  <div class="card set-card">
    <h2>Requests</h2>
    <p class="desc">Limits apply to viewers. Mods and you skip them when "Mods skip limits" is on.</p>
    <div class="row3">
      ${fNum('requests.maxPerUser', 'Levels per person', '0 = no limit', 0, 1000)}
      ${fNum('requests.maxQueue', 'Max queue size', '0 = no limit', 0, 10000)}
      ${fNum('requests.cooldownSec', 'Cooldown (seconds)', 'Wait after requesting', 0, 86400)}
    </div>
    <div class="row2">
      ${fSelect('requests.whoCanRequest', 'Who can request', [['everyone', 'Everyone'], ['subs', 'Subs / members and up'], ['vips', 'VIPs and up'], ['mods', 'Mods only']])}
      ${fNum('requests.repeatHours', 'No repeats for (hours)', 'Blocks levels you played recently. 0 = allow repeats.', 0, 8760)}
    </div>
    ${fSelect('requests.rated', 'Rated levels', [['any', 'Rated and unrated'], ['rated', 'Only rated (has stars)'], ['unrated', 'Only unrated']])}
    <div class="field"><div class="label">Allowed difficulties</div>${chipsHTML('requests.difficulties', DIFF_KEYS, DIFF_LABELS)}</div>
    <div class="field"><div class="label">Allowed lengths</div>${chipsHTML('requests.lengths', LEN_KEYS, LEN_LABELS)}</div>
    ${fCheck('requests.openOnStart', 'Open requests when the bot starts', 'So a queue you closed at the end of one stream isn\'t still closed at the start of the next. Off: it stays how you left it.')}
    ${fCheck('requests.allowNotes', 'Allow notes', 'Viewers can add a message: <code>' + esc(d.prefix) + 'req 12345 first try pls</code>')}
    ${fCheck('requests.modsBypass', 'Mods skip limits', 'Mods can request when closed, past limits and filters.')}
    ${fCheck('autoDetectIds', 'Viewers can request by just typing a level ID', 'A level ID in a chat message counts as a request, even with other text around it, no ' + esc(d.prefix) + 'req needed. Works with <code>12345678</code>, <code>pls play 12345678</code>, <code>ID: 128</code> or a GDBrowser link (IDs shorter than 6 digits need <code>ID:</code> in front).')}
    ${fCheck('announceNext', 'Announce the next level in chat', 'Posts "Next up: …" (and pings the requester) when you move on.')}
  </div>

  <div class="card set-card">
    <h2>Bans &amp; blocks</h2>
    <p class="desc">Changes here save right away.</p>
    <div id="blockedBox">${blockedHTML()}</div>
  </div>

  <div class="card set-card" style="grid-column:1/-1">
    <h2>Stream overlay</h2>
    <p class="desc">Add this as a Browser Source in OBS or Streamlabs, <b>width 560, height 700</b>. The overlay itself is about 440 wide; the rest is room for the <a href="#effects">pop effects</a>. It shows the current level, what's next and pops up new requests.</p>
    <div class="field"><div class="copybox" style="max-width:640px"><input type="text" readonly value="${esc(u.overlay)}"><button class="btn sm" type="button" data-copyval="${esc(u.overlay)}">Copy</button>
      <a class="btn sm ghost" href="/overlay?demo=1" target="_blank" rel="noopener">Preview</a></div></div>
    <div class="field"><div class="label">Style <span class="muted small" style="font-weight:600">for the request overlay, the session frames and your timers</span></div>${stylePickerHTML()}
      <div class="help">One source can wear a different style than the rest: add <code>?style=glass</code> (or <code>arcade</code>, <code>neon</code>, <code>blocks</code>) to the end of its link in OBS.</div></div>
    <div class="set-grid inner">
      <div>
        <div class="row3">
          ${fSelect('overlay.theme', 'Theme', [['dark', 'Dark'], ['light', 'Light']])}
          ${fNum('overlay.showNext', 'Show next', 'levels', 0, 10)}
          ${fNum('overlay.scale', 'Size', '1 = normal', 0.5, 3, 0.1)}
        </div>
        <div class="field"><label>Accent color</label><input type="color" data-path="overlay.accent" data-type="text" value="${esc(d.overlay.accent)}" style="width:64px;height:36px;padding:2px"></div>
      </div>
      <div>
        ${fCheck('overlay.showRequester', 'Show who requested')}
        ${fCheck('overlay.showToasts', 'Pop up new requests')}
        ${fCheck('overlay.showHint', 'Show the "type a level ID" hint and open/closed')}
        ${fCheck('overlay.diffNames', 'Write the difficulty\'s name under its icon')}
      </div>
    </div>
  </div>

  ${facesCardHTML()}

  <div class="card set-card" style="grid-column:1/-1">
    <h2>Commands</h2>
    <p class="desc">Viewers type these in chat. Aliases are extra names for the same command (comma separated). Commands marked MOD only work for mods and you.</p>
    <div class="row3">${fText('prefix', 'Command prefix', 'Usually <code>!</code>', '!')}</div>
    <div class="table-wrap"><table class="cmd-table"><thead><tr><th>Command</th><th>What it does</th><th>Aliases</th><th>On</th></tr></thead><tbody>${cmdRows}</tbody></table></div>
  </div>

  <div class="card set-card">
    <h2>Hotkeys ${win ? '' : '<span class="muted small">(Windows only)</span>'}</h2>
    <p class="desc">Global shortcuts that work while GD is focused. Click a box and press the keys you want. Backspace clears it.</p>
    ${fCheck('hotkeys.enabled', 'Use hotkeys')}
    ${['next|Next level', 'typeId|Type the level ID into GD', 'copyId|Copy the level ID', 'toggleOpen|Open/close requests', 'complete|Mark the current level completed'].map((x) => {
      const [k, label] = x.split('|');
      return `<div class="field"><label>${label}</label><input type="text" readonly class="hotkey-input" data-hotkey="${k}" value="${esc(d.hotkeys[k] || '')}" placeholder="not set">
      <div class="hk-status" data-hkstatus="${k}"></div></div>`;
    }).join('')}
    ${fCheck('hotkeys.copyOnNext', 'Copy the new level ID to the clipboard on "Next level"')}
    ${fCheck('hotkeys.typeOnNext', 'Also type the ID into GD when the Next hotkey is pressed', 'Only if GD\'s search box is already selected when you press it.')}
    ${fCheck('hotkeys.clearBeforeType', 'Clear the search box before typing', 'Presses Backspace a few times first.')}
    ${fCheck('hotkeys.enterAfterType', 'Press Enter after typing')}
  </div>

  <div class="card set-card">
    <h2>App</h2>
    ${fCheck('openBrowser', 'Open this dashboard when the bot starts')}
    ${fNum('port', 'Dashboard port', 'Needs a restart. If you change it, update the Twitch redirect URL and OBS overlay URL too.', 1024, 65535)}
    ${fCheck('allowLan', 'Allow other devices on my network', 'For a 2-PC setup: open the dashboard/overlay using this PC\'s IP address. Needs a restart.')}
    <div class="field"><div class="label">New versions</div>
      <div class="help upd-status" id="updStatus"></div>
      <div><button class="btn sm" type="button" data-update="check">Look now</button></div></div>
    ${fCheck('updates.check', 'Look for new versions', 'A few times a day the bot asks GitHub whether a newer version is out, and tells you here. Nothing is installed without you.')}
    ${fCheck('updates.autoAtStart', 'Install new versions when the bot starts', 'It looks before it begins reading chat, so the bot never restarts by itself in the middle of a stream.')}
    <div class="field"><div class="label">Check the GD servers</div>
      <div class="add-form"><input type="text" id="gdCheckInput" placeholder="level ID (default 128)"><button class="btn" type="button" id="btnCheckGD">Look up</button></div>
      <div class="help" id="gdCheckResult">Data folder: <code>${esc(u.dataDir)}</code></div></div>
  </div>

  <div class="card set-card" style="grid-column:1/-1">
    <h2>Chat replies</h2>
    <p class="desc">Change what the bot says. Placeholders like <code>{user}</code>, <code>{level}</code>, <code>{creator}</code>, <code>{id}</code>, <code>{pos}</code>, <code>{difficulty}</code>, <code>{requester}</code> get filled in. Leave a reply empty to make the bot stay quiet for it.</p>
    <div class="msg-grid">${msgs}</div>
  </div>

  </div>`;
  updateSettingsStatus();
  autosizeTextareas();
}

function autosizeTextareas() {
  $$('#settingsForm textarea').forEach((t) => { t.style.height = 'auto'; t.style.height = Math.min(120, t.scrollHeight + 2) + 'px'; });
}

function markDirty() {
  S.dirty = true;
  $('#saveBar').hidden = false;
}

async function saveSettings() {
  const body = { settings: S.draft };
  if (S.secrets.twitch) body.twitchClientSecret = S.secrets.twitch;
  if (S.secrets.youtube) body.youtubeClientSecret = S.secrets.youtube;
  const res = await post('/api/settings', body);
  toast(res.message || (res.ok ? 'Saved' : 'Save failed'), res.ok ? 'ok' : 'err', res.restartNeeded ? 8000 : 3000);
  if (res.ok) {
    S.dirty = false; S.secrets = {}; $('#saveBar').hidden = true;
    S.renderedSettingsJSON = '';
    const r = await fetch('/api/state').then((x) => x.json()).catch(() => null);
    if (r) S.snap = r.snapshot;
    renderAll(true);
  }
  return res.ok;
}

// Instant-save helper for the ban/block lists.
async function quickSettings(mutate) {
  if (S.dirty) {
    mutate(S.draft);
    $('#blockedBox').innerHTML = blockedHTML();
    toast('Click "Save changes" to apply', 'info');
    return;
  }
  const d = clone(S.snap.settings);
  mutate(d);
  const res = await post('/api/settings', { settings: d });
  if (!res.ok) toast(res.message, 'err');
}

/* ---------------- help ---------------- */

function renderHelp() {
  const s = S.snap; if (!s) return;
  const p = s.settings.prefix, cmds = s.commands;
  const rows = cmds.filter((c) => s.settings.commands[c.name]?.enabled).map((c) => {
    const al = (s.settings.commands[c.name].aliases || []).map((a) => p + a).join(', ');
    return `<tr><td>${esc(p + c.name)} ${esc(c.usage || '')}${c.perm === 'mods' ? '<span class="badge-mod">MOD</span>' : ''}</td>
      <td>${esc(c.desc)}${al ? `<br><span class="faint small">also ${esc(al)}</span>` : ''}</td></tr>`;
  }).join('');
  $('#view-help').innerHTML = `<div class="help-grid">
    <div class="card help-card">
      <h2>Quick start</h2>
      <ol class="steps">
        <li>Go to <a href="#settings">Settings</a> and type your <b>Twitch channel</b> and/or <b>YouTube handle</b>. Chat starts flowing in right away.</li>
        <li>Optional: connect a Twitch app (and a Google app for YouTube) so the bot can <b>reply</b> in chat.</li>
        <li>Add the <b>overlay</b> to OBS/Streamlabs as a Browser Source: <code>${esc(s.urls.overlay)}</code></li>
        <li>Viewers ${s.settings.autoDetectIds ? 'just type a level ID like <code>12345678</code> in chat, or use' : 'type'} <code>${esc(p)}req 12345678</code> (a level ID or name). Press <b>Next level</b> (or the hotkey) to play the next one.</li>
        <li>In GD, open the search, click the search box and press the <b>Type ID</b> hotkey (or paste the copied ID).</li>
      </ol>
    </div>
    <div class="card help-card">
      <h2>Works with any GD version</h2>
      <p>The bot never touches Geometry Dash itself: no mod, no injected code. It reads your chat, looks levels up on RobTop's servers and keeps the queue. So it keeps working on <b>2.2091</b>, on an older version you roll back to for the Versus mod, and after future updates.</p>
      <p>Getting a level into GD: <b>Next level</b> copies the ID to your clipboard, and the <b>Type ID into GD</b> hotkey types it into whatever box is selected (GD's level search). Use the button version if you prefer: click it, then click GD's search box within 3 seconds.</p>
    </div>
    <div class="card help-card">
      <h2>What goes on stream</h2>
      <ul class="steps">
        <li><b>Request overlay:</b> <code>${esc(s.urls.overlay)}</code> shows the level you're on and what's next. Pick its look under <a href="#settings">Settings</a> → Stream overlay: Arcade, Glass, Neon or Blocks.</li>
        <li><b>Session frames:</b> a session timer, levels completed and lives, each its own Browser Source. Their links are in the Session card on the <a href="#queue">Queue</a> tab.</li>
        <li><b>Timers:</b> make your own stopwatch or countdown in the Timers card, with a label, an icon and a color. Each one gets its own link for OBS.</li>
        <li><b>Effects:</b> on the <a href="#effects">Effects</a> tab, choose what pops and what sound plays when you go to the next level, complete one, lose a life and so on. Give a Browser Source some extra width and height so a pop has room to grow.</li>
        <li><b>Difficulty icons:</b> swap the bot's icons for your own images under Settings → Difficulty icons.</li>
      </ul>
    </div>
    <div class="card help-card">
      <h2>Chat commands</h2>
      <table class="cmd-ref">${rows}</table>
    </div>
    <div class="card help-card">
      <h2>Tips</h2>
      <ul class="steps">
        <li><b>OBS dock:</b> in OBS go to Docks → Custom Browser Docks and add <code>${esc(s.urls.dashboard)}</code> to control the queue without leaving OBS.</li>
        <li><b>Separate bot account:</b> log in with a second Twitch account and make it a mod (<code>/mod botname</code>) so its replies aren't rate-limited.</li>
        <li><b>Raids or busy streams:</b> set "Levels per person" and "Max queue size", or close requests with <code>${esc(p)}close</code>.</li>
        <li>Everything (settings, queue, logins, logs) lives in <code>${esc(s.urls.dataDir)}</code>. Keep that folder to keep your setup.</li>
        <li>Closing the black bot window stops the bot. The queue is saved and comes back next time.</li>
        <li><b>New versions:</b> when one is out, a bar at the top of this page offers it. <b>Update now</b> downloads it, restarts the bot and keeps your queue and settings; the version you had goes into the <code>backup</code> folder. The bot never restarts by itself while it is running. <a href="#settings">Settings</a> → App can make it update when it starts, or stop it from looking.</li>
        <li><b>IDs in chat not showing up?</b> Check the switch at the top says <b>Requests open</b>: it stays how you left it, even after a restart. The Activity box on the Queue tab says why each request wasn't added.</li>
      </ul>
    </div>
  </div>
  <p class="credit">Icons: <a href="https://gvesster.itch.io" target="_blank" rel="noopener">Gvesster Icon Pack</a> · Font: Montserrat (SIL OFL) · Difficulty icons and sounds: made for this bot</p>`;
}

/* ---------------- render loop ---------------- */

function renderAll(forceSettings) {
  if (!S.snap) return;
  setConn(S.connected);
  renderStatus();
  renderSetup();
  renderClosed();
  renderFit();
  renderUpdate();
  renderNow();
  renderSession();
  renderTimers();
  renderQueue();
  if (S.tab === 'history') renderHistory();
  if (S.tab === 'effects') renderEffects();
  if (S.tab === 'settings') { renderSettings(forceSettings); renderFaces(); }
  if (S.tab === 'help') renderHelp();
  renderChat();
}

function showTab(tab) {
  if (!['queue', 'history', 'effects', 'settings', 'help'].includes(tab)) tab = 'queue';
  S.tab = tab;
  $$('.view').forEach((v) => { v.hidden = v.id !== 'view-' + tab; });
  $$('#tabs a').forEach((a) => a.classList.toggle('active', a.dataset.tab === tab));
  if (tab === 'settings') { renderSettings(!S.dirty); renderFaces(); }
  if (tab === 'history') renderHistory();
  if (tab === 'effects') renderEffects();
  if (tab === 'help') renderHelp();
}

/* ---------------- events ---------------- */

let menuFor = null;
function openRowMenu(btn, id) {
  const r = (S.snap.queue.queue || []).find((x) => x.id === id);
  if (!r) return;
  menuFor = r;
  const m = $('#rowMenu');
  m.innerHTML = `
    <button data-m="top">Move to top</button>
    <button data-m="bottom">Move to bottom</button>
    <button data-m="copy">Copy ID ${r.level.id}</button>
    <button data-m="gdb">View on GDBrowser ↗</button>
    <hr>
    <button data-m="blockLevel" class="danger">Block this level</button>
    ${r.level.creator && r.level.creator !== '-' ? `<button data-m="blockCreator" class="danger">Block all levels by ${esc(r.level.creator)}</button>` : ''}
    ${r.platform !== 'local' ? `<button data-m="ban" class="danger">Ban ${esc(r.userName)} from requesting</button>` : ''}`;
  m.hidden = false;
  const b = btn.getBoundingClientRect();
  const w = 240;
  m.style.left = Math.max(8, Math.min(window.innerWidth - w - 8, b.right - w)) + 'px';
  m.style.top = Math.min(window.innerHeight - m.offsetHeight - 8, b.bottom + 4) + 'px';
}

function closeMenu() { $('#rowMenu').hidden = true; menuFor = null; }

function keyName(e) {
  const c = e.code || '';
  if (/^Key[A-Z]$/.test(c)) return c.slice(3);
  if (/^Digit[0-9]$/.test(c)) return c.slice(5);
  if (/^Numpad[0-9]$/.test(c)) return 'Num' + c.slice(6);
  if (/^F([1-9]|1[0-9]|2[0-4])$/.test(c)) return c;
  const map = {
    Space: 'Space', Insert: 'Insert', Delete: 'Delete', Home: 'Home', End: 'End', PageUp: 'PageUp', PageDown: 'PageDown',
    ArrowUp: 'Up', ArrowDown: 'Down', ArrowLeft: 'Left', ArrowRight: 'Right', Pause: 'Pause', ScrollLock: 'ScrollLock',
    NumpadMultiply: 'NumMultiply', NumpadAdd: 'NumAdd', NumpadSubtract: 'NumSubtract', NumpadDecimal: 'NumDecimal', NumpadDivide: 'NumDivide',
    Minus: 'Minus', Equal: 'Equals', Comma: 'Comma', Period: 'Period', Slash: 'Slash', Semicolon: 'Semicolon', Quote: 'Quote',
    Backquote: 'Backquote', BracketLeft: 'BracketLeft', BracketRight: 'BracketRight', Backslash: 'Backslash',
    MediaTrackNext: 'MediaNext', MediaTrackPrevious: 'MediaPrev', MediaPlayPause: 'MediaPlayPause', MediaStop: 'MediaStop',
  };
  return map[c] || '';
}

function setupEvents() {
  window.addEventListener('hashchange', () => showTab(location.hash.slice(1)));

  document.addEventListener('click', async (e) => {
    const t = e.target;
    if (!t.closest('#rowMenu') && !t.closest('[data-row="menu"]')) closeMenu();

    const copyEl = t.closest('[data-copy]');
    if (copyEl) { copyText(copyEl.dataset.copy); return; }
    const copyVal = t.closest('[data-copyval]');
    if (copyVal) { copyText(copyVal.dataset.copyval); return; }

    const a = t.closest('[data-act]');
    if (a && !a.disabled) {
      const k = a.dataset.act;
      if (k === 'typeId') await act('typeId', { delay: 3 });
      else await act(k);
      return;
    }
    if (t.closest('#tgOpen')) { await act('open', { value: !S.snap.queue.open }, true); return; }
    if (t.closest('#btnOpenNow')) { await act('open', { value: true }, true); return; }
    if (t.closest('#btnFitOk')) { storeSet('gdrb-fit-ok', t.closest('#btnFitOk').dataset.k); renderFit(); return; }
    const upd = t.closest('[data-update]');
    if (upd) {
      const k = upd.dataset.update;
      if (k === 'install') await updateInstall();
      else if (k === 'later') { storeSet('gdrb-update-later', S.snap.update.latest || ''); renderUpdate(); }
      else if (k === 'dismiss') await post('/api/update/dismiss');
      else if (k === 'check') {
        upd.disabled = true;
        const res = await post('/api/update/check');
        upd.disabled = false;
        toast(res.message, res.ok ? 'ok' : 'err', 6000);
        if (res.update) { S.snap.update = res.update; storeSet('gdrb-update-later', ''); renderUpdate(); updateSettingsStatus(); }
      }
      return;
    }
    if (t.closest('#tgRandom')) { await act('random', { value: !S.snap.queue.random }, true); return; }
    if (t.closest('#tgSilent')) { await act('silent', { value: !S.snap.queue.silent }, true); return; }
    if (t.closest('#tgTheme')) {
      storeSet('gdrb-theme', document.documentElement.dataset.theme === 'light' ? 'dark' : 'light');
      applyTheme(); renderStatus(); return;
    }

    const rowBtn = t.closest('[data-row]');
    if (rowBtn) {
      const id = rowBtn.closest('.qrow')?.dataset.id;
      const q = S.snap.queue.queue || [];
      const idx = q.findIndex((r) => r.id === id);
      switch (rowBtn.dataset.row) {
        case 'play': await act('play', { id }); break;
        case 'remove': await act('remove', { id }, true); break;
        case 'up': await act('move', { id, to: idx - 1 }, true); break;
        case 'down': await act('move', { id, to: idx + 1 }, true); break;
        case 'menu': openRowMenu(rowBtn, id); break;
      }
      return;
    }
    const mi = t.closest('#rowMenu [data-m]');
    if (mi && menuFor) {
      const r = menuFor; closeMenu();
      switch (mi.dataset.m) {
        case 'top': await act('move', { id: r.id, to: 0 }, true); break;
        case 'bottom': await act('move', { id: r.id, to: 99999 }, true); break;
        case 'copy': copyText(r.level.id); break;
        case 'gdb': window.open('https://gdbrowser.com/' + r.level.id, '_blank', 'noopener'); break;
        case 'blockLevel': if (confirm(`Block "${r.level.name}" (${r.level.id})? It's removed from the queue and can't be requested again.`)) await act('blockLevel', { levelId: r.level.id }); break;
        case 'blockCreator': if (confirm(`Block every level by ${r.level.creator}?`)) await act('blockCreator', { name: r.level.creator }); break;
        case 'ban': if (confirm(`Ban ${r.userName} (${platformName(r.platform)}) from requesting? Their levels are removed from the queue.`)) await act('blockUser', { platform: r.platform, name: r.userName, userId: r.userId }); break;
      }
      return;
    }
    const hist = t.closest('[data-hist]');
    if (hist) { await act('requeue', { id: hist.closest('tr').dataset.id }); return; }

    if (t.closest('#btnShuffle')) { await act('shuffle'); return; }
    if (t.closest('#btnClear')) { if (confirm('Remove every level from the queue?')) await act('clear'); return; }
    if (t.closest('#btnClearHistory')) { if (confirm('Clear the play history? Levels you played become requestable again.')) await act('clearHistory'); return; }

    // settings buttons
    const auth = t.closest('[data-auth]');
    if (auth) {
      const k = auth.dataset.auth;
      if (k === 'twitch-logout') { await post('/api/twitch/logout'); return; }
      if (k === 'youtube-logout') { await post('/api/youtube/logout'); return; }
      if (S.dirty && !(await saveSettings())) return;
      location.href = k === 'twitch-login' ? '/auth/twitch/start' : '/auth/youtube/start';
      return;
    }
    const rm = t.closest('[data-resetmsg]');
    if (rm) {
      const k = rm.dataset.resetmsg;
      const ta = $(`textarea[data-path="messages.${k}"]`);
      if (ta) { ta.value = S.snap.defaultMessages[k] || ''; setPath(S.draft, 'messages.' + k, ta.value); markDirty(); autosizeTextareas(); }
      return;
    }
    const ub = t.closest('[data-unblock]');
    if (ub || t.closest('[data-block]')) { document.activeElement?.blur(); S.renderedSettingsJSON = ''; }
    if (ub) {
      const i = +ub.dataset.i, kind = ub.dataset.unblock;
      await quickSettings((d) => {
        const key = kind === 'user' ? 'blockedUsers' : kind === 'level' ? 'blockedLevels' : 'blockedCreators';
        d.requests[key] = (d.requests[key] || []).filter((_, j) => j !== i);
      });
      return;
    }
    const bb = t.closest('[data-block]');
    if (bb) {
      const kind = bb.dataset.block;
      if (kind === 'user') {
        const name = $('#banName').value.trim().replace(/^@/, '');
        if (name) await act('blockUser', { platform: $('#banPlatform').value, name });
      } else if (kind === 'level') {
        const id = parseInt($('#blockLevelId').value.replace(/\D/g, ''), 10);
        if (id > 0) await act('blockLevel', { levelId: id });
      } else {
        const name = $('#blockCreatorName').value.trim();
        if (name) await act('blockCreator', { name });
      }
      S.renderedSettingsJSON = '';
      return;
    }
    if (t.closest('#btnCheckGD')) {
      const out = $('#gdCheckResult');
      out.textContent = 'Asking the GD servers…';
      const res = await post('/api/check-gd', { query: $('#gdCheckInput').value });
      out.innerHTML = res.ok
        ? `<span style="color:var(--good)">Working.</span> Found <b>${esc(res.level.name)}</b> by ${esc(res.level.creator)} (${res.level.id}), ${esc(res.level.difficulty)}.`
        : `<span style="color:var(--bad)">${esc(res.message)}</span>`;
    }
  });

  // queue drag & drop
  const list = $('#queueList');
  list.addEventListener('dragstart', (e) => {
    const row = e.target.closest('.qrow'); if (!row) return;
    S.dragId = row.dataset.id; row.classList.add('dragging');
    e.dataTransfer.effectAllowed = 'move';
    try { e.dataTransfer.setData('text/plain', row.dataset.id); } catch { /* ignore */ }
  });
  list.addEventListener('dragover', (e) => {
    const row = e.target.closest('.qrow'); if (!row || !S.dragId) return;
    e.preventDefault();
    $$('.qrow', list).forEach((r) => r.classList.remove('drop-above', 'drop-below'));
    const rect = row.getBoundingClientRect();
    row.classList.add(e.clientY < rect.top + rect.height / 2 ? 'drop-above' : 'drop-below');
  });
  list.addEventListener('drop', async (e) => {
    const row = e.target.closest('.qrow'); if (!row || !S.dragId) return;
    e.preventDefault();
    const q = S.snap.queue.queue || [];
    const from = q.findIndex((r) => r.id === S.dragId);
    let to = q.findIndex((r) => r.id === row.dataset.id);
    if (row.classList.contains('drop-below')) to += 1;
    if (from < to) to -= 1;
    const id = S.dragId;
    S.dragId = null;
    if (from !== to && from >= 0) await act('move', { id, to }, true);
    renderQueue();
  });
  list.addEventListener('dragend', () => { S.dragId = null; renderQueue(); });

  $('#addForm').addEventListener('submit', async (e) => {
    e.preventDefault();
    const inp = $('#addInput'), v = inp.value.trim();
    if (!v) return;
    inp.disabled = true;
    const res = await act('add', { query: v });
    inp.disabled = false;
    if (res.ok) inp.value = '';
    inp.focus();
  });
  $('#sayForm').addEventListener('submit', async (e) => {
    e.preventDefault();
    const inp = $('#sayInput'), v = inp.value.trim();
    if (!v) return;
    const res = await act('say', { text: v }, true);
    if (res.ok) inp.value = ''; else toast(res.message, 'err');
  });

  // quick setup
  document.addEventListener('submit', async (e) => {
    if (e.target.id !== 'quickSetup') return;
    e.preventDefault();
    const d = clone(S.snap.settings);
    d.twitch.channel = $('#qsTwitch').value.trim();
    d.youtube.channel = $('#qsYoutube').value.trim();
    if (!d.twitch.channel && !d.youtube.channel) { toast('Type at least one channel', 'err'); return; }
    if (d.twitch.channel) d.twitch.enabled = true;
    if (d.youtube.channel) d.youtube.enabled = true;
    const res = await post('/api/settings', { settings: d });
    toast(res.ok ? 'Saved! Connecting to chat…' : res.message, res.ok ? 'ok' : 'err');
  });

  // settings form editing
  const form = $('#settingsForm');
  const onEdit = (e) => {
    const t = e.target;
    if (t.id === 'twSecret') { S.secrets.twitch = t.value; markDirty(); return; }
    if (t.id === 'ytSecret') { S.secrets.youtube = t.value; markDirty(); return; }
    if (t.dataset.aliases) {
      setPath(S.draft, `commands.${t.dataset.aliases}.aliases`, t.value.split(',').map((x) => x.trim()).filter(Boolean));
      markDirty(); return;
    }
    if (t.closest('[data-chips]')) {
      const box = t.closest('[data-chips]');
      const vals = $$('input', box).filter((i) => i.checked).map((i) => i.value);
      $$('label.chip', box).forEach((l) => l.classList.toggle('on', $('input', l).checked));
      setPath(S.draft, box.dataset.chips, vals);
      markDirty(); return;
    }
    const path = t.dataset.path;
    if (!path) return;
    let v = t.value;
    if (t.dataset.type === 'bool') v = t.checked;
    else if (t.dataset.type === 'num') v = t.value === '' ? 0 : Number(t.value);
    setPath(S.draft, path, v);
    if (t.tagName === 'TEXTAREA') autosizeTextareas();
    markDirty();
  };
  form.addEventListener('input', onEdit);
  form.addEventListener('change', onEdit);

  // hotkey recorder
  form.addEventListener('focusin', (e) => { if (e.target.dataset.hotkey) { e.target.classList.add('rec'); e.target.dataset.old = e.target.value; e.target.value = 'Press keys…'; } });
  form.addEventListener('focusout', (e) => {
    const t = e.target;
    if (!t.dataset.hotkey) return;
    t.classList.remove('rec');
    if (t.value === 'Press keys…') t.value = t.dataset.old || '';
  });
  form.addEventListener('keydown', (e) => {
    const t = e.target;
    if (!t.dataset.hotkey) return;
    e.preventDefault();
    if (e.key === 'Escape') { t.value = t.dataset.old || ''; t.blur(); return; }
    if (e.key === 'Backspace' || e.key === 'Delete') {
      if (!e.ctrlKey && !e.altKey && !e.shiftKey) { t.value = ''; setPath(S.draft, 'hotkeys.' + t.dataset.hotkey, ''); markDirty(); t.dataset.old = ''; t.blur(); return; }
    }
    const k = keyName(e);
    if (!k) return; // modifier only so far
    const mods = [e.ctrlKey && 'Ctrl', e.altKey && 'Alt', e.shiftKey && 'Shift', e.metaKey && 'Win'].filter(Boolean);
    const combo = [...mods, k].join('+');
    t.value = combo; t.dataset.old = combo;
    setPath(S.draft, 'hotkeys.' + t.dataset.hotkey, combo);
    markDirty();
    t.blur();
  });

  $('#btnSave').addEventListener('click', saveSettings);
  $('#btnDiscard').addEventListener('click', () => { S.dirty = false; S.secrets = {}; $('#saveBar').hidden = true; renderSettings(true); });
  window.addEventListener('beforeunload', (e) => { if (S.dirty) { e.preventDefault(); e.returnValue = ''; } });
  setInterval(() => { if (S.snap && !S.dragId) { renderNow(); renderQueue(); } }, 30000); // refresh "x min ago"
}

function handleAuthRedirect() {
  const p = new URLSearchParams(location.search);
  const kind = p.get('auth');
  if (!kind) return;
  const msg = p.get('msg') || '';
  const b = $('#banner');
  b.innerHTML = `<div class="banner ${kind === 'ok' ? 'ok' : 'error'}"><span>${esc(msg)}</span><button class="btn sm ghost" type="button">Dismiss</button></div>`;
  $('button', b).addEventListener('click', () => { b.innerHTML = ''; });
  history.replaceState(null, '', '/' + (location.hash || '#settings'));
}

// Batch bursts of chat/activity into one redraw per frame.
const pending = {};
function later(key, fn) {
  if (pending[key]) return;
  pending[key] = true;
  requestAnimationFrame(() => { pending[key] = false; fn(); });
}

function connect() {
  const es = new EventSource('/api/events');
  es.onopen = () => { setConn(true); };
  es.onerror = () => { setConn(false); };
  es.addEventListener('state', (e) => {
    const snap = JSON.parse(e.data);
    if (versionChanged(snap)) return;
    S.snap = snap; renderAll();
  });
  es.addEventListener('activity', (e) => {
    S.activity.push(JSON.parse(e.data));
    if (S.activity.length > 200) S.activity.shift();
    later('activity', renderActivity);
  });
  es.addEventListener('chat', (e) => {
    S.chat.push(JSON.parse(e.data));
    if (S.chat.length > 150) S.chat.shift();
    later('chat', renderChat);
  });
  es.addEventListener('toast', (e) => {
    const t = JSON.parse(e.data);
    S.fresh.add(t.id);
    setTimeout(() => S.fresh.delete(t.id), 2500);
  });
}

async function boot() {
  applyTheme();
  handleAuthRedirect();
  setupEvents();
  showTab((location.hash || '#queue').slice(1));
  try {
    const j = await fetch('/api/state').then((r) => r.json());
    S.snap = j.snapshot; S.activity = j.activity || []; S.chat = j.chat || [];
    versionChanged(S.snap);   // remembers which version this page belongs to
    S.connected = true;
    renderAll(); renderActivity(); renderChat();
    showTab(S.tab);
  } catch { setConn(false); }
  connect();
}

boot();

/* ---------------- session: timer, levels completed, lives ---------------- */
const isDone = (id) => (S.snap?.session?.done || []).includes(id);
function doneBtn(r) {
  const d = isDone(r.id);
  return `<button class="btn ${d ? 'is-done' : ''}" data-sdone="${esc(r.id)}" data-v="${d ? 0 : 1}" title="${d ? 'Click to undo' : 'Adds 1 to Levels completed on the overlay'}">${ic('checkmark')} ${d ? 'Completed' : 'Mark completed'}</button>`;
}
function tickBtn(r) {
  const d = isDone(r.id);
  return `<button class="tick ${d ? 'on' : ''}" data-sdone="${esc(r.id)}" data-v="${d ? 0 : 1}" title="${d ? 'Completed. Click to undo' : 'Mark completed'}">✓</button>`;
}
function fmtDur(ms) {
  const t = Math.max(0, Math.floor(ms / 1000)), h = Math.floor(t / 3600), m = Math.floor(t / 60) % 60, s = t % 60;
  return h ? `${h}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}` : `${m}:${String(s).padStart(2, '0')}`;
}
const sessMs = (s) => s.bankedMs + (s.running ? Math.max(0, Date.now() + (S.sessOff || 0) - s.startedAt) : 0);
function sessTick() { const s = S.snap?.session, c = $('#sessClock'); if (s && c) c.textContent = fmtDur(sessMs(s)); }
function renderSession() {
  const el = $('#sessionCard'), s = S.snap?.session;
  if (!el || !s) return;
  if (!el.dataset.ready) {
    el.dataset.ready = '1';
    const link = (path, label, size) => `<div class="sess-link"><span>${label} <span class="faint">${size}</span></span><span class="qid" data-copy="${esc(location.origin + path)}" title="Copy for an OBS Browser Source">${esc(path)}</span></div>`;
    el.innerHTML = `<div class="card-head"><h2>${ic('hourglass')} Session</h2><button class="btn ghost sm danger-text" data-sact="sessionNew" data-confirm="1" title="Reset the timer, levels completed and lives">${ic('rebirth')} New session</button></div>
      <div class="sess-timer"><span class="sess-clock" id="sessClock">0:00</span>
        <button class="btn primary" id="sessToggle" data-sact="sessionStart">Start</button>
        <button class="btn ghost sm" data-sact="sessionResetTimer" data-confirm="1" title="Set the timer back to 0:00">Reset</button></div>
      <div class="sess-row"><span>${ic('trophy')} Levels completed</span><div class="stepper"><button class="btn ghost sm icon" data-sact="completedAdd" data-to="-1" title="Remove one">${ic('minus')}</button><b id="sessDone">0</b><button class="btn ghost sm icon" data-sact="completedAdd" data-to="1" title="Add one (confetti)">${ic('plus')}</button></div></div>
      <div class="sess-row"><span>${ic('heart')} Lives</span><div class="stepper"><button class="btn ghost sm icon" data-sact="livesAdd" data-to="-1" title="Lose a life">${ic('minus')}</button><b id="sessLives">3 / 3</b><button class="btn ghost sm icon" data-sact="livesAdd" data-to="1" title="Gain a life">${ic('plus')}</button></div></div>
      <div class="mini-hearts" id="sessHearts"></div>
      <form class="sess-row" id="livesForm"><span>Start with</span><div class="stepper"><input id="livesInput" type="number" min="1" max="99" value="3"><button class="btn sm" type="submit">Set lives</button></div></form>
      <div class="sess-links"><div class="muted small">OBS sources · click to copy</div>
        ${link('/overlay/timer', 'Timer', '360×80')}${link('/overlay/completed', 'Levels completed', '600×400')}${link('/overlay/lives', 'Lives', '520×200')}</div>`;
    $('#livesForm').addEventListener('submit', (e) => { e.preventDefault(); act('livesSet', { to: +$('#livesInput').value || 1 }, true); });
  }
  if (S.sessSnap !== s) { S.sessSnap = s; S.sessOff = s.now - Date.now(); }
  $('#sessDone').textContent = s.completed;
  $('#sessLives').textContent = `${s.lives} / ${s.livesMax}`;
  const hk = `${s.lives}/${s.livesMax}`;
  if ($('#sessHearts').dataset.k !== hk) {
    $('#sessHearts').dataset.k = hk;
    $('#sessHearts').innerHTML = s.livesMax > 15 ? '' : Array.from({ length: s.livesMax }, (_, i) => i < s.lives ? ic('heart') : ic('heart-broken', 'lost')).join('');
  }
  if (document.activeElement !== $('#livesInput')) $('#livesInput').value = s.livesMax;
  const t = $('#sessToggle');
  t.dataset.sact = s.running ? 'sessionPause' : 'sessionStart';
  t.textContent = s.running ? 'Pause' : sessMs(s) > 0 ? 'Resume' : 'Start';
  t.classList.toggle('primary', !s.running);
  sessTick();
}
setInterval(sessTick, 500);
document.addEventListener('click', (e) => {
  const d = e.target.closest('[data-sdone]');
  if (d) { act('markDone', { id: d.dataset.sdone, value: d.dataset.v === '1' }, true); return; }
  const b = e.target.closest('[data-sact]');
  if (!b) return;
  if (b.dataset.confirm && !b.classList.contains('armed')) {
    b.classList.add('armed'); b.dataset.label = b.innerHTML; b.textContent = 'Click again';
    setTimeout(() => { if (b.classList.contains('armed')) { b.classList.remove('armed'); b.innerHTML = b.dataset.label; } }, 2500);
    return;
  }
  if (b.classList.contains('armed')) { b.classList.remove('armed'); b.innerHTML = b.dataset.label; }
  act(b.dataset.sact, { to: +(b.dataset.to || 0) }, !b.dataset.confirm);
});

// every press flashes on its press frame and fades at once (~0.65 s), like the game's buttons
document.addEventListener('pointerdown', (e) => {
  const b = e.target.closest('.btn, .switch-btn, .tick');
  if (!b || b.disabled) return;
  b.classList.remove('press');
  void b.offsetWidth;
  b.classList.add('press');
  setTimeout(() => b.classList.remove('press'), 700);
});

/* ---------------- your timers: a stopwatch or a countdown, each one its own overlay frame ---------------- */
const tMs = (t) => t.bankedMs + (t.running ? Math.max(0, Date.now() + (S.timerOff || 0) - t.startedAt) : 0);
const tDone = (t) => t.mode === 'timer' && (t.done || tMs(t) >= t.durationMs);
// a countdown shows the second it is in, like the overlay: 5:00 for the whole first second, 0:00 exactly at the end
const tText = (t) => (t.mode === 'timer' ? fmtDur(Math.ceil(Math.max(0, t.durationMs - tMs(t)) / 1000) * 1000) : fmtDur(tMs(t)));

// armed: "click again" for things that can't be undone. True on the second click.
function armed(b) {
  if (b.classList.contains('armed')) { b.classList.remove('armed'); b.innerHTML = b.dataset.label; return true; }
  b.classList.add('armed'); b.dataset.label = b.innerHTML; b.textContent = 'Click again';
  setTimeout(() => { if (b.classList.contains('armed')) { b.classList.remove('armed'); b.innerHTML = b.dataset.label; } }, 2500);
  return false;
}

function timerEditorHTML(t) {
  const meta = S.snap.meta || {}, url = (S.snap.urls.overlayCustom || location.origin + '/overlay/t/') + t.id;
  return `<div class="tedit">
    <div class="field"><label>Label</label><input type="text" maxlength="24" data-tin="label" placeholder="No label"></div>
    <div class="field"><div class="label">Kind</div><div class="seg">
      <button type="button" data-tmode="stopwatch">Stopwatch<small>counts up</small></button>
      <button type="button" data-tmode="timer">Timer<small>counts down</small></button></div></div>
    <div class="field" data-tdur><div class="label">Count down from</div>
      <div class="dur"><input type="number" min="0" max="5999" data-tin="min" aria-label="Minutes"><span>min</span><input type="number" min="0" max="59" data-tin="sec" aria-label="Seconds"><span>sec</span></div>
      <div class="presets">${[1, 5, 10, 15, 30, 60].map((m) => `<button type="button" data-tpre="${m * 60000}">${m < 60 ? m + ' min' : '1 hour'}</button>`).join('')}
        <button type="button" data-tadd="-60" title="Take a minute off, even while it runs">−1 min</button><button type="button" data-tadd="60" title="Add a minute, even while it runs">+1 min</button></div></div>
    <div class="field"><div class="label">Icon</div><div class="icon-grid">${(meta.timerIcons || []).map((n) =>
      `<button type="button" data-ticon="${esc(n)}" title="${esc(n)}"><img src="/assets/icons/${esc(n)}.png" alt="${esc(n)}" draggable="false"></button>`).join('')}</div></div>
    <div class="field"><div class="label">Color</div><div class="swatches">${(meta.timerColors || []).map((c) =>
      `<button type="button" data-tcolor="${esc(c)}" style="--c:${esc(c)}" title="${c === '#ffffff' ? 'White (the default)' : esc(c)}"></button>`).join('')}
      <label class="swatch-any" title="Any other color"><input type="color" data-tin="color"><span>Other…</span></label></div></div>
    <div class="field"><div class="label">OBS Browser Source <span class="faint">about 360×90</span></div>
      <div class="copybox"><input type="text" readonly value="${esc(url)}"><button class="btn sm" type="button" data-copyval="${esc(url)}">Copy</button></div>
      <div class="help">Each timer is its own source, so you can put them anywhere. Add <code>?scale=1.5</code> to the end of the link for a bigger one.</div></div>
    <div class="tfoot"><button class="btn ghost sm danger-text" type="button" data-tact="delete">${ic('trash')} Delete</button><button class="btn sm" type="button" data-tact="edit">Done</button></div>
  </div>`;
}

function renderTimers() {
  const el = $('#timersCard'), ts = S.snap?.timers;
  if (!el || !ts) return;
  if (S.timersSnap !== ts) { S.timersSnap = ts; S.timerOff = ts.now - Date.now(); }
  const ids = ts.list.map((t) => t.id);
  if (S.timerWantNew && S.timerIds) {   // the timer you just added opens for editing
    const fresh = ids.find((id) => !S.timerIds.includes(id));
    if (fresh) { S.timerOpen = fresh; S.timerWantNew = false; }
  }
  S.timerIds = ids;
  if (S.timerOpen && !ids.includes(S.timerOpen)) S.timerOpen = '';
  const max = 8, key = ids.join(',') + '|' + (S.timerOpen || '') + '|' + ((S.snap.meta || {}).timerIcons || []).length;
  if (S.timersKey !== key) {   // rebuilt only when timers come or go, never while you type in one
    S.timersKey = key;
    el.innerHTML = `<div class="card-head"><h2>${ic('clock')} Timers</h2><div class="head-actions">
        <button class="btn ghost sm" type="button" data-tnew="stopwatch" ${ids.length >= max ? 'disabled' : ''} title="A new frame that counts up">${ic('plus')}Stopwatch</button>
        <button class="btn ghost sm" type="button" data-tnew="timer" ${ids.length >= max ? 'disabled' : ''} title="A new frame that counts down">${ic('plus')}Timer</button></div></div>
      ${ids.length ? '' : '<div class="empty small">No timers yet. A stopwatch counts up, a timer counts down. Each one is its own frame for OBS, with the label, icon and color you pick.</div>'}
      <div class="timer-list">${ts.list.map((t) => `<div class="trow${S.timerOpen === t.id ? ' open' : ''}" data-tid="${esc(t.id)}">
        <div class="tmain">
          <button class="tface" type="button" data-tact="edit" title="Label, icon, color and the OBS link">
            <img class="ic" alt="" draggable="false"><span class="tlabel"></span><span class="tclock">0:00</span></button>
          <div class="tbtns">
            <button class="btn primary sm" type="button" data-tact="toggle">Start</button>
            <button class="btn ghost sm icon" type="button" data-tact="reset" title="Back to the start">${ic('rebirth')}</button>
            <button class="btn ghost sm icon" type="button" data-tact="edit" title="Label, icon, color and the OBS link">${ic('pencil')}</button>
          </div>
        </div>${S.timerOpen === t.id ? timerEditorHTML(t) : ''}</div>`).join('')}</div>`;
  }
  timersSync();
}

// timersSync writes what the bot has into the card without rebuilding it (so a color picker or a text box you are in stays put).
function timersSync() {
  const ts = S.snap?.timers;
  if (!ts) return;
  for (const t of ts.list) {
    const row = $(`#timersCard .trow[data-tid="${t.id}"]`);
    if (!row) continue;
    const done = tDone(t), img = $('.tface img', row), src = `/assets/icons/${t.icon}.png`, lab = $('.tlabel', row), clock = $('.tclock', row);
    if (img.getAttribute('src') !== src) img.src = src;
    if (lab.textContent !== t.label) lab.textContent = t.label;
    lab.style.color = clock.style.color = t.color;
    clock.textContent = tText(t);
    row.classList.toggle('running', t.running);
    row.classList.toggle('done', done);
    const tog = $('[data-tact="toggle"]', row), word = t.running ? 'Pause' : done ? 'Restart' : tMs(t) > 0 ? 'Resume' : 'Start';
    if (tog.textContent !== word) tog.textContent = word;
    tog.classList.toggle('primary', !t.running);
    const ed = $('.tedit', row);
    if (!ed) continue;
    const put = (sel, v) => { const i = $(sel, ed); if (i && i !== document.activeElement && i.value !== String(v)) i.value = v; };
    const total = Math.round(t.durationMs / 1000);
    put('[data-tin="label"]', t.label);
    put('[data-tin="min"]', Math.floor(total / 60));
    put('[data-tin="sec"]', total % 60);
    put('[data-tin="color"]', t.color);
    $('[data-tdur]', ed).hidden = t.mode !== 'timer';
    $$('[data-tmode]', ed).forEach((b) => b.classList.toggle('on', b.dataset.tmode === t.mode));
    $$('[data-ticon]', ed).forEach((b) => b.classList.toggle('on', b.dataset.ticon === t.icon));
    $$('[data-tcolor]', ed).forEach((b) => b.classList.toggle('on', b.dataset.tcolor === t.color));
    $$('[data-tpre]', ed).forEach((b) => b.classList.toggle('on', +b.dataset.tpre === t.durationMs));
  }
}
setInterval(() => {   // only the clocks move between updates
  for (const t of S.snap?.timers?.list || []) {
    if (!t.running) continue;
    const row = $(`#timersCard .trow[data-tid="${t.id}"]`);
    if (row) { $('.tclock', row).textContent = tText(t); row.classList.toggle('done', tDone(t)); }
  }
}, 250);

const timerSet = (id, patch) => act('timerSet', { id, text: JSON.stringify(patch) }, true);
const timerLater = {};   // typing and dragging a color send a moment after you stop, not on every key
function timerSetSoon(id, field, patch, ms) {
  clearTimeout(timerLater[id + field]);
  timerLater[id + field] = setTimeout(() => timerSet(id, patch), ms);
}
document.addEventListener('click', (e) => {
  if (!e.target.closest('#timersCard')) return;
  const add = e.target.closest('[data-tnew]');
  if (add) { S.timerWantNew = true; act('timerAdd', { text: add.dataset.tnew }, false); return; }
  const row = e.target.closest('.trow'), id = row?.dataset.tid, t = (S.snap?.timers?.list || []).find((x) => x.id === id);
  if (!t) return;
  const b = e.target.closest('[data-tact]');
  if (b) {
    switch (b.dataset.tact) {
      case 'toggle': act(t.running ? 'timerPause' : 'timerStart', { id }, true); break;
      case 'reset': act('timerReset', { id }, true); break;
      case 'edit': S.timerOpen = S.timerOpen === id ? '' : id; renderTimers(); break;
      case 'delete': if (armed(b)) act('timerDelete', { id }, true); break;
    }
    return;
  }
  let x;
  if ((x = e.target.closest('[data-tmode]'))) timerSet(id, { mode: x.dataset.tmode });
  else if ((x = e.target.closest('[data-ticon]'))) timerSet(id, { icon: x.dataset.ticon });
  else if ((x = e.target.closest('[data-tcolor]'))) timerSet(id, { color: x.dataset.tcolor });
  else if ((x = e.target.closest('[data-tpre]'))) timerSet(id, { durationMs: +x.dataset.tpre });
  else if ((x = e.target.closest('[data-tadd]'))) act('timerAddTime', { id, to: +x.dataset.tadd }, true);
});
const onTimerInput = (e) => {
  const i = e.target.closest('#timersCard [data-tin]'), id = i?.closest('.trow')?.dataset.tid;
  if (!id) return;
  const ed = i.closest('.tedit');
  switch (i.dataset.tin) {
    case 'label': timerSetSoon(id, 'label', { label: i.value }, e.type === 'change' ? 0 : 350); break;
    case 'color': timerSetSoon(id, 'color', { color: i.value }, e.type === 'change' ? 0 : 90); break;
    default: {   // minutes and seconds apply when you leave the box
      if (e.type !== 'change') return;
      const secs = Math.max(1, (Math.max(0, +$('[data-tin="min"]', ed).value || 0)) * 60 + Math.max(0, +$('[data-tin="sec"]', ed).value || 0));
      timerSet(id, { durationMs: secs * 1000 });
    }
  }
};
document.addEventListener('input', onTimerInput);
document.addEventListener('change', onTimerInput);

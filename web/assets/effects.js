'use strict';
/* The Effects tab: what each moment looks and sounds like on stream.
   A moment can "pop" its frame (scale it up for a moment) and play a sound. Everything here saves as you change it.
   Uses the dashboard's helpers from app.js ($, $$, esc, clone, ic, act, post, toast, S) and GDFX from overlay-fx.js. */

const FX = { cfg: null, key: '', open: new Set(['next']), saveTimer: 0, saving: false, touched: 0, drawn: {} };

const FX_FIELDS = {   // slider range, then the range you may type
  scale: { label: 'Size', min: 1, max: 2, step: 0.01, lo: 0.5, hi: 3, unit: '×', help: 'How big the frame gets. 1.00 is its normal size.' },
  in: { label: 'Grow', min: 0, max: 1.5, step: 0.01, lo: 0, hi: 10, unit: 's', help: 'Seconds it takes to get big.' },
  hold: { label: 'Hold', min: 0, max: 5, step: 0.05, lo: 0, hi: 30, unit: 's', help: 'Seconds it stays big.' },
  out: { label: 'Settle', min: 0, max: 2, step: 0.01, lo: 0, hi: 10, unit: 's', help: 'Seconds it takes to go back.' },
  volume: { label: 'Volume', min: 0, max: 100, step: 1, lo: 0, hi: 100, unit: '%', help: 'For this sound, on top of the main volume.' },
};

// every frame an effect can play on: [the bot's name for it, what you call it]
function fxElements() {
  const out = [['queue', 'Request overlay'], ['timer', 'Session timer'], ['completed', 'Levels completed'], ['lives', 'Lives']];
  for (const t of S.snap?.timers?.list || []) out.push(['t:' + t.id, (t.mode === 'timer' ? 'Timer: ' : 'Stopwatch: ') + (t.label || 'no label')]);
  return out;
}
// the frames one moment can play on
function fxTargets(info) {
  const all = fxElements(), timers = S.snap?.timers?.list || [];
  if (info.el === 'any') return all;
  if (info.key === 'timerDone') return all.filter(([k]) => k.startsWith('t:') && timers.some((t) => 't:' + t.id === k && t.mode === 'timer'));
  if (info.el === 't') return all.filter(([k]) => k === 'timer' || k.startsWith('t:'));
  return all.filter(([k]) => k === info.el);
}
const fxSounds = () => [...(S.snap?.meta?.sounds || []), ...(S.snap?.meta?.customSounds || [])];
const fxSoundOf = (id) => fxSounds().find((x) => x.id === id);

function fxOriginName(m) {
  const near = (v, t) => Math.abs(v - t) < 0.5;
  const x = near(m.originX, 0) ? 'left' : near(m.originX, 50) ? 'center' : near(m.originX, 100) ? 'right' : '';
  const y = near(m.originY, 0) ? 'top' : near(m.originY, 50) ? 'middle' : near(m.originY, 100) ? 'bottom' : '';
  if (x === 'center' && y === 'middle') return 'The center';
  if (x && y) return (y === 'middle' ? 'The ' + x + ' edge' : x === 'center' ? 'The ' + y + ' edge' : 'The ' + y + ' ' + x + ' corner');
  return `${Math.round(m.originX)}% across, ${Math.round(m.originY)}% down`;
}

function fxMock(info) {   // a stand-in for the real frame, for the preview box
  const el = info.el === 'any' ? 'queue' : info.el;
  if (el === 'queue') return `<div class="mk mk-queue"><img src="/difficulty/harder?v=${S.snap?.faces?.v || 0}" alt=""><div><span class="mk-l">Now playing</span><b>Level name</b><span class="mk-s">By Creator</span></div></div>`;
  if (el === 'completed') return '<div class="mk mk-col"><span class="mk-l">Levels completed</span><div class="mk-big"><img src="/assets/icons/trophy-256.png" alt=""><b>7</b></div></div>';
  if (el === 'lives') return `<div class="mk mk-col"><span class="mk-l">Lives</span><div class="mk-big">${'<img src="/assets/icons/heart-256.png" alt="">'.repeat(3)}</div></div>`;
  return `<div class="mk mk-timer"><img src="/assets/icons/hourglass-256.png" alt=""><span class="mk-l">${info.key === 'timerDone' ? 'Break' : 'Session'}</span><b>${info.key === 'timerDone' ? '0:00' : '12:34'}</b></div>`;
}

function fxSlider(f) {
  const d = FX_FIELDS[f];
  return `<div class="fx-row" title="${esc(d.help)}"><label>${d.label}</label>
    <input type="range" min="${d.min}" max="${d.max}" step="${d.step}" data-fxf="${f}">
    <span class="fx-numwrap"><input type="number" class="fx-num" min="${d.lo}" max="${d.hi}" step="${d.step}" data-fxf="${f}"><span class="unit">${d.unit}</span></span></div>`;
}

function fxSoundOptions() {
  const meta = S.snap.meta || {}, opt = (x) => `<option value="${esc(x.id)}">${esc(x.name)}</option>`;
  return `<option value="">No sound</option><optgroup label="Comes with the bot">${(meta.sounds || []).map(opt).join('')}</optgroup>` +
    ((meta.customSounds || []).length ? `<optgroup label="Your sounds">${meta.customSounds.map(opt).join('')}</optgroup>` : '');
}

function fxMomentHTML(info) {
  const targets = fxTargets(info), easeNames = S.snap.meta.fxEases || [];
  return `<div class="card fx-card${FX.open.has(info.key) ? ' open' : ''}" data-fx="${esc(info.key)}">
    <div class="fx-head">
      <button type="button" class="fx-open" data-fxopen title="Show or hide the settings"><span class="chev">▸</span>
        <span class="fx-name"><b>${esc(info.label)}</b><span class="muted small">${esc(info.help)}</span></span></button>
      <span class="fx-sum" data-fxsum></span>
      <button type="button" class="switch-btn" data-fxpop title="Scale the frame up for a moment"><span class="lbl">Pop</span><span class="knob"></span></button>
    </div>
    <div class="fx-body">
      <div class="fx-controls">
        <div class="fx-group" data-fxpopgroup>
          ${fxSlider('scale')}${fxSlider('in')}${fxSlider('hold')}${fxSlider('out')}
          <div class="fx-row" title="How it speeds up and slows down. Back and Elastic shoot past the size and spring back."><label>Easing</label>
            <select data-fxf="ease">${easeNames.map((e) => `<option value="${esc(e)}">${esc(GDFX.EASE_LABELS[e] || e)}</option>`).join('')}</select></div>
          <div class="fx-row fx-origin-row" title="The point the frame grows away from. Click or drag in the box."><label>Grows from</label>
            <div class="origin-pad" data-fxorigin><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i><span class="dot"></span></div>
            <span class="fx-origin-name" data-fxoriginname></span></div>
          <label class="check"><input type="checkbox" data-fxf="glow"><span>Glow while it is big</span></label>
        </div>
        <div class="fx-group">
          <div class="fx-row"><label>Sound</label><select data-fxf="sound">${fxSoundOptions()}</select>
            <button type="button" class="btn ghost sm icon" data-fxplay title="Hear it">${ic('sound-on')}</button></div>
          ${fxSlider('volume')}
        </div>
      </div>
      <div class="fx-side">
        <div class="fx-stage" data-fxstage><div class="fx-mock" data-fxmock>${fxMock(info)}</div></div>
        <canvas class="fx-curve" data-fxcurve title="The frame's size over time"></canvas>
        <div class="fx-actions">
          <button type="button" class="btn sm" data-fxpreview title="Play it here, in this box">${ic('skip')}Preview</button>
          ${targets.length > 1 ? `<select data-fxtarget title="Which frame to try it on">${targets.map(([k, l]) => `<option value="${esc(k)}">${esc(l)}</option>`).join('')}</select>`
    : `<input type="hidden" data-fxtarget value="${esc(targets[0] ? targets[0][0] : '')}">`}
          <button type="button" class="btn primary sm" data-fxlive title="Play it on the real overlay, right now">Try it on stream</button>
          <button type="button" class="linkbtn" data-fxreset title="Back to how this moment came">reset</button>
        </div>
        <div class="fx-fit" data-fxfit></div>
      </div>
    </div></div>`;
}

function effectsHTML() {
  const meta = S.snap.meta || {};
  const chip = (x, mine) => `<span class="sound${mine ? ' mine' : ''}"><button type="button" data-play="${esc(x.url)}" title="Hear it">${ic('sound-on')}${esc(x.name)}</button>${mine
    ? `<button type="button" class="del" data-delsound="${esc(x.id.slice(2))}" title="Remove this sound">×</button>` : ''}</span>`;
  return `<div class="fx-top">
    <div class="card fx-master">
      <div class="card-head"><h2>${ic('sound-on')} Sound effects</h2>
        <button type="button" class="switch-btn" id="fxSounds" title="Every sound, on or off"><span class="lbl">Sounds</span><span class="knob"></span></button></div>
      <div class="fx-row"><label>Main volume</label><input type="range" min="0" max="100" step="1" id="fxVolume"><span class="fx-numwrap"><b id="fxVolumeVal">70</b><span class="unit">%</span></span></div>
      <p class="muted small">Sounds come out of your OBS overlays, so your viewers hear them too. One plays whenever any overlay is on screen, and only once however many overlays you have.</p>
    </div>
    <div class="card fx-spot">
      <div class="card-head"><h2>${ic('star')} Spotlight</h2></div>
      <p class="muted small">Pop a frame right now, whenever you want eyes on it. It uses the Spotlight settings further down.</p>
      <div class="spot-btns" id="fxSpot"></div>
    </div>
  </div>
  <div class="fx-list">${(meta.fxMoments || []).map(fxMomentHTML).join('')}</div>
  <div class="card fx-sounds">
    <div class="card-head"><h2>${ic('music')} Sounds</h2><div class="head-actions"><button type="button" class="btn sm" id="fxAddSound">${ic('plus')}Add your own</button></div></div>
    <p class="muted small">${(meta.sounds || []).length} sounds come with the bot. They were made for it, so they are safe to use on stream. Your own MP3, WAV or OGG files (up to 5 MB each) are kept in the bot's data folder on this PC and appear in every Sound list above.</p>
    <div class="sound-grid">${(meta.sounds || []).map((x) => chip(x, false)).join('')}</div>
    <h3>Your sounds</h3>
    <div class="sound-grid">${(meta.customSounds || []).map((x) => chip(x, true)).join('') || '<span class="faint small">None yet. Use "Add your own".</span>'}</div>
  </div>`;
}

function renderEffects() {
  const s = S.snap, view = $('#view-effects');
  if (!s || !view || !s.meta) return;
  const server = s.settings.effects;
  // take the bot's copy unless you are in the middle of changing something here
  const idle = !FX.saving && !FX.saveTimer && Date.now() - FX.touched > 1500;
  if (!FX.cfg || (idle && JSON.stringify(server) !== JSON.stringify(FX.cfg))) FX.cfg = clone(server);
  const key = JSON.stringify([s.meta.fxMoments, s.meta.fxEases, s.meta.sounds, s.meta.customSounds, fxElements(), s.faces && s.faces.v]);
  if (key !== FX.key) { FX.key = key; FX.drawn = {}; view.innerHTML = effectsHTML(); }
  fxSync();
}

// fxSync writes the current effects into the controls that are already on the page (the one you are using is left alone).
function fxSync() {
  const cfg = FX.cfg, view = $('#view-effects');
  if (!cfg || !view || !view.firstChild) return;
  const active = document.activeElement;
  const put = (el, v) => { if (el && el !== active && el.value !== String(v)) el.value = v; };
  $('#fxSounds').classList.toggle('on', !!cfg.sounds);
  $('#fxSounds').classList.toggle('off', !cfg.sounds);
  put($('#fxVolume'), cfg.volume);
  $('#fxVolumeVal').textContent = cfg.volume;
  const overlays = S.snap.overlays || {};

  for (const info of S.snap.meta.fxMoments || []) {
    const card = $(`.fx-card[data-fx="${info.key}"]`, view), m = cfg.moments[info.key];
    if (!card || !m) continue;
    card.classList.toggle('nopop', !m.pop);
    const sw = $('[data-fxpop]', card);
    sw.classList.toggle('on', !!m.pop); sw.classList.toggle('off', !m.pop);
    for (const f of Object.keys(FX_FIELDS)) {
      const v = f === 'volume' ? m[f] : (+m[f]).toFixed(2);
      $$(`[data-fxf="${f}"]`, card).forEach((el) => put(el, el.type === 'range' ? m[f] : v));
    }
    put($('select[data-fxf="ease"]', card), m.ease);
    const snd = $('select[data-fxf="sound"]', card);
    put(snd, fxSoundOf(m.sound) ? m.sound : '');
    $('[data-fxf="glow"]', card).checked = !!m.glow;
    const dot = $('.origin-pad .dot', card);
    dot.style.left = m.originX + '%'; dot.style.top = m.originY + '%';
    $('[data-fxoriginname]', card).textContent = fxOriginName(m);

    // the one-line summary on a closed card
    const sound = fxSoundOf(m.sound), bits = [];
    if (m.pop && m.scale !== 1) bits.push(`×${(+m.scale).toFixed(2)}`, `${(GDFX.duration(m)).toFixed(2).replace(/\.?0+$/, '')} s`, (GDFX.EASE_LABELS[m.ease] || m.ease).replace(/ \(.*/, ''));
    bits.push(sound ? '♪ ' + sound.name : 'no sound');
    $('[data-fxsum]', card).textContent = bits.join(' · ');

    // the size-over-time curve
    const sig = JSON.stringify([m.pop, m.scale, m.in, m.hold, m.out, m.ease]);
    const cv = $('[data-fxcurve]', card);
    if (card.classList.contains('open') && (FX.drawn[info.key] !== sig || !cv.width)) { if (fxDrawCurve(cv, m)) FX.drawn[info.key] = sig; }

    // does this pop fit the real Browser Source?
    const target = $('[data-fxtarget]', card).value, fit = $('[data-fxfit]', card), o = overlays[target];
    let cls = '', txt = '';
    if (!target) { cls = 'warn'; txt = 'Add a timer that counts down (Queue tab → Timers) to use this moment.'; }
    else if (!m.pop || m.scale <= 1) txt = '';
    else if (!o || !o.w) txt = 'This frame isn\'t open in OBS right now, so the bot can\'t check that the pop fits.';
    else {
      const held = fxHeld(m, o);
      if (!held) { cls = 'ok'; txt = `Fits your Browser Source (${Math.round(o.vw)}×${Math.round(o.vh)}).`; } else { cls = 'warn'; txt = fxHeldText(held); }
    }
    fit.className = 'fx-fit ' + cls;
    if (fit.textContent !== txt) fit.textContent = txt;
  }

  // Spotlight: one button per frame, with a light that says whether OBS is showing it
  const spot = fxElements().map(([k, l]) => {
    const o = overlays[k], st = !o ? 'none' : o.hidden ? 'hid' : 'on';
    const tip = st === 'on' ? 'On screen in OBS' : st === 'hid' ? 'Open in OBS, but not on screen right now' : 'Not open in OBS (add it as a Browser Source)';
    return `<button type="button" class="btn sm ${st === 'on' ? '' : 'ghost'}" data-fxspot="${esc(k)}" title="${tip}"><span class="lamp ${st}"></span>${esc(l)}</button>`;
  }).join('');
  if (FX.spotHTML !== spot) { FX.spotHTML = spot; $('#fxSpot').innerHTML = spot; }
}

// fxHeld: is this pop too big for the Browser Source its frame is in (o = that overlay's size report)?
// Overlays never let a frame poke out of its source, so such a pop is held to the size that fits.
function fxHeld(m, o) {
  if (!m.pop || m.scale <= 1 || !o || !o.w || !o.h) return null;
  const got = GDFX.reach(m, { w: o.w, h: o.h }, o.vw, o.vh);
  if (!got.held || (got.scale - 1) / (m.scale - 1) > 0.85) return null;   // a hair short of full size isn't worth a warning
  const need = GDFX.needs(m, { w: o.w, h: o.h });
  return { vw: Math.round(o.vw), vh: Math.round(o.vh), w: Math.max(need.w, Math.round(o.vw)), h: Math.max(need.h, Math.round(o.vh)), want: +m.scale, got: got.scale };
}
function fxHeldText(h) {
  return `Held back by your Browser Source: it is ${h.vw}×${h.vh}, so this pop only reaches ×${h.got.toFixed(2)} instead of ×${h.want.toFixed(2)}. ` +
    `For the full pop, open the source's Properties in OBS and set it to at least ${h.w}×${h.h} (the frame stays where it is and keeps its size), or lower Size here.`;
}
// fxHeldNow lists the moments that are switched on but can't play at full size on stream right now: [{ label, frame, ...fxHeld }]
function fxHeldNow() {
  const s = S.snap, out = [];
  if (!s || !s.meta || !s.settings.effects) return out;
  for (const info of s.meta.fxMoments || []) {
    if (info.key === 'spotlight') continue;
    const m = s.settings.effects.moments[info.key];
    for (const [k, frame] of fxTargets(info)) {
      const h = fxHeld(m || {}, (s.overlays || {})[k]);
      if (h) out.push({ key: info.key, label: info.label, el: k, frame, ...h });
    }
  }
  return out;
}

// fxDrawCurve draws the frame's size over the length of the pop. False when the canvas isn't laid out yet.
function fxDrawCurve(cv, m) {
  const w = cv.clientWidth, h = cv.clientHeight, dpr = window.devicePixelRatio || 1;
  if (!w || !h) return false;
  cv.width = Math.round(w * dpr); cv.height = Math.round(h * dpr);
  const c = cv.getContext('2d');
  c.setTransform(dpr, 0, 0, dpr, 0, 0);
  c.clearRect(0, 0, w, h);
  const on = m.pop && m.scale !== 1, total = Math.max(0.05, GDFX.duration(m)), N = 160, pts = [];
  let lo = 1, hi = 1;
  for (let i = 0; i <= N; i++) { const s = on ? GDFX.scaleAt(m, (i / N) * total * 0.9999) : 1; pts.push(s); lo = Math.min(lo, s); hi = Math.max(hi, s); }
  if (hi - lo < 0.02) { hi += 0.05; lo -= 0.01; }
  const top = 19, bottom = 7, y = (s) => h - bottom - ((s - lo) / (hi - lo)) * (h - top - bottom), x = (i) => 6 + (i / N) * (w - 12);
  c.strokeStyle = 'rgba(255,255,255,.28)'; c.lineWidth = 1; c.setLineDash([4, 4]);
  c.beginPath(); c.moveTo(6, y(1)); c.lineTo(w - 6, y(1)); c.stroke(); c.setLineDash([]);
  c.strokeStyle = on ? '#5fd6ff' : 'rgba(255,255,255,.35)'; c.lineWidth = 2.5; c.lineJoin = 'round';
  c.beginPath(); pts.forEach((s, i) => (i ? c.lineTo(x(i), y(s)) : c.moveTo(x(i), y(s)))); c.stroke();
  c.fillStyle = 'rgba(255,255,255,.75)'; c.font = '700 10.5px system-ui, sans-serif'; c.textBaseline = 'top';
  c.fillText(on ? `peaks at ×${hi.toFixed(2)}` : 'pop is off', 8, 3);
  c.textAlign = 'right'; c.fillText(on ? total.toFixed(2) + ' s' : '', w - 8, 3); c.textAlign = 'left';
  return true;
}

/* ---- saving: a moment after the last change ---- */
function fxChanged() {
  FX.touched = Date.now();
  clearTimeout(FX.saveTimer);
  FX.saveTimer = setTimeout(fxSave, 350);
  fxSync();
}
async function fxSave() {
  clearTimeout(FX.saveTimer); FX.saveTimer = 0;
  FX.saving = true;
  const res = await post('/api/effects', FX.cfg);
  FX.saving = false;
  if (!res.ok) toast(res.message || 'Couldn\'t save the effects', 'err');
}
const fxFlush = () => (FX.saveTimer ? fxSave() : Promise.resolve());

/* ---- trying things ---- */
function fxPreview(key, withSound) {
  const card = $(`.fx-card[data-fx="${key}"]`), m = FX.cfg.moments[key];
  if (!card || !m) return;
  if (m.pop && m.scale !== 1) {
    const mock = $('[data-fxmock]', card);
    GDFX.pop(mock, m, { bounds: $('[data-fxstage]', card).getBoundingClientRect(), fit: false, glowEl: $('.mk', mock), glowColor: GDFX.rgb(S.snap.settings.overlay.accent) });
  }
  const snd = fxSoundOf(m.sound);
  if (withSound && snd && FX.cfg.sounds) GDFX.play(snd.url, (FX.cfg.volume / 100) * (m.volume / 100));
}
async function fxLive(key, target) {
  const m = FX.cfg.moments[key];
  if (!target) { toast('Add a timer that counts down first (Queue tab → Timers)', 'info'); return; }
  if (!(m.pop && m.scale !== 1) && !(FX.cfg.sounds && fxSoundOf(m.sound))) { toast('Turn on Pop or pick a sound first, otherwise there is nothing to play', 'info'); return; }
  await fxFlush();
  await act('fxFire', { id: key, name: target, text: JSON.stringify(m) }, true);
  const o = (S.snap.overlays || {})[target], name = (fxElements().find(([k]) => k === target) || [])[1] || 'That frame';
  if (!o) toast(`${name} isn't open in OBS right now, so there is nothing to pop. Add it as a Browser Source first.`, 'info', 5200);
  else if (o.hidden) toast(`${name} isn't on screen in OBS right now. It popped, but nobody saw it.`, 'info', 4600);
}

document.addEventListener('click', async (e) => {
  const t = e.target;
  if (!t.closest || !t.closest('#view-effects')) return;
  let x;
  if ((x = t.closest('[data-play]'))) { GDFX.play(x.dataset.play, Math.max(0.3, (FX.cfg ? FX.cfg.volume : 70) / 100)); return; }
  if ((x = t.closest('[data-delsound]'))) {
    if (!armed(x)) return;
    const r = await fetch('/api/sounds/' + encodeURIComponent(x.dataset.delsound), { method: 'DELETE', headers: { 'X-GDRB': '1' } }).then((y) => y.json()).catch(() => ({ ok: false }));
    toast(r.message || (r.ok ? 'Removed' : 'Couldn\'t remove that sound'), r.ok ? 'ok' : 'err');
    return;
  }
  if (t.closest('#fxAddSound')) { $('#soundFile').click(); return; }
  if (t.closest('#fxSounds')) { FX.cfg.sounds = !FX.cfg.sounds; fxChanged(); return; }
  if ((x = t.closest('[data-fxspot]'))) { fxLive('spotlight', x.dataset.fxspot); return; }
  const card = t.closest('.fx-card'), key = card && card.dataset.fx, m = key && FX.cfg.moments[key];
  if (!m) return;
  if (t.closest('[data-fxopen]')) {
    if (FX.open.has(key)) FX.open.delete(key); else FX.open.add(key);
    card.classList.toggle('open', FX.open.has(key));
    fxSync();
    return;
  }
  if (t.closest('[data-fxpop]')) { m.pop = !m.pop; fxChanged(); if (m.pop) { FX.open.add(key); card.classList.add('open'); fxSync(); fxPreview(key, false); } return; }
  if (t.closest('[data-fxpreview]')) { fxPreview(key, true); return; }
  if (t.closest('[data-fxplay]')) { const snd = fxSoundOf(m.sound); if (snd) GDFX.play(snd.url, Math.max(0.05, (FX.cfg.volume / 100) * (m.volume / 100))); else toast('Pick a sound first', 'info', 2000); return; }
  if (t.closest('[data-fxlive]')) { fxLive(key, $('[data-fxtarget]', card).value); return; }
  if (t.closest('[data-fxreset]')) {
    const def = ((S.snap.meta || {}).fxDefaults || {})[key];
    if (def) { FX.cfg.moments[key] = clone(def); fxChanged(); fxPreview(key, false); }
  }
});

const fxOnInput = (e) => {
  const t = e.target;
  if (!t.closest || !t.closest('#view-effects') || !FX.cfg) return;
  if (t.id === 'fxVolume') { FX.cfg.volume = +t.value; fxChanged(); return; }
  const card = t.closest('.fx-card'), key = card && card.dataset.fx, m = key && FX.cfg.moments[key], f = t.dataset.fxf;
  if (!m) return;
  if (t.matches('[data-fxtarget]')) { fxSync(); return; }
  if (!f) return;
  const d = FX_FIELDS[f];
  if (d) {
    const v = parseFloat(t.value);
    if (!Number.isFinite(v)) return;   // an empty or half-typed number box: wait
    m[f] = Math.max(d.lo, Math.min(d.hi, f === 'volume' ? Math.round(v) : Math.round(v * 100) / 100));
  } else if (f === 'glow') m.glow = t.checked;
  else m[f] = t.value;   // ease, sound
  fxChanged();
  if (e.type !== 'change') return;
  // when you let go: show what you changed
  if (f === 'sound') { const snd = fxSoundOf(m.sound); if (snd) GDFX.play(snd.url, Math.max(0.05, (FX.cfg.volume / 100) * (m.volume / 100))); }
  else if (f !== 'volume') fxPreview(key, false);
};
document.addEventListener('input', fxOnInput);
document.addEventListener('change', fxOnInput);

// the "grows from" pad: click or drag; it snaps to the edges and the middle
let fxPad = null;
function fxPadMove(e) {
  if (!fxPad) return;
  const r = fxPad.pad.getBoundingClientRect(), snap = (v) => { for (const s of [0, 50, 100]) if (Math.abs(v - s) < 9) return s; return Math.round(v); };
  fxPad.m.originX = snap(Math.max(0, Math.min(100, ((e.clientX - r.left) / r.width) * 100)));
  fxPad.m.originY = snap(Math.max(0, Math.min(100, ((e.clientY - r.top) / r.height) * 100)));
  fxChanged();
}
document.addEventListener('pointerdown', (e) => {
  const pad = e.target.closest && e.target.closest('[data-fxorigin]');
  if (!pad || !FX.cfg) return;
  const key = pad.closest('.fx-card').dataset.fx;
  fxPad = { pad, key, m: FX.cfg.moments[key] };
  pad.setPointerCapture(e.pointerId);
  fxPadMove(e);
});
document.addEventListener('pointermove', fxPadMove);
document.addEventListener('pointerup', () => { if (fxPad) { const k = fxPad.key; fxPad = null; fxPreview(k, false); } });

// adding your own sounds
document.addEventListener('change', async (e) => {
  if (e.target.id !== 'soundFile') return;
  const files = [...e.target.files];
  e.target.value = '';
  for (const f of files) {
    if (f.size > 5 * 1024 * 1024) { toast(`${f.name} is over 5 MB. Short effects work best; trim it and try again.`, 'err', 5000); continue; }
    const r = await fetch('/api/sounds/' + encodeURIComponent(f.name), { method: 'POST', headers: { 'X-GDRB': '1' }, body: f }).then((x) => x.json())
      .catch(() => ({ ok: false, message: 'The bot app isn\'t responding.' }));
    toast(r.message || (r.ok ? 'Added' : 'Couldn\'t add ' + f.name), r.ok ? 'ok' : 'err');
  }
});
window.addEventListener('resize', () => { FX.drawn = {}; if (S.tab === 'effects') fxSync(); });

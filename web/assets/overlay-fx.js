// Shared by every overlay page and the dashboard's Effects page:
// easing styles, the "pop" tween, sound playback and the overlays' size reports.
'use strict';
const GDFX = (() => {
  /* ---- easing: the "Out" form of each style, named like Roblox's Enum.EasingStyle ---- */
  const EASE = {
    linear: (t) => t,
    sine: (t) => Math.sin((t * Math.PI) / 2),
    quad: (t) => 1 - (1 - t) ** 2,
    cubic: (t) => 1 - (1 - t) ** 3,
    quart: (t) => 1 - (1 - t) ** 4,
    quint: (t) => 1 - (1 - t) ** 5,
    expo: (t) => (t >= 1 ? 1 : 1 - 2 ** (-10 * t)),
    circ: (t) => Math.sqrt(1 - (t - 1) ** 2),
    back: (t) => { const c = 1.70158; return 1 + (c + 1) * (t - 1) ** 3 + c * (t - 1) ** 2; },
    elastic: (t) => (t <= 0 ? 0 : t >= 1 ? 1 : 2 ** (-10 * t) * Math.sin((t * 10 - 0.75) * ((2 * Math.PI) / 3)) + 1),
    bounce: (t) => {
      const n = 7.5625, d = 2.75;
      if (t < 1 / d) return n * t * t;
      if (t < 2 / d) return n * (t -= 1.5 / d) * t + 0.75;
      if (t < 2.5 / d) return n * (t -= 2.25 / d) * t + 0.9375;
      return n * (t -= 2.625 / d) * t + 0.984375;
    },
  };
  const EASE_LABELS = { back: 'Back (overshoots)', elastic: 'Elastic (springy)', bounce: 'Bounce', quad: 'Quad', cubic: 'Cubic', quart: 'Quart', quint: 'Quint',
    sine: 'Sine', expo: 'Exponential', circ: 'Circular', linear: 'Linear' };
  const clamp = (v, lo, hi) => Math.max(lo, Math.min(hi, v));
  const num = (v, d) => (Number.isFinite(+v) ? +v : d);

  // scaleAt: how big the frame is `t` seconds into a pop. It grows to cfg.scale, holds, then settles back.
  function scaleAt(cfg, t) {
    const S = num(cfg.scale, 1.2), tin = Math.max(0, num(cfg.in, 0.2)), hold = Math.max(0, num(cfg.hold, 0)), tout = Math.max(0, num(cfg.out, 0.4));
    const ease = EASE[cfg.ease] || EASE.back;
    if (t < tin) return 1 + (S - 1) * ease(tin > 0 ? t / tin : 1);
    if (t < tin + hold) return S;
    if (t < tin + hold + tout) return S + (1 - S) * ease(tout > 0 ? (t - tin - hold) / tout : 1);
    return 1;
  }
  const duration = (cfg) => Math.max(0, num(cfg.in, 0.2)) + Math.max(0, num(cfg.hold, 0)) + Math.max(0, num(cfg.out, 0.4));

  const EDGE = 4;   // px kept free around a popped frame
  // back and elastic overshoot the target size for a moment
  function peak(cfg, S) { return cfg.ease === 'back' ? 1 + (S - 1) * 1.1 : cfg.ease === 'elastic' ? 1 + (S - 1) * 1.37 : S; }

  // needs: the Browser Source size a pop needs to play at its full size, given the frame's box (w x h).
  // The pop leans into whatever free space there is, so only the total room matters, not where the frame sits.
  function needs(cfg, box) {
    const S = Math.max(1, num(cfg.scale, 1));
    return { w: Math.ceil(box.w * peak(cfg, S) + EDGE * 2), h: Math.ceil(box.h * peak(cfg, S) + EDGE * 2) };
  }

  // reach: the size a pop really gets to in a Browser Source of vw x vh. A pop never grows past its source
  // (a frame cut off at the edges looks broken on stream): one that doesn't fit is held to the biggest size that does.
  function reach(cfg, box, vw, vh) {
    const S = num(cfg.scale, 1), P = peak(cfg, S);
    if (S <= 1 || !box.w || !box.h) return { scale: S, held: false };
    const room = Math.min((vw - EDGE * 2) / box.w, (vh - EDGE * 2) / box.h);
    if (P <= room) return { scale: S, held: false };
    return { scale: Math.round((1 + ((S - 1) * (Math.max(1, room) - 1)) / (P - 1)) * 1000) / 1000, held: true };
  }

  /* ---- the pop ---- */
  const running = new WeakMap();
  function stop(el) {
    const r = running.get(el);
    if (r) { cancelAnimationFrame(r.raf); if (r.glow) r.glow.cancel(); running.delete(el); }
    el.style.transform = ''; el.style.transformOrigin = '';
  }
  // pop(el, cfg): scale `el` up and back. cfg = { scale, in, hold, out, ease, originX, originY, glow }.
  // opts.bounds (default: the window) is the area the frame stays inside while it is big; a pop too big for it
  // is held to the size that fits, unless opts.fit is false.
  // opts.glowEl is the panel that lights up (default: el), opts.glowColor its color as "r, g, b".
  function pop(el, cfg, opts = {}) {
    if (!el) return;
    stop(el);
    const r = el.getBoundingClientRect();
    if (!r.width || !r.height) return;
    const b = opts.bounds || { left: 0, top: 0, right: innerWidth, bottom: innerHeight };
    if (opts.fit !== false) cfg = { ...cfg, scale: reach(cfg, { w: r.width, h: r.height }, b.right - b.left, b.bottom - b.top).scale };
    const S = num(cfg.scale, 1.2);
    if (S === 1 && !cfg.glow) return;   // nothing to show: no room to grow, and no glow
    const ox = clamp(num(cfg.originX, 50), 0, 100) / 100, oy = clamp(num(cfg.originY, 50), 0, 100) / 100;
    const k = r.width / (el.offsetWidth || r.width);   // a parent's own scale (?scale=1.5): local px to screen px
    // lean: when the big frame would poke out of the Browser Source, slide it toward the free side.
    // Worked out for the biggest size it reaches (back and elastic overshoot), then applied in step with the scale.
    const P = peak(cfg, S);
    const lean = (start, size, o, lo, hi) => {
      const p = start + size * o, a = p - (p - start) * P, z = p + (start + size - p) * P;
      const over0 = Math.max(0, lo - a), over1 = Math.max(0, z - hi);
      return P <= 1 ? 0 : over0 && over1 ? (over0 - over1) / 2 : over0 - over1;
    };
    const tx = lean(r.left, r.width, ox, b.left + EDGE, b.right - EDGE) / k, ty = lean(r.top, r.height, oy, b.top + EDGE, b.bottom - EDGE) / k;
    el.style.transformOrigin = `${ox * 100}% ${oy * 100}%`;
    const total = duration(cfg) * 1000, t0 = performance.now();
    const state = { raf: 0, glow: null };
    const g = opts.glowEl || el;
    if (cfg.glow && g.animate && total > 0) {
      // A halo drawn as one more shadow on top of the panel's own (a filter would sit under them and barely show).
      // It comes up as the frame grows, stays while it is big and fades as it settles.
      const c = opts.glowColor || '255, 255, 255', own = getComputedStyle(g).boxShadow;
      const sh = (a, blur, spread) => `0 0 ${blur}px ${spread}px rgba(${c}, ${a})` + (own && own !== 'none' ? ', ' + own : '');
      const t1 = clamp((num(cfg.in, 0.2) * 1000) / total, 0.02, 0.9), t2 = clamp(((num(cfg.in, 0.2) + num(cfg.hold, 0)) * 1000) / total, t1, 0.98);
      state.glow = g.animate([{ boxShadow: sh(0, 0, 0) }, { boxShadow: sh(0.95, 26, 3), offset: t1 }, { boxShadow: sh(0.8, 22, 2), offset: t2 }, { boxShadow: sh(0, 0, 0) }],
        { duration: Math.max(200, total), easing: 'linear' });
    }
    const step = (now) => {
      const t = (now - t0) / 1000;
      if (t * 1000 >= total) { stop(el); if (opts.done) opts.done(); return; }
      const s = S === 1 ? 1 : scaleAt(cfg, t), p = P === 1 ? 0 : (s - 1) / (P - 1);
      el.style.transform = `translate(${(tx * p).toFixed(2)}px, ${(ty * p).toFixed(2)}px) scale(${s.toFixed(4)})`;
      state.raf = requestAnimationFrame(step);
    };
    running.set(el, state);
    state.raf = requestAnimationFrame(step);
  }

  /* ---- is this overlay on screen? OBS tells its Browser Sources directly; anywhere else the page knows ---- */
  let obsVisible = null;
  if (typeof window !== 'undefined' && window.addEventListener) {
    window.addEventListener('obsSourceVisibleChanged', (e) => { if (e.detail && typeof e.detail.visible === 'boolean') obsVisible = e.detail.visible; });
  }
  const onScreen = () => (obsVisible !== null ? obsVisible : document.visibilityState === 'visible');

  /* ---- sounds ---- */
  function play(url, volume = 1) {
    try {
      const a = new Audio(url);
      a.volume = clamp(num(volume, 1), 0, 1);
      const p = a.play();
      if (p && p.catch) p.catch(() => { /* a normal browser tab blocks sound until it is clicked; OBS doesn't */ });
      return a;
    } catch { return null; }
  }
  // playOnce: several overlays are usually open at once (one per Browser Source), and each one hears about
  // every moment. They share a lock named after the moment's id, so exactly one of the visible ones plays it.
  function playOnce(id, url, volume) {
    if (!onScreen()) return;
    const go = () => play(url, volume);
    if (!navigator.locks || !navigator.locks.request) { go(); return; }
    navigator.locks.request('gdrb-fx-' + id, { ifAvailable: true }, (lock) => {
      if (!lock) return undefined;
      go();
      return new Promise((res) => setTimeout(res, 1500));
    }).catch(go);
  }

  // onFx: what an overlay does with one of the bot's "fx" events. opts.el(ev.el) says whether this page shows
  // that frame, opts.pop(ev) runs the pop. Any overlay that is on screen may play the sound.
  const onFx = (opts) => (ev) => {
    if (!ev) return;
    if (ev.sound && !opts.mute) playOnce(ev.id, ev.sound.url, ev.sound.volume);
    if (ev.pop && opts.el(ev.el)) opts.pop(ev);
  };

  /* ---- the live feed ---- */
  // live: this page's connection to the bot. opts.on = { state(snapshot), toast(t), fx(ev), ... }, one handler per
  // event; opts.open() and opts.down() say when the bot is reachable or not.
  // It is a WebSocket, not an ordinary request: a browser (and OBS, for all of its Browser Sources together) allows
  // six ordinary connections to the bot, and a page that streams updates keeps one of them for good, so the seventh
  // overlay would never load. WebSockets are counted separately. If one can't be opened at all, it falls back to
  // the older event stream.
  function live(opts) {
    const query = opts.overlay ? '?overlay=1' : '';
    let everOpen = false, fails = 0, born = '';
    const emit = (event, data) => {
      // After an update the bot that answers is a newer program than the one this page came from:
      // load its page instead of carrying on with the old one. (OBS never reloads a Browser Source by itself.)
      if (event === 'state' && data && data.version) {
        if (!born) born = data.version;
        else if (born !== data.version) { location.reload(); return; }
      }
      const h = opts.on[event];
      if (h) { try { h(data); } catch (e) { console.error(e); } }
    };
    const stream = () => {
      const es = new EventSource('/api/events' + query);
      es.onopen = () => { if (opts.open) opts.open(); };
      es.onerror = () => { if (opts.down) opts.down(); };
      for (const k of Object.keys(opts.on)) es.addEventListener(k, (e) => { let d; try { d = JSON.parse(e.data); } catch { return; } emit(k, d); });
    };
    const connect = () => {
      let ws;
      try { ws = new WebSocket((location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + '/api/ws' + query); } catch { stream(); return; }
      ws.onopen = () => { everOpen = true; fails = 0; if (opts.open) opts.open(); };
      ws.onmessage = (m) => { let j; try { j = JSON.parse(m.data); } catch { return; } emit(j.event, j.data); };
      ws.onclose = () => {
        if (opts.down) opts.down();
        if (!everOpen && ++fails >= 2) { stream(); return; }   // WebSockets don't work here: use the event stream
        setTimeout(connect, 2000);
      };
    };
    connect();
  }

  /* ---- size reports: tell the bot how big this Browser Source is and where the frame sits in it ---- */
  function report(el, target) {
    const page = Math.random().toString(36).slice(2, 12);
    let last = '', timer = 0;
    const send = (force) => {
      const node = target();
      if (!node || running.has(node)) return;   // not while it is mid-pop
      const r = node.getBoundingClientRect();
      const body = JSON.stringify({ page, el, vw: innerWidth, vh: innerHeight, x: Math.round(r.left), y: Math.round(r.top), w: Math.round(r.width), h: Math.round(r.height),
        hidden: !onScreen() });
      if (!force && body === last) return;
      last = body;
      fetch('/api/overlay/seen', { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-GDRB': '1' }, body, keepalive: true }).catch(() => { last = ''; });
    };
    const soon = () => { clearTimeout(timer); timer = setTimeout(send, 600); };
    addEventListener('resize', soon);
    document.addEventListener('visibilitychange', soon);
    addEventListener('obsSourceVisibleChanged', soon);
    if (window.ResizeObserver) { const node = target(); if (node) new ResizeObserver(soon).observe(node); }
    // closing the page (a removed source, a refresh) tells the bot straight away instead of leaving it to time out
    addEventListener('pagehide', () => {
      fetch('/api/overlay/seen', { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-GDRB': '1' }, body: JSON.stringify({ page, el, gone: true }), keepalive: true }).catch(() => {});
    });
    setInterval(() => send(true), 40000);
    setTimeout(send, 900);
    return soon;
  }

  // "#5fd6ff" -> "95, 214, 255" for rgba(var(--x), .5)
  function rgb(hex) {
    const m = /^#?([0-9a-f]{6})$/i.exec(hex || '');
    if (!m) return '255, 255, 255';
    const n = parseInt(m[1], 16);
    return `${n >> 16}, ${(n >> 8) & 255}, ${n & 255}`;
  }

  // deep("#5fd6ff") -> a darker shade of the same color, for accent-colored text on a light panel
  function deep(hex) {
    const m = /^#?([0-9a-f]{6})$/i.exec(hex || '');
    if (!m) return '#1d4ed8';
    const n = parseInt(m[1], 16);
    let c = [n >> 16, (n >> 8) & 255, n & 255];
    const lin = (v) => { v /= 255; return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4; };
    const lum = (x) => 0.2126 * lin(x[0]) + 0.7152 * lin(x[1]) + 0.0722 * lin(x[2]);
    for (let i = 0; i < 60 && lum(c) > 0.16; i++) c = c.map((v) => v * 0.94);
    return '#' + c.map((v) => Math.round(v).toString(16).padStart(2, '0')).join('');
  }

  return { EASE, EASE_LABELS, scaleAt, duration, needs, reach, peak, pop, stop, play, playOnce, onFx, live, report, onScreen, rgb, deep };
})();
if (typeof module !== 'undefined') module.exports = GDFX;

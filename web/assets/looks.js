'use strict';
/* Looks (Settings tab): the overlay style picker and the difficulty icons.
   Uses the dashboard's helpers from app.js ($, $$, esc, ic, toast, armed, S, DIFF_KEYS, DIFF_LABELS). */

/* ---------------- overlay styles ---------------- */

const STYLE_INFO = {
  arcade: ['Arcade', 'Chunky and outlined, like the game. The original look.'],
  glass: ['Glass', 'See-through panels, thin lines and soft shadows.'],
  neon: ['Neon', 'Dark panels with lines that glow in your accent color.'],
  blocks: ['Blocks', 'Flat color blocks. The difficulty is written in a box instead of drawn.'],
};

// one small still preview per style: the request overlay and a timer frame, in the theme and accent you have picked
function styleShotURLs(style) {
  const o = S.draft.overlay, q = `style=${encodeURIComponent(style)}&theme=${o.theme === 'light' ? 'light' : 'dark'}&accent=${encodeURIComponent(String(o.accent || '').replace('#', ''))}&static=1`;
  return [`/overlay?demo=1&toast=0&scale=0.6&names=${o.diffNames ? 1 : 0}&${q}`, `/overlay/timer?scale=0.8&${q}`];
}
function stylePickerHTML() {
  const o = S.draft.overlay, styles = (S.snap.meta && S.snap.meta.styles) || Object.keys(STYLE_INFO);
  return `<div class="style-grid" id="stylePicker">${styles.map((st) => {
    const [name, desc] = STYLE_INFO[st] || [st, ''], [a, b] = styleShotURLs(st);
    return `<label class="style-tile${o.style === st ? ' on' : ''}">
      <input type="radio" name="overlayStyle" value="${esc(st)}" data-path="overlay.style" data-type="text" ${o.style === st ? 'checked' : ''}>
      <span class="style-shot"><iframe src="${esc(a)}" data-shot="0" tabindex="-1" scrolling="no" title=""></iframe><iframe class="shot-timer" src="${esc(b)}" data-shot="1" tabindex="-1" scrolling="no" title=""></iframe></span>
      <span class="style-name">${esc(name)}<span class="style-check">${ic('checkmark')}</span></span><span class="style-desc">${esc(desc)}</span></label>`;
  }).join('')}</div>`;
}
document.addEventListener('change', (e) => {
  const t = e.target, picker = $('#stylePicker');
  if (!picker || !t.dataset) return;
  if (t.name === 'overlayStyle') $$('.style-tile', picker).forEach((l) => l.classList.toggle('on', $('input', l).checked));
  if (['overlay.theme', 'overlay.accent', 'overlay.diffNames'].includes(t.dataset.path)) {   // the previews follow the theme and accent
    $$('.style-tile', picker).forEach((l) => {
      const urls = styleShotURLs($('input', l).value);
      $$('iframe', l).forEach((f) => { const u = urls[+f.dataset.shot]; if (f.getAttribute('src') !== u) f.src = u; });
    });
  }
});

/* ---------------- difficulty icons ---------------- */

const FACES = { slot: null, sheet: null };
const SHEET_ORDER = ['easy', 'normal', 'hard', 'harder', 'insane', 'easy_demon', 'medium_demon', 'hard_demon', 'insane_demon', 'extreme_demon', 'auto', 'na'];

function facesCardHTML() {
  return `<div class="card set-card" style="grid-column:1/-1">
    <h2>Difficulty icons</h2>
    <p class="desc">The picture shown for each difficulty, on the overlay and on this dashboard. The bot comes with its own set. To use other ones (your own art, or the faces from the game), replace them one at a time, add several image files at once, or cut them out of a single sprite sheet. They are saved straight away, on this PC only.</p>
    <div id="facesBox"></div></div>`;
}

function renderFaces() {
  const box = $('#facesBox'), f = S.snap && S.snap.faces;
  if (!box || !f) return;
  const key = JSON.stringify(f);
  if (box.dataset.key === key && box.firstChild) return;
  box.dataset.key = key;
  const mine = new Set(f.custom);
  box.innerHTML = `<div class="face-grid">${DIFF_KEYS.map((k) => `<div class="face-slot${mine.has(k) ? ' mine' : ''}" data-face="${k}">
      <img src="/difficulty/${k}?v=${f.v}" alt="" draggable="false"><span class="face-name">${esc(DIFF_LABELS[k])}</span>
      <span class="face-btns"><button type="button" class="btn ghost sm" data-faceup title="Use your own image for ${esc(DIFF_LABELS[k])}">Replace</button>${mine.has(k)
    ? '<button type="button" class="linkbtn" data-facereset title="Back to the bot\'s own icon">reset</button>' : ''}</span></div>`).join('')}</div>
    <div class="face-actions">
      <button type="button" class="btn sm" id="faceMany" title="Pick several files at once. They are matched by their names: easy.png, hard-demon.png, auto.png …">${ic('plus')}Add several images</button>
      <button type="button" class="btn sm" id="faceSheet" title="One picture that has all the faces on it">${ic('search')}Cut them from a sprite sheet</button>
      ${mine.size ? `<button type="button" class="btn ghost sm danger-text" id="faceResetAll">${ic('rebirth')}Back to the bot's icons</button>` : ''}
    </div><div id="sheetBox"></div>`;
  renderSheet();
}

// faceKeyFromName: which difficulty a file is for, from its name. Understands "hard-demon.png", "demon-extreme.png",
// "Insane.png", "unrated.png" and the game's own numbering (difficulty_00 … difficulty_10, difficulty_auto).
function faceKeyFromName(name) {
  const n = String(name).toLowerCase().replace(/\.[a-z0-9]+$/, '').replace(/[^a-z0-9]+/g, ' ').trim();
  const num = /difficulty (\d{1,2})( |$)/.exec(n);
  if (num) return ['na', 'easy', 'normal', 'hard', 'harder', 'insane', 'hard_demon', 'easy_demon', 'medium_demon', 'insane_demon', 'extreme_demon'][+num[1]] || '';
  if (/demon/.test(n)) {
    if (/extreme/.test(n)) return 'extreme_demon';
    if (/insane/.test(n)) return 'insane_demon';
    if (/medium/.test(n)) return 'medium_demon';
    if (/easy/.test(n)) return 'easy_demon';
    return 'hard_demon';   // a plain "demon" is the classic hard demon
  }
  if (/auto/.test(n)) return 'auto';
  if (/harder/.test(n)) return 'harder';
  if (/insane/.test(n)) return 'insane';
  if (/hard/.test(n)) return 'hard';
  if (/normal/.test(n)) return 'normal';
  if (/easy/.test(n)) return 'easy';
  if (/(^| )(na|n a|unrated|none|unknown)( |$)/.test(n)) return 'na';
  return '';
}

async function faceUpload(key, blob) {
  return fetch('/api/difficulty/' + key, { method: 'POST', headers: { 'X-GDRB': '1' }, body: blob }).then((r) => r.json()).catch(() => ({ ok: false, message: 'The bot app isn\'t responding.' }));
}
async function faceDelete(key) {
  return fetch('/api/difficulty/' + key, { method: 'DELETE', headers: { 'X-GDRB': '1' } }).then((r) => r.json()).catch(() => ({ ok: false }));
}

/* ---- cutting the icons out of one sprite sheet ---- */

// sliceSheet finds the separate pictures on a sheet and returns each as a square PNG (a data: link), in reading order.
function sliceSheet(img) {
  const W = img.naturalWidth, H = img.naturalHeight, N = W * H;
  if (!W || !H) throw new Error('That image couldn\'t be read.');
  if (N > 16e6) throw new Error('That image is very large. Use one under 4000×4000.');
  const cv = document.createElement('canvas');
  cv.width = W; cv.height = H;
  const cx = cv.getContext('2d', { willReadFrequently: true });
  cx.drawImage(img, 0, 0);
  const data = cx.getImageData(0, 0, W, H), px = data.data;
  // 1. picture or background? A see-through sheet says so itself; a flat one has its corner's color removed from the outside in.
  const solid = new Uint8Array(N);
  let clear = 0;
  for (let i = 0; i < N; i++) if (px[i * 4 + 3] < 40) clear++;
  if (clear > N * 0.02) { for (let i = 0; i < N; i++) solid[i] = px[i * 4 + 3] >= 40 ? 1 : 0; } else {
    const r0 = px[0], g0 = px[1], b0 = px[2], st = [];
    const bg = (i) => Math.abs(px[i * 4] - r0) + Math.abs(px[i * 4 + 1] - g0) + Math.abs(px[i * 4 + 2] - b0) < 48;
    const push = (i) => { if (solid[i] && bg(i)) { solid[i] = 0; st.push(i); } };
    solid.fill(1);
    for (let x = 0; x < W; x++) { push(x); push((H - 1) * W + x); }
    for (let y = 0; y < H; y++) { push(y * W); push(y * W + W - 1); }
    while (st.length) { const i = st.pop(), x = i % W; if (x > 0) push(i - 1); if (x < W - 1) push(i + 1); if (i >= W) push(i - W); if (i < N - W) push(i + W); }
  }
  // 2. connected pieces, each with a number and a box
  const label = new Int32Array(N), boxes = [null];
  for (let s = 0; s < N; s++) {
    if (!solid[s] || label[s]) continue;
    const id = boxes.length, b = { id, x0: W, y0: H, x1: 0, y1: 0, n: 0, ids: [id] }, st = [s];
    label[s] = id;
    const visit = (j) => { if (solid[j] && !label[j]) { label[j] = id; st.push(j); } };
    while (st.length) {
      const i = st.pop(), x = i % W, y = (i - x) / W;
      b.n++; if (x < b.x0) b.x0 = x; if (x > b.x1) b.x1 = x; if (y < b.y0) b.y0 = y; if (y > b.y1) b.y1 = y;
      if (x > 0) visit(i - 1); if (x < W - 1) visit(i + 1); if (y > 0) visit(i - W); if (y < H - 1) visit(i + W);
    }
    boxes.push(b);
  }
  let list = boxes.slice(1).filter((b) => b.n >= 12);
  const area = (b) => (b.x1 - b.x0 + 1) * (b.y1 - b.y0 + 1);
  // 3. a small piece that sits inside a bigger one belongs to it (a shine, a loose eye)
  list.sort((a, b) => area(b) - area(a));
  const out = [];
  for (const b of list) {
    const host = out.find((h) => { const ix = Math.min(h.x1, b.x1) - Math.max(h.x0, b.x0) + 1, iy = Math.min(h.y1, b.y1) - Math.max(h.y0, b.y0) + 1; return ix > 0 && iy > 0 && ix * iy >= area(b) * 0.6; });
    if (host) { host.ids.push(...b.ids); host.x0 = Math.min(host.x0, b.x0); host.y0 = Math.min(host.y0, b.y0); host.x1 = Math.max(host.x1, b.x1); host.y1 = Math.max(host.y1, b.y1); } else out.push(b);
  }
  // 4. keep the icon-sized ones: text and stray marks are much smaller or much wider
  const big = out.length ? area(out[0]) : 0;
  list = out.filter((b) => { const w = b.x1 - b.x0 + 1, h = b.y1 - b.y0 + 1; return area(b) >= big * 0.3 && w / h > 0.45 && w / h < 2.2; }).slice(0, 60);
  // 5. reading order: top row first, left to right
  list.sort((a, b) => a.y0 - b.y0);
  const rows = [];
  for (const b of list) {
    const mid = (b.y0 + b.y1) / 2, row = rows.find((r) => mid >= r.y0 && mid <= r.y1);
    if (row) { row.items.push(b); row.y0 = Math.min(row.y0, b.y0); row.y1 = Math.max(row.y1, b.y1); } else rows.push({ y0: b.y0, y1: b.y1, items: [b] });
  }
  list = rows.flatMap((r) => r.items.sort((a, b) => a.x0 - b.x0));
  // 6. each one on its own square, with nothing of its neighbors
  return list.map((b) => {
    const w = b.x1 - b.x0 + 1, h = b.y1 - b.y0 + 1, side = Math.max(w, h), ids = new Set(b.ids);
    const crop = cx.createImageData(side, side), ox = Math.floor((side - w) / 2), oy = Math.floor((side - h) / 2);
    for (let y = 0; y < h; y++) {
      for (let x = 0; x < w; x++) {
        const i = (b.y0 + y) * W + b.x0 + x;
        if (!ids.has(label[i])) continue;
        const o = ((oy + y) * side + ox + x) * 4;
        crop.data[o] = px[i * 4]; crop.data[o + 1] = px[i * 4 + 1]; crop.data[o + 2] = px[i * 4 + 2]; crop.data[o + 3] = px[i * 4 + 3];
      }
    }
    const one = document.createElement('canvas');
    one.width = one.height = side;
    one.getContext('2d').putImageData(crop, 0, 0);
    if (side <= 256) return { url: one.toDataURL('image/png') };
    const small = document.createElement('canvas');   // more detail than an overlay ever shows: shrink it
    small.width = small.height = 256;
    const sx = small.getContext('2d');
    sx.imageSmoothingQuality = 'high';
    sx.drawImage(one, 0, 0, 256, 256);
    return { url: small.toDataURL('image/png') };
  });
}

function renderSheet() {
  const box = $('#sheetBox'), sh = FACES.sheet;
  if (!box) return;
  if (!sh) { box.innerHTML = ''; return; }
  const used = new Set(Object.values(sh.assign)), n = Object.keys(sh.assign).length;
  box.innerHTML = `<div class="sheet">
    <h3>Cut them from a sprite sheet</h3>
    <p class="muted small">Found ${sh.cands.length} picture${sh.cands.length === 1 ? '' : 's'} on it. Click the picture that belongs to the difficulty that is lit up; it moves on to the next one by itself. Click a difficulty to go back to it, and skip any you don't have.</p>
    <div class="sheet-slots">${SHEET_ORDER.map((k) => { const c = sh.cands[sh.assign[k]]; return `<button type="button" class="sheet-slot${sh.active === k ? ' active' : ''}${c ? ' set' : ''}" data-sheetslot="${k}">
      ${c ? `<img src="${c.url}" alt="">` : '<span class="ph">?</span>'}<span>${esc(DIFF_LABELS[k])}</span></button>`; }).join('')}</div>
    <div class="sheet-cands">${sh.cands.map((c, i) => `<button type="button" class="sheet-cand${used.has(i) ? ' used' : ''}" data-sheetcand="${i}" title="Use this picture for ${esc(DIFF_LABELS[sh.active] || '')}"><img src="${c.url}" alt=""></button>`).join('')}</div>
    <div class="tfoot"><button type="button" class="btn ghost sm" id="sheetCancel">Cancel</button>
      <button type="button" class="btn primary sm" id="sheetUse" ${n ? '' : 'disabled'}>${n ? `Use these ${n}` : 'Pick at least one'}</button></div></div>`;
}

function loadImage(file) {
  return new Promise((res, rej) => {
    const url = URL.createObjectURL(file), img = new Image();
    img.onload = () => { URL.revokeObjectURL(url); res(img); };
    img.onerror = () => { URL.revokeObjectURL(url); rej(new Error('That file isn\'t an image the browser can open.')); };
    img.src = url;
  });
}

document.addEventListener('click', async (e) => {
  const t = e.target;
  if (!t.closest || !t.closest('#facesBox')) return;
  const file = $('#faceFile');
  let x;
  if ((x = t.closest('[data-faceup]'))) { FACES.slot = x.closest('.face-slot').dataset.face; file.multiple = false; file.click(); return; }
  if ((x = t.closest('[data-facereset]'))) { await faceDelete(x.closest('.face-slot').dataset.face); return; }
  if (t.closest('#faceMany')) { FACES.slot = 'many'; file.multiple = true; file.click(); return; }
  if (t.closest('#faceSheet')) { FACES.slot = 'sheet'; file.multiple = false; file.click(); return; }
  if ((x = t.closest('#faceResetAll'))) { if (armed(x)) { await faceDelete('all'); toast('Back to the bot\'s own difficulty icons', 'ok'); } return; }
  const sh = FACES.sheet;
  if (!sh) return;
  if ((x = t.closest('[data-sheetslot]'))) { sh.active = x.dataset.sheetslot; renderSheet(); return; }
  if ((x = t.closest('[data-sheetcand]'))) {
    if (!sh.active) return;
    const i = +x.dataset.sheetcand;
    for (const k of Object.keys(sh.assign)) if (sh.assign[k] === i) delete sh.assign[k];   // a picture is one difficulty at a time
    sh.assign[sh.active] = i;
    const at = SHEET_ORDER.indexOf(sh.active);
    sh.active = [...SHEET_ORDER.slice(at + 1), ...SHEET_ORDER.slice(0, at)].find((k) => !(k in sh.assign)) || '';
    renderSheet();
    return;
  }
  if (t.closest('#sheetCancel')) { FACES.sheet = null; renderSheet(); return; }
  if (t.closest('#sheetUse')) {
    let ok = 0, bad = '';
    for (const [k, i] of Object.entries(sh.assign)) {
      const blob = await fetch(sh.cands[i].url).then((r) => r.blob());
      const r = await faceUpload(k, blob);
      if (r.ok) ok++; else bad = r.message || 'One of them couldn\'t be saved.';
    }
    FACES.sheet = null;
    renderSheet();
    toast(bad || `${ok} difficulty icon${ok === 1 ? '' : 's'} replaced`, bad ? 'err' : 'ok');
  }
});

document.addEventListener('change', async (e) => {
  if (e.target.id !== 'faceFile') return;
  const files = [...e.target.files], slot = FACES.slot;
  e.target.value = '';
  FACES.slot = null;
  if (!files.length || !slot) return;
  if (slot === 'sheet') {
    try {
      const cands = sliceSheet(await loadImage(files[0]));
      if (cands.length < 2) { toast('Couldn\'t find separate pictures on that image. A sprite sheet needs a see-through or single-color background.', 'err', 6000); return; }
      FACES.sheet = { cands, assign: {}, active: SHEET_ORDER[0] };
      renderSheet();
      const box = $('#sheetBox');
      if (box && box.scrollIntoView) box.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
    } catch (err) { toast(err.message || 'That image couldn\'t be read.', 'err', 5000); }
    return;
  }
  if (slot !== 'many') {
    const r = await faceUpload(slot, files[0]);
    toast(r.ok ? `${DIFF_LABELS[slot]} now uses your image` : r.message || 'Couldn\'t use that image', r.ok ? 'ok' : 'err');
    return;
  }
  let ok = 0;
  const lost = [];
  for (const f of files) {
    const k = faceKeyFromName(f.name);
    if (!k) { lost.push(f.name); continue; }
    const r = await faceUpload(k, f);
    if (r.ok) ok++; else lost.push(f.name);
  }
  if (ok) toast(`${ok} difficulty icon${ok === 1 ? '' : 's'} replaced`, 'ok');
  if (lost.length) toast(`Couldn't tell which difficulty these are for: ${lost.slice(0, 4).join(', ')}${lost.length > 4 ? ' and more' : ''}. Name them like easy.png or hard-demon.png, or use Replace on each one.`, 'err', 9000);
});

if (typeof module !== 'undefined') module.exports = { faceKeyFromName };

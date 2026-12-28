{
const $ = (id) => document.getElementById(id), keys = $('keys');
const about = [
  'Agents take cards from Next, carry them to Working, and bring them to you or straight to Done.',
  'Each mission is a line. Agents stand at the station they are working on.',
  'What happened while you were away, and the few things only you can decide.'];
const devs = [
  { box: $('desk'), cols: 160, rows: 46, i: 0, font: 11 },
  { box: $('phone'), cols: 46, rows: 44, i: 1, font: 13 }];
let ready = false, last = 0, v = Math.max(0, ['#a', '#b', '#c'].indexOf(location.hash));
let mode = innerWidth >= 1500 ? 'both' : innerWidth < 760 ? 'phone' : 'desk', focus = devs[0];
const hex = (n) => '#' + (n & 0xffffff).toString(16).padStart(6, '0');

for (const d of devs) {
  d.cv = d.box.firstElementChild; d.cx = d.cv.getContext('2d'); d.raw = new Uint8Array(160 * 60 * 12);
  d.cells = new Uint32Array(d.raw.buffer); d.old = new Uint32Array(d.cells.length);
}

function glyph(cx, r, x, y, w, h) {
  const eighth = r - 0x2580;
  if (r === 0x2580) cx.fillRect(x, y, w, Math.round(h / 2));
  else if (eighth >= 1 && eighth <= 8) { const t = Math.round(h * eighth / 8); cx.fillRect(x, y + h - t, w, t); }
  else if (r === 0x258c) cx.fillRect(x, y, Math.ceil(w / 2.6), h);
  else if (r === 0x25a0) { const s = Math.min(w * 1.7, h * .8); cx.beginPath(); cx.roundRect(x + w * .1, y + (h - s) / 2, s, s, s * .18); cx.fill(); }
  else if (r >= 0x2800 && r < 0x2900) {
    const b = r - 0x2800, dot = Math.max(1, w * .3), at = [[0, 0], [0, 1], [0, 2], [1, 0], [1, 1], [1, 2], [0, 3], [1, 3]];
    at.forEach(([c, l], i) => { if (b >> i & 1) cx.fillRect(x + (c + .5) * w / 2 - dot / 2, y + (l + .5) * h / 4 - dot / 2, dot, dot); });
  } else if ('─━│┃┏┓┗┛┳╭╮╰╯'.includes(String.fromCodePoint(r))) {
    const c = String.fromCodePoint(r), t = Math.max(1, Math.round(h * ('━┃┏┓┗┛┳'.includes(c) ? .15 : .06)));
    const mx = Math.round(x + w / 2 - t / 2), my = Math.round(y + h / 2 - t / 2);
    if ('─━┳'.includes(c)) cx.fillRect(x, my, w, t);
    if ('│┃'.includes(c)) cx.fillRect(mx, y, t, h);
    if ('┏┗╭╰'.includes(c)) cx.fillRect(mx, my, x + w - mx, t);
    if ('┓┛╮╯'.includes(c)) cx.fillRect(x, my, mx + t - x, t);
    if ('┏┓┳╭╮'.includes(c)) cx.fillRect(mx, my, t, y + h - my);
    if ('┗┛╰╯'.includes(c)) cx.fillRect(mx, y, t, my + t - y);
  } else return false;
  return true;
}

function draw(d) {
  if (!ready || d.box.hidden || !d.cw) return;
  missions.draw(d.i, d.raw);
  const { cx, cw, lh, cells, old, cols, rows } = d;
  for (let y = 0; y < rows; y++) {
    let changed = d.fresh;
    const a = y * cols * 3, b = a + cols * 3;
    for (let i = a; !changed && i < b; i++) changed = cells[i] !== old[i];
    if (!changed) continue;
    const Y = y * lh;
    for (let x = 0; x < cols;) {
      let n = x; const bg = cells[a + x * 3 + 2];
      while (n < cols && cells[a + n * 3 + 2] === bg) n++;
      cx.fillStyle = hex(bg);
      const X = Math.round(x * cw); cx.fillRect(X, Y, Math.round(n * cw) - X, lh);
      x = n;
    }
    for (let x = 0; x < cols; x++) {
      const r = cells[a + x * 3], fg = cells[a + x * 3 + 1];
      if (r === 32) continue;
      const X = Math.round(x * cw), W = Math.round((x + 1) * cw) - X;
      cx.fillStyle = hex(fg);
      if (glyph(cx, r, X, Y, W, lh)) continue;
      const f = (fg >> 24 ? '700 ' : '400 ') + d.px + 'px "JetBrains Mono",ui-monospace,Menlo,monospace';
      if (d.f !== f) cx.font = d.f = f;
      cx.fillText(String.fromCodePoint(r), X + W / 2, Y + lh * .53);
    }
  }
  old.set(cells); d.fresh = false;
}

function size() {
  if (!ready) return;
  const room = $('stage').clientWidth, ratio = Math.min(3, devicePixelRatio || 1);
  $('desk').hidden = mode === 'phone'; $('phone').hidden = mode === 'desk';
  const shown = devs.filter((d) => !d.box.hidden);
  const each = shown.reduce((n, d) => n + d.cols, 0), pad = 22 * shown.length + 16 * (shown.length - 1);
  $('stage').style.overflowX = 'visible';
  for (const d of shown) {
    let cw = (room - pad) / each;
    if (d.i === 1 && shown.length === 1) {
      cw = Math.min(9.6, cw);
      d.rows = innerWidth < 760 ? Math.max(31, Math.min(46, Math.floor((innerHeight - 108) / (cw * 2.12)))) : 44;
    } else if (d.i === 1) d.rows = 43;
    cw = Math.min(10.5, cw);
    if (d.i === 0 && cw < 5.6) { cw = 5.6; $('stage').style.overflowX = 'auto'; }
    d.css = cw; d.cssH = Math.round(cw * (d.i ? 2.12 : 2));
    d.cw = cw * ratio; d.lh = Math.round(d.cssH * ratio); d.cssH = d.lh / ratio;
    d.px = d.cw / .6; d.f = '';
    const W = Math.round(d.cols * d.cw), H = d.rows * d.lh;
    if (d.cv.width !== W || d.cv.height !== H) {
      d.cv.width = W; d.cv.height = H;
      d.cv.style.width = W / ratio + 'px'; d.cv.style.height = H / ratio + 'px';
    }
    d.cx.textAlign = 'center'; d.cx.textBaseline = 'middle';
    missions.size(d.i, d.cols, d.rows); d.fresh = true; draw(d);
  }
  if (focus.box.hidden) focus = shown[0];
}

// The keyboard opens only when a tap lands on something you write in.
function sync() {
  devs.forEach(draw);
  const d = focus;
  if (missions.writing(d.i)) {
    keys.value = missions.draft(d.i);
    keys.focus({ preventScroll: true });
    keys.setSelectionRange(keys.value.length, keys.value.length);
  } else if (d.i === 1) keys.blur();
}

function show(n) {
  v = n;
  for (const b of $('pick').children) b.setAttribute('aria-pressed', +b.dataset.v === n);
  $('about').textContent = about[n];
  try { history.replaceState(null, '', '#' + 'abc'[n]); } catch {}
  if (ready) { for (const d of devs) missions.act(d.i, 'var:' + n); sync(); }
}
function fit(m) {
  mode = m;
  for (const b of $('size').children) b.setAttribute('aria-pressed', b.dataset.s === m);
  size();
}
$('pick').onclick = (e) => { const b = e.target.closest('button'); if (b) show(+b.dataset.v); };
$('size').onclick = (e) => { const b = e.target.closest('button'); if (b) fit(b.dataset.s); };

keys.addEventListener('keydown', (e) => {
  if (!ready || e.ctrlKey || e.metaKey || e.altKey || e.isComposing) return;
  const names = { Enter: 'enter', Escape: 'esc', ArrowDown: 'down', ArrowUp: 'up', ArrowLeft: 'left', ArrowRight: 'right' };
  const k = names[e.key] || (e.key.length === 1 ? e.key : ''), w = missions.writing(focus.i);
  if (!k || w && !['enter', 'esc'].includes(k)) return;
  e.preventDefault();
  if (k === 'v' && !w) show((v + 1) % 3); else missions.key(focus.i, k);
  sync();
});
keys.addEventListener('input', () => {
  if (!ready) return;
  if (!missions.writing(focus.i)) { keys.value = ''; return; }
  const nl = keys.value.includes('\n');
  missions.type(focus.i, keys.value.replace(/\n/g, ''));
  if (nl) { missions.key(focus.i, 'enter'); sync(); } else draw(focus);
});

for (const d of devs) {
  let g = null, tap = null;
  const at = (e) => { const r = d.cv.getBoundingClientRect(); return [Math.floor((e.clientX - r.left) / d.css), Math.floor((e.clientY - r.top) / d.cssH)]; };
  d.cv.addEventListener('pointerdown', (e) => {
    tap = null;
    if (!ready || e.button) return;
    const [x, y] = at(e);
    g = { x: e.clientX, y: e.clientY, last: e.clientY, side: e.clientX, cell: [x, y], done: false, drag: false };
    const mine = g;
    g.timer = setTimeout(() => { if (g === mine && !g.drag && missions.hold(d.i, x, y)) { g.done = true; focus = d; sync(); } }, 480);
    try { d.cv.setPointerCapture(e.pointerId); } catch {}
  });
  d.cv.addEventListener('pointermove', (e) => {
    if (!g || g.done) return;
    const dx = e.clientX - g.x, dy = e.clientY - g.y;
    if (!g.drag && Math.hypot(dx, dy) > 9) { g.drag = true; g.flat = Math.abs(dx) > Math.abs(dy); clearTimeout(g.timer); }
    if (!g.drag) return;
    if (g.flat) {
      const st = $('stage');
      if (d.i === 0 && st.scrollWidth > st.clientWidth) { st.scrollLeft += g.side - e.clientX; g.side = e.clientX; g.slid = true; }
      return;
    }
    const n = Math.trunc((g.last - e.clientY) / d.cssH);
    if (!n) return;
    g.last -= n * d.cssH;
    if (missions.scroll(d.i, ...g.cell, n)) draw(d); else if (e.pointerType !== 'mouse') scrollBy(0, n * d.cssH);
  });
  const end = (e) => {
    if (!g) return;
    const was = g; g = null; clearTimeout(was.timer);
    if (was.done || e.type === 'pointercancel') return;
    focus = d;
    if (was.drag) { if (was.flat && !was.slid && e.clientX - was.x > 60) { missions.back(d.i); sync(); } return; }
    tap = was.cell;
  };
  // Acting on click, not pointerup, is what lets a phone open its keyboard.
  d.cv.addEventListener('mousedown', (e) => e.preventDefault());
  d.cv.addEventListener('click', () => {
    if (!tap) return;
    const cell = tap; tap = null;
    missions.click(d.i, ...cell);
    if (d.i === 0 && matchMedia('(pointer: fine)').matches) keys.focus({ preventScroll: true });
    sync();
  });
  d.cv.addEventListener('pointerup', end);
  d.cv.addEventListener('pointercancel', end);
  d.cv.addEventListener('contextmenu', (e) => { e.preventDefault(); if (e.button === 2 && missions.hold(d.i, ...at(e))) { focus = d; sync(); } });
  d.cv.addEventListener('wheel', (e) => { if (ready && missions.scroll(d.i, ...at(e), Math.sign(e.deltaY) * 3)) { e.preventDefault(); draw(d); } }, { passive: false });
}

window.missionsReady = () => {
  ready = true;
  if (matchMedia('(prefers-reduced-motion: reduce)').matches) missions.still();
  $('load').hidden = true; $('how').hidden = false;
  fit(mode); show(v);
  const loop = (t) => {
    if (t - last >= 48) { last = t; missions.tick(); devs.forEach(draw); }
    requestAnimationFrame(loop);
  };
  requestAnimationFrame(loop);
  let wide = 0;
  new ResizeObserver(() => { if ($('stage').clientWidth !== wide) { wide = $('stage').clientWidth; size(); } }).observe($('stage'));
  document.fonts?.load('700 14px "JetBrains Mono"').then(() => document.fonts.load('400 14px "JetBrains Mono"')).then(size);
};
(async () => {
  try {
    const raw = Uint8Array.from(atob(MISSIONS_WASM), (c) => c.charCodeAt(0));
    const buf = await new Response(new Blob([raw]).stream().pipeThrough(new DecompressionStream('gzip'))).arrayBuffer();
    const go = new Go();
    go.run((await WebAssembly.instantiate(buf, go.importObject)).instance);
  } catch (err) {
    $('load').textContent = 'The prototype could not start in this browser: ' + err.message;
  }
})();
}

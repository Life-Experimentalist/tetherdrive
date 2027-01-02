// Night and day for the page: the clouds, the stars, the sun and moon in the corner, the
// sunset and moonrise between them, and the shadows that fall away from whichever is up.
//
// The sky is adapted from the landing page of EquiLens, by the same author, used under the
// Apache License 2.0 (https://www.apache.org/licenses/LICENSE-2.0). The changes: Tetherdrive's
// colours, a pole star with stars that turn around it at three speeds, a shooting star now
// and then, and a shadow model the 3D picture shares.
//
// Everything follows one number, k: 0 is noon, 1 is midnight. While nothing is changing it is 0
// or 1 from the saved theme. During a change it is window.tdNight. The position of the sun
// or moon is window.tdLamp while it moves, and otherwise the button in the corner.
// Events: "tdsky" (the colours moved), "tdlamp" (the light moved), "motion" (motion was switched).
(() => {
  'use strict';
  const root = document.documentElement, tog = document.getElementById('theme');
  const R = Math.random;
  const motion = () => window.tdMotion;
  const isLight = () => root.dataset.theme === 'light';
  const night = () => window.tdNight != null ? window.tdNight : isLight() ? 0 : 1;
  const clamp = (x, a = 0, b = 1) => Math.max(a, Math.min(b, x));
  const smooth = (a, b, x) => { const t = clamp((x - a) / (b - a)); return t * t * (3 - 2 * t); };
  const changed = () => dispatchEvent(new Event('tdsky'));
  const lamp = () => {
    if (window.tdLamp) return window.tdLamp;
    const b = tog.getBoundingClientRect();
    return {x: b.left + b.width / 2, y: b.top + b.height / 2};
  };

  // ---- day: a blue sky and clouds that swell and drift ----

  const clouds = (() => {
    const c = document.querySelector('.daysky canvas'), g = c.getContext('2d');
    let list = [], w = 0, h = 0, timer = 0;
    const ball = (rgb, a) => {
      const s = document.createElement('canvas');
      s.width = s.height = 128;
      const x = s.getContext('2d'), f = x.createRadialGradient(64, 64, 0, 64, 64, 64);
      f.addColorStop(0, `rgba(${rgb},${a})`); f.addColorStop(.6, `rgba(${rgb},${a * .72})`); f.addColorStop(1, `rgba(${rgb},0)`);
      x.fillStyle = f; x.fillRect(0, 0, 128, 128);
      return s;
    };
    const white = ball('255,255,255', .85), under = ball('160,188,220', .26);
    // A cloud is a heap of puffs. Each puff swells and wanders at its own pace, so the outline keeps changing.
    const puff = (x, y, r, img) => ({x, y, r, img, p: R() * 6.3, q: R() * 6.3, v: .12 + R() * .3});
    function cloud(i, n) {
      const near = R(), puffs = [], lumps = 2 + (R() * 3 | 0), spread = 140 + R() * 90;
      const peaks = Array.from({length: lumps}, () => [R() * 1.4 - .7, .5 + R() * .8]);
      for (let k = 0; k < 18; k++) { const t = R() * 2 - 1; puffs.push(puff(t * spread * .95, R() * 12, 24 + R() * 24 * (1 - t * t * .6), under)); }
      for (let k = 0; k < 46; k++) {
        const t = R() * 2 - 1;
        let lift = 0;
        for (const p of peaks) lift = Math.max(lift, p[1] * Math.max(0, 1 - Math.abs(t - p[0]) * 2.2));
        const r = 18 + (1 - t * t) * (14 + R() * 26) + lift * 18;
        puffs.push(puff(t * spread, -r * .5 - R() * lift * 60, r, white));
      }
      return {puffs, s: .4 + near * .75, y: (i + R() * .8) / n, x: R(), speed: 4 + near * 9, a: .55 + near * .4};
    }
    function draw(t) {
      g.clearRect(0, 0, c.width, c.height);
      for (const d of list) {
        const span = w + 700 * d.s, x = ((d.x * span + t * d.speed) % span) - 350 * d.s, y = d.y * h * .88;
        g.globalAlpha = d.a;
        for (const p of d.puffs) {
          const r = p.r * (1 + .28 * Math.sin(t * p.v + p.p)) * d.s;
          const px = x + (p.x + 16 * Math.sin(t * p.v * .7 + p.q)) * d.s, py = y + (p.y + 7 * Math.cos(t * p.v * .9 + p.p)) * d.s;
          g.drawImage(p.img, (px - r) / 2, (py - r) / 2, r, r);
        }
      }
    }
    // Half the resolution is plenty for something this soft.
    const size = () => { w = innerWidth; h = innerHeight; c.width = w / 2; c.height = h / 2; draw(performance.now() / 1000); };
    const n = innerWidth < 700 ? 6 : 10;
    for (let i = 0; i < n; i++) list.push(cloud(i, n));
    size();
    addEventListener('resize', size);
    // It only moves while it is day, or turning to it, and motion is on.
    const run = () => {
      const day = isLight() || window.tdNight != null;
      if (day && motion() && !timer) timer = setInterval(() => { if (!document.hidden) draw(performance.now() / 1000); }, 50);
      if (!(day && motion()) && timer) { clearInterval(timer); timer = 0; }
    };
    addEventListener('tdsky', run); addEventListener('motion', run);
    run();
  })();

  // ---- night: stars that turn around one pole star ----

  const stars = (() => {
    const c = document.querySelector('canvas.stars'), g = c.getContext('2d');
    // The pole star sits upper right, clear of the words.
    const POLE = [.74, .17], HUES = ['#fffaf2', '#b3cfff', '#ffd9a8'];
    let list = [], w = 0, h = 0, px = 0, py = 0, reach = 0, timer = 0, meteor = null, next = performance.now() / 1000 + 5;
    const gauss = () => (R() + R() + R() - 1.5) / 1.5;
    const halo = (() => {
      const s = document.createElement('canvas');
      s.width = s.height = 64;
      const x = s.getContext('2d'), f = x.createRadialGradient(32, 32, 0, 32, 32, 32);
      f.addColorStop(0, 'rgba(255,245,214,.9)'); f.addColorStop(.25, 'rgba(255,245,214,.3)'); f.addColorStop(1, 'rgba(255,245,214,0)');
      x.fillStyle = f; x.fillRect(0, 0, 64, 64);
      return s;
    })();
    function make() {
      w = c.width = innerWidth; h = c.height = innerHeight;
      px = w * POLE[0]; py = h * POLE[1];
      // The disc the stars sit on reaches the furthest corner, so the turning never shows an edge.
      reach = Math.hypot(Math.max(px, w - px), Math.max(py, h - py));
      const n = Math.min(3600, Math.round(Math.PI * reach * reach / 1100));
      list = [];
      for (let i = 0; i < n; i++) {
        const band = R() < .25, z = R();
        let far = Math.sqrt(R()) * reach, angle = R() * 6.283;
        // A faint milky way: a wide stripe that passes beside the pole.
        if (band) {
          const t = R() * 2 - 1, off = .34 + gauss() * .14, x = t * .8 - off * .55, y = t * .55 + off * .8;
          far = Math.hypot(x, y) * reach; angle = Math.atan2(y, x);
        }
        const big = !band && R() < .015;
        list.push({
          far, angle, big,
          speed: band || z < .55 ? .02 : z < .87 ? .035 : .055,
          size: big ? 2.6 + R() * 1.6 : 1 + Math.pow(R(), 4) * (band ? 1.2 : 2),
          alpha: big ? 1 : band ? .3 + R() * .4 : .35 + R() * .65,
          hue: R() * 3 | 0, rate: .5 + R() * 2.8, phase: R() * 6.283
        });
      }
      list.sort((a, b) => a.hue - b.hue);
    }
    // A streak across the upper sky every so often.
    function streak(now) {
      if (!meteor && now > next) {
        const a = .35 + R() * .35, dir = R() < .5 ? 1 : -1;
        meteor = {x: w * (.1 + R() * .6), y: h * (.03 + R() * .3), dx: Math.cos(a) * dir, dy: Math.sin(a), born: now, life: .7 + R() * .4, speed: 700 + R() * 500};
        next = now + 7 + R() * 10;
      }
      if (!meteor) return;
      const age = (now - meteor.born) / meteor.life;
      if (age >= 1) { meteor = null; return; }
      const d = age * meteor.life * meteor.speed, x = meteor.x + meteor.dx * d, y = meteor.y + meteor.dy * d;
      const tail = 150 * Math.sin(Math.PI * Math.min(age * 1.3, 1)) + 20;
      const f = g.createLinearGradient(x, y, x - meteor.dx * tail, y - meteor.dy * tail);
      f.addColorStop(0, 'rgba(255,250,235,.95)'); f.addColorStop(1, 'rgba(255,250,235,0)');
      g.globalAlpha = Math.sin(Math.PI * age);
      g.strokeStyle = f; g.lineWidth = 1.6; g.lineCap = 'round';
      g.beginPath(); g.moveTo(x, y); g.lineTo(x - meteor.dx * tail, y - meteor.dy * tail); g.stroke();
      g.globalAlpha = 1;
    }
    function draw(t, live) {
      g.clearRect(0, 0, w, h);
      let hue = -1;
      for (const s of list) {
        const a = s.angle + t * .5 * s.speed, x = px + Math.cos(a) * s.far, y = py - Math.sin(a) * s.far;
        if (x < -6 || y < -6 || x > w + 6 || y > h + 6) continue;
        // Two sines at unrelated speeds, so no two stars blink in step.
        const tw = .72 + .28 * Math.sin(t * s.rate + s.phase) * Math.sin(t * s.rate * .37 + s.phase * 2.3);
        if (s.hue !== hue) { hue = s.hue; g.fillStyle = HUES[hue]; }
        g.globalAlpha = s.alpha * tw;
        g.fillRect(x - s.size / 2, y - s.size / 2, s.size, s.size);
        if (s.big) { g.globalAlpha = s.alpha * tw * .5; g.fillRect(x - s.size * 2.2, y - .5, s.size * 4.4, 1); g.fillRect(x - .5, y - s.size * 2.2, 1, s.size * 4.4); }
      }
      g.globalAlpha = 1;
      g.drawImage(halo, px - 16, py - 16, 32, 32);
      g.fillStyle = '#fff5d6'; g.beginPath(); g.arc(px, py, 2.6, 0, 6.3); g.fill();
      if (live && night() > .8) streak(t);
    }
    const now = () => performance.now() / 1000;
    const run = () => {
      const on = night() > .02 && motion();
      if (on && !timer) timer = setInterval(() => { if (!document.hidden) draw(now(), true); }, 40);
      if (!on && timer) { clearInterval(timer); timer = 0; meteor = null; }
    };
    make(); draw(now(), false);
    // A phone's address bar hiding also fires resize. Only a change of width builds a new sky.
    let wide = innerWidth;
    addEventListener('resize', () => { if (innerWidth !== wide) { wide = innerWidth; make(); } else { w = c.width = innerWidth; h = c.height = innerHeight; } draw(now(), false); });
    addEventListener('tdsky', run); addEventListener('motion', run);
    run();
  })();

  // ---- the sun and the moon: globes shaded pixel by pixel, the surface turns and the light stays put ----

  const orbs = (() => {
    const N = 96, W = 256, H = 128;
    const hash = (x, y, z) => { let h = Math.imul(x, 374761393) ^ Math.imul(y, 668265263) ^ Math.imul(z, 1274126177); h = Math.imul(h ^ h >>> 13, 1103515245); return ((h ^ h >>> 16) >>> 0) / 4294967295; };
    const mixn = (a, b, t) => a + (b - a) * t;
    function noise(x, y, z) {
      const i = Math.floor(x), j = Math.floor(y), k = Math.floor(z);
      let u = x - i, v = y - j, w = z - k;
      u *= u * (3 - 2 * u); v *= v * (3 - 2 * v); w *= w * (3 - 2 * w);
      const l = c => mixn(mixn(hash(i, j, k + c), hash(i + 1, j, k + c), u), mixn(hash(i, j + 1, k + c), hash(i + 1, j + 1, k + c), u), v);
      return mixn(l(0), l(1), w);
    }
    const fbm = (x, y, z) => noise(x, y, z) * .55 + noise(x * 2.1, y * 2.1, z * 2.1) * .3 + noise(x * 4.3, y * 4.3, z * 4.3) * .15;
    // A flat map of the whole surface, made once.
    function map(f) {
      const m = new Float32Array(W * H);
      for (let j = 0; j < H; j++) for (let i = 0; i < W; i++) {
        const lat = (j / (H - 1) - .5) * Math.PI, lon = i / W * Math.PI * 2, c = Math.cos(lat);
        m[j * W + i] = f(c * Math.sin(lon), -Math.sin(lat), c * Math.cos(lon));
      }
      return m;
    }
    const craters = [];
    for (let n = 0; n < 34; n++) {
      const a = hash(n, 1, 7) * 6.283, y = hash(n, 2, 7) * 1.7 - .85, q = Math.sqrt(1 - y * y);
      craters.push([q * Math.sin(a), y, q * Math.cos(a), .04 + Math.pow(hash(n, 3, 7), 3) * .15]);
    }
    const rock = map((x, y, z) => {
      const sea = smooth(.46, .64, fbm(x * 2.2 + 5, y * 2.2 + 1, z * 2.2 + 3));
      let tone = 220 - 86 * sea + (fbm(x * 7, y * 7, z * 7) - .5) * 50;
      for (const c of craters) {
        const d = Math.hypot(x - c[0], y - c[1], z - c[2]) / c[3];
        if (d < 1.5) { const lit = ((x - c[0]) * .8 + (y - c[1]) * .5) / c[3]; tone += d < 1 ? -lit * 26 * d - 9 : (1.5 - d) * 30; }
      }
      return tone;
    });
    const fire = map((x, y, z) => (fbm(x * 9, y * 9, z * 9) - .5) * 46 + (fbm(x * 3 + 9, y * 3, z * 3) - .5) * 70);
    // Which map pixel each screen pixel looks at, and how lit it is.
    const px = [];
    for (let r = 0; r < N; r++) for (let k = 0; k < N; k++) {
      const nx = (k + .5) / N * 2 - 1, ny = 1 - (r + .5) / N * 2, d = Math.hypot(nx, ny);
      if (d > 1) continue;
      const z = Math.sqrt(1 - d * d), l = nx * .66 + ny * .34 + z * .67;
      px.push({o: (r * N + k) * 4, row: Math.round((Math.asin(-ny) / Math.PI + .5) * (H - 1)) * W, u: Math.atan2(nx, z) / (Math.PI * 2) * W, z, k: .09 + .93 * Math.pow(smooth(-.08, 1, l), .65), a: 255 * Math.min(1, (1 - d) * N / 3)});
    }
    function globe(sel, m, colour) {
      const g = tog.querySelector(sel).getContext('2d'), im = g.createImageData(N, N), D = im.data;
      for (const p of px) D[p.o + 3] = p.a;
      return turn => {
        for (const p of px) {
          const u = p.u + turn, a = Math.floor(u), f = u - a, v = m[p.row + (a & 255)] * (1 - f) + m[p.row + ((a + 1) & 255)] * f;
          colour(D, p, v);
        }
        g.putImageData(im, 0, 0);
      };
    }
    const sun = globe('.sun', fire, (D, p, v) => { const core = Math.pow(p.z, 2.2), o = p.o; D[o] = 255; D[o + 1] = 140 + 88 * p.z + 30 * core + v * .8; D[o + 2] = 30 + 50 * p.z + 140 * core + v; });
    const moon = globe('.moon', rock, (D, p, v) => { const o = p.o, c = v * p.k; D[o] = c; D[o + 1] = c * 1.005; D[o + 2] = c * 1.04 + 14 * (1 - p.k); });
    sun(0); moon(0);
    // One turn of the moon takes about 40 seconds, the sun about 30.
    setInterval(() => {
      if (document.hidden || !motion() || tog.classList.contains('away')) return;
      const t = performance.now() / 1000;
      if (isLight()) sun(t * W / 30); else moon(t * W / 40);
    }, 66);
  })();

  // ---- shadows of the cards on the page ----

  const cast = (() => {
    const cards = [...document.querySelectorAll('.cmd,pre,.pick button,.acts button,.shots img')];
    const seen = new Map();
    const blue = [40, 72, 130, .26], warm = [150, 62, 18, .36], dark = [2, 6, 20, .5];
    const mix = (a, b, t) => a.map((x, i) => x + (b[i] - x) * t);
    let queued = false;
    function go() {
      queued = false;
      const l = lamp(), k = night(), low = clamp(l.y / innerHeight);
      // Evening is long and warm, noon short and blue, the moon faint.
      const len = (1 - k) * (18 + 34 * low) + k * 6;
      const c = mix(mix(blue, warm, smooth(.25, .8, low)), dark, k);
      root.style.setProperty('--shade', `rgba(${c[0] | 0},${c[1] | 0},${c[2] | 0},${c[3].toFixed(2)})`);
      const rects = cards.map(e => e.getBoundingClientRect());
      cards.forEach((e, i) => {
        const r = rects[i], dx = r.left + r.width / 2 - l.x, dy = r.top + r.height / 2 - l.y, n = Math.hypot(dx, dy) || 1;
        const sx = Math.round(dx / n * len) + 'px', sy = Math.round(dy / n * len) + 'px', was = seen.get(e);
        if (!was || was[0] !== sx || was[1] !== sy) { e.style.setProperty('--sx', sx); e.style.setProperty('--sy', sy); seen.set(e, [sx, sy]); }
      });
    }
    const later = () => { if (!queued) { queued = true; requestAnimationFrame(go); } };
    for (const name of ['scroll', 'resize', 'tdlamp', 'tdsky']) addEventListener(name, later, {passive: true});
    go();
  })();

  // ---- the button: sunset and moonrise ----

  // Both themes' colours, read once, so a sunset can blend between them frame by frame.
  const BG = ['space', 'glass', 'thumb', 'grain'], FG = ['white', 'mist', 'mark', 'line', 'edge'];
  const rgba = v => {
    if (v[0] === '#') {
      v = v.slice(1);
      if (v.length < 5) v = v.replace(/./g, '$&$&');
      const m = v.match(/../g).map(x => parseInt(x, 16));
      return [m[0], m[1], m[2], m.length > 3 ? m[3] / 255 : 1];
    }
    const m = v.match(/[\d.]+/g).map(Number);
    return [m[0], m[1], m[2], m.length > 3 ? m[3] : 1];
  };
  function palette(theme) {
    const was = root.dataset.theme;
    root.dataset.theme = theme;
    const cs = getComputedStyle(root), o = {};
    for (const k of BG.concat(FG)) { const v = cs.getPropertyValue('--' + k).trim(); o[k] = k === 'grain' ? [+v] : rgba(v); }
    root.dataset.theme = was;
    return o;
  }
  const name = () => {
    const t = isLight() ? 'Switch to night' : 'Switch to day';
    tog.setAttribute('aria-label', t); tog.title = t;
  };
  const apply = theme => {
    root.dataset.theme = theme;
    try { localStorage.theme = theme; } catch {}
    name();
  };
  name();

  const bend = (a, c, d, t) => (1 - t) * (1 - t) * a + 2 * (1 - t) * t * c + t * t * d;
  let turning = false;
  tog.addEventListener('click', () => {
    if (turning) return;
    const from = isLight() ? 'light' : 'dark', to = from === 'light' ? 'dark' : 'light';
    if (!motion()) { apply(to); changed(); return; }
    turning = true;
    const day = palette('light'), dark = palette('dark');
    const b = tog.getBoundingClientRect(), hx = b.left + b.width / 2, hy = b.top + b.height / 2, W = innerWidth, H = innerHeight;
    const dusk = document.createElement('div'), orb = document.createElement('canvas'), g = orb.getContext('2d');
    const cloudBox = document.querySelector('.daysky'), starBox = document.querySelector('canvas.stars');
    let start = 0, risen = false;
    dusk.className = 'dusk ' + (from === 'dark' ? 'rise' : 'set');
    orb.width = orb.height = 96;
    const body = theme => {
      orb.className = 'orbit ' + (theme === 'light' ? 'sun' : 'moon');
      g.clearRect(0, 0, 96, 96);
      g.drawImage(tog.querySelector(theme === 'light' ? '.sun' : '.moon'), 0, 0);
    };
    // Everything that differs between day and night follows k. Backgrounds move first and longest, the words later and quicker.
    function sky(k) {
      const bg = smooth(.02, .8, k), fg = smooth(.2, .46, k);
      BG.concat(FG).forEach((key, i) => {
        const t = i < BG.length ? bg : fg, a = day[key], z = dark[key], v = a.map((x, j) => x + (z[j] - x) * t);
        root.style.setProperty('--' + key, key === 'grain' ? v[0] : `rgba(${Math.round(v[0])},${Math.round(v[1])},${Math.round(v[2])},${v[3].toFixed(3)})`);
      });
      cloudBox.style.display = 'block'; cloudBox.style.opacity = 1 - smooth(0, .65, k);
      starBox.style.display = 'block'; starBox.style.opacity = smooth(.35, 1, k);
      dusk.style.opacity = Math.pow(Math.max(0, Math.sin(Math.PI * k)), .9) * .92;
      window.tdNight = k;
      const want = k > .32 ? 'dark' : 'light';
      if (root.dataset.theme !== want) apply(want);
      changed();
    }
    body(from);
    // The dusk colours sit under the 3D picture, so it stays in view through the change.
    document.body.insertBefore(dusk, document.getElementById('sky'));
    document.body.appendChild(orb);
    tog.classList.add('away');
    (function step(now) {
      start = start || now;
      const t = clamp((now - start) / 3600), first = t < .5, u = first ? t * 2 : (t - .5) * 2, p = t * t * (3 - 2 * t);
      let e, x, y;
      sky(from === 'light' ? p : 1 - p);
      if (first) { e = u * u * (1.6 - .6 * u); x = bend(hx, W * .4, W * .1, e); y = bend(hy, hy, H + 90, e); }
      else {
        if (!risen) { risen = true; body(to); }
        e = 1 - Math.pow(1 - u, 2.2); x = bend(W * .9, W * 1.01, hx, e); y = bend(H + 90, H * .2, hy, e);
      }
      // Low in the sky a sun or moon looks bigger and redder.
      const low = clamp((y - H * .3) / (H * .7));
      orb.style.transform = `translate(${x - 16}px,${y - 16}px) scale(${1 + low * 1.5})`;
      orb.style.filter = low ? `sepia(${low * .75}) saturate(${1 + low * 1.8}) hue-rotate(${-18 * low}deg) brightness(${1 - low * .12})` : 'none';
      window.tdLamp = {x, y};
      dispatchEvent(new Event('tdlamp'));
      if (t < 1) return requestAnimationFrame(step);
      for (const k of BG.concat(FG)) root.style.removeProperty('--' + k);
      for (const e2 of [cloudBox, starBox]) { e2.style.opacity = ''; e2.style.display = ''; }
      apply(to);
      dusk.remove(); orb.remove(); tog.classList.remove('away');
      window.tdLamp = window.tdNight = null;
      dispatchEvent(new Event('tdlamp')); changed();
      turning = false;
    })(performance.now());
  });

  // ---- the motion button, which works with or without the 3D picture ----

  const still = document.getElementById('still');
  const say = () => { still.textContent = motion() ? 'Pause motion' : 'Play motion'; };
  still.onclick = () => {
    window.tdMotion = !window.tdMotion;
    try { localStorage.setItem('td-motion', window.tdMotion ? 'on' : 'off'); } catch {}
    say();
    dispatchEvent(new Event('motion'));
  };
  say();
  still.hidden = false;

  // If the 3D picture cannot start, the page carries on without it.
  addEventListener('nogl', () => { root.classList.remove('gl'); document.getElementById('sky').replaceChildren(); });
  if (root.classList.contains('gl')) {
    import('./picture.js?v=8').catch(e => { console.warn('The 3D picture could not start', e); dispatchEvent(new Event('nogl')); });
  }
})();

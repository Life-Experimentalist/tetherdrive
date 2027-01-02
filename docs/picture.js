// The picture behind the page: this PC at the back, the machines it reaches in a row in
// front (a server, a Pi, a phone...), and the two routes between them, laid out on a floor.
// Every few seconds one of the machines is swapped for another kind. The camera moves as you
// scroll; the drives' state comes from the page as "drive" events, and a "machine" event
// asks for one kind to be shown. This file answers with an "onscreen" event listing them.
// The stars, clouds and the sun or moon are drawn by sky.js. This file only takes its
// light from them: the shadows fall away from wherever the sun or moon is on the screen,
// long and warm in the evening, short and blue at noon, faint under the moon.
// If it cannot start, sky.js removes it and the page carries on without a picture.
import * as THREE from 'three';

const sky = document.getElementById('sky');
const renderer = new THREE.WebGLRenderer({antialias: true, alpha: true, powerPreference: 'low-power'});
renderer.setPixelRatio(Math.min(devicePixelRatio, innerWidth <= 900 ? 1.5 : 2));
renderer.shadowMap.enabled = true;
renderer.shadowMap.type = THREE.PCFShadowMap;
renderer.domElement.addEventListener('webglcontextlost', e => { e.preventDefault(); dead = true; playing = false; dispatchEvent(new Event('nogl')); });
sky.append(renderer.domElement);

const scene = new THREE.Scene();
const camera = new THREE.PerspectiveCamera(28, 1, .1, 600);
const YELLOW = 0xffd400, MIST = 0xb6c6d6, GREEN = 0x3dd68c;

const ambient = new THREE.HemisphereLight(0xeaf3ff, 0x687b90, 1.5);
scene.add(ambient);
// The one light that casts shadows: the sun by day, the moon at night.
const sun = new THREE.DirectionalLight(0xfff1d8, 2);
sun.castShadow = true;
sun.shadow.mapSize.setScalar(innerWidth <= 900 ? 1024 : 2048);
Object.assign(sun.shadow.camera, {left: -8, right: 8, top: 6, bottom: -6, near: 1, far: 50});
sun.shadow.bias = -.0005;
sun.shadow.normalBias = .03;
sun.target.position.set(0, .4, -.4);
scene.add(sun, sun.target);

// ---- drawing on canvases, for textures ----

const light = () => document.documentElement.dataset.theme === 'light';
const font = (weight, size) => `${weight} ${size}px Archivo, "Segoe UI", sans-serif`;
const redraws = [];
function surface(w, h, draw) {
  const c = document.createElement('canvas');
  c.width = w; c.height = h;
  const g = c.getContext('2d');
  const map = new THREE.CanvasTexture(c);
  map.colorSpace = THREE.SRGBColorSpace;
  map.anisotropy = 8;
  const paint = () => { g.clearRect(0, 0, w, h); draw(g, w, h); map.needsUpdate = true; };
  paint();
  redraws.push(paint);
  return {map, paint};
}
function round(g, x, y, w, h, r) { g.beginPath(); g.roundRect(x, y, w, h, r); }

// ---- glows ----

const glow = surface(128, 128, g => {
  const r = g.createRadialGradient(64, 64, 0, 64, 64, 64);
  r.addColorStop(0, '#ffffffff'); r.addColorStop(.25, '#ffffff77'); r.addColorStop(1, '#ffffff00');
  g.fillStyle = r; g.fillRect(0, 0, 128, 128);
}).map;
const sprite = (color, size, opacity = 1) => {
  const s = new THREE.Sprite(new THREE.SpriteMaterial({map: glow, color, opacity, transparent: true, depthWrite: false, blending: THREE.AdditiveBlending}));
  s.scale.setScalar(size);
  return s;
};

const plates = [], labels = [];

// ---- building blocks ----

const solid = color => new THREE.MeshStandardMaterial({color, roughness: .5, metalness: .05});

function outline(w, h, r) {
  const s = new THREE.Shape(), x = -w / 2, y = -h / 2;
  s.moveTo(x + r, y);
  s.lineTo(x + w - r, y); s.absarc(x + w - r, y + r, r, -Math.PI / 2, 0);
  s.lineTo(x + w, y + h - r); s.absarc(x + w - r, y + h - r, r, 0, Math.PI / 2);
  s.lineTo(x + r, y + h); s.absarc(x + r, y + h - r, r, Math.PI / 2, Math.PI);
  s.lineTo(x, y + r); s.absarc(x + r, y + r, r, Math.PI, Math.PI * 1.5);
  return s;
}
// A slab with rounded corners, w by h seen from the front, d deep.
// The edges are rounded a little, so they catch the light.
function slab(w, h, d, r, material) {
  const b = Math.min(.015, d / 3, r / 2);
  const geo = new THREE.ExtrudeGeometry(outline(w - 2 * b, h - 2 * b, Math.max(r - b, .005)), {depth: d - 2 * b, bevelEnabled: true, bevelSize: b, bevelThickness: b, bevelSegments: 2, curveSegments: 8});
  geo.translate(0, 0, -(d - 2 * b) / 2);
  const mesh = new THREE.Mesh(geo, material);
  mesh.castShadow = mesh.receiveShadow = true;
  return mesh;
}
// A flat zone on the floor with a thin edge, one for each end of the diagram.
function plate(x, w, d, z = 0) {
  const shape = outline(w, d, .22);
  const fill = new THREE.Mesh(new THREE.ShapeGeometry(shape, 8), new THREE.MeshBasicMaterial({color: 0x13283a, transparent: true, opacity: .55, depthWrite: false}));
  const edge = new THREE.LineLoop(new THREE.BufferGeometry().setFromPoints(shape.getPoints(8)), new THREE.LineBasicMaterial({color: MIST, transparent: true, opacity: .4}));
  plates.push([fill.material, edge.material]);
  for (const part of [fill, edge]) { part.rotation.x = -Math.PI / 2; part.position.set(x, 0, z); scene.add(part); }
  return [fill, edge];
}
// A name that always faces the reader.
function label(text, height = .36, mark = false) {
  const say = typeof text === 'function' ? text : () => text;
  const art = surface(640, 96, g => {
    g.font = font(700, 48); g.textAlign = 'center'; g.textBaseline = 'middle';
    g.shadowColor = light() ? '#eef3f8' : '#080d14'; g.shadowBlur = 14;
    g.fillStyle = mark ? (light() ? '#8a6100' : '#ffd400') : (light() ? '#0c1621' : '#ffffff'); g.fillText(say(), 320, 50, 600); g.fillText(say(), 320, 50, 600);
  });
  const s = new THREE.Sprite(new THREE.SpriteMaterial({map: art.map, transparent: true, depthWrite: false, depthTest: false}));
  s.scale.set(height * 640 / 96, height, 1);
  s.renderOrder = 2;
  scene.add(s);
  labels.push(art);
  s.userData.art = art;
  return s;
}

// ---- shadows ----

// A floor that shows nothing but the shadows, and fades out before its edge.
const floor = new THREE.Mesh(new THREE.PlaneGeometry(18, 12), new THREE.ShadowMaterial({color: 0x16264e, opacity: .5, transparent: true, depthWrite: false}));
floor.material.onBeforeCompile = shader => {
  shader.vertexShader = shader.vertexShader.replace('#include <common>', '#include <common>\nvarying vec3 vFloor;').replace('#include <begin_vertex>', '#include <begin_vertex>\nvFloor = position;');
  shader.fragmentShader = shader.fragmentShader.replace('#include <common>', '#include <common>\nvarying vec3 vFloor;')
    .replace('#include <fog_fragment>', '#include <fog_fragment>\ngl_FragColor.a *= 1.0 - smoothstep(5.0, 8.0, length(vec2(vFloor.x * .8, vFloor.y * 1.25)));');
};
floor.rotation.x = -Math.PI / 2;
floor.position.set(0, .003, -.4);
floor.receiveShadow = true;
floor.renderOrder = 1;
scene.add(floor);
// A soft dark patch under each machine, so nothing looks like it floats even when the light is faint.
const patches = [];
function patch(w, d) {
  const m = new THREE.Mesh(new THREE.PlaneGeometry(w, d), new THREE.MeshBasicMaterial({map: glow, color: 0x0c1226, transparent: true, opacity: .34, depthWrite: false}));
  m.rotation.x = -Math.PI / 2;
  m.renderOrder = 1;
  scene.add(m);
  patches.push(m);
  return m;
}

// ---- this PC, at the back ----

// The kinds of machine the page lists. Each has a name, a drive letter, what "on the ..."
// reads as, and a glyph (SVG path data, 24 by 24).
const MACHINES = window.MACHINES;
const kind = id => MACHINES.find(m => m.id === id);
// A glyph drawn in a square of size px at x, y.
function glyph(g, d, x, y, size, colour, width = 1.8) {
  g.save();
  g.translate(x, y); g.scale(size / 24, size / 24);
  g.strokeStyle = colour; g.lineWidth = width; g.lineCap = g.lineJoin = 'round';
  g.stroke(new Path2D(d));
  g.restore();
}

let link = document.body.dataset.link;
const stateColour = () => link === 'wifi' || link === 'vpn' ? '#3dd68c' : '#ffd400';

// This PC stands at the back, the machines it reaches in a row in front, the routes between.
// A wide screen has room for three machines, a phone for two.
const PC_Z = -2.9, ROW_Z = 2, HUB_Z = .35, RUN = [-1.4, -.3];
const ROWS = {3: [-2.9, 0, 2.9], 2: [-1.6, 1.6]};
const slots = [];
const fills = {server: .34, pi: .61, nas: .78, laptop: .45, phone: .27, esp32: .08};

plate(0, 2.7, 2.3, PC_Z);
patch(3.4, 2.8).position.set(0, .006, PC_Z - .05);
const pc = new THREE.Group();
// The drives in This PC: the local disk, then one for each machine in the picture.
const screenArt = surface(640, 420, g => {
  g.fillStyle = '#0f1b28'; g.fillRect(0, 0, 640, 420);
  g.fillStyle = '#fff'; g.font = font(750, 34); g.fillText('This PC', 30, 48);
  const drive = (y, name, note, fill, colour, mark) => {
    g.fillStyle = '#ffffff14'; round(g, 24, y, 592, 78, 12); g.fill();
    g.fillStyle = colour; round(g, 40, y + 13, 52, 52, 10); g.fill();
    if (mark) glyph(g, mark, 46, y + 19, 40, '#080d14', 2);
    g.fillStyle = '#fff'; g.font = font(700, 27); g.fillText(name, 108, y + 32, 490);
    g.fillStyle = '#ffffff30'; g.fillRect(108, y + 42, 488, 10);
    g.fillStyle = colour; g.fillRect(108, y + 42, 488 * fill, 10);
    g.fillStyle = '#b6c6d6'; g.font = font(500, 21); g.fillText(note, 108, y + 70, 490);
  };
  drive(68, 'Local Disk (C:)', 'On this computer', .58, '#4cc2ff');
  const gone = link === 'gone';
  slots.filter(s => s.active && s.id).forEach((s, i) => {
    const m = kind(s.id);
    drive(154 + i * 86, `${m.name}${gone ? ' (disconnected)' : ''} (${m.letter}:)`,
      {wifi: `On ${m.on}, over home Wi-Fi`, vpn: `On ${m.on}, over the VPN`, wait: 'Not answering', back: 'Connecting...', gone: 'Saving is refused'}[link],
      gone ? 0 : fills[m.id], stateColour(), m.glyph);
  });
});
const monitor = slab(2.3, 1.56, .12, .09, solid(0x2c435a));
monitor.position.y = 1.2;
const screen = new THREE.Mesh(new THREE.PlaneGeometry(2.16, 1.42), new THREE.MeshBasicMaterial({map: screenArt.map}));
screen.position.set(0, 1.2, .065);
const neck = slab(.26, .42, .08, .03, solid(0x52708c));
neck.position.set(0, .24, -.04);
const foot = slab(.9, .55, .07, .1, solid(0x52708c));
foot.rotation.x = -Math.PI / 2;
foot.position.set(0, .04, 0);
pc.add(monitor, screen, neck, foot);
pc.position.set(0, 0, PC_Z);
scene.add(pc);

// ---- the other machines: a small model of each kind ----

const models = {};
const SILVER = 0xb6c6d6, BODY = 0x2c435a, PLINTH = 0x22384e, BOARD = 0x1d7a5c, BLACK = 0x0b0f14;
// A slab lying on the floor: w wide, d deep, h high, its middle at x, y, z.
function flat(w, d, h, r, colour, x, y, z) {
  const m = slab(w, d, h, r, solid(colour));
  m.rotation.x = -Math.PI / 2;
  m.position.set(x, y, z);
  return m;
}
// A slab standing up: w wide, h high, d deep.
function upright(w, h, d, r, colour, x, y, z) {
  const m = slab(w, h, d, r, solid(colour));
  m.position.set(x, y, z);
  return m;
}
// The light that shows the drive's state, flat on a board or facing front.
function lamp(group, lights, x, y, z, onTop = false) {
  const led = new THREE.Mesh(new THREE.CircleGeometry(.055, 24), new THREE.MeshBasicMaterial({color: GREEN}));
  const halo = sprite(GREEN, .36, .8);
  led.position.set(x, y, z);
  halo.position.set(x, y + (onTop ? .06 : 0), z + (onTop ? 0 : .035));
  if (onTop) led.rotation.x = -Math.PI / 2;
  lights.push([led, halo]);
  group.add(led, halo);
}
function build(id, make) {
  const group = new THREE.Group(), lights = [];
  make(group, lights);
  group.visible = false;
  scene.add(group);
  models[id] = {group, lights};
}
const pins = (group, count, gap, x, y, z) => {
  const pin = new THREE.BoxGeometry(.03, .09, .03), gold = solid(0xe0a400);
  for (let i = 0; i < count; i++) { const p = new THREE.Mesh(pin, gold); p.castShadow = true; p.position.set(x + i * gap, y, z); group.add(p); }
};

build('server', (g, lights) => {
  for (let i = 0; i < 3; i++) {
    const unit = upright(1.6, .44, .95, .07, BODY, 0, .28 + i * .52, 0);
    g.add(unit);
    for (let j = 0; j < 5; j++) g.add(upright(.07, .24, .02, .03, 0x0b0f45, -.6 + j * .14, unit.position.y, .49));
    lamp(g, lights, .56, unit.position.y, .485);
  }
});

// The Raspberry Pi, or any small board like it.
build('pi', (g, lights) => {
  g.add(flat(2.05, 1.5, .16, .14, PLINTH, 0, .08, 0));
  g.add(flat(1.75, 1.15, .07, .06, BOARD, 0, .195, 0));
  g.add(flat(.46, .46, .06, .03, BLACK, -.3, .26, -.02));
  g.add(flat(.3, .3, .05, .03, 0x52708c, .15, .255, .2));
  g.add(flat(1.05, .12, .08, .01, BLACK, -.18, .265, -.49));
  pins(g, 20, .05, -.66, .3, -.49);
  g.add(upright(.5, .3, .42, .03, SILVER, .62, .38, -.3), upright(.5, .3, .42, .03, SILVER, .62, .38, .22));
  lamp(g, lights, -.72, .235, .42, true);
});

build('nas', (g, lights) => {
  g.add(upright(1.35, 1.3, 1.05, .1, BODY, 0, .69, 0));
  for (let i = 0; i < 4; i++) {
    const x = -.48 + i * .32;
    g.add(upright(.26, .88, .03, .04, 0x0b0f45, x, .6, .535), upright(.14, .03, .02, .01, 0x52708c, x, .28, .55));
    lamp(g, lights, x, 1.18, .54);
  }
});

const keys = surface(512, 320, g => {
  g.fillStyle = '#1b2d40'; g.fillRect(0, 0, 512, 320);
  g.fillStyle = '#ffffff30';
  for (let r = 0; r < 5; r++) for (let c = 0; c < 13; c++) { round(g, 12 + c * 37.5, 14 + r * 40, 32, 33, 6); g.fill(); }
  round(g, 150, 226, 212, 78, 10); g.fillStyle = '#ffffff18'; g.fill();
});
const bars = surface(512, 320, g => {
  g.fillStyle = '#0f1b28'; g.fillRect(0, 0, 512, 320);
  g.fillStyle = '#b6c6d6';
  [[40, 70, 260], [40, 120, 340], [40, 170, 190]].forEach(([x, y, w]) => { round(g, x, y, w, 20, 10); g.fill(); });
  g.fillStyle = '#ffd400'; g.fillRect(40, 220, 28, 22);
});
// A laptop stands for a Linux, macOS or Windows computer.
build('laptop', (g, lights) => {
  g.add(flat(1.9, 1.3, .07, .08, BODY, 0, .055, .1));
  const board = new THREE.Mesh(new THREE.PlaneGeometry(1.62, 1.01), new THREE.MeshBasicMaterial({map: keys.map, transparent: true}));
  board.rotation.x = -Math.PI / 2;
  board.position.set(0, .095, .2);
  g.add(board);
  const lid = new THREE.Group();
  lid.position.set(0, .09, -.52);
  lid.rotation.x = -.2;
  const screen = new THREE.Mesh(new THREE.PlaneGeometry(1.74, 1.09), new THREE.MeshBasicMaterial({map: bars.map}));
  screen.position.set(0, .63, .032);
  lid.add(upright(1.9, 1.24, .06, .08, BODY, 0, .63, 0), screen);
  g.add(lid);
  lamp(g, lights, -.8, .096, .66, true);
});

const termux = surface(400, 810, g => {
  g.fillStyle = '#0b1219'; g.fillRect(0, 0, 400, 810);
  g.font = '600 27px "Cascadia Mono", Consolas, monospace'; g.textBaseline = 'middle';
  [['$ pkg install openssh', '#b6c6d6'], ['$ sshd', '#b6c6d6'], ['$ _', '#ffd400']].forEach(([t, c], i) => {
    g.fillStyle = c; g.fillText(t, 26, 120 + i * 52, 350);
  });
});
// Android, through the Termux app.
build('phone', (g, lights) => {
  g.add(flat(1.1, .8, .1, .1, PLINTH, 0, .05, .1));
  const phone = new THREE.Group();
  phone.position.set(0, .1, 0);
  phone.rotation.x = -.16;
  const screen = new THREE.Mesh(new THREE.PlaneGeometry(.74, 1.5), new THREE.MeshBasicMaterial({map: termux.map}));
  screen.position.set(0, .85, .056);
  phone.add(upright(.86, 1.65, .1, .15, BODY, 0, .85, 0), screen);
  g.add(phone);
  lamp(phone, lights, 0, 1.56, .06);
});

// A bare development board: the module under its metal can, pin rows, a USB socket.
build('esp32', (g, lights) => {
  g.add(flat(2.1, 1.1, .14, .12, PLINTH, 0, .07, 0));
  g.add(flat(1.9, .8, .05, .05, 0x0f1720, 0, .165, 0));
  g.add(flat(.6, .5, .08, .02, SILVER, -.3, .23, 0), flat(.3, .6, .015, .02, 0x2c435a, -.78, .198, 0));
  pins(g, 15, .09, -.5, .24, -.33);
  pins(g, 15, .09, -.5, .24, .33);
  g.add(flat(.24, .3, .09, .02, SILVER, .84, .23, 0), flat(.13, .13, .06, .02, SILVER, .5, .22, -.12), flat(.13, .13, .06, .02, SILVER, .5, .22, .12));
  lamp(g, lights, .25, .195, .1, true);
});


// ---- the row of machines, and the swapping ----

let BASE = .95;
const OUT = .45, IN = .8, SET = ['pi', 'server', 'laptop'];
const p = (x, z) => new THREE.Vector3(x, .07, z);
// A path through corners, the corners rounded.
function rounded(corners, r = .3) {
  const path = new THREE.CurvePath();
  let from = corners[0];
  for (let i = 1; i < corners.length - 1; i++) {
    const at = corners[i];
    const into = at.clone().add(corners[i - 1].clone().sub(at).setLength(r));
    const out = at.clone().add(corners[i + 1].clone().sub(at).setLength(r));
    path.add(new THREE.LineCurve3(from, into));
    path.add(new THREE.QuadraticBezierCurve3(into, at, out));
    from = out;
  }
  path.add(new THREE.LineCurve3(from, corners.at(-1)));
  return path;
}
const branchMat = new THREE.MeshBasicMaterial({color: YELLOW, transparent: true});
const hub = new THREE.Mesh(new THREE.SphereGeometry(.09, 16, 16), branchMat);
hub.position.copy(p(0, HUB_Z));
scene.add(hub);

for (let i = 0; i < 3; i++) {
  const slot = {i, id: null, active: false, x: 0, swap: null, since: 0, ping: -9, curve: null};
  slot.plate = plate(0, 2.4, 2, ROW_Z);
  slot.patch = patch(3.2, 2.6);
  slot.tag = label(() => slot.id ? `${kind(slot.id).name} (${kind(slot.id).letter}:)` : '');
  slot.flash = sprite(YELLOW, 3.4, 0);
  slot.flash.renderOrder = 1;
  slot.branch = new THREE.Mesh(new THREE.BufferGeometry(), branchMat);
  slot.spark = sprite(0xfff6c8, .3);
  scene.add(slot.flash, slot.branch, slot.spark);
  slots.push(slot);
}

// A slot stands somewhere in the row, and is wired to the hub.
function place(slot, x) {
  slot.x = x;
  for (const part of slot.plate) part.position.set(x, 0, ROW_Z);
  slot.patch.position.set(x, .006, ROW_Z - .05);
  slot.tag.position.set(x, .05, ROW_Z + 1.3);
  slot.flash.position.set(x, .35, ROW_Z);
  slot.curve = rounded(x === 0 ? [p(0, HUB_Z), p(0, ROW_Z - 1.05)] : [p(0, HUB_Z), p(x, HUB_Z), p(x, ROW_Z - 1.05)]);
  slot.branch.geometry.dispose();
  slot.branch.geometry = new THREE.TubeGeometry(new THREE.CatmullRomCurve3(slot.curve.getSpacedPoints(60), false, 'centripetal'), 90, .034, 8);
}
const yawOf = slot => -slot.x * .03;
// The model of the machine in the slot, standing still.
function seat(slot) {
  const g = models[slot.id].group;
  g.visible = true;
  g.position.set(slot.x, 0, ROW_Z - .1);
  g.rotation.y = yawOf(slot);
  g.scale.setScalar(BASE);
}
const unseat = id => { models[id].group.visible = false; };

const fileArts = [];
const shown = () => slots.filter(s => s.active).map(s => s.swap ? s.swap.id : s.id);
// The kinds that are in no slot, and not on their way into one.
const pool = () => MACHINES.map(m => m.id).filter(id => !slots.some(s => s.active && (s.id === id || (s.swap && s.swap.id === id))));
const announce = () => dispatchEvent(new CustomEvent('onscreen', {detail: shown()}));
// What is drawn with the drive letters is drawn again, and the page told what is in the picture.
function changed() {
  screenArt.paint();
  for (const art of fileArts) art.paint();
  announce();
}
function arrive(slot, id) {
  if (slot.id) unseat(slot.id);
  slot.id = id;
  slot.since = time;
  seat(slot);
  slot.tag.userData.art.paint();
  changed();
}
// Swap the machine in a slot: turn out and shrink, then the next drops in with a turn. Still, it just changes.
function send(slot, id) {
  if (!playing) { slot.swap = null; arrive(slot, id); return; }
  slot.swap = {id, start: time, done: false};
  announce();
}
function settle(slot) {
  const sw = slot.swap;
  if (!sw) return;
  slot.swap = null;
  if (!sw.done) arrive(slot, sw.id);
  seat(slot);
  slot.tag.material.opacity = 1;
  slot.flash.material.opacity = 0;
}
const back = v => 1 + 2.2 * Math.pow(v - 1, 3) + 1.2 * Math.pow(v - 1, 2);
function stage(slot) {
  const sw = slot.swap, yaw = yawOf(slot), q = (time - slot.ping) / .9;
  if (!sw) { slot.flash.material.opacity = q >= 0 && q < 1 ? .6 * Math.sin(q * Math.PI) : 0; return; }
  const t = time - sw.start;
  if (t < OUT) {
    const u = t / OUT, g = models[slot.id].group;
    g.scale.setScalar(BASE * (1 - u * u)); g.rotation.y = yaw + u * u * 2.6; g.position.y = u * u * .9;
    slot.tag.material.opacity = 1 - u;
    return;
  }
  if (!sw.done) { sw.done = true; arrive(slot, sw.id); }
  const v = Math.min((t - OUT) / IN, 1), g = models[slot.id].group;
  g.scale.setScalar(BASE * Math.max(back(v), 0)); g.rotation.y = yaw - (1 - v) * (1 - v) * 2.6; g.position.y = Math.pow(1 - v, 3) * 1.5;
  slot.tag.material.opacity = v;
  slot.flash.material.opacity = .7 * Math.sin(v * Math.PI);
  if (v >= 1) settle(slot);
}

// Every few seconds, one slot at random gets a kind that is not on show.
let nextSwap = 4, holdUntil = 0, lastSlot = null, lastGone = null;
function roll() {
  const open = slots.filter(s => s.active && !s.swap);
  const ready = open.length > 1 ? open.filter(s => s !== lastSlot) : open;
  if (!ready.length) return;
  const slot = ready[Math.floor(Math.random() * ready.length)];
  const free = pool(), fresh = free.filter(id => id !== lastGone), list = fresh.length ? fresh : free;
  lastSlot = slot; lastGone = slot.id;
  send(slot, list[Math.floor(Math.random() * list.length)]);
}
// The page asks for a kind: it is brought in, or pointed out if it is there, and kept for a while.
addEventListener('machine', e => {
  const id = e.detail;
  holdUntil = time + 12;
  nextSwap = Math.max(nextSwap, holdUntil + 1);
  const at = slots.find(s => s.active && (s.swap ? s.swap.id : s.id) === id);
  if (at) { at.ping = time; if (!playing) draw(); return; }
  const open = slots.filter(s => s.active && !s.swap).sort((a, b) => a.since - b.since);
  if (!open.length || !kind(id)) return;
  send(open[0], id);
  draw();
});

// How many machines fit: all three on a wide screen, two on a phone.
let count = 0;
function fit() {
  const want = innerWidth <= 900 ? 2 : 3;
  if (want === count) return;
  count = want;
  // On a phone the two machines are drawn smaller, so the tall one does not hide a route's node.
  BASE = want === 2 ? .74 : .95;
  slots.forEach((slot, i) => {
    const on = i < want;
    if (slot.active && !on) { settle(slot); unseat(slot.id); slot.id = null; }
    slot.active = on;
    for (const o of [...slot.plate, slot.patch, slot.tag, slot.branch, slot.spark]) o.visible = on;
    if (!on) { slot.flash.material.opacity = 0; return; }
    place(slot, ROWS[want][i]);
    if (!slot.id) { const free = pool(); arrive(slot, free.includes(SET[i]) ? SET[i] : free[0]); }
    else seat(slot);
  });
  changed();
}

// ---- the routes: straight runs with rounded corners, through a node each ----

// From This PC, out to one side, along a run, back to the middle, to the hub the machines hang from.
const trace = ox => rounded([p(0, PC_Z + 1.15), p(0, RUN[0]), p(ox, RUN[0]), p(ox, RUN[1]), p(0, RUN[1]), p(0, HUB_Z)]);

function node(ox, name, icon) {
  const z = (RUN[0] + RUN[1]) / 2;
  const art = surface(256, 256, g => {
    g.fillStyle = '#0f1b28'; round(g, 4, 4, 248, 248, 52); g.fill();
    g.strokeStyle = '#b6c6d6'; g.lineWidth = 6; g.stroke();
    g.strokeStyle = g.fillStyle = '#fff'; g.lineWidth = 16; g.lineCap = 'round'; g.lineJoin = 'round';
    icon(g);
  });
  const body = slab(.74, .74, .14, .16, solid(0x22384e));
  body.rotation.x = -Math.PI / 2;
  body.position.set(ox, .07, z);
  const top = new THREE.Mesh(new THREE.PlaneGeometry(.74, .74), new THREE.MeshBasicMaterial({map: art.map, transparent: true}));
  top.rotation.x = -Math.PI / 2;
  top.position.set(ox, .145, z);
  scene.add(body, top);
  const tag = label(name, .32);
  tag.position.set(ox, .55, z - .42);
  return tag;
}

const wifiIcon = g => {
  for (const r of [34, 70, 106]) { g.beginPath(); g.arc(128, 182, r, Math.PI * 1.25, Math.PI * 1.75); g.stroke(); }
  g.beginPath(); g.arc(128, 182, 11, 0, Math.PI * 2); g.fill();
};
const vpnIcon = g => {
  g.beginPath(); g.moveTo(128, 56); g.lineTo(190, 80); g.lineTo(190, 128);
  g.bezierCurveTo(190, 170, 160, 192, 128, 204); g.bezierCurveTo(96, 192, 66, 170, 66, 128);
  g.lineTo(66, 80); g.closePath(); g.stroke();
  g.beginPath(); g.moveTo(100, 128); g.lineTo(122, 150); g.lineTo(160, 108); g.stroke();
};

function route(ox, name, icon) {
  const curve = trace(ox);
  const line = new THREE.Line(new THREE.BufferGeometry().setFromPoints(curve.getSpacedPoints(240)),
    new THREE.LineDashedMaterial({color: MIST, dashSize: .1, gapSize: .1, transparent: true, opacity: .45}));
  line.computeLineDistances();
  const material = new THREE.MeshBasicMaterial({color: YELLOW, transparent: true});
  const halves = [new THREE.Mesh(new THREE.BufferGeometry(), material), new THREE.Mesh(new THREE.BufferGeometry(), material)];
  const ends = [0, 1].map(() => new THREE.Mesh(new THREE.SphereGeometry(.075, 16, 16), material));
  const pulses = Array.from({length: 5}, () => sprite(0xfff6c8, .3));
  scene.add(line, ...halves, ...ends, ...pulses);
  return {curve, line, material, halves, ends, pulses, tag: node(ox, name, icon), on: 0, split: -1};
}
const routes = {wifi: route(-1.35, 'Home Wi-Fi', wifiIcon), vpn: route(1.35, 'VPN', vpnIcon)};

// A cut route stops short on both sides of the middle.
function tube(r, split) {
  if (Math.abs(r.split - split) < .004) return;
  r.split = split;
  r.halves.forEach((mesh, side) => {
    const end = .5 - split * .14;
    const points = [];
    for (let i = 0; i <= 90; i++) {
      const u = i / 90 * end;
      points.push(r.curve.getPointAt(side ? 1 - u : u));
    }
    r.ends[side].position.copy(points.at(-1));
    mesh.geometry.dispose();
    mesh.geometry = new THREE.TubeGeometry(new THREE.CatmullRomCurve3(points, false, 'centripetal'), 120, .034, 10);
  });
}

// ---- what travels over them while you read about paths ----

// The letter on each name is one of the drives in the picture.
const letterOf = i => { const on = slots.filter(s => s.active && s.id); return on.length ? kind(on[i % on.length].id).letter : 'S'; };
const files = ['projects\\api', 'films\\holiday.mkv', 'photos', 'shared\\report.pdf'].map((path, i) => {
  const art = surface(640, 96, g => {
    const name = `${letterOf(i)}:\\${path}`;
    g.font = '700 40px "Cascadia Mono", Consolas, monospace';
    const w = g.measureText(name).width + 48;
    g.fillStyle = '#ffd400'; round(g, 320 - w / 2, 14, w, 68, 14); g.fill();
    g.fillStyle = '#080d14'; g.textAlign = 'center'; g.textBaseline = 'middle'; g.fillText(name, 320, 50);
  });
  const s = new THREE.Sprite(new THREE.SpriteMaterial({map: art.map, transparent: true, depthWrite: false, depthTest: false}));
  s.scale.set(2.2, .33, 1);
  s.renderOrder = 3;
  scene.add(s);
  fileArts.push(art);
  return s;
});

// ---- camera: one place for each part of the page ----

// yaw and pitch turn around the diagram, reach scales the distance, look is what is centred.
const shotList = {
  hero:   {yaw: 0,    pitch: .52, reach: .86,  look: [0, .4, -.2], dim: 1,   files: 0, x: 0,    y: .185},
  paths:  {yaw: .24,  pitch: .46, reach: .98,  look: [0, .4, -.2], dim: 1,   files: 1, x: -.21, y: 0},
  routes: {yaw: 0,    pitch: .95, reach: 1.02, look: [0, .2, -.2], dim: 1,   files: 0, x: -.21, y: 0},
  away:   {yaw: -.24, pitch: .44, reach: .98,  look: [0, .4, -.2], dim: 1,   files: 0, x: -.21, y: 0},
  machines: {yaw: -.12, pitch: .5, reach: 1.04, look: [0, .4, -.2], dim: 1, files: 0, x: -.21, y: 0},
  far:    {yaw: .1,   pitch: .75, reach: 1.7,  look: [0, 0, 0],    dim: 0,   files: 0, x: -.21, y: 0}
};
const sections = [...document.querySelectorAll('[data-shot]')];
const shot = {yaw: 0, pitch: 0, reach: 1, look: new THREE.Vector3(), dim: 1, files: 0, x: 0, y: 0};
const aim = {yaw: 0, pitch: 0, reach: 1, look: new THREE.Vector3(), dim: 1, files: 0, x: 0, y: 0};

function scrolled() {
  const mid = scrollY + innerHeight / 2;
  const centres = sections.map(s => s.offsetTop + Math.min(s.offsetHeight, innerHeight) / 2);
  let i = 0;
  while (i < centres.length - 2 && mid > centres[i + 1]) i++;
  let k = THREE.MathUtils.clamp((mid - centres[i]) / (centres[i + 1] - centres[i]), 0, 1);
  k = k * k * (3 - 2 * k);
  const a = shotList[sections[i].dataset.shot], b = shotList[sections[i + 1].dataset.shot];
  for (const key of ['yaw', 'pitch', 'reach', 'dim', 'files', 'x', 'y']) aim[key] = THREE.MathUtils.lerp(a[key], b[key], k);
  aim.look.fromArray(a.look).lerp(new THREE.Vector3().fromArray(b.look), k);
  // Where the first screen is taller than the window, its picture scrolls with it, so the buttons stay under it.
  if (i === 0 && innerWidth > 900 && innerHeight <= 1000) aim.y -= scrollY / innerHeight * (1 - k);
}

let width = 0, height = 0, distance = 20;
function resize() {
  fit();
  width = sky.clientWidth; height = sky.clientHeight;
  renderer.setSize(width, height, false);
  camera.aspect = width / height;
  const narrow = innerWidth <= 900;
  const b = document.getElementById('theme').getBoundingClientRect();
  home = {x: b.left + b.width / 2, y: b.top + b.height / 2};
  // On a wide screen the picture sits under or beside the text, on a phone above it.
  const share = narrow ? 1 : .55;
  const tan = Math.tan(THREE.MathUtils.degToRad(camera.fov / 2));
  distance = Math.max((narrow ? 6.8 : 9.4) / (2 * tan * camera.aspect * share), narrow ? 5 / (2 * tan * .42) : 8.2 / (2 * tan));
  // On a wide, short screen the words reach far down: the first picture gets smaller and lower to stay clear of them.
  const words = document.querySelector('.hero .under').getBoundingClientRect().bottom + scrollY;
  const top = words / height, size = 6.5 / (distance * 2 * tan), room = Math.max((innerHeight <= 760 ? 1.05 : .84) - top, .25);
  shotList.hero.reach = .86 * (narrow ? 1 : Math.max(1, size / room));
  shotList.hero.y = narrow ? .185 : Math.max(.185, top + Math.min(size, room) / 2 - .5);
  scrolled();
}

// ---- the theme and the light ----

const clamp = THREE.MathUtils.clamp, smooth = (a, b, x) => { const t = clamp((x - a) / (b - a), 0, 1); return t * t * (3 - 2 * t); };
// 0 at noon, 1 at midnight; in between while sky.js is changing from one to the other.
const night = () => window.tdNight != null ? window.tdNight : light() ? 0 : 1;

// Light text and lines, dark ones, and every colour between, by how far the night has come.
const mixed = (day, dark, k) => new THREE.Color(day).lerp(new THREE.Color(dark), k);
let painted = null;
function paintTheme() {
  const k = night();
  for (const [fill, edge] of plates) { fill.color.copy(mixed(0xc4d5e4, 0x13283a, k)); edge.color.copy(mixed(0x425668, MIST, k)); }
  branchMat.color.copy(mixed(0xe0a400, YELLOW, k));
  for (const r of Object.values(routes)) { r.line.material.color.copy(mixed(0x425668, MIST, k)); r.material.color.copy(mixed(0xe0a400, YELLOW, k)); }
  // The names are drawn in canvases, so they are only redrawn when light or dark text is wanted.
  if (painted !== light()) { painted = light(); for (const art of labels) art.paint(); }
}

// Where the sun or moon is on the screen: while it moves, sky.js says so. At rest, it is the button.
let home = {x: innerWidth - 40, y: 37};
const lampAt = () => window.tdLamp || home;
const dir = new THREE.Vector3(), warm = new THREE.Color(), tint = new THREE.Color();
function lighting(yaw) {
  const k = night(), l = lampAt();
  // Up in the sky the shadows are short; low, they stretch. The side the light comes from follows the screen.
  const high = clamp((innerHeight - l.y) / innerHeight, 0, 1), up = .24 + .5 * high, cu = Math.cos(up);
  const side = clamp((l.x / innerWidth - .5) * 2, -1, 1), cy = Math.cos(yaw), sy = Math.sin(yaw);
  dir.set(cy * side * cu * .9 + sy * cu * .8, Math.sin(up), -sy * side * cu * .9 + cy * cu * .8).normalize();
  sun.position.copy(sun.target.position).addScaledVector(dir, 22);
  // White-gold at noon, orange low, pale blue under the moon.
  const eve = 1 - smooth(.15, .7, high);
  warm.set(0xfff1d8).lerp(tint.set(0xff9a55), eve).lerp(tint.set(0xa9bdff), k);
  sun.color.copy(warm);
  sun.intensity = 2 * (1 - k) + 1.25 * k;
  ambient.color.set(0xeaf3ff).lerp(tint.set(0x7d93c9), k);
  ambient.groundColor.set(0x687b90).lerp(tint.set(0x0b141d), k);
  ambient.intensity = 1.5 - .1 * k;
  sun.shadow.radius = 2 + 7 * k + 3 * (1 - high);
  // Blue shade at noon, warm brown in the evening, nearly black at night.
  floor.material.color.set(0x16264e).lerp(tint.set(0x3a1606), eve * (1 - k)).lerp(tint.set(0x02040c), k);
  floor.material.opacity = (.38 * (1 - k) + .12 * k) * Math.min(1, .35 + high * 2);
  for (const p of patches) p.material.opacity = .34 - .18 * k;
}
addEventListener('tdsky', () => { paintTheme(); playing ? 0 : draw(); });
addEventListener('tdlamp', () => { playing ? 0 : draw(); });

// ---- the drive's state ----

let split = 0;
function apply() {
  screenArt.paint();
  for (const {lights} of Object.values(models)) for (const [led, halo] of lights) { led.material.color.set(stateColour()); halo.material.color.set(stateColour()); }
}
// Connecting and not answering keep showing the route last used.
let via = 'wifi';
addEventListener('drive', e => {
  link = e.detail;
  if (link === 'wifi' || link === 'vpn') via = link;
  apply();
  draw();
});

// ---- drawing ----

const cross = label('✕', .55, true);
const pointer = new THREE.Vector2(), tilt = new THREE.Vector2();
let time = 0, last = 0, playing = false, snap = true, dead = false;

function frame() {
  const ease = snap ? 1 : .07;
  for (const key of ['yaw', 'pitch', 'reach', 'dim', 'files', 'x', 'y']) shot[key] += (aim[key] - shot[key]) * ease;
  shot.look.lerp(aim.look, ease);
  tilt.lerp(pointer, snap ? 1 : .05);

  const yaw = shot.yaw + tilt.x * .12, pitch = shot.pitch + tilt.y * .06, d = distance * (innerWidth <= 900 ? Math.max(shot.reach, 1) : shot.reach);
  camera.position.set(Math.sin(yaw) * Math.cos(pitch) * d, Math.sin(pitch) * d, Math.cos(yaw) * Math.cos(pitch) * d).add(shot.look);
  camera.lookAt(shot.look);
  const narrow = innerWidth <= 900;
  camera.setViewOffset(width, height, narrow ? 0 : width * shot.x, narrow ? height * .24 : -height * shot.y, width, height);
  renderer.domElement.style.opacity = innerWidth <= 900 ? Math.min(shot.dim, scrollY > innerHeight * .4 ? .55 : 1) : shot.dim;

  lighting(yaw);
  if (playing && time >= nextSwap && time >= holdUntil && !slots.some(s => s.swap)) { roll(); nextSwap = time + 3.6 + Math.random() * 2.2; }
  for (const slot of slots) if (slot.active) stage(slot);

  const cut = link === 'gone' || link === 'wait';
  split = snap ? +cut : split + (cut - split) * .08;
  for (const [name, r] of Object.entries(routes)) {
    const used = name === via;
    r.on += ((used ? 1 : 0) - r.on) * (snap ? 1 : .09);
    tube(r, used ? split : 0);
    r.material.opacity = r.on * (link === 'back' ? .55 + .45 * Math.sin(time * 9) : 1);
    for (const h of r.halves) h.visible = r.on > .02;
    for (const e of r.ends) e.visible = r.on > .5 && split > .1;
    r.line.material.opacity = .45 * (1 - r.on);
    r.tag.material.opacity = .55 + .45 * r.on;
    r.pulses.forEach((p, i) => {
      const u = (time * .2 + i / r.pulses.length) % 1;
      p.position.copy(r.curve.getPointAt(u));
      p.material.opacity = (1 - split) * r.on * Math.sin(u * Math.PI);
    });
  }
  branchMat.opacity = (link === 'back' ? .55 + .45 * Math.sin(time * 9) : 1) * (1 - .7 * split);
  slots.forEach((slot, i) => {
    const u = (time * .25 + i / 3) % 1;
    if (slot.active) slot.spark.position.copy(slot.curve.getPointAt(u));
    slot.spark.material.opacity = (1 - split) * Math.sin(u * Math.PI);
  });
  cross.position.copy(routes[via].curve.getPointAt(.5)).y = .2;
  cross.material.opacity = split;
  // One path at a time, so the names never run into each other.
  const turn = (time * .24) % files.length;
  files.forEach((f, i) => {
    const u = THREE.MathUtils.clamp(turn - i, 0, 1);
    f.position.copy(routes[via].curve.getPointAt(u));
    f.position.y = 2.4;
    f.material.opacity = shot.files * (1 - split) * Math.min(1, Math.sin(u * Math.PI) * 1.8);
  });

  try { renderer.render(scene, camera); } catch (e) { console.warn('The 3D picture stopped', e); dead = true; playing = false; dispatchEvent(new Event('nogl')); }
}

// One still picture when motion is off; a loop when it is on.
function draw() {
  if (playing || dead) return;
  snap = true;
  scrolled();
  frame();
}
function loop(now) {
  if (!playing || dead) return;
  time += Math.min((now - last) / 1000, .05);
  last = now;
  frame();
  snap = false;
  requestAnimationFrame(loop);
}
// The button that turns motion on and off belongs to sky.js; it says so with a "motion" event.
function play(on) {
  playing = on;
  if (on) { nextSwap = time + 3; last = performance.now(); requestAnimationFrame(loop); } else { slots.forEach(settle); draw(); }
}

addEventListener('resize', () => { resize(); draw(); });
addEventListener('scroll', () => { scrolled(); draw(); }, {passive: true});
addEventListener('pointermove', e => { if (playing) pointer.set(e.clientX / innerWidth - .5, e.clientY / innerHeight - .5); });
addEventListener('motion', () => play(window.tdMotion));

// Everything that casts a shadow also receives one, so the parts of a model shade each other.
scene.traverse(o => { if (o.isMesh && o.material.isMeshStandardMaterial) o.castShadow = o.receiveShadow = true; });
paintTheme();
apply();
resize();
time = 2;
draw();
play(window.tdMotion);
document.fonts.ready.then(() => { redraws.forEach(paint => paint()); draw(); });

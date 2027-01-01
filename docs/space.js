// The picture behind the page: a diagram of this PC, the other machine and the two
// routes between them, laid out on a floor in space. The camera moves as you scroll;
// the drive's state comes from the page as "drive" events, and which machine the other
// end is (a server, a Pi, a phone...) as "machine" events, from the list in the page.
// Without WebGL the page keeps its plain background.
import * as THREE from 'three';

const sky = document.getElementById('sky');
const renderer = new THREE.WebGLRenderer({antialias: true, alpha: true, powerPreference: 'low-power'});
renderer.setPixelRatio(Math.min(devicePixelRatio, 2));
sky.append(renderer.domElement);

const scene = new THREE.Scene();
const camera = new THREE.PerspectiveCamera(28, 1, .1, 600);
const YELLOW = 0xffd400, MIST = 0xb6c6d6, GREEN = 0x3dd68c;

scene.add(new THREE.HemisphereLight(0xe2f0ff, 0x0b141d, 1.7));
const sun = new THREE.DirectionalLight(0xffffff, 1.6);
sun.position.set(-4, 8, 6);
scene.add(sun);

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

// ---- the sky ----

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

let seed = 7;
const rand = () => (seed = seed * 16807 % 2147483647) / 2147483647;
function stars(count, size, near, far) {
  const pos = new Float32Array(count * 3), col = new Float32Array(count * 3), c = new THREE.Color();
  for (let i = 0; i < count; i++) {
    const v = new THREE.Vector3(rand() - .5, rand() - .5, rand() - .5).normalize().multiplyScalar(near + rand() * (far - near));
    pos.set([v.x, v.y, v.z], i * 3);
    c.set([0xffffff, MIST, 0x7cc4e8][Math.floor(rand() * 3)]);
    col.set([c.r, c.g, c.b], i * 3);
  }
  const geo = new THREE.BufferGeometry();
  geo.setAttribute('position', new THREE.BufferAttribute(pos, 3));
  geo.setAttribute('color', new THREE.BufferAttribute(col, 3));
  return new THREE.Points(geo, new THREE.PointsMaterial({size, map: glow, vertexColors: true, transparent: true, depthWrite: false, blending: THREE.AdditiveBlending}));
}
const farStars = stars(2000, .9, 80, 220), nearStars = stars(260, .3, 30, 70);
scene.add(farStars, nearStars);

const clouds = [], plates = [], labels = [];
for (const [x, y, z, s, c, o] of [[10, -8, -40, 55, 0x14587a, .45], [-30, -20, -60, 70, 0x0f6a63, .22]]) {
  const cloud = sprite(c, s, o);
  cloud.position.set(x, y, z);
  scene.add(cloud);
  clouds.push(cloud);
}

// ---- building blocks ----

const solid = color => new THREE.MeshStandardMaterial({color, roughness: .45, metalness: .2});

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
function slab(w, h, d, r, material) {
  const geo = new THREE.ExtrudeGeometry(outline(w, h, r), {depth: d, bevelEnabled: false, curveSegments: 8});
  geo.translate(0, 0, -d / 2);
  return new THREE.Mesh(geo, material);
}
// A flat zone on the floor with a thin edge, one for each end of the diagram.
function plate(x, w, d) {
  const shape = outline(w, d, .22);
  const fill = new THREE.Mesh(new THREE.ShapeGeometry(shape, 8), new THREE.MeshBasicMaterial({color: 0x13283a, transparent: true, opacity: .55, depthWrite: false}));
  const edge = new THREE.LineLoop(new THREE.BufferGeometry().setFromPoints(shape.getPoints(8)), new THREE.LineBasicMaterial({color: MIST, transparent: true, opacity: .4}));
  plates.push([fill.material, edge.material]);
  for (const part of [fill, edge]) { part.rotation.x = -Math.PI / 2; part.position.x = x; scene.add(part); }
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
  return s;
}

// ---- this PC ----

// The machine at the other end, from the list the page keeps. Each has a name, a
// drive letter, what "on the ..." reads as, and a glyph (SVG path data, 24 by 24).
const MACHINES = window.MACHINES;
let machine = MACHINES.find(m => m.id === document.body.dataset.machine) || MACHINES[0];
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

plate(-3.15, 2.7, 2.3);
const pc = new THREE.Group();
const screenArt = surface(640, 420, g => {
  g.fillStyle = '#0f1b28'; g.fillRect(0, 0, 640, 420);
  g.fillStyle = '#fff'; g.font = font(750, 40); g.fillText('This PC', 34, 66);
  const drive = (y, name, note, fill, colour, mark) => {
    g.fillStyle = '#ffffff14'; round(g, 24, y, 592, 134, 14); g.fill();
    g.fillStyle = colour; round(g, 48, y + 36, 62, 62, 12); g.fill();
    if (mark) glyph(g, mark, 59, y + 47, 40, '#080d14', 2);
    g.fillStyle = '#fff'; g.font = font(700, 30); g.fillText(name, 134, y + 52, 470);
    g.fillStyle = '#ffffff30'; g.fillRect(134, y + 68, 456, 14);
    g.fillStyle = colour; g.fillRect(134, y + 68, 456 * fill, 14);
    g.fillStyle = '#b6c6d6'; g.font = font(500, 25); g.fillText(note, 134, y + 114);
  };
  drive(96, 'Local Disk (C:)', 'On this computer', .58, '#4cc2ff');
  const gone = link === 'gone';
  drive(250, `${machine.name}${gone ? ' (disconnected)' : ''} (${machine.letter}:)`,
    {wifi: `On ${machine.on}, over home Wi-Fi`, vpn: `On ${machine.on}, over the VPN`, wait: 'Not answering', back: 'Connecting...', gone: 'Saving is refused'}[link],
    gone ? 0 : .34, stateColour(), machine.glyph);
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
pc.position.set(-3.15, 0, -.1);
pc.rotation.y = .2;
scene.add(pc);
label('This PC').position.set(-3.15, .05, 1.55);

// ---- the other machine: a small model of each kind, one shown at a time ----

plate(3.15, 2.5, 2.3);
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
  group.position.set(3.15, 0, -.1);
  group.rotation.y = -.2;
  group.visible = id === machine.id;
  scene.add(group);
  models[id] = {group, lights};
}
const pins = (group, count, gap, x, y, z) => {
  const pin = new THREE.BoxGeometry(.03, .09, .03), gold = solid(0xe0a400);
  for (let i = 0; i < count; i++) { const p = new THREE.Mesh(pin, gold); p.position.set(x + i * gap, y, z); group.add(p); }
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

let pop = 1;
function show() {
  for (const [id, m] of Object.entries(models)) m.group.visible = id === machine.id;
  pop = 0;
}
label(() => `Your ${machine.noun}`).position.set(3.15, .05, 1.55);

// ---- the routes: straight runs with rounded corners, through a node each ----

function trace(z) {
  const p = (x, z) => new THREE.Vector3(x, .07, z);
  const corners = [p(-1.9, 0), p(-1.35, 0), p(-1.35, z), p(1.35, z), p(1.35, 0), p(1.95, 0)];
  const path = new THREE.CurvePath(), r = .3;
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

function node(z, name, icon) {
  const art = surface(256, 256, g => {
    g.fillStyle = '#0f1b28'; round(g, 4, 4, 248, 248, 52); g.fill();
    g.strokeStyle = '#b6c6d6'; g.lineWidth = 6; g.stroke();
    g.strokeStyle = g.fillStyle = '#fff'; g.lineWidth = 16; g.lineCap = 'round'; g.lineJoin = 'round';
    icon(g);
  });
  const body = slab(.74, .74, .14, .16, solid(0x22384e));
  body.rotation.x = -Math.PI / 2;
  body.position.set(0, .07, z);
  const top = new THREE.Mesh(new THREE.PlaneGeometry(.74, .74), new THREE.MeshBasicMaterial({map: art.map, transparent: true}));
  top.rotation.x = -Math.PI / 2;
  top.position.set(0, .145, z);
  scene.add(body, top);
  const tag = label(name, .32);
  tag.position.set(0, .55, z - .42);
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

function route(z, name, icon) {
  const curve = trace(z);
  const line = new THREE.Line(new THREE.BufferGeometry().setFromPoints(curve.getSpacedPoints(240)),
    new THREE.LineDashedMaterial({color: MIST, dashSize: .1, gapSize: .1, transparent: true, opacity: .45}));
  line.computeLineDistances();
  const material = new THREE.MeshBasicMaterial({color: YELLOW, transparent: true});
  const halves = [new THREE.Mesh(new THREE.BufferGeometry(), material), new THREE.Mesh(new THREE.BufferGeometry(), material)];
  const ends = [0, 1].map(() => new THREE.Mesh(new THREE.SphereGeometry(.075, 16, 16), material));
  const pulses = Array.from({length: 5}, () => sprite(0xfff6c8, .3));
  scene.add(line, ...halves, ...ends, ...pulses);
  return {curve, line, material, halves, ends, pulses, tag: node(z, name, icon), on: 0, split: -1};
}
const routes = {wifi: route(1.05, 'Home Wi-Fi', wifiIcon), vpn: route(-1.55, 'VPN', vpnIcon)};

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

const files = ['projects\\api', 'films\\holiday.mkv', 'photos', 'shared\\report.pdf'].map(path => {
  const art = surface(640, 96, g => {
    const name = `${machine.letter}:\\${path}`;
    g.font = '700 40px "Cascadia Mono", Consolas, monospace';
    const w = g.measureText(name).width + 48;
    g.fillStyle = '#ffd400'; round(g, 320 - w / 2, 14, w, 68, 14); g.fill();
    g.fillStyle = '#080d14'; g.textAlign = 'center'; g.textBaseline = 'middle'; g.fillText(name, 320, 50);
  });
  const s = new THREE.Sprite(new THREE.SpriteMaterial({map: art.map, transparent: true, depthWrite: false, depthTest: false}));
  s.scale.set(2.2, .33, 1);
  s.renderOrder = 3;
  scene.add(s);
  return s;
});

// ---- the drive itself, in front: what all of this gives you ----

const driveArt = surface(640, 240, g => {
  const gone = link === 'gone', colour = stateColour();
  g.fillStyle = '#0f1b28'; round(g, 6, 6, 628, 228, 30); g.fill();
  g.strokeStyle = gone ? '#ffd400' : '#b6c6d6'; g.lineWidth = 5; g.setLineDash(gone ? [18, 14] : []); g.stroke(); g.setLineDash([]);
  g.fillStyle = colour; round(g, 36, 40, 160, 160, 28); g.fill();
  g.fillStyle = '#080d14'; g.font = font(850, 96); g.textAlign = 'center'; g.textBaseline = 'middle'; g.fillText(machine.letter + ':', 118, 125);
  g.textAlign = 'left'; g.textBaseline = 'alphabetic';
  g.fillStyle = '#fff'; g.font = font(750, 48); g.fillText(machine.name, 228, 96, 376);
  g.fillStyle = '#ffffff30'; g.fillRect(228, 124, 376, 16);
  if (!gone) { g.fillStyle = colour; g.fillRect(228, 124, 128, 16); }
  g.fillStyle = '#b6c6d6'; g.font = font(500, 34);
  g.fillText({wifi: 'Connected', vpn: 'Connected', wait: 'Not answering', back: 'Connecting...', gone: 'Disconnected'}[link], 228, 190);
});
const drive = new THREE.Mesh(new THREE.PlaneGeometry(2.4, .9), new THREE.MeshBasicMaterial({map: driveArt.map, transparent: true}));
drive.position.set(0, .45, 3.15);
drive.rotation.x = -.45;
scene.add(drive);

// ---- camera: one place for each part of the page ----

// yaw and pitch turn around the diagram, reach scales the distance, look is what is centred.
const shotList = {
  hero:   {yaw: 0,    pitch: .52, reach: .86,  look: [0, .4, .45], dim: 1,   files: 0, x: 0,    y: .185},
  paths:  {yaw: .24,  pitch: .46, reach: .98,  look: [0, .4, .45], dim: 1,   files: 1, x: -.21, y: 0},
  routes: {yaw: 0,    pitch: .95, reach: 1.02, look: [0, .2, .35], dim: 1,   files: 0, x: -.21, y: 0},
  away:   {yaw: -.24, pitch: .44, reach: .98,  look: [0, .4, .45], dim: 1,   files: 0, x: -.21, y: 0},
  machines: {yaw: -.12, pitch: .5, reach: 1.04, look: [0, .4, .45], dim: 1, files: 0, x: -.21, y: 0},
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
}

let width = 0, height = 0, distance = 20;
function resize() {
  width = sky.clientWidth; height = sky.clientHeight;
  renderer.setSize(width, height, false);
  camera.aspect = width / height;
  const narrow = innerWidth <= 900;
  // On a wide screen the picture sits under or beside the text, on a phone above it.
  const share = narrow ? 1 : .55;
  const tan = Math.tan(THREE.MathUtils.degToRad(camera.fov / 2));
  distance = Math.max(9.4 / (2 * tan * camera.aspect * share), narrow ? 5 / (2 * tan * .42) : 6.6 / (2 * tan));
  scrolled();
}

// ---- the theme ----

// Light from above has no stars or glow, and needs darker lines to be seen.
function paintTheme() {
  const day = light();
  farStars.visible = nearStars.visible = !day;
  for (const c of clouds) c.visible = !day;
  for (const [fill, edge] of plates) { fill.color.set(day ? 0xc4d5e4 : 0x13283a); edge.color.set(day ? 0x425668 : MIST); }
  for (const r of Object.values(routes)) { r.line.material.color.set(day ? 0x425668 : MIST); r.material.color.set(day ? 0xe0a400 : YELLOW); }
  for (const art of labels) art.paint();
}
addEventListener('theme', () => { paintTheme(); playing ? frame() : draw(); });

// ---- the drive's state ----

let split = 0;
function apply() {
  screenArt.paint();
  driveArt.paint();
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

// The page picks which machine is at the other end.
addEventListener('machine', e => {
  machine = MACHINES.find(m => m.id === e.detail) || machine;
  show();
  redraws.forEach(paint => paint());
  draw();
});

// ---- drawing ----

const cross = label('✕', .55, true);
const pointer = new THREE.Vector2(), tilt = new THREE.Vector2();
let time = 0, last = 0, playing = false, snap = true;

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

  farStars.rotation.y = time * .004 + tilt.x * .02;
  nearStars.rotation.y = time * .01 + scrollY * .00005;
  drive.position.y = .45 + Math.sin(time * .9) * .04;
  pop += (1 - pop) * (snap ? 1 : .12);
  models[machine.id].group.scale.setScalar(.7 + .3 * pop);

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

  renderer.render(scene, camera);
}

// One still picture when motion is off; a loop when it is on.
function draw() {
  if (playing) return;
  snap = true;
  scrolled();
  frame();
}
function loop(now) {
  if (!playing) return;
  time += Math.min((now - last) / 1000, .05);
  last = now;
  frame();
  snap = false;
  requestAnimationFrame(loop);
}
const button = document.getElementById('still');
function play(on) {
  playing = on;
  button.textContent = on ? 'Pause motion' : 'Play motion';
  if (on) { last = performance.now(); requestAnimationFrame(loop); } else draw();
}

addEventListener('resize', () => { resize(); draw(); });
addEventListener('scroll', () => { scrolled(); draw(); }, {passive: true});
addEventListener('pointermove', e => { if (playing) pointer.set(e.clientX / innerWidth - .5, e.clientY / innerHeight - .5); });
button.onclick = () => play(!playing);

paintTheme();
apply();
resize();
time = 2;
draw();
button.hidden = false;
play(!matchMedia('(prefers-reduced-motion: reduce)').matches);
document.fonts.ready.then(() => { redraws.forEach(paint => paint()); draw(); });

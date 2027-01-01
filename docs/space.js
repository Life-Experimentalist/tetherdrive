// The picture behind the page: this PC, the other machine, and the two ways between
// them, in space. The camera moves as you scroll; the drive's state comes from the
// page as "drive" events. Without WebGL the page keeps its plain background.
import * as THREE from 'three';
import {RoundedBoxGeometry} from 'three/addons/geometries/RoundedBoxGeometry.js';
import {TextGeometry} from 'three/addons/geometries/TextGeometry.js';
import {FontLoader} from 'three/addons/loaders/FontLoader.js';

const sky = document.getElementById('sky');
const renderer = new THREE.WebGLRenderer({antialias: true, alpha: true, powerPreference: 'low-power'});
renderer.setPixelRatio(Math.min(devicePixelRatio, 1.75));
sky.append(renderer.domElement);

const scene = new THREE.Scene();
const camera = new THREE.PerspectiveCamera(40, 1, .1, 600);
const YELLOW = 0xffd400, MIST = 0xc5ccff, BLUE = 0x2233cc;

scene.add(new THREE.HemisphereLight(0xdfe4ff, 0x101660, 1.5));
const sun = new THREE.DirectionalLight(0xffffff, 1.8);
sun.position.set(-4, 6, 8);
scene.add(sun);
const lamp = new THREE.PointLight(YELLOW, 14, 12);
lamp.position.set(0, -1.2, 2);
scene.add(lamp);

// ---- sky: two depths of stars and a few clouds of gas ----

function canvas(w, h, draw) {
  const c = document.createElement('canvas');
  c.width = w; c.height = h;
  draw(c.getContext('2d'), w, h);
  const t = new THREE.CanvasTexture(c);
  t.colorSpace = THREE.SRGBColorSpace;
  t.anisotropy = 4;
  return t;
}
const glow = canvas(128, 128, g => {
  const r = g.createRadialGradient(64, 64, 0, 64, 64, 64);
  r.addColorStop(0, '#ffffffff'); r.addColorStop(.25, '#ffffff88'); r.addColorStop(1, '#ffffff00');
  g.fillStyle = r; g.fillRect(0, 0, 128, 128);
});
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
    c.set([0xffffff, MIST, 0x8fa0ff, 0xffe9a0][Math.floor(rand() * 4)]);
    col.set([c.r, c.g, c.b], i * 3);
  }
  const geo = new THREE.BufferGeometry();
  geo.setAttribute('position', new THREE.BufferAttribute(pos, 3));
  geo.setAttribute('color', new THREE.BufferAttribute(col, 3));
  return new THREE.Points(geo, new THREE.PointsMaterial({size, map: glow, vertexColors: true, transparent: true, depthWrite: false, blending: THREE.AdditiveBlending}));
}
const farStars = stars(2600, .9, 70, 200), nearStars = stars(500, .35, 24, 60);
scene.add(farStars, nearStars);

const gas = new THREE.Group();
for (const [x, y, z, s, c, o] of [[18, 6, -50, 60, BLUE, .6], [-34, -14, -60, 70, 0x4a2fc0, .4], [6, -22, -45, 44, 0x1668b0, .3], [40, -2, -70, 50, 0x6a3ad0, .35]]) {
  const cloud = sprite(c, s, o);
  cloud.position.set(x, y, z);
  gas.add(cloud);
}
scene.add(gas);

// ---- the two machines ----

const solid = (color, extra) => new THREE.MeshStandardMaterial({color, roughness: .38, metalness: .25, ...extra});
const box = (w, h, d, r, material) => new THREE.Mesh(new RoundedBoxGeometry(w, h, d, 4, r), material);

const pc = new THREE.Group();
const screenCanvas = document.createElement('canvas');
screenCanvas.width = 640; screenCanvas.height = 420;
const screenMap = new THREE.CanvasTexture(screenCanvas);
screenMap.colorSpace = THREE.SRGBColorSpace;
screenMap.anisotropy = 4;
pc.add(box(3, 2.04, .16, .07, solid(0x232a78)));
const screen = new THREE.Mesh(new THREE.PlaneGeometry(2.86, 1.88), new THREE.MeshBasicMaterial({map: screenMap}));
screen.position.z = .085;
const neck = box(.22, .5, .1, .03, solid(0x232a78)), foot = box(1.2, .08, .7, .03, solid(0x232a78));
neck.position.set(0, -1.22, -.05);
foot.position.set(0, -1.48, .1);
pc.add(screen, neck, foot);
pc.position.set(-3.1, .1, 0);
pc.rotation.y = .32;
scene.add(pc);

function drawScreen(link) {
  const g = screenCanvas.getContext('2d'), font = (w, s) => `${w} ${s}px Archivo, "Segoe UI", sans-serif`;
  g.fillStyle = '#0b0f45'; g.fillRect(0, 0, 640, 420);
  g.fillStyle = '#fff'; g.font = font(800, 40); g.fillText('This PC', 34, 66);
  const drive = (y, name, note, fill, colour) => {
    g.fillStyle = '#ffffff14'; g.fillRect(24, y, 592, 130);
    g.fillStyle = colour; g.fillRect(48, y + 34, 62, 62);
    g.fillStyle = '#fff'; g.font = font(700, 30); g.fillText(name, 134, y + 52);
    g.fillStyle = '#ffffff30'; g.fillRect(134, y + 68, 456, 14);
    g.fillStyle = colour; g.fillRect(134, y + 68, 456 * fill, 14);
    g.fillStyle = '#c5ccff'; g.font = font(400, 24); g.fillText(note, 134, y + 112);
  };
  drive(100, 'Local Disk (C:)', 'On this computer', .58, '#8fa0ff');
  const gone = link === 'gone';
  drive(250, gone ? 'Home server (disconnected) (S:)' : 'Home server (S:)',
    {wifi: 'On the server, over home Wi-Fi', vpn: 'On the server, over the VPN', wait: 'Not answering', back: 'Connecting...', gone: 'Saving is refused'}[link],
    gone ? 0 : .34, gone || link === 'wait' || link === 'back' ? '#ffd400' : '#3dd68c');
  screenMap.needsUpdate = true;
}

const server = new THREE.Group(), lights = [];
for (let i = 0; i < 3; i++) {
  const unit = box(1.7, .5, 1.1, .09, solid(0x2a34a0));
  unit.position.y = (i - 1) * .58;
  const slot = box(.8, .07, .02, .01, solid(0x0b0f45));
  slot.position.set(-.25, unit.position.y, .56);
  const led = new THREE.Mesh(new THREE.SphereGeometry(.055, 12, 12), new THREE.MeshBasicMaterial({color: 0x3dd68c}));
  led.position.set(.6, unit.position.y, .57);
  const halo = sprite(0x3dd68c, .45);
  halo.position.copy(led.position);
  lights.push([led, halo]);
  server.add(unit, slot, led, halo);
}
// The air around it, brightest at the rim.
server.add(new THREE.Mesh(new THREE.SphereGeometry(1.75, 48, 48), new THREE.ShaderMaterial({
  transparent: true, depthWrite: false, blending: THREE.AdditiveBlending,
  vertexShader: 'varying float rim;void main(){vec4 p=modelViewMatrix*vec4(position,1.);rim=1.-abs(dot(normalize(normalMatrix*normal),normalize(-p.xyz)));gl_Position=projectionMatrix*p;}',
  fragmentShader: 'varying float rim;void main(){gl_FragColor=vec4(.35,.45,1.,pow(rim,3.)*.75);}'
})));
const rings = new THREE.Group();
for (const [r, o] of [[2.15, .5], [2.5, .22]]) {
  const ring = new THREE.Mesh(new THREE.TorusGeometry(r, .008, 8, 160), new THREE.MeshBasicMaterial({color: MIST, transparent: true, opacity: o}));
  ring.rotation.x = 1.38;
  rings.add(ring);
}
const moon = new THREE.Mesh(new THREE.SphereGeometry(.09, 20, 20), solid(MIST));
rings.add(moon);
server.add(rings);
server.position.set(3.2, .1, -.4);
server.rotation.y = -.42;
scene.add(server);

// ---- the ways between them ----

function label(text, colour = '#ffffff', height = .34) {
  const width = 640;
  const t = canvas(width, 96, g => {
    g.font = '700 50px Archivo, "Segoe UI", sans-serif';
    g.textAlign = 'center'; g.textBaseline = 'middle';
    g.shadowColor = '#070a2e'; g.shadowBlur = 12;
    g.fillStyle = colour; g.fillText(text, width / 2, 50);
  });
  const s = new THREE.Sprite(new THREE.SpriteMaterial({map: t, transparent: true, depthWrite: false}));
  s.scale.set(height * width / 96, height, 1);
  return s;
}

const from = new THREE.Vector3(-1.7, .1, .25), to = new THREE.Vector3(2.3, .1, 0);
function route(bend, name) {
  const mid = from.clone().lerp(to, .5).add(bend);
  const curve = new THREE.QuadraticBezierCurve3(from, mid, to);
  const line = new THREE.Line(new THREE.BufferGeometry().setFromPoints(curve.getPoints(80)),
    new THREE.LineDashedMaterial({color: MIST, dashSize: .12, gapSize: .14, transparent: true, opacity: .45}));
  line.computeLineDistances();
  const material = new THREE.MeshBasicMaterial({color: YELLOW, transparent: true});
  const halves = [new THREE.Mesh(new THREE.BufferGeometry(), material), new THREE.Mesh(new THREE.BufferGeometry(), material)];
  const pulses = Array.from({length: 7}, () => sprite(0xfff0a0, .34));
  const tag = label(name);
  tag.position.copy(curve.getPoint(.5)).add(new THREE.Vector3(0, bend.y > 0 ? .34 : -.34, 0));
  scene.add(line, ...halves, ...pulses, tag);
  return {curve, line, material, halves, pulses, tag, on: 0, split: -1};
}
const routes = {wifi: route(new THREE.Vector3(0, -1.15, 1), 'Home Wi-Fi'), vpn: route(new THREE.Vector3(0, 2.9, -1.6), 'VPN')};

// A cut cable hangs from both ends.
function tube(r, split) {
  if (Math.abs(r.split - split) < .002) return;
  r.split = split;
  r.halves.forEach((mesh, side) => {
    const points = [];
    for (let i = 0; i <= 24; i++) {
      const u = i / 24 * (.5 - split * .17);
      const p = r.curve.getPoint(side ? 1 - u : u);
      p.y -= split * 1.25 * Math.pow(i / 24, 2.2);
      points.push(p);
    }
    mesh.geometry.dispose();
    mesh.geometry = new THREE.TubeGeometry(new THREE.CatmullRomCurve3(points), 48, .032, 8);
  });
}

// ---- what travels over them while you read about paths ----

const files = ['S:\\projects\\api', 'S:\\films\\holiday.mkv', 'S:\\photos', 'S:\\shared\\report.pdf'].map(name => {
  const s = label(name, '#ffd400', .3);
  scene.add(s);
  return s;
});

// ---- the letter itself ----

const letter = new THREE.Group();
letter.position.set(.15, -2.35, .9);
scene.add(letter);
const face = solid(0xffffff), side = solid(BLUE, {emissive: 0x0d1466});
const wire = new THREE.LineBasicMaterial({color: YELLOW});
let full, ghost;
new FontLoader().load('https://cdn.jsdelivr.net/npm/three@0.180.0/examples/fonts/helvetiker_bold.typeface.json', font => {
  const geo = new TextGeometry('S:', {font, size: 1.3, depth: .5, curveSegments: 10, bevelEnabled: true, bevelThickness: .04, bevelSize: .025, bevelSegments: 3});
  geo.center();
  full = new THREE.Mesh(geo, [face, side]);
  ghost = new THREE.LineSegments(new THREE.EdgesGeometry(geo, 30), wire);
  letter.add(full, ghost);
  apply();
  draw();
});

// ---- camera: one place for each part of the page ----

// yaw and pitch turn around the scene, reach scales the distance, look is what is centred.
const shotList = {
  hero:   {yaw: -.12, pitch: .1,  reach: 1,    look: [0, -.35, 0],  dim: 1,   files: 0},
  paths:  {yaw: .5,   pitch: .14, reach: .92,  look: [.3, -.2, 0],  dim: 1,   files: 1},
  routes: {yaw: 0,    pitch: .62, reach: 1.04, look: [0, .1, -.2],  dim: 1,   files: 0},
  away:   {yaw: -.42, pitch: .06, reach: .94,  look: [0, -.5, 0],   dim: 1,   files: 0},
  far:    {yaw: .25,  pitch: .3,  reach: 2.4,  look: [0, 0, 0],     dim: .28, files: 0}
};
const sections = [...document.querySelectorAll('[data-shot]')];
const shot = {yaw: 0, pitch: 0, reach: 1, look: new THREE.Vector3(), dim: 1, files: 0};
const aim = {yaw: 0, pitch: 0, reach: 1, look: new THREE.Vector3(), dim: 1, files: 0};

function scrolled() {
  const mid = scrollY + innerHeight / 2;
  const centres = sections.map(s => s.offsetTop + Math.min(s.offsetHeight, innerHeight) / 2);
  let i = 0;
  while (i < centres.length - 2 && mid > centres[i + 1]) i++;
  let k = THREE.MathUtils.clamp((mid - centres[i]) / (centres[i + 1] - centres[i]), 0, 1);
  k = k * k * (3 - 2 * k);
  const a = shotList[sections[i].dataset.shot], b = shotList[sections[i + 1].dataset.shot];
  for (const key of ['yaw', 'pitch', 'reach', 'dim', 'files']) aim[key] = THREE.MathUtils.lerp(a[key], b[key], k);
  aim.look.fromArray(a.look).lerp(new THREE.Vector3().fromArray(b.look), k);
}

let width = 0, height = 0, distance = 14;
function resize() {
  width = sky.clientWidth; height = sky.clientHeight;
  renderer.setSize(width, height, false);
  camera.aspect = width / height;
  const narrow = innerWidth <= 900;
  // On a wide screen the picture sits right of the text, on a phone above it.
  const share = narrow ? 1 : .56;
  const tan = Math.tan(THREE.MathUtils.degToRad(camera.fov / 2));
  distance = Math.max(10.5 / (2 * tan * camera.aspect * share), narrow ? 7 / (2 * tan * .42) : 7.4 / (2 * tan));
  camera.setViewOffset(width, height, narrow ? 0 : -width * .22, narrow ? height * .24 : 0, width, height);
  camera.updateProjectionMatrix();
  scrolled();
}

// ---- the drive's state ----

let link = document.body.dataset.link, split = 0;
function apply() {
  drawScreen(link);
  const colour = link === 'gone' || link === 'wait' || link === 'back' ? YELLOW : 0x3dd68c;
  for (const [led, halo] of lights) { led.material.color.set(colour); halo.material.color.set(colour); }
  if (full) { full.visible = link !== 'gone'; ghost.visible = link === 'gone'; }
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

const pointer = new THREE.Vector2(), tilt = new THREE.Vector2();
let time = 0, last = 0, playing = false, snap = true;

function frame() {
  const ease = snap ? 1 : .07;
  for (const key of ['yaw', 'pitch', 'reach', 'dim', 'files']) shot[key] += (aim[key] - shot[key]) * ease;
  shot.look.lerp(aim.look, ease);
  tilt.lerp(pointer, snap ? 1 : .05);

  const yaw = shot.yaw + tilt.x * .16 + Math.sin(time * .17) * .03, pitch = shot.pitch + tilt.y * .1, d = distance * shot.reach;
  camera.position.set(Math.sin(yaw) * Math.cos(pitch) * d, Math.sin(pitch) * d, Math.cos(yaw) * Math.cos(pitch) * d).add(shot.look);
  camera.lookAt(shot.look);
  renderer.domElement.style.opacity = innerWidth <= 900 ? Math.min(shot.dim, scrollY > innerHeight * .4 ? .55 : 1) : shot.dim;

  farStars.rotation.y = time * .004 + tilt.x * .02;
  nearStars.rotation.y = time * .012 + scrollY * .00006;
  nearStars.rotation.x = scrollY * .00009;
  pc.position.y = .1 + Math.sin(time * .8) * .06;
  server.position.y = .1 + Math.sin(time * .8 + 2) * .08;
  moon.position.set(Math.cos(time * .6) * 2.15, Math.sin(time * .6) * .41, Math.sin(time * .6) * 2.11);
  letter.rotation.y = Math.sin(time * .5) * .35 + tilt.x * .3;
  letter.position.y = -2.35 + Math.sin(time * .9) * .07;

  const cut = link === 'gone' || link === 'wait';
  split = snap ? +cut : split + (cut - split) * .06;
  for (const [name, r] of Object.entries(routes)) {
    const used = name === via;
    r.on += ((used ? 1 : 0) - r.on) * (snap ? 1 : .09);
    tube(r, used ? split : 0);
    r.material.opacity = r.on * (link === 'back' ? .45 + .45 * Math.sin(time * 9) : 1);
    for (const h of r.halves) h.visible = r.on > .02;
    r.line.material.opacity = .42 * (1 - r.on);
    r.tag.material.opacity = (.45 + .55 * r.on) * Math.min(shot.dim, 1);
    r.pulses.forEach((p, i) => {
      const u = (time * .22 + i / r.pulses.length) % 1;
      p.position.copy(r.curve.getPoint(u));
      p.material.opacity = (1 - split) * r.on * Math.sin(u * Math.PI);
    });
  }
  // One path at a time, so the names never run into each other.
  const turn = (time * .24) % files.length;
  files.forEach((f, i) => {
    const u = THREE.MathUtils.clamp(turn - i, 0, 1);
    f.position.copy(routes[via].curve.getPoint(u));
    f.position.y += .45;
    f.material.opacity = shot.files * (1 - split) * Math.min(1, Math.sin(u * Math.PI) * 1.6);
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

apply();
resize();
time = 2;
draw();
button.hidden = false;
play(!matchMedia('(prefers-reduced-motion: reduce)').matches);
document.fonts.ready.then(() => { apply(); draw(); });

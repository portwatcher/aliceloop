// Map page: draws a route map (GET /api/maps/{name}) with three.js — the
// sparse point cloud, the reference camera route by segment, overlays such
// as another video's registered frames, a replay along the route, and live
// fixes from `aliceloop locate` (map_live.js).
import * as THREE from "/vendor/three/three.module.js";
import { OrbitControls } from "/vendor/three/OrbitControls.js";
import { $, api, el, clear, setStatus } from "/common.js";
import { createLive } from "/map_live.js";

const status = $("#status");
const css = getComputedStyle(document.documentElement);
const token = (name) => new THREE.Color(css.getPropertyValue(name).trim() || "#888");
const segColor = (i) => token(`--map-seg-${(i % 6) + 1}`);
const ovColor = (i) => token(`--map-ov-${(i % 4) + 1}`);
// events: where the route is split for a fight, an interaction or a wait
const EVENT_KINDS = { combat: "战斗", interact: "交互", wait: "等待" };
const evColor = (kind) => token(`--map-ev-${kind in EVENT_KINDS ? kind : "wait"}`);
const mmss = (t) => `${Math.floor(t / 60)}:${(t % 60).toFixed(1).padStart(4, "0")}`;

function decode(b64, Type) {
  const bin = atob(b64);
  const bytes = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
  return new Type(bytes.buffer);
}

// ---------- renderer, built once ----------
const stage = $("#stage");
const renderer = new THREE.WebGLRenderer({ antialias: true });
renderer.setPixelRatio(Math.min(window.devicePixelRatio, 2));
stage.append(renderer.domElement);
const camera = new THREE.PerspectiveCamera(55, 1, 0.1, 4000);
const controls = new OrbitControls(camera, renderer.domElement);
controls.enableDamping = true;
controls.dampingFactor = 0.08;
let scene = new THREE.Scene();

function resize() {
  const w = stage.clientWidth || 1;
  const h = stage.clientHeight || 1;
  renderer.setSize(w, h, false);
  camera.aspect = w / h;
  camera.updateProjectionMatrix();
}
new ResizeObserver(resize).observe(stage);

// ---------- view state ----------
const view = {
  map: null, points: null, route: null, heads: null, overlays: null, marker: null, arrow: null,
  pos: null, rgb: null, seg: null, col: null, ymin: 0, ymax: 1,
  mode: "rgb", bright: 2.2, segOn: [], idx: 0, playing: false, follow: false, acc: 0, name: "", liveFollow: false,
  center: new THREE.Vector3(), size: 100,
};

// dot is a round point sprite, so route and overlay markers are discs, not squares.
const dot = (() => {
  const c = document.createElement("canvas");
  c.width = c.height = 64;
  const g = c.getContext("2d");
  g.fillStyle = "#fff";
  g.beginPath();
  g.arc(32, 32, 30, 0, Math.PI * 2);
  g.fill();
  return new THREE.CanvasTexture(c);
})();

// discs are drawn at a fixed pixel size, so markers never cover the map up close.
function discs(verts, colors, size) {
  const g = new THREE.BufferGeometry();
  g.setAttribute("position", new THREE.Float32BufferAttribute(verts, 3));
  g.setAttribute("color", new THREE.Float32BufferAttribute(colors, 3));
  return new THREE.Points(g, new THREE.PointsMaterial({ size, sizeAttenuation: false, vertexColors: true, map: dot, alphaTest: 0.5 }));
}

function lines(verts, colors, opacity) {
  const g = new THREE.BufferGeometry();
  g.setAttribute("position", new THREE.Float32BufferAttribute(verts, 3));
  g.setAttribute("color", new THREE.Float32BufferAttribute(colors, 3));
  return new THREE.LineSegments(g, new THREE.LineBasicMaterial({ vertexColors: true, transparent: true, opacity }));
}

// live fixes; following puts the view behind the newest located pose.
const live = createLive({
  THREE, token, discs, scene: () => scene, mapName: () => view.name,
  out: (text) => { $("#live-out").textContent = text; },
  onFix: (f) => {
    if (!view.liveFollow) return;
    const [x, y, z] = f.p, [dx, dy, dz] = f.f;
    controls.target.set(x, y, z);
    camera.position.set(x - dx * 9, y - dy * 9 + 3.5, z - dz * 9);
  },
});

function recolor() {
  const { n } = view.map;
  const low = new THREE.Color("#2b3a8f"), mid = new THREE.Color("#3fb8c9"), high = new THREE.Color("#e3e07a");
  const segs = view.map.segments.map((_, i) => segColor(i));
  const c = new THREE.Color();
  for (let i = 0; i < n; i++) {
    if (view.mode === "rgb") {
      c.setRGB(...[0, 1, 2].map((k) => Math.min(1, (view.rgb[i * 3 + k] / 255) * view.bright)));
    } else if (view.mode === "seg") {
      c.copy(segs[view.seg[i]] || segs[0]);
    } else {
      const h = (view.pos[i * 3 + 1] - view.ymin) / (view.ymax - view.ymin || 1);
      c.copy(h < 0.5 ? low.clone().lerp(mid, h * 2) : mid.clone().lerp(high, h * 2 - 1));
    }
    const dim = view.segOn[view.seg[i]] === false ? 0.06 : 1;
    view.col[i * 3] = c.r * dim;
    view.col[i * 3 + 1] = c.g * dim;
    view.col[i * 3 + 2] = c.b * dim;
  }
  view.points.geometry.attributes.color.needsUpdate = true;
}

function build(map) {
  scene = new THREE.Scene();
  view.map = map;
  view.segOn = map.segments.map(() => true);
  renderer.setClearColor(token("--map-ground"));

  // point cloud: int16 positions scaled by q, rgb bytes, one segment index per point,
  // either in points.bin (map.cloud, an ArrayBuffer) or inline as base64 (older maps)
  let P;
  if (map.cloud) {
    P = new Int16Array(map.cloud, 0, map.n * 3);
    view.rgb = new Uint8Array(map.cloud, map.n * 6, map.n * 3);
    view.seg = new Uint8Array(map.cloud, map.n * 9, map.n);
  } else {
    P = decode(map.pos, Int16Array);
    view.rgb = decode(map.col, Uint8Array);
    view.seg = decode(map.seg, Uint8Array);
  }
  view.pos = new Float32Array(map.n * 3);
  view.col = new Float32Array(map.n * 3);
  view.ymin = Infinity;
  view.ymax = -Infinity;
  for (let i = 0; i < map.n * 3; i++) view.pos[i] = P[i] / map.q;
  for (let i = 0; i < map.n; i++) {
    view.ymin = Math.min(view.ymin, view.pos[i * 3 + 1]);
    view.ymax = Math.max(view.ymax, view.pos[i * 3 + 1]);
  }
  const pg = new THREE.BufferGeometry();
  pg.setAttribute("position", new THREE.BufferAttribute(view.pos, 3));
  pg.setAttribute("color", new THREE.BufferAttribute(view.col, 3));
  // fixed pixel size: points stay fine grains however close the camera gets
  view.points = new THREE.Points(pg, new THREE.PointsMaterial({ size: +$("#psize").value, sizeAttenuation: false, vertexColors: true }));
  scene.add(view.points);

  // route [t, x, y, z, vx, vy, vz, segment], broken where frames are missing
  const rv = [], rc = [], hv = [], hc = [], dv = [], dc = [];
  map.route.forEach((b, i) => {
    const k = segColor(b[7]);
    dv.push(b[1], b[2], b[3]);
    dc.push(k.r, k.g, k.b);
    if (i % 4 === 0) {
      hv.push(b[1], b[2], b[3], b[1] + b[4] * 2.2, b[2] + b[5] * 2.2, b[3] + b[6] * 2.2);
      hc.push(k.r, k.g, k.b, k.r * 0.4, k.g * 0.4, k.b * 0.4);
    }
    const a = map.route[i - 1];
    if (!a || b[0] - a[0] > 0.6) return;
    rv.push(a[1], a[2], a[3], b[1], b[2], b[3]);
    rc.push(k.r, k.g, k.b, k.r, k.g, k.b);
  });
  view.route = new THREE.Group();
  view.route.add(lines(rv, rc, 1), discs(dv, dc, 4));
  view.heads = lines(hv, hc, 0.8);
  view.heads.visible = $("#ly-heads").getAttribute("aria-pressed") === "true";
  scene.add(view.route, view.heads);

  // overlays [t, x, y, z, score]
  view.overlays = new THREE.Group();
  (map.overlays || []).forEach((ov, i) => {
    const k = ovColor(i), v = [], c = [];
    ov.items.forEach((p) => {
      v.push(p[1], p[2], p[3]);
      c.push(k.r, k.g, k.b);
    });
    view.overlays.add(discs(v, c, 5));
  });
  scene.add(view.overlays);

  // events: a pin standing on the route where it is split
  view.events = new THREE.Group();
  (map.events || []).forEach((ev) => {
    const k = evColor(ev.kind), [x, y, z] = ev.at;
    view.events.add(lines([x, y, z, x, y + 4, z], [k.r, k.g, k.b, k.r, k.g, k.b], 1), discs([x, y + 4, z], [k.r, k.g, k.b], 10));
  });
  scene.add(view.events);

  // replay marker
  view.marker = new THREE.Group();
  const accent = token("--map-marker");
  view.marker.add(new THREE.Mesh(new THREE.SphereGeometry(0.35, 20, 14), new THREE.MeshBasicMaterial({ color: accent })));
  view.arrow = new THREE.ArrowHelper(new THREE.Vector3(0, 0, 1), new THREE.Vector3(), 3, accent.getHex(), 0.8, 0.5);
  view.marker.add(view.arrow);
  scene.add(view.marker);
  live.attach();

  const box = new THREE.Box3().setFromBufferAttribute(new THREE.Float32BufferAttribute(map.route.flatMap((r) => [r[1], r[2], r[3]]), 3));
  box.getCenter(view.center);
  view.size = box.getSize(new THREE.Vector3()).length() || 100;
  for (const name of ["points", "route", "overlays"]) {
    view[name].visible = $(`#ly-${name}`).getAttribute("aria-pressed") === "true";
  }
  $("#time").max = String(map.route.length - 1);
  recolor();
  setView("all");
  place(0);
}

// ---------- panel ----------
function renderPanel(map) {
  $("#map-source").textContent = map.source || "";
  const s = map.stats || {};
  const count = (n) => (n >= 1e4 ? `${(n / 1e4).toFixed(n >= 1e6 ? 0 : 1)} 万` : String(n));
  const tiles = [
    s.images !== undefined && [s.frames ? `${s.images} / ${s.frames}` : s.images, "注册帧"],
    s.dense ? [count(s.shown), "稠密点"] : s.points !== undefined && [count(s.points), "三维点"],
    s.reproj !== undefined && [`${s.reproj} px`, "重投影误差"],
  ].filter(Boolean);
  clear($("#map-stats")).append(...tiles.map(([v, l]) => el("div", {}, el("b", { text: String(v) }), el("span", { text: l }))));

  const counts = map.segments.map(() => 0);
  map.route.forEach((r) => counts[r[7]]++);
  clear($("#seg-legend")).append(
    ...map.segments.map((sg, i) => {
      const b = el("button", { type: "button", class: "leg", "aria-pressed": "true" },
        el("i", { class: "swatch", style: `background:#${segColor(i).getHexString()}` }),
        el("span", { text: sg.label }), el("small", { text: `${counts[i]} 帧` }));
      b.addEventListener("click", () => {
        view.segOn[i] = !view.segOn[i];
        b.setAttribute("aria-pressed", String(view.segOn[i]));
        recolor();
      });
      return b;
    }),
  );

  const evs = map.events || [];
  $("#event-section").hidden = evs.length === 0;
  clear($("#ev-legend")).append(
    ...evs.map((ev) => {
      const b = el("button", { type: "button", class: "leg", title: "跳到这里" },
        el("i", { class: "swatch dot", style: `background:#${evColor(ev.kind).getHexString()}` }),
        el("span", { text: ev.label }), el("small", { text: `${EVENT_KINDS[ev.kind] || ev.kind} · ${mmss(ev.t)}` }),
        ev.note && el("span", { class: "leg-note", text: ev.note }));
      b.addEventListener("click", () => {
        const i = map.route.reduce((best, r, j) => (Math.abs(r[0] - ev.t) < Math.abs(map.route[best][0] - ev.t) ? j : best), 0);
        place(i);
      });
      return b;
    }),
  );

  const ovs = map.overlays || [];
  $("#overlay-section").hidden = ovs.length === 0;
  clear($("#ov-legend")).append(
    ...ovs.map((ov, i) => {
      const b = el("button", { type: "button", class: "leg", "aria-pressed": "true" },
        el("i", { class: "swatch dot", style: `background:#${ovColor(i).getHexString()}` }),
        el("span", { text: ov.label }), el("small", { text: `${ov.items.length} 帧` }),
        ov.note && el("span", { class: "leg-note", text: ov.note }));
      b.addEventListener("click", () => {
        const pts = view.overlays.children[i];
        pts.visible = !pts.visible;
        b.setAttribute("aria-pressed", String(pts.visible));
      });
      return b;
    }),
  );
  clear($("#map-notes")).append(...(map.notes || []).map((n) => el("li", { text: n })));
}

function press(id, on) {
  $(`#${id}`).setAttribute("aria-pressed", String(on));
}

function setView(kind) {
  view.follow = false;
  press("vw-follow", false);
  view.liveFollow = false;
  press("live-follow", false);
  const c = view.center, d = view.size * 1.1;
  controls.target.copy(c);
  if (kind === "top") camera.position.set(c.x, c.y + d, c.z + 0.01);
  else if (kind === "side") camera.position.set(c.x + d, c.y + 2, c.z);
  else camera.position.set(c.x + d * 0.55, c.y + d * 0.45, c.z + d * 0.55);
  controls.update();
}

function place(i) {
  const route = view.map.route;
  view.idx = Math.max(0, Math.min(route.length - 1, i));
  const r = route[view.idx];
  const dir = new THREE.Vector3(r[4], r[5], r[6]).normalize();
  view.marker.position.set(r[1], r[2], r[3]);
  view.arrow.setDirection(dir);
  $("#time").value = String(view.idx);
  $("#time-out").textContent = mmss(r[0]);
  $("#seg-out").textContent = view.map.segments[r[7]]?.label || "";
  if (view.follow) {
    controls.target.set(r[1], r[2], r[3]);
    camera.position.set(r[1] - dir.x * 9, r[2] - dir.y * 9 + 3.5, r[3] - dir.z * 9);
  }
}

function setPlaying(on) {
  view.playing = on;
  const b = $("#play");
  b.textContent = on ? "❚❚" : "▶";
  b.setAttribute("aria-label", on ? "暂停" : "播放");
  press("play", on);
}

function bindControls() {
  for (const m of ["rgb", "seg", "h"]) {
    $(`#cm-${m}`).addEventListener("click", () => {
      view.mode = m;
      for (const x of ["rgb", "seg", "h"]) press(`cm-${x}`, x === m);
      if (view.map) recolor();
    });
  }
  for (const name of ["points", "route", "heads", "overlays"]) {
    $(`#ly-${name}`).addEventListener("click", () => {
      const on = $(`#ly-${name}`).getAttribute("aria-pressed") !== "true";
      press(`ly-${name}`, on);
      if (view[name]) view[name].visible = on;
    });
  }
  $("#bright").addEventListener("input", (e) => {
    view.bright = +e.target.value;
    $("#bright-out").textContent = `${view.bright.toFixed(1)}×`;
    if (view.map && view.mode === "rgb") recolor();
  });
  $("#psize").addEventListener("input", (e) => {
    $("#psize-out").textContent = `${(+e.target.value).toFixed(1)} px`;
    if (view.points) view.points.material.size = +e.target.value;
  });
  for (const v of ["all", "top", "side"]) $(`#vw-${v}`).addEventListener("click", () => view.map && setView(v));
  $("#vw-follow").addEventListener("click", () => {
    view.follow = !view.follow;
    press("vw-follow", view.follow);
    view.liveFollow = false;
    press("live-follow", false);
    if (view.map) place(view.idx);
  });
  $("#time").addEventListener("input", (e) => view.map && place(+e.target.value));
  $("#play").addEventListener("click", () => {
    if (!view.map) return;
    if (!view.playing && view.idx >= view.map.route.length - 1) place(0);
    setPlaying(!view.playing);
  });
  $("#map-select").addEventListener("change", (e) => open(e.target.value));
  $("#live-on").addEventListener("click", () => {
    const on = !live.on;
    press("live-on", on);
    live.setOn(on);
  });
  $("#live-follow").addEventListener("click", () => {
    view.liveFollow = !view.liveFollow;
    press("live-follow", view.liveFollow);
    if (view.liveFollow) {
      view.follow = false;
      press("vw-follow", false);
      setPlaying(false);
    }
  });
  $("#live-clear").addEventListener("click", () => live.clear());
}

// ---------- loading ----------
async function open(name) {
  setPlaying(false);
  setStatus(status, `正在载入 ${name}…`);
  try {
    const map = await api("GET", `/api/maps/${encodeURIComponent(name)}`);
    if (map.points) {
      setStatus(status, `正在载入 ${name} 的点云（${(map.n / 1e4).toFixed(0)} 万点）…`);
      const res = await fetch(`/api/maps/${encodeURIComponent(name)}/points`);
      if (!res.ok) throw new Error(`点云 ${res.status} ${res.statusText}`);
      map.cloud = await res.arrayBuffer();
      if (map.cloud.byteLength < map.n * 10) throw new Error("点云文件不完整");
    }
    if (view.name !== name) live.reset();
    view.name = name;
    renderPanel(map);
    build(map);
    $("#empty").hidden = true;
    history.replaceState(null, "", `#${name}`);
    setStatus(status, "");
  } catch (err) {
    setStatus(status, `载入 ${name} 失败：${err.message}`, true);
  }
}

async function start() {
  bindControls();
  resize();
  let list;
  try {
    list = await api("GET", "/api/maps");
  } catch (err) {
    setStatus(status, `读取地图列表失败：${err.message}`, true);
    return;
  }
  const maps = list.maps.filter((m) => !m.error);
  const select = $("#map-select");
  clear(select).append(...maps.map((m) => el("option", { value: m.name, text: m.title })));
  select.disabled = maps.length === 0;
  if (maps.length === 0) {
    const empty = $("#empty");
    empty.hidden = false;
    empty.textContent = `还没有地图。用 tools/routemap/export_map.py 把重建结果导出到 ${list.root}/<名称>/map.json，再刷新本页。`;
    return;
  }
  const wanted = decodeURIComponent(location.hash.slice(1));
  const name = maps.some((m) => m.name === wanted) ? wanted : maps[0].name;
  select.value = name;
  open(name);
}

let last = performance.now();
function frame(now) {
  const dt = Math.min(0.1, (now - last) / 1000);
  last = now;
  if (view.playing && view.map) {
    view.acc += dt * 10; // 10 route frames per second, the rate frames were sampled at
    while (view.acc >= 1) {
      view.acc -= 1;
      if (view.idx < view.map.route.length - 1) place(view.idx + 1);
      else setPlaying(false);
    }
  }
  controls.update();
  renderer.render(scene, camera);
  requestAnimationFrame(frame);
}

start();
requestAnimationFrame(frame);

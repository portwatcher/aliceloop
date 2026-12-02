// Live localization on the Map page: polls GET /api/maps/{name}/live for the
// fixes `aliceloop locate` logs and draws them over the map — a trail of
// located poses, uncertain ones apart, and the newest pose as a marker with
// the camera's forward arrow. Lost frames draw nothing; they only count.
import { api } from "/common.js";

const POLL_MS = 250;
const MAX_TRAIL = 20000;

// createLive wires the drawing to map.js's scene and helpers:
// THREE, token(name) -> Color, discs(verts, colors, px) -> Points,
// scene() -> the current scene, mapName() -> the open map, onFix(fix) for
// the camera follow and out(text) for the status line.
export function createLive({ THREE, token, discs, scene, mapName, onFix, out }) {
  const st = {
    on: false, file: "", offset: 0, timer: 0, busy: false,
    located: [], uncertain: [], counts: { located: 0, uncertain: 0, lost: 0 }, last: null,
    group: null, trail: null, doubt: null, marker: null, arrow: null, active: false,
  };

  function attach() {
    st.group = new THREE.Group();
    const c = token("--map-live");
    st.marker = new THREE.Group();
    st.marker.add(new THREE.Mesh(new THREE.SphereGeometry(0.45, 20, 14), new THREE.MeshBasicMaterial({ color: c })));
    st.arrow = new THREE.ArrowHelper(new THREE.Vector3(0, 0, -1), new THREE.Vector3(), 4, c.getHex(), 1, 0.6);
    st.marker.add(st.arrow);
    st.marker.visible = false;
    st.group.add(st.marker);
    st.group.visible = st.on;
    scene().add(st.group);
    redraw();
  }

  function redraw() {
    if (!st.group) return;
    for (const k of ["trail", "doubt"]) {
      if (st[k]) {
        st.group.remove(st[k]);
        st[k].geometry.dispose();
      }
    }
    const paint = (pts, name, px) => {
      const c = token(name), cols = [];
      for (let i = 0; i < pts.length / 3; i++) cols.push(c.r, c.g, c.b);
      const p = discs(pts, cols, px);
      st.group.add(p);
      return p;
    };
    st.trail = paint(st.located, "--map-live", 4);
    st.doubt = paint(st.uncertain, "--map-live-uncertain", 3);
    if (st.last && st.last.p) {
      st.marker.visible = true;
      st.marker.position.set(...st.last.p);
      st.arrow.setDirection(new THREE.Vector3(...st.last.f).normalize());
    }
  }

  function clearTrail() {
    st.located = [];
    st.uncertain = [];
    st.counts = { located: 0, uncertain: 0, lost: 0 };
    st.last = null;
    if (st.marker) st.marker.visible = false;
    redraw();
    say();
  }

  function add(fixes) {
    for (const f of fixes) {
      st.counts[f.state] = (st.counts[f.state] || 0) + 1;
      if (f.p && f.state === "located") st.located.push(...f.p);
      else if (f.p && f.state === "uncertain") st.uncertain.push(...f.p);
      if (f.p && f.state === "located") st.last = f;
    }
    if (st.located.length > MAX_TRAIL * 3) st.located = st.located.slice(-MAX_TRAIL * 3);
    if (st.uncertain.length > MAX_TRAIL * 3) st.uncertain = st.uncertain.slice(-MAX_TRAIL * 3);
    const newest = fixes[fixes.length - 1];
    if (newest) say(newest);
    redraw();
    if (st.last && newest === st.last) onFix(st.last);
  }

  const mmss = (t) => `${Math.floor(t / 60)}:${(t % 60).toFixed(1).padStart(4, "0")}`;
  const names = { located: "已定位", uncertain: "不确定", lost: "无法定位" };

  function say(f) {
    const n = st.counts;
    const tally = `已定位 ${n.located} · 不确定 ${n.uncertain} · 无法定位 ${n.lost}`;
    if (!st.file) return out("还没有定位记录。运行 aliceloop locate 后，这里显示最新结果。");
    const run = st.active ? "定位进行中" : "定位已停止";
    if (!f) return out(`${run}（${st.file}）· ${tally}`);
    const where = f.p ? ` · 路线 ${mmss(f.route_t)} · 偏离 ${f.offset.toFixed(1)}` : "";
    out(`${run} · ${names[f.state] || f.state}（${f.mode === "track" ? "跟踪" : "检索"}，内点 ${f.inliers}）${where}` +
      ` · ${Math.round(f.ms)} ms，往返 ${Math.round(f.round_ms)} ms · ${tally}`);
  }

  async function poll() {
    st.timer = 0;
    if (!st.on || st.busy || !mapName()) return schedule();
    st.busy = true;
    try {
      const q = `?file=${encodeURIComponent(st.file)}&after=${st.offset}`;
      const r = await api("GET", `/api/maps/${encodeURIComponent(mapName())}/live${q}`);
      if (r.reset || r.file !== st.file) clearTrail();
      st.file = r.file || "";
      st.offset = r.offset || 0;
      st.active = r.active;
      if (r.fixes.length) add(r.fixes);
      else say(st.last);
    } catch (err) {
      out(`读取实时定位失败：${err.message}`);
    } finally {
      st.busy = false;
      schedule();
    }
  }

  function schedule() {
    if (st.on && !st.timer) st.timer = setTimeout(poll, POLL_MS);
  }

  function setOn(on) {
    st.on = on;
    if (st.group) st.group.visible = on;
    if (on) poll();
    else out("");
  }

  // A new map starts from that map's newest log.
  function reset() {
    st.file = "";
    st.offset = 0;
    clearTrail();
  }

  return { attach, setOn, reset, clear: clearTrail, get on() { return st.on; } };
}

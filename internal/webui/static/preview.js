// The Build page's recipe preview: the recipe as the harness saved it, the
// done report, the screen catalog and the verification state, and a frame
// of the session with the screens' and nodes' ROIs drawn over it.
import { api, badge, clear, el, pretty, svg } from "/common.js";

// roisOf collects a node's ROIs: its own and those of the nodes an
// all_of / any_of recognition combines.
function roisOf(nodes, name, depth = 0, seen = new Set()) {
  const n = nodes.get(name);
  if (!n || depth > 4 || seen.has(name)) return [];
  seen.add(name);
  const r = n.recognition || {};
  const out = r.roi ? [r.roi] : [];
  for (const child of [...(r.all_of || []), ...(r.any_of || [])]) out.push(...roisOf(nodes, child, depth + 1, seen));
  return out;
}

export class Preview {
  constructor(ui) {
    this.ui = ui;
    this.id = null;
    this.data = null;
    this.image = "";
    this.hot = "";
    this.pending = null;
    ui.pick.addEventListener("change", () => {
      ui.follow.checked = false;
      this.show(ui.pick.value);
    });
    ui.follow.addEventListener("change", () => ui.follow.checked && this.data && this.show(this.latest()));
  }

  // attach points the preview at a build and loads it.
  attach(id) {
    this.id = id;
    this.data = null;
    this.image = "";
    this.hot = "";
    this.ui.json.href = `/api/builds/${id}/recipe.json`;
    this.ui.zip.href = `/api/builds/${id}/export`;
    clear(this.ui.pick);
    return this.refresh();
  }

  // soon refreshes at most every 600 ms while events arrive.
  soon() {
    if (this.pending) return;
    this.pending = setTimeout(() => {
      this.pending = null;
      this.refresh();
    }, 600);
  }

  async refresh() {
    if (!this.id) return;
    const id = this.id;
    try {
      const data = await api("GET", `/api/builds/${id}/recipe`);
      if (id !== this.id) return;
      this.data = data;
      this.render();
    } catch (e) {
      this.ui.status.textContent = e.message;
    }
  }

  latest() {
    const imgs = this.data.images;
    return imgs.length ? imgs[imgs.length - 1].id : "";
  }

  // follow selects a new image when following the newest.
  follow(imageID) {
    if (this.ui.follow.checked && imageID) this.image = imageID;
  }

  select(imageID) {
    this.ui.follow.checked = false;
    this.image = imageID;
    if (this.data) this.show(imageID);
  }

  render() {
    const d = this.data;
    const r = d.recipe;
    const ui = this.ui;
    ui.status.textContent = r
      ? `${r.name} · ${r.game.title || r.game.id || "未命名游戏"}${r.client_size ? ` · 客户区 ${r.client_size[0]}×${r.client_size[1]}` : ""} · ${r.nodes.length} 个节点 · ${d.status.recipe_dir}`
      : `还没有 recipe.json（${d.status.recipe_dir}）`;
    const open = d.report.open || [];
    clear(ui.report).append(
      el("div", { class: "row" }, badge(d.report.verified ? "verified" : "running", d.report.verified ? "完成条件全部满足" : `还有 ${open.length} 项未完成`),
        d.start_screen_seen ? el("span", { class: "small muted" }, `起始画面已在 ${d.start_screen_seen} 上识别，输入工具已启用`) : el("span", { class: "small muted" }, "起始画面尚未在实时画面上识别，输入工具未启用")),
      open.length ? el("details", {}, el("summary", { class: "small" }, "未完成的条件"), el("ul", { class: "small" }, open.map((o) => el("li", {}, o)))) : "");
    const pick = ui.pick;
    const before = pick.value;
    clear(pick);
    for (const img of d.images) {
      const source = img.source.length > 48 ? "…" + img.source.slice(-47) : img.source;
      pick.append(el("option", { value: img.id, title: img.source }, `${img.id} · ${source}${img.live ? "" : "（非实时）"} · ${img.width}×${img.height}`));
    }
    if (!this.image || ui.follow.checked) this.image = this.latest();
    pick.value = this.image || before;
    this.renderLists();
    this.show(this.image);
  }

  renderLists() {
    const d = this.data;
    const r = d.recipe;
    const ui = this.ui;
    const sigs = new Map(((r && r.screens) || []).map((s) => [s.name, s.signature]));
    const item = (it, extra, key) => el("li", {
      class: this.hot === key ? "selected" : "",
      tabindex: key ? "0" : null,
      onclick: key ? () => this.highlight(key, it.image) : null,
      onkeydown: key ? (e) => (e.key === "Enter" || e.key === " ") && (e.preventDefault(), this.highlight(key, it.image)) : null,
    }, badge(it.ok ? "ok" : it.evidence ? "warn" : "", it.ok ? "已确认" : it.evidence ? "已过期" : "未确认"),
      el("span", { class: "grow" }, el("strong", { class: "mono" }, it.name), extra ? el("span", { class: "muted small" }, " ", extra) : "",
        it.note ? el("div", { class: "small muted" }, it.note) : "", it.evidence ? el("div", { class: "small muted mono" }, it.evidence + (it.image ? " · " + it.image : "")) : ""));
    fill(ui.screens, d.screens, (it) => item(it, sigs.has(it.name) ? `签名 ${sigs.get(it.name)}` : "", "screen:" + it.name), "目录里还没有画面");
    fill(ui.entries, d.entries, (it) => item(it, "", ""), "清单里还没有 entry");
    fill(ui.nodes, d.nodes, (it) => item(it, "", "node:" + it.name), "没有需要在实时画面上确认的节点");
    fill(ui.assumptions, d.assumptions, (a) => el("li", {},
      badge(a.evidence ? "ok" : "warn", a.evidence ? "已证实" : "待证实"),
      el("span", { class: "grow" }, el("strong", { class: "mono" }, a.id), a.field ? el("span", { class: "mono small muted" }, " " + a.field) : "",
        el("div", {}, a.assumption), el("div", { class: "small muted" }, `原因：${a.reason} · 验证：${a.verify}`),
        a.evidence ? el("div", { class: "small muted mono" }, a.evidence) : "")), "没有假设");
  }

  highlight(key, imageID) {
    this.hot = this.hot === key ? "" : key;
    if (imageID && this.hot) {
      this.ui.follow.checked = false;
      this.image = imageID;
      this.ui.pick.value = imageID;
    }
    this.renderLists();
    this.show(this.image);
  }

  // show draws image id with the ROIs scaled from the recipe's client
  // size (or the frame's own size) to the displayed size.
  show(id) {
    const wrap = this.ui.frame;
    const d = this.data;
    if (!id || !d) return;
    this.image = id;
    const info = d.images.find((i) => i.id === id);
    if (!info) return;
    const r = d.recipe;
    const [w, h] = r && r.client_size && r.client_size.length === 2 ? r.client_size : [info.width, info.height];
    const overlay = svg("svg", { viewBox: `0 0 ${w} ${h}`, preserveAspectRatio: "none", "aria-hidden": "true" });
    if (r) {
      const nodes = new Map(r.nodes.map((n) => [n.name, n]));
      const draw = (key, name, cls) => {
        for (const roi of roisOf(nodes, name)) {
          const g = svg("g", { class: `roi ${cls}${this.hot === key ? " hot" : ""}` },
            svg("rect", { x: roi[0], y: roi[1], width: roi[2], height: roi[3] }),
            svg("text", { x: roi[0] + 3, y: Math.max(12, roi[1] - 4) }, name));
          overlay.append(g);
        }
      };
      for (const s of r.screens || []) draw("screen:" + s.name, s.signature, "screen");
      for (const n of d.nodes) draw("node:" + n.name, n.name, "node");
    }
    const img = el("img", { src: `/api/builds/${this.id}/images/${id}.png`, alt: `${id}（${info.source}）` });
    clear(wrap).append(img, overlay);
  }
}

function fill(list, items, render, empty) {
  clear(list);
  if (!items || !items.length) {
    list.append(el("li", {}, el("span", { class: "muted small" }, empty)));
    return;
  }
  for (const it of items) list.append(render(it));
}

// argsLine is a call's arguments on one line.
export function argsLine(args) {
  const text = typeof args === "string" ? args : JSON.stringify(args);
  return text.length > 140 ? text.slice(0, 139) + "…" : text;
}

export { pretty };

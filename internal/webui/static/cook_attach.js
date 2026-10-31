// The Cook page's attachments: files dropped on the start panel, pasted
// (screenshots, files copied in Explorer, local paths as text), picked
// with the file buttons, or typed one path per line. Files the browser
// hands over by content are uploaded into a staging area and typed there
// (POST /api/cooks/uploads); paths are typed where they are (POST
// /api/cooks/attachments). In the desktop window the drop's real paths
// come from the window (GET /api/desktop/drop), so nothing is uploaded and
// a dropped .exe can be the game. Every chip shows the kind the server
// gave it, as harness.Attach types files for the terminal.
import { api, clear, el, setStatus } from "/common.js";

export const kindText = {
  recipe: "基础配方",
  run: "运行证据",
  text: "任务文本",
  image: "参考图",
  executable: "游戏",
  file: "配方文件",
};

// Client-side copies of the server's limits (cook_uploads.go), so a large
// drop fails before it uploads.
const maxFile = 256 << 20;
const maxStage = 1 << 30;

const pathLine = /^(?:"[^"]+"|'[^']+'|(?:[A-Za-z]:[\\/]|\\\\|\/|~[\\/]|file:\/\/).+)$/;

// pastedPaths returns the lines of a paste when every line is a local
// path (or a file:// URL), else null.
export function pastedPaths(text) {
  const lines = text.split(/\r?\n/).map((l) => l.trim()).filter(Boolean);
  if (!lines.length || !lines.every((l) => pathLine.test(l))) return null;
  return lines.map((l) => {
    l = l.replace(/^["']|["']$/g, "");
    if (l.startsWith("file://")) {
      try {
        const u = new URL(l);
        l = decodeURIComponent(u.pathname);
        if (/^\/[A-Za-z]:\//.test(l)) l = l.slice(1).replaceAll("/", "\\");
      } catch {}
    }
    return l;
  });
}

const size = (n) => (n >= 1 << 20 ? `${(n / (1 << 20)).toFixed(1)} MiB` : n >= 1024 ? `${Math.round(n / 1024)} KiB` : `${n} B`);

// readEntry walks a dropped directory entry into [{file, path}].
async function readEntry(entry, out) {
  if (entry.isFile) {
    const file = await new Promise((ok, fail) => entry.file(ok, fail));
    out.push({ file, path: entry.fullPath.replace(/^\/+/, "") });
    return;
  }
  const reader = entry.createReader();
  for (;;) {
    const batch = await new Promise((ok, fail) => reader.readEntries(ok, fail));
    if (!batch.length) break;
    for (const e of batch) await readEntry(e, out);
  }
}

export class Attachments {
  // ui: {chips, status, zone, task}; hooks: onChange(list), onGame(path).
  constructor(ui, hooks) {
    this.ui = ui;
    this.hooks = hooks;
    this.list = []; // {key, name, kind, size, ref, staged, item, base, run, busy, error}
    this.stage = "";
    this.note = ""; // a hint that stays beside chip errors (a skipped .exe)
    this.desktop = { window: false, drop_seq: 0 };
    this.seq = 0;
    api("GET", "/api/desktop").then((d) => (this.desktop = d)).catch(() => {});
  }

  get window() {
    return !!this.desktop.window;
  }

  // body is what the start request lists.
  body() {
    const ok = this.list.filter((a) => !a.busy && !a.error);
    return { attachments: ok.filter((a) => !a.staged).map((a) => a.ref), staged: ok.filter((a) => a.staged).map((a) => a.ref) };
  }

  busy() {
    return this.list.some((a) => a.busy);
  }

  bad() {
    return this.list.filter((a) => a.error);
  }

  base() {
    return this.list.find((a) => a.kind === "recipe" && !a.error && !a.busy) || null;
  }

  // runs are the attached runs' evidence (several are allowed).
  runs() {
    return this.list.filter((a) => a.kind === "run" && !a.error && !a.busy);
  }

  // reset forgets the chips after a cook started; the staged files stay
  // for the session that read them.
  reset() {
    this.list = [];
    this.stage = this.note = "";
    this.status("");
    this.render();
  }

  status(text, isError) {
    setStatus(this.ui.status, text, isError);
  }

  chip(name) {
    const a = { key: ++this.seq, name, kind: "", busy: true };
    this.list.push(a);
    this.render();
    return a;
  }

  // accept files a typed attachment replaces or refuses: one base recipe,
  // and the executable goes to the game step instead of a chip.
  accept(a, view) {
    Object.assign(a, { kind: view.kind, name: view.name || a.name, size: view.size, ref: view.ref, base: view.base, run: view.run, busy: false });
    if (a.kind === "executable") {
      this.list = this.list.filter((x) => x !== a);
      this.hooks.onGame(view.path);
      return;
    }
    if (a.kind === "recipe" && this.list.some((x) => x !== a && x.kind === "recipe" && !x.error)) {
      a.error = "一次烹制只派生一个基础配方；先移除另一个";
    }
  }

  // addPaths types local paths, installed recipe names, run ids or
  // example:<name>.
  async addPaths(paths) {
    if (!paths.length) return;
    const chips = paths.map((p) => this.chip(p.split(/[\\/]/).pop() || p));
    try {
      const r = await api("POST", "/api/cooks/attachments", { paths });
      r.attachments.forEach((t, i) => {
        const a = chips[i];
        if (t.error) Object.assign(a, { busy: false, error: t.error });
        else this.accept(a, { ...t.attachment, ref: t.attachment.ref });
      });
    } catch (e) {
      for (const a of chips) Object.assign(a, { busy: false, error: e.message });
    }
    this.changed();
  }

  // addFiles uploads [{file, path}] groups: one item per dropped file or
  // top-level folder.
  async addFiles(entries) {
    const groups = new Map();
    const exes = [];
    for (const e of entries) {
      if (/\.exe$/i.test(e.path)) {
        exes.push(e.path);
        continue;
      }
      const top = e.path.includes("/") ? e.path.split("/")[0] + "/" : e.path;
      if (!groups.has(top)) groups.set(top, []);
      groups.get(top).push(e);
    }
    if (exes.length) {
      this.note = `${exes.join("、")}：游戏的 .exe 不上传。请在第 2 步填写它的路径，或选择记住的游戏${this.window ? "" : "（在桌面窗口里拖入会直接带上路径）"}。`;
      this.status(this.note, true);
    }
    for (const [top, files] of groups) await this.upload(top.replace(/\/$/, ""), files);
    this.changed();
  }

  async upload(name, files) {
    const total = files.reduce((n, f) => n + f.file.size, 0);
    const a = this.chip(name + (files.length > 1 ? `（${files.length} 个文件）` : ""));
    const big = files.find((f) => f.file.size > maxFile);
    if (big || total > maxStage) {
      Object.assign(a, { busy: false, error: big ? `${big.path} 超过 256 MiB` : `共 ${size(total)}，超过 1 GiB` });
      return;
    }
    let item = "";
    try {
      for (const [i, f] of files.entries()) {
        if (files.length > 1) this.status(`正在上传 ${name}：${i + 1}/${files.length}`);
        const q = new URLSearchParams({ stage: this.stage, item, path: f.path });
        const r = await api("POST", `/api/cooks/uploads?${q}`, f.file);
        this.stage = r.stage;
        item = r.item;
        a.item = item;
      }
      const r = await api("POST", `/api/cooks/uploads/${this.stage}/${item}`);
      const views = r.attachments;
      this.accept(a, { ...views[0], ref: views[0].ref });
      a.staged = true;
      for (const v of views.slice(1)) {
        const more = { key: ++this.seq, staged: true, item, busy: true };
        this.list.push(more);
        this.accept(more, v);
      }
      if (files.length > 1) this.status(`已上传 ${name}（${files.length} 个文件，${size(total)}）。`);
    } catch (e) {
      Object.assign(a, { busy: false, error: e.message });
      if (item) api("DELETE", `/api/cooks/uploads/${this.stage}/${item}`).catch(() => {});
    }
  }

  async remove(a) {
    this.list = this.list.filter((x) => x !== a);
    if (a.error && !this.bad().length) this.status(this.note, !!this.note);
    if (a.staged && a.item && !this.list.some((x) => x.item === a.item)) {
      api("DELETE", `/api/cooks/uploads/${this.stage}/${a.item}`).catch(() => {});
    }
    this.changed();
  }

  changed() {
    this.render();
    this.hooks.onChange(this.list);
  }

  render() {
    clear(this.ui.chips);
    for (const a of this.list) {
      const label = a.busy ? "…" : a.error ? "错误" : kindText[a.kind] || a.kind;
      this.ui.chips.append(el("li", { class: "chip" + (a.busy ? " busy" : "") + (a.error ? " bad" : ""), title: a.error || a.ref || "" },
        el("span", { class: "kind " + (a.kind || "") }, label),
        el("span", { class: "name" }, a.name),
        a.size ? el("span", { class: "muted" }, size(a.size)) : "",
        el("button", { type: "button", "aria-label": `移除 ${a.name}`, title: "移除", disabled: a.busy, onclick: () => this.remove(a) }, "×")));
    }
    const bad = this.bad();
    if (bad.length) this.status([this.note, ...bad.map((a) => `${a.name}：${a.error}`)].filter(Boolean).join("；"), true);
  }

  // drop handles a drop on the start panel. In the desktop window the
  // window reports the paths, and they win over the File objects.
  async drop(dt) {
    const after = this.desktop.drop_seq || 0;
    const files = [...(dt.files || [])];
    const entries = [];
    const items = [...(dt.items || [])].filter((i) => i.kind === "file");
    // Entries and text are readable only while the event runs.
    const roots = items.map((i) => (i.webkitGetAsEntry ? i.webkitGetAsEntry() : null));
    const text = dt.getData ? dt.getData("text/plain") : "";
    if (this.window && files.length) {
      try {
        const d = await api("GET", `/api/desktop/drop?after=${after}`);
        this.desktop.drop_seq = d.seq;
        if (d.paths.length) return this.addPaths(d.paths);
      } catch {}
    }
    try {
      if (roots.length && roots.every(Boolean)) {
        for (const r of roots) await readEntry(r, entries);
      } else {
        for (const f of files) entries.push({ file: f, path: f.name });
      }
    } catch (e) {
      this.status(`读取拖入的文件失败：${e.message}`, true);
      return;
    }
    if (entries.length) return this.addFiles(entries);
    const paths = text && pastedPaths(text);
    if (paths) return this.addPaths(paths);
  }

  // paste takes clipboard files (a screenshot tool's image, files copied
  // in Explorer where the browser exposes them) or pasted local paths; it
  // returns whether it took the paste.
  paste(ev) {
    const cd = ev.clipboardData;
    if (!cd) return false;
    const files = [...cd.files];
    if (files.length) {
      ev.preventDefault();
      const stamp = new Date().toTimeString().slice(0, 8).replaceAll(":", "");
      this.addFiles(files.map((f, i) => {
        const generic = /^image\.(png|jpe?g|gif)$/i.test(f.name) || !f.name;
        const ext = (f.type.split("/")[1] || "png").replace("jpeg", "jpg");
        return { file: f, path: generic ? `screenshot-${stamp}${files.length > 1 ? "-" + (i + 1) : ""}.${ext}` : f.name };
      }));
      return true;
    }
    const paths = pastedPaths(cd.getData("text/plain") || "");
    if (paths) {
      ev.preventDefault();
      this.addPaths(paths);
      return true;
    }
    return false;
  }

  // pick opens the desktop window's native dialog (paths), or the page's
  // file input (uploads).
  async pick(folder, input) {
    if (!this.window) {
      input.click();
      return;
    }
    try {
      const r = await api("POST", "/api/desktop/pick", { folder });
      await this.addPaths(r.paths);
    } catch (e) {
      this.status(e.message, true);
    }
  }

  // fromInput uploads what a file input picked; a folder input's files
  // carry webkitRelativePath.
  fromInput(input) {
    const entries = [...input.files].map((f) => ({ file: f, path: f.webkitRelativePath || f.name }));
    input.value = "";
    return this.addFiles(entries);
  }
}

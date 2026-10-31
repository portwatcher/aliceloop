// Helpers shared by the console pages. Every element is built with
// textContent, never innerHTML, so recipe and model text cannot inject
// markup.

// el builds an element: el("li", {class: "x", onclick: f}, "text", child).
export function el(tag, attrs, ...children) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k.startsWith("on")) node.addEventListener(k.slice(2), v);
    else if (k === "class") node.className = v;
    else if (k === "text") node.textContent = v;
    else if (k in node && typeof v !== "string") node[k] = v;
    else node.setAttribute(k, v === true ? "" : v);
  }
  for (const c of children.flat()) {
    if (c === undefined || c === null || c === false) continue;
    node.append(c instanceof Node ? c : String(c));
  }
  return node;
}

export const $ = (sel, root = document) => root.querySelector(sel);

// svg builds an SVG element with attributes.
export function svg(tag, attrs, ...children) {
  const node = document.createElementNS("http://www.w3.org/2000/svg", tag);
  for (const [k, v] of Object.entries(attrs || {})) node.setAttribute(k, v);
  for (const c of children) node.append(c instanceof Node ? c : String(c));
  return node;
}

// api calls the console's JSON API and throws the server's message.
export async function api(method, path, body) {
  const init = { method, headers: {} };
  if (body instanceof FormData || body instanceof Blob) init.body = body;
  else if (body !== undefined) {
    init.headers["Content-Type"] = "application/json";
    init.body = JSON.stringify(body);
  }
  const res = await fetch(path, init);
  const text = await res.text();
  let data = null;
  try {
    data = text ? JSON.parse(text) : null;
  } catch {
    data = { error: text.trim() };
  }
  if (!res.ok) {
    const err = new Error((data && data.error) || res.statusText);
    err.status = res.status;
    err.data = data;
    throw err;
  }
  return data;
}

// follow opens a server-sent event stream: handlers by event type, and
// onEnd once the run or cook ended. close() stops following.
export function follow(path, handlers, onEnd) {
  const source = new EventSource(path);
  for (const [type, f] of Object.entries(handlers)) {
    source.addEventListener(type, (e) => {
      try {
        f(JSON.parse(e.data), Number(e.lastEventId));
      } catch (err) {
        console.error(type, err);
      }
    });
  }
  source.addEventListener("end", () => {
    source.close();
    if (onEnd) onEnd();
  });
  return { close: () => source.close() };
}

// time formats a timestamp as a local clock time.
export function clock(t) {
  if (!t) return "";
  const d = new Date(t);
  return isNaN(d) ? "" : d.toLocaleTimeString(undefined, { hour12: false });
}

export function dateTime(t) {
  if (!t) return "";
  const d = new Date(t);
  return isNaN(d) ? "" : d.toLocaleString(undefined, { hour12: false });
}

// stateText names a run, entry or cook state in Chinese.
const states = {
  pending: "待运行",
  preparing: "准备中",
  running: "运行中",
  stopping: "停止中",
  passed: "通过",
  failed: "失败",
  skipped: "跳过",
  stopped: "已停止",
  "not run": "未运行",
  verified: "已验证",
  capped: "达到上限",
  engine_gap: "引擎缺口",
};
export const stateText = (s) => states[s] || s || "";

export function badge(state, text) {
  return el("span", { class: "badge " + String(state || "").replace(/\s+/g, "_") }, text || stateText(state));
}

// setStatus writes the page's live status line.
export function setStatus(node, text, isError) {
  node.textContent = text;
  node.classList.toggle("error", !!isError);
}

// pretty formats JSON text, or returns it unchanged.
export function pretty(text) {
  if (typeof text !== "string") return JSON.stringify(text, null, 2);
  try {
    return JSON.stringify(JSON.parse(text), null, 2);
  } catch {
    return text;
  }
}

export function clear(node) {
  while (node.firstChild) node.firstChild.remove();
  return node;
}

// scrollIfNear keeps a log pinned to its end while the reader is there.
export function appendScrolling(list, item, limit = 2000) {
  const near = list.scrollHeight - list.scrollTop - list.clientHeight < 40;
  list.append(item);
  while (list.children.length > limit) list.firstChild.remove();
  if (near) list.scrollTop = list.scrollHeight;
}

// The dependency gate. Every page imports this module, so every page
// starts it: while MaaFramework or the OCR models are missing, or being
// installed, the page's header and main are inert and dimmed and one
// panel lists the dependencies with the install's progress and one
// button, 安装依赖. The server refuses runs and cooks meanwhile too. When
// the checks pass the panel goes and the page is usable, without a
// reload; pages that care listen for the window's "deps-ready" event.
const depTitles = { maa: "MaaFramework 运行时", ocr: "OCR 模型", models: "分类模型", interception: "Windows 键鼠驱动" };
const stageTitles = { release: "查询最新发行版", download: "下载", verify: "校验", extract: "解压", ocr: "下载 OCR 模型", models: "下载分类模型", permission: "等待管理员授权", restart: "等待重启 Windows" };
const gated = (st) => !st.ready || st.installing;
const gate = { panel: null, stream: null, last: null };

function mb(n) {
  return (n / 1048576).toFixed(1);
}

function depRow(d, st) {
  let state = "bad";
  let text = "缺失";
  if (d.ok) [state, text] = ["ok", "已就绪"];
  else if (st.installing && st.progress && st.progress.dep === d.name) [state, text] = ["running", "安装中"];
  else if (d.restart_required) [state, text] = ["warn", "需重启"];
  else if (!d.required) [state, text] = ["warn", "可选"];
  else if (d.manual) [state, text] = ["warn", "需处理"];
  const detail = d.ok ? [d.version, d.path].filter(Boolean).join(" · ") : d.detail === "not installed" ? "未安装" : d.detail;
  return el(
    "li",
    {},
    badge(state, text),
    el(
      "span",
      { class: "grow" },
      el("strong", {}, depTitles[d.name] || d.title),
      " ",
      el("span", { class: "muted small" }, detail || ""),
      !d.ok && d.url ? [" ", el("a", { href: d.url, target: "_blank", rel: "noopener", class: "small" }, "手动获取")] : null,
    ),
  );
}

function progressRow(p) {
  if (!p) return el("p", { class: "muted small" }, "正在检查…");
  const stage = stageTitles[p.stage] || p.stage;
  const what = p.message ? `${stage}：${p.message}` : stage;
  const bar = el("progress", { max: p.total > 0 ? p.total : undefined, value: p.total > 0 ? p.done : undefined, "aria-label": "安装进度" });
  if (p.total <= 0) bar.removeAttribute("value");
  const amount = p.total > 0 ? `${mb(p.done)} / ${mb(p.total)} MB（${Math.floor((p.done * 100) / p.total)}%）` : p.done > 0 ? `${mb(p.done)} MB` : "";
  return el("div", { class: "gate-progress" }, bar, el("p", { class: "small" }, what, amount ? " " : "", amount));
}

function lockPage(locked) {
  for (const node of document.querySelectorAll("body > header, body > main")) {
    node.inert = locked;
    node.classList.toggle("gated", locked);
    if (locked) node.setAttribute("aria-hidden", "true");
    else node.removeAttribute("aria-hidden");
  }
}

function showDeps(st) {
  gate.last = st;
  if (!gated(st)) {
    if (gate.panel) {
      gate.panel.remove();
      gate.panel = null;
      lockPage(false);
      window.dispatchEvent(new CustomEvent("deps-ready", { detail: st }));
    }
    return;
  }
  const missing = st.deps.filter((d) => d.required && !d.ok);
  const restarting = missing.some((d) => d.restart_required);
  const installingDriver = st.deps.some((d) => d.name === "interception" && !d.ok && !d.manual && !d.restart_required);
  const canInstall = st.deps.some((d) => !d.ok && !d.manual && !d.restart_required);
  const canRecheck = missing.some((d) => d.manual && !d.restart_required);
  const button = el("button", { type: "button", class: "primary", disabled: st.installing || (!canInstall && !canRecheck), onclick: installDeps }, st.installing ? "正在安装…" : canInstall ? "安装依赖" : restarting ? "等待重启 Windows" : "重新检查");
  const panel = el(
    "section",
    { class: "panel gate", role: "region", "aria-labelledby": "gate-title", "aria-busy": st.installing ? "true" : "false" },
    el("h2", { id: "gate-title" }, st.installing ? "正在安装依赖" : restarting ? "需要重启 Windows" : canInstall ? "需要安装依赖" : "需要处理依赖"),
    el(
      "p",
      { class: "muted" },
      st.installing
        ? restarting
          ? "正在安装其余依赖。键鼠驱动已安装，完成后请重启 Windows 并重新打开 AliceLoop。"
          : installingDriver
            ? "AliceLoop 正在下载并校验官方组件。键鼠驱动安装时会请求管理员授权，安装后需要重启 Windows。"
            : "AliceLoop 正在下载并校验所需组件，完成后控制台自动可用。"
        : restarting
          ? "键鼠驱动已安装。请保存其他工作，重启 Windows 后重新打开 AliceLoop；重启前不会重复安装驱动。"
          : `运行和烹制配方需要${missing.map((d) => depTitles[d.name] || d.title).join("和") || "以下组件"}。已有组件不会重复安装；请按下方状态处理。`,
    ),
    el("ul", { class: "list" }, st.deps.map((d) => depRow(d, st))),
    st.installing ? progressRow(st.progress) : null,
    st.error ? el("p", { class: "error", role: "alert" }, `安装失败：${st.error}`) : null,
    el("div", { class: "row" }, button, st.error ? el("span", { class: "muted small" }, "按错误提示处理后可重试；已下载的部分会接着下载。") : null),
  );
  if (gate.panel) gate.panel.replaceWith(panel);
  else {
    const header = document.querySelector("body > header");
    if (header) header.after(panel);
    else document.body.prepend(panel);
    lockPage(true);
  }
  gate.panel = panel;
}

function followDeps(after) {
  if (gate.stream) return;
  gate.stream = follow(`/api/deps/events?after=${after}`, {
    deps: (st) => {
      showDeps(st);
      if (!gated(st)) {
        gate.stream.close();
        gate.stream = null;
      }
    },
  });
}

async function installDeps() {
  try {
    const st = await api("POST", "/api/deps/install");
    showDeps(st);
    followDeps(st.seq);
  } catch (e) {
    showDeps({ ...(gate.last || { deps: [] }), ready: false, installing: false, error: e.message });
  }
}

async function startGate() {
  let st;
  try {
    st = await api("GET", "/api/deps");
  } catch {
    return;
  }
  if (!st.managed) return;
  showDeps(st);
  if (gated(st)) followDeps(st.seq);
}

startGate();

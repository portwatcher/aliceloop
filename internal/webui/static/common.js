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
// onEnd once the run or build ended. close() stops following.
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

// stateText names a run, entry or build state in Chinese.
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

// The update banner. Every page loads this module: when the console
// found a newer AliceLoop on GitHub, a bar under the header names it and
// offers 更新并重启, which downloads and checks the release, puts it in
// place of the executable and restarts the console. In the desktop window
// a new window opens; in the browser this page reloads once the new
// console answers. 稍后 hides the bar for that version on this computer.
// The Settings page shows the same state in its 版本与更新 section
// (settings_update.js, through onUpdate).
import { api, el, follow } from "/common.js";

const dismissKey = "aliceloop.update.dismissed";
const stageText = { download: "正在下载", verify: "正在校验" };
const state = { view: null, stream: null, bar: null, listeners: [], actionError: "", dismissed: "", waiting: false };

function dismissed(version) {
  try {
    return localStorage.getItem(dismissKey) === version;
  } catch {
    return false;
  }
}

function dismiss(version) {
  try {
    localStorage.setItem(dismissKey, version);
  } catch {
    // Without storage the bar stays hidden until the page reloads.
  }
  state.dismissed = version;
  renderBar(state.view);
}

const mb = (n) => (n / 1048576).toFixed(1);

// onUpdate calls f with every new state, the current one first.
export function onUpdate(f) {
  state.listeners.push(f);
  if (state.view) f(state.view);
}

function show(v) {
  state.view = v;
  for (const f of state.listeners) f(v);
  renderBar(v);
  if (v.checking || v.installing) followUpdates(v.seq);
  if (v.restarting) awaitRestart(v.installed);
}

function followUpdates(after) {
  if (state.stream) return;
  state.stream = follow(`/api/update/events?after=${after}`, {
    update: (v) => {
      show(v);
      if (!v.checking && !v.installing && state.stream) {
        state.stream.close();
        state.stream = null;
      }
    },
  });
}

// awaitRestart reloads the page once the restarted console reports the
// installed version (the browser console; the desktop window is gone).
function awaitRestart(version) {
  if (state.waiting) return;
  state.waiting = true;
  const started = Date.now();
  const poll = async () => {
    try {
      const v = await api("GET", "/api/update");
      if (v.current === version) {
        location.reload();
        return;
      }
    } catch {
      // The console is between processes.
    }
    if (Date.now() - started > 90000) {
      state.actionError = "新版本没有按时启动；请手动打开 AliceLoop。";
      renderBar(state.view);
      return;
    }
    setTimeout(poll, 1000);
  };
  setTimeout(poll, 1500);
}

// checkNow asks GitHub again and returns the new state.
export async function checkNow() {
  const v = await api("POST", "/api/update/check");
  show(v);
  return v;
}

// install starts 更新并重启.
export async function install() {
  state.actionError = "";
  try {
    show(await api("POST", "/api/update/install"));
  } catch (e) {
    state.actionError = e.message;
    if (state.view) show(state.view);
  }
}

async function restart() {
  state.actionError = "";
  try {
    show(await api("POST", "/api/update/restart"));
  } catch (e) {
    state.actionError = e.message;
    renderBar(state.view);
  }
}

function progressLine(v) {
  const p = v.progress;
  const what = `${(p && stageText[p.stage]) || "正在准备"} AliceLoop ${v.latest.version}…`;
  if (!p || p.stage !== "download" || p.total <= 0) return [el("span", {}, what), el("progress", { "aria-label": "下载进度" })];
  return [
    el("span", {}, `${what} ${mb(p.done)} / ${mb(p.total)} MB`),
    el("progress", { max: p.total, value: p.done, "aria-label": "下载进度" }),
  ];
}

// barContent is the bar for v, or null when none shows.
function barContent(v) {
  const latest = v.latest;
  const error = state.actionError || v.install_error;
  const errorLine = error ? el("span", { class: "error", role: "alert" }, `更新失败：${error}`) : null;
  const notes = latest ? el("a", { href: latest.url, target: "_blank", rel: "noopener" }, "发行说明") : null;
  if (v.restarting && !state.actionError) return [el("span", {}, `已安装 AliceLoop ${v.installed}，正在重启…`)];
  if (v.installed) {
    return [
      el("span", {}, `AliceLoop ${v.installed} 已安装，重启后生效。`),
      errorLine,
      el("button", { type: "button", class: "primary small", onclick: restart }, "立即重启"),
    ];
  }
  if (v.installing) return progressLine(v);
  if (!v.available || dismissed(latest.version) || state.dismissed === latest.version) return null;
  return [
    el("span", {}, el("strong", {}, `AliceLoop ${latest.version}`), ` 已发布（当前 ${v.current}）。`),
    notes,
    errorLine,
    el("span", { class: "grow" }),
    el("button", { type: "button", class: "primary small", onclick: install }, error ? "重试" : "更新并重启"),
    el("button", { type: "button", class: "small", onclick: () => dismiss(latest.version) }, "稍后"),
  ];
}

function renderBar(v) {
  const content = v && v.managed ? barContent(v) : null;
  if (!content) {
    if (state.bar) state.bar.remove();
    state.bar = null;
    return;
  }
  const bar = el("section", { class: "update-bar", role: "region", "aria-label": "AliceLoop 更新", "aria-live": "polite" }, content);
  if (state.bar) state.bar.replaceWith(bar);
  else {
    const header = document.querySelector("body > header");
    if (header) header.after(bar);
    else document.body.prepend(bar);
  }
  state.bar = bar;
}

async function start() {
  try {
    show(await api("GET", "/api/update"));
  } catch {
    // An older console, or none: no banner.
  }
}

start();

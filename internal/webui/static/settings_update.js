// The Settings page's 版本与更新 section: the running version, the newest
// release the last check found, update_check with its source, 检查更新,
// and 更新并重启 when a newer release can be installed. The state is the
// banner's (update.js).
import { $, api, badge, clear, dateTime, setStatus } from "/common.js";
import { sourceState, sourceText } from "/settings_profile.js";
import { checkNow, install, onUpdate } from "/update.js";

const ui = {
  version: $("#update-version"),
  latest: $("#update-latest"),
  auto: $("#update_check"),
  source: $("#update-source"),
  check: $("#update-check-now"),
  install: $("#update-install"),
  status: $("#update-status"),
};

function latestText(v) {
  if (v.checking) return ["正在查询 GitHub 上的最新发行版…", false];
  if (v.error) return [`检查失败：${v.error}`, true];
  if (!v.latest) return [v.checked ? "" : "还没有检查过。", false];
  const l = v.latest;
  const when = [l.published ? `发布于 ${dateTime(l.published)}` : "", v.checked ? `检查于 ${dateTime(v.checked)}` : ""].filter(Boolean).join("，");
  if (!v.newer) return [`已是最新：最新发行版 ${l.version}（${when}）。`, false];
  if (!l.binary) return [`${l.version} 已发布（${when}），但没有这个平台的程序，请到发行页手动获取：${l.url}`, true];
  if (v.dev) return [`${l.version} 已发布（${when}）。源码构建不会替换自己，请到发行页下载：${l.url}`, false];
  return [`${l.version} 已发布（${when}）。`, false];
}

function render(v) {
  if (!v.managed) {
    ui.version.textContent = "这个控制台不检查更新。";
    for (const n of [ui.auto, ui.check]) n.disabled = true;
    return;
  }
  ui.version.textContent = `当前版本 ${v.current}${v.dev ? "（源码构建：只能手动检查，不会自动检查或安装）" : ""}`;
  const [text, bad] = latestText(v);
  setStatus(ui.latest, text, bad);
  const locked = v.auto_source === "env";
  ui.auto.value = !v.auto_source || v.auto_source === "default" ? "" : v.auto ? "on" : "off";
  ui.auto.disabled = locked;
  clear(ui.source).append(badge(sourceState[v.auto_source], sourceText[v.auto_source] || v.auto_source || "默认"));
  ui.source.title = locked ? `${v.auto_env} 已在环境变量中设置，它优先于配置文件；要修改请改环境变量或取消设置它。` : v.auto_env ? `环境变量 ${v.auto_env} 可覆盖此项` : "";
  ui.check.disabled = v.checking || v.installing;
  ui.install.classList.toggle("hidden", !v.available || !!v.installed);
  ui.install.disabled = v.installing;
}

ui.check.addEventListener("click", async () => {
  ui.check.disabled = true;
  setStatus(ui.status, "");
  try {
    await checkNow();
  } catch (e) {
    setStatus(ui.status, e.message, true);
  } finally {
    ui.check.disabled = false;
  }
});

ui.install.addEventListener("click", install);

ui.auto.addEventListener("change", async () => {
  setStatus(ui.status, "正在保存…");
  try {
    await api("PUT", "/api/settings", { update_check: ui.auto.value });
    render(await api("GET", "/api/update"));
    setStatus(ui.status, "已保存");
  } catch (e) {
    setStatus(ui.status, e.message, true);
  }
});

onUpdate(render);

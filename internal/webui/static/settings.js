// The Settings page: the provider profiles (a list with the one in use, an
// editor for one of them: settings_profile.js) and the settings beside
// them, the default budget and run's model fallback, each value with its
// source, then the version and updates (settings_update.js). A value the
// environment sets is read-only here; an API key is write-only and never
// comes back from the server.
import { $, api, badge, clear, dateTime, el, setStatus } from "/common.js";
import { Editor, agentLine, agentName, loginHint, signedText, sourceState, sourceText } from "/settings_profile.js";
import "/settings_update.js";

// The global inputs by setting key.
const globals = {
  budget_usd: $("#budget_usd"),
  decision_provider: $("#decision_provider"),
  escalation: $("#escalation"),
  computer_use: $("#computer_use"),
  run_budget_usd: $("#run_budget_usd"),
  run_model_calls: $("#run_model_calls"),
};
const numeric = new Set(["budget_usd", "run_budget_usd", "run_model_calls"]);
// Caps whose 0 is a real value (the fallback off), shown and sent as 0.
const zeroable = new Set(["run_budget_usd", "run_model_calls"]);

const ui = {
  path: $("#path"),
  keysDir: $("#keys-dir"),
  loadError: $("#load-error"),
  activeNote: $("#active-note"),
  profiles: $("#profiles"),
  add: $("#add"),
  detect: $("#detect"),
  listStatus: $("#list-status"),
  agents: $("#agents"),
  globals: $("#globals"),
  saveGlobals: $("#save-globals"),
  globalsStatus: $("#globals-status"),
  fallback: $("#fallback"),
  llmOption: $('#decision_provider option[value=""]'),
  testPanel: $("#test-panel"),
  testStatus: $("#test-status"),
  testReply: $("#test-reply"),
};

let view = null;
let loaded = {}; // the global values as loaded, to send only what changed

const editor = new Editor({
  onSaved: (v, name) => {
    render(v);
    const p = v.profiles.find((q) => q.name === name);
    if (p) editor.open(v, p);
  },
  onTest: (name) => test(name),
});

function shown(key, f) {
  if (zeroable.has(key)) return f.value === undefined || f.value === null ? "0" : String(f.value);
  if (numeric.has(key)) return f.value ? String(f.value) : "";
  return f.value || "";
}

// statusBadges are a profile's state in a few badges: its key file or the
// agent's login, the spend guard's verdict, and its last connection test.
function statusBadges(p) {
  const out = [];
  if (p.error) out.push(badge("bad", "无法加载"));
  else if (p.kind === "claude_code" || p.kind === "codex") {
    const state = { yes: "ok", no: "bad", expired: "warn" }[p.signed_in] || "";
    out.push(badge(state, signedText[p.signed_in] || p.signed_in));
  } else {
    out.push(badge({ present: "ok", absent: "warn", missing: "bad" }[p.key], { present: "密钥文件", absent: "无密钥", missing: "密钥文件缺失" }[p.key]));
    if (p.price_error) out.push(badge("warn", "无价格"));
  }
  if (p.tested) out.push(badge(p.tested.ok ? "ok" : "bad", p.tested.ok ? "测试通过" : "测试失败"));
  else out.push(badge("", "未测试"));
  const node = el("div", { class: "row", style: "gap: 4px" }, ...out);
  const hint = [];
  if (p.error) hint.push(p.error);
  if ((p.signed_in === "no" || p.signed_in === "expired") && loginHint[p.kind]) hint.push(`在终端运行 ${loginHint[p.kind]}`);
  // A failed test's error can be long; the cell shows its start and the
  // tooltip all of it.
  const why = p.tested && p.tested.error ? p.tested.error : "";
  if (p.tested) hint.push(`${p.tested.ok ? "通过" : "失败"}于 ${dateTime(p.tested.at)}${why ? `：${why.length > 60 ? why.slice(0, 60) + "…" : why}` : ""}`);
  return el("td", { style: "max-width: 320px" }, node, hint.length ? el("div", { class: "small muted", title: why }, hint.join("；")) : "");
}

function renderProfiles(v) {
  clear(ui.profiles);
  if (!v.profiles || !v.profiles.length) {
    ui.profiles.append(el("tr", {}, el("td", { colspan: 5, class: "muted" }, "没有配置。")));
    return;
  }
  for (const p of v.profiles) {
    const agent = p.kind === "claude_code" || p.kind === "codex";
    const way = agent ? `本机 ${agentName[p.kind]} 订阅` : "API 密钥";
    const model = p.use ? el("span", {}, el("span", { class: "mono" }, p.use.model), p.use.base_url ? el("div", { class: "small muted mono" }, p.use.base_url) : "") : el("span", { class: "muted" }, "—");
    const actions = el("div", { class: "row", style: "gap: 4px" },
      p.in_use ? "" : el("button", { type: "button", class: "small", onclick: () => activate(p.name), title: "烹制和运行时兜底从此使用这个配置" }, "设为启用"),
      el("button", { type: "button", class: "small", onclick: () => editor.open(view, p) }, "编辑"),
      el("button", { type: "button", class: "small", onclick: () => test(p.name) }, "测试"),
      el("button", { type: "button", class: "small", onclick: () => duplicate(p.name) }, "复制"),
      el("button", { type: "button", class: "small danger", disabled: p.name === v.file_active || p.in_use, title: p.in_use ? "启用中的配置不能删除；先启用另一个" : "", onclick: () => remove(p.name) }, "删除"));
    ui.profiles.append(el("tr", {},
      el("td", {}, el("strong", { class: "mono" }, p.name), " ", p.in_use ? badge("ok", "启用中") : ""),
      el("td", { class: "nowrap" }, way),
      el("td", {}, model),
      statusBadges(p),
      el("td", {}, actions)));
  }
}

function render(v) {
  view = v;
  ui.path.textContent = v.path;
  ui.keysDir.textContent = v.keys_dir;
  ui.loadError.classList.toggle("hidden", !v.error);
  ui.loadError.textContent = v.error ? `配置无效：${v.error}` : "";
  const forced = v.active_source === "env" || v.active_source === "flag";
  ui.activeNote.classList.toggle("hidden", !forced && v.listed);
  if (forced) ui.activeNote.textContent = `环境变量 ALICELOOP_PROVIDER 选定了配置 ${v.active}，它优先于这里的“设为启用”；要换请改环境变量或取消设置它。`;
  else if (!v.listed) ui.activeNote.textContent = "配置文件里还没有配置列表：现有的模型设置就是名为 default 的配置。第一次保存、新建或启用时，它们会写成 providers 列表，明文密钥会移到密钥文件。";
  renderProfiles(v);
  loaded = {};
  for (const [key, input] of Object.entries(globals)) {
    const f = v.fields[key];
    const locked = f.source === "env";
    input.value = loaded[key] = shown(key, f);
    input.disabled = locked;
    const tag = document.querySelector(`#globals [data-source="${key}"]`);
    clear(tag).append(badge(sourceState[f.source], sourceText[f.source] || f.source));
    tag.title = locked ? `${f.env} 已在环境变量中设置，它优先于配置文件；要修改请改环境变量或取消设置它。` : f.env ? `环境变量 ${f.env} 可覆盖此项` : "";
    if (locked) tag.append(` ${f.env} 优先`);
  }
  ui.llmOption.textContent = v.active ? `llm（启用的配置 ${v.active}）` : "llm（启用的配置）";
  setStatus(ui.fallback, v.fallback ? `运行时兜底：${v.fallback}` : "");
}

async function load() {
  try {
    render(await api("GET", "/api/settings"));
  } catch (e) {
    setStatus(ui.listStatus, e.message, true);
  }
}

// act runs one list action and shows the new state.
async function act(what, method, path, body) {
  setStatus(ui.listStatus, `${what}…`);
  try {
    render(await api(method, path, body));
    setStatus(ui.listStatus, `${what}：完成`);
    if (editor.name && !view.profiles.some((p) => p.name === editor.name)) editor.close();
  } catch (e) {
    setStatus(ui.listStatus, e.message, true);
  }
}

function activate(name) {
  act(`启用 ${name}`, "POST", "/api/settings/active", { name });
}

function duplicate(name) {
  let to = `${name}-copy`;
  for (let i = 2; view.profiles.some((p) => p.name === to); i++) to = `${name}-copy${i}`;
  to = prompt(`复制配置 ${name}（连同它的密钥文件），新配置的名称：`, to);
  if (to) act(`复制 ${name} 为 ${to.trim()}`, "POST", `/api/settings/profiles/${encodeURIComponent(name)}/duplicate`, { name: to.trim() });
}

function remove(name) {
  if (confirm(`删除配置 ${name}？\n它在 ${view.keys_dir} 下的密钥文件也会删除；自备的密钥文件不动。`)) act(`删除 ${name}`, "DELETE", `/api/settings/profiles/${encodeURIComponent(name)}`);
}

// test sends one minimal request with the named profile, after saying
// what it costs.
async function test(name) {
  const p = view.profiles.find((q) => q.name === name);
  if (!p) return;
  if (editor.name === name && editor.dirty()) {
    setStatus(ui.listStatus, `配置 ${name} 有未保存的改动：测试连接使用已保存的配置，请先保存`, true);
    return;
  }
  const agent = p.kind === "claude_code" || p.kind === "codex";
  const what = agent
    ? `在本机启动一次 ${agentName[p.kind]}（模型 ${p.agent_model || "其默认"}），用它的订阅额度。`
    : `模型 ${p.use ? p.use.model : p.model} @ ${p.use ? p.use.base_url : p.base_url}\n按量计费（最多 512 个输出 token），经过花费守卫，记入 ~/.aliceloop/connection-test-spend.json（累计上限 $1）。`;
  if (!confirm(`用配置 ${name} 发送一次测试请求？\n${what}`)) return;
  ui.testPanel.classList.remove("hidden");
  setStatus(ui.testStatus, agent ? "正在启动助手…（首次可能需要十几秒）" : "正在请求模型…");
  ui.testReply.textContent = "";
  try {
    const r = await api("POST", "/api/settings/test", { profile: name });
    const used = r.usage ? `；输入 ${r.usage.input_tokens} / 输出 ${r.usage.output_tokens} token` : "";
    setStatus(ui.testStatus, `配置 ${r.profile} 连接成功：${r.model}${r.base_url ? ` @ ${r.base_url}` : "（本机订阅）"}${used}`);
    ui.testReply.textContent = r.reply || (r.called ? `（模型调用了工具 ${r.called}，没有返回文本）` : "（模型没有返回文本）");
  } catch (e) {
    setStatus(ui.testStatus, `配置 ${name} 失败：${e.message}`, true);
    if (e.data && e.data.ledger) ui.testReply.textContent = `测试账本：$${e.data.ledger.charged_usd.toFixed(6)} / $${e.data.ledger.budget_usd}`;
  }
  await load();
}

// detect asks the server for every supported agent's status, so the
// user sees which one is installed and logged in before adding it.
async function detect() {
  ui.detect.disabled = true;
  setStatus(ui.agents, "正在检测本机的 Claude Code 和 Codex…");
  try {
    const agents = await api("GET", "/api/settings/agents");
    const lines = Object.values(agents).map(agentLine);
    setStatus(ui.agents, lines.join("；"), lines.some((l) => l.includes("not installed") || l.includes("未登录")));
  } catch (e) {
    setStatus(ui.agents, e.message, true);
  } finally {
    ui.detect.disabled = false;
  }
}

// saveGlobals sends the global fields that differ from what was loaded.
async function saveGlobals(ev) {
  ev.preventDefault();
  const body = {};
  for (const [key, input] of Object.entries(globals)) {
    const value = input.value.trim();
    if (input.disabled || value === loaded[key]) continue;
    body[key] = numeric.has(key) ? (value === "" ? 0 : Number(value)) : value;
  }
  if (!Object.keys(body).length) {
    setStatus(ui.globalsStatus, "没有改动");
    return;
  }
  ui.saveGlobals.disabled = true;
  setStatus(ui.globalsStatus, "正在保存…");
  try {
    render(await api("PUT", "/api/settings", body));
    setStatus(ui.globalsStatus, "已保存；下一次烹制和运行使用新设置");
  } catch (e) {
    setStatus(ui.globalsStatus, e.message, true);
  } finally {
    ui.saveGlobals.disabled = false;
  }
}

ui.add.addEventListener("click", () => view && editor.open(view, null));
ui.detect.addEventListener("click", detect);
ui.globals.addEventListener("submit", saveGlobals);
load();

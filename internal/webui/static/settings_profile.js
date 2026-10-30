// The Settings page's profile editor: one provider profile's fields, as
// the list's 编辑 or 新建配置 opens it. Two ways stand side by side: an
// OpenAI-compatible endpoint with an API key (the API fields), or a local
// coding agent's subscription (Claude Code or Codex through its CLI; the
// agent fields). In the profile in use, a value the environment sets is
// read-only; the API key is write-only and goes to the profile's key file.
import { $, api, badge, clear, setStatus } from "/common.js";

export const agentName = { claude_code: "Claude Code", codex: "Codex" };
export const signedText = { yes: "已登录", no: "未登录", expired: "登录已过期", unknown: "登录状态未知（钥匙串）" };
export const loginHint = { claude_code: "claude login", codex: "codex login" };
export const sourceText = { env: "环境变量", file: "配置文件", default: "默认", flag: "命令行" };
export const sourceState = { env: "warn", file: "ok", default: "", flag: "warn" };

// Inputs by the profile's JSON key, with the setting key whose source
// view.fields reports for the profile in use.
const fields = {
  kind: { input: $("#kind"), setting: "llm_provider" },
  agent_path: { input: $("#agent_path") },
  agent_model: { input: $("#agent_model") },
  base_url: { input: $("#base_url") },
  llm_api: { input: $("#llm_api") },
  model: { input: $("#model") },
  reasoning_effort: { input: $("#reasoning_effort") },
  api_key_file: { input: $("#api_key_file") },
  "pricing.input_usd_per_m": { input: $("#price_in"), numeric: true },
  "pricing.output_usd_per_m": { input: $("#price_out"), numeric: true },
};

const ui = {
  panel: $("#editor-panel"),
  title: $("#editor-title"),
  form: $("#profile"),
  name: $("#name"),
  apiKey: $("#api_key"),
  clearKey: $("#clear_api_key"),
  keyStatus: $("#key-status"),
  agentStatus: $("#agent-status"),
  price: $("#price"),
  save: $("#save"),
  test: $("#test"),
  cancel: $("#cancel"),
  status: $("#save-status"),
};

// valueOf is a profile's field as the editor shows it.
function valueOf(p, key) {
  if (key.startsWith("pricing.")) {
    const v = (p.pricing || {})[key.slice("pricing.".length)];
    return v ? String(v) : "";
  }
  if (key === "kind" && p.kind === "api") return "";
  return p[key] || "";
}

// agentLine describes one detected agent.
export function agentLine(st) {
  const name = agentName[st.kind] || st.kind;
  if (st.error) return `${name}：${st.error}`;
  return `${name}：${st.path}${st.version ? `，版本 ${st.version}` : ""}，${signedText[st.signed_in] || st.signed_in}`;
}

export class Editor {
  constructor({ onSaved, onTest }) {
    this.onSaved = onSaved;
    this.onTest = onTest;
    this.view = null;
    this.profile = null; // null while adding a new one
    this.loaded = {};
    ui.form.addEventListener("submit", (ev) => this.save(ev));
    ui.cancel.addEventListener("click", () => this.close());
    ui.test.addEventListener("click", () => this.test());
    fields.kind.input.addEventListener("change", () => this.showMode());
  }

  get name() {
    return this.profile ? this.profile.name : null;
  }

  // open shows profile p of view (null: a new one).
  open(view, p) {
    this.view = view;
    this.profile = p;
    const inUse = !!(p && p.in_use);
    ui.title.textContent = p ? `编辑配置 ${p.name}${inUse ? "（启用中）" : ""}` : "新建配置";
    ui.name.value = this.loadedName = p ? p.name : "";
    this.loaded = {};
    for (const [key, f] of Object.entries(fields)) {
      const setting = f.setting || key;
      const shown = view.fields[setting];
      const locked = inUse && shown && shown.source === "env";
      f.input.value = this.loaded[key] = locked ? String(shown.value ?? "") : p ? valueOf(p, key) : "";
      f.input.disabled = locked;
      this.sourceTag(setting, locked ? shown : { source: p && valueOf(p, key) ? "file" : "default", env: shown && shown.env });
    }
    const key = view.fields.api_key;
    const keyLocked = inUse && key.source === "env";
    ui.apiKey.value = "";
    ui.apiKey.disabled = keyLocked;
    ui.apiKey.placeholder = p && p.key === "present" ? "已设置（不显示）；输入新密钥替换" : "未设置";
    ui.clearKey.checked = false;
    ui.clearKey.disabled = !p || p.key !== "present" || !!p.api_key_file || keyLocked;
    this.sourceTag("api_key", keyLocked ? key : { source: p && p.key === "present" ? "file" : "default", env: key.env });
    this.showStatus();
    this.showMode();
    setStatus(ui.status, "");
    ui.panel.classList.remove("hidden");
    ui.name.focus();
  }

  close() {
    this.profile = null;
    ui.panel.classList.add("hidden");
  }

  sourceTag(setting, f) {
    const tag = document.querySelector(`#profile [data-source="${setting}"]`);
    if (!tag) return;
    clear(tag).append(badge(sourceState[f.source], sourceText[f.source] || f.source));
    const locked = f.source === "env";
    tag.title = locked ? `${f.env} 已在环境变量中设置，它优先于配置文件；要修改请改环境变量或取消设置它。` : f.env ? `启用时，环境变量 ${f.env} 可覆盖此项` : "";
    if (locked) tag.append(` ${f.env} 优先`);
  }

  // mode is the chosen way, as the select stands: "api" or "agent".
  mode() {
    const v = fields.kind.input.value;
    return v === "claude_code" || v === "codex" ? "agent" : "api";
  }

  showMode() {
    const m = this.mode();
    for (const node of ui.panel.querySelectorAll("[data-mode]")) node.classList.toggle("hidden", node.dataset.mode !== m);
  }

  // showStatus says where the key is, how the agent is signed in and what
  // the spend guard makes of the profile, as last saved.
  showStatus() {
    const p = this.profile;
    const v = this.view;
    if (!p) {
      setStatus(ui.keyStatus, `输入的密钥保存到 ${v.keys_dir}${v.keys_dir.includes("\\") ? "\\" : "/"}<名称>，仅本人可读。`);
      setStatus(ui.agentStatus, "保存后显示登录状态；也可以先点列表下的“检测本机助手”。");
      setStatus(ui.price, "");
      return;
    }
    const keyText = { present: `密钥文件：${p.key_path}`, absent: `还没有密钥；输入后保存到 ${p.key_path || v.keys_dir}`, missing: `密钥文件不存在：${p.key_path}` };
    setStatus(ui.keyStatus, keyText[p.key] || "", p.key === "missing");
    if (p.kind === "claude_code" || p.kind === "codex") {
      let line = p.in_use && v.agent ? agentLine(v.agent) : `${agentName[p.kind]}：${signedText[p.signed_in] || p.signed_in}`;
      if (p.signed_in === "no" || p.signed_in === "expired") line += `。请在终端运行 ${loginHint[p.kind]} 登录。`;
      setStatus(ui.agentStatus, line, p.signed_in === "no" || p.signed_in === "expired" || !!(p.in_use && v.agent && v.agent.error));
      setStatus(ui.price, "订阅方式：账本不计费，费用是助手订阅计划的额度；烹制的工具调用、输入和时间上限，运行时的调用次数上限照常约束。");
    } else if (p.error) setStatus(ui.price, `配置无法加载：${p.error}`, true);
    else if (p.price) setStatus(ui.price, `花费守卫按每百万 token 输入 $${p.price.input_usd_per_m}、输出 $${p.price.output_usd_per_m} 预留（${p.price.builtin ? "内置价格" : "配置价格"}，已含 10% 余量）。`);
    else if (p.price_error) setStatus(ui.price, `用这个配置烹制会被花费守卫拒绝：${p.price_error}`, true);
    else setStatus(ui.price, "");
  }

  // changes is the request body: for a new profile every filled field,
  // for an existing one what differs from what was loaded.
  changes() {
    const body = {};
    const name = ui.name.value.trim();
    if (!this.profile || name !== this.loadedName) body.name = name;
    for (const [key, f] of Object.entries(fields)) {
      if (f.input.disabled) continue;
      const value = f.input.value.trim();
      if (value === this.loaded[key]) continue;
      const out = f.numeric ? (value === "" ? 0 : Number(value)) : value;
      if (key.startsWith("pricing.")) {
        body.pricing = body.pricing || {};
        body.pricing[key.slice("pricing.".length)] = out;
      } else body[key] = out;
    }
    if (ui.apiKey.value.trim()) body.api_key = ui.apiKey.value.trim();
    if (ui.clearKey.checked) body.clear_api_key = true;
    return body;
  }

  dirty() {
    return this.profile !== null && Object.keys(this.changes()).length > 0;
  }

  async save(ev) {
    ev.preventDefault();
    const body = this.changes();
    if (this.profile && !Object.keys(body).length) {
      setStatus(ui.status, "没有改动");
      return;
    }
    ui.save.disabled = true;
    setStatus(ui.status, "正在保存…");
    try {
      const path = this.profile ? `/api/settings/profiles/${encodeURIComponent(this.profile.name)}` : "/api/settings/profiles";
      const view = await api(this.profile ? "PUT" : "POST", path, body);
      const name = body.name || this.profile.name;
      this.onSaved(view, name);
      setStatus(ui.status, "已保存");
    } catch (e) {
      setStatus(ui.status, e.message, true);
    } finally {
      ui.save.disabled = false;
    }
  }

  test() {
    if (!this.profile) {
      setStatus(ui.status, "先保存这个配置，再测试连接", true);
      return;
    }
    if (this.dirty()) {
      setStatus(ui.status, "有未保存的改动：测试连接使用已保存的配置，请先保存", true);
      return;
    }
    this.onTest(this.profile.name);
  }
}

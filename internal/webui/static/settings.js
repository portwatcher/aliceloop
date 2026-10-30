// The Settings page: how build and run's fallback reach a model, each
// value with its source. Two ways stand side by side: an OpenAI-compatible
// endpoint with an API key (the API fields), or a local coding agent's
// subscription (Claude Code or Codex through its CLI; the agent fields).
// A value the environment sets is read-only here; the API key is
// write-only and never comes back from the server.
import { $, api, badge, clear, el, setStatus } from "/common.js";

// Inputs by setting key; pricing keys are dotted as in config.yaml.
const inputs = {
  llm_provider: $("#llm_provider"),
  agent_path: $("#agent_path"),
  agent_model: $("#agent_model"),
  base_url: $("#base_url"),
  llm_api: $("#llm_api"),
  model: $("#model"),
  reasoning_effort: $("#reasoning_effort"),
  api_key: $("#api_key"),
  api_key_file: $("#api_key_file"),
  budget_usd: $("#budget_usd"),
  "pricing.input_usd_per_m": $("#price_in"),
  "pricing.output_usd_per_m": $("#price_out"),
  decision_provider: $("#decision_provider"),
  escalation: $("#escalation"),
  computer_use: $("#computer_use"),
  run_budget_usd: $("#run_budget_usd"),
  run_model_calls: $("#run_model_calls"),
};
const numeric = new Set(["budget_usd", "pricing.input_usd_per_m", "pricing.output_usd_per_m", "run_budget_usd", "run_model_calls"]);
// Caps whose 0 is a real value (the fallback off), shown and sent as 0.
const zeroable = new Set(["run_budget_usd", "run_model_calls"]);
const sourceText = { env: "环境变量", file: "配置文件", default: "默认", flag: "命令行" };
const sourceState = { env: "warn", file: "ok", default: "", flag: "warn" };
const agentName = { claude_code: "Claude Code", codex: "Codex" };
const signedText = { yes: "已登录", no: "未登录", expired: "登录已过期（请在终端重新登录）", unknown: "登录状态未知（钥匙串）" };

const ui = {
  form: $("#settings"),
  path: $("#path"),
  loadError: $("#load-error"),
  clearKey: $("#clear_api_key"),
  price: $("#price"),
  fallback: $("#fallback"),
  agents: $("#agents"),
  agentStatus: $("#agent-status"),
  detect: $("#detect"),
  save: $("#save"),
  test: $("#test"),
  saveStatus: $("#save-status"),
  testPanel: $("#test-panel"),
  testStatus: $("#test-status"),
  testReply: $("#test-reply"),
};

let view = null;
let loaded = {}; // the values as loaded, to send only what changed

function shown(key, f) {
  if (zeroable.has(key)) return f.value === undefined || f.value === null ? "0" : String(f.value);
  if (numeric.has(key)) return f.value ? String(f.value) : "";
  return f.value || "";
}

// mode is the chosen way, as the select stands: "api" or "agent".
function mode() {
  const v = inputs.llm_provider.value;
  return v === "claude_code" || v === "codex" ? "agent" : "api";
}

// showMode shows the rows of the chosen way and hides the other's.
function showMode() {
  const m = mode();
  for (const node of document.querySelectorAll("[data-mode]")) node.classList.toggle("hidden", node.dataset.mode !== m);
}

// agentLine describes one detected agent.
function agentLine(st) {
  const name = agentName[st.kind] || st.kind;
  if (st.error) return `${name}：${st.error}`;
  return `${name}：${st.path}${st.version ? `，版本 ${st.version}` : ""}，${signedText[st.signed_in] || st.signed_in}`;
}

function render(v) {
  view = v;
  ui.path.textContent = v.path;
  ui.loadError.classList.toggle("hidden", !v.error);
  ui.loadError.textContent = v.error ? `配置无效：${v.error}` : "";
  loaded = {};
  for (const [key, input] of Object.entries(inputs)) {
    const f = v.fields[key];
    const locked = f.source === "env";
    if (key === "api_key") {
      input.value = "";
      input.placeholder = f.set ? (f.via ? "已从密钥文件读取（不显示）" : "已设置（不显示）；输入新密钥替换") : "未设置";
      ui.clearKey.disabled = locked || !!f.via || f.source !== "file";
      ui.clearKey.checked = false;
    } else {
      input.value = loaded[key] = shown(key, f);
    }
    input.disabled = locked;
    const tag = document.querySelector(`[data-source="${key}"]`);
    let label = sourceText[f.source] || f.source;
    if (f.via) label += " · 密钥文件";
    clear(tag).append(badge(sourceState[f.source], label));
    tag.title = locked ? `${f.env} 已在环境变量中设置，它优先于配置文件；要修改请改环境变量或取消设置它。` : f.env ? `环境变量 ${f.env} 可覆盖此项` : "";
    if (locked) tag.append(el("span", { class: "small muted" }, ` ${f.env} 优先`));
  }
  showMode();
  if (v.agent) {
    setStatus(ui.agentStatus, agentLine(v.agent), !!v.agent.error);
    setStatus(ui.price, "订阅方式：账本不计费，费用是助手订阅计划的额度；烹制的工具调用、输入和时间上限，运行时的调用次数上限照常约束。");
  } else if (v.price) {
    setStatus(ui.agentStatus, "");
    setStatus(ui.price, `花费守卫按每百万 token 输入 $${v.price.input_usd_per_m}、输出 $${v.price.output_usd_per_m} 预留（${v.price.builtin ? "内置价格" : "配置价格"}，已含 10% 余量）。`);
  } else if (v.price_error) {
    setStatus(ui.agentStatus, "");
    setStatus(ui.price, `烹制会被花费守卫拒绝：${v.price_error}`, true);
  } else {
    setStatus(ui.agentStatus, "");
    setStatus(ui.price, "");
  }
  setStatus(ui.fallback, v.fallback ? `运行时兜底：${v.fallback}` : "");
}

// changes is the PUT body: the fields that differ from what was loaded,
// never a field the environment sets.
function changes() {
  const body = {};
  for (const [key, input] of Object.entries(inputs)) {
    if (input.disabled || key === "api_key") continue;
    const value = input.value.trim();
    if (value === loaded[key]) continue;
    const out = numeric.has(key) ? (value === "" ? 0 : Number(value)) : value;
    if (key.startsWith("pricing.")) {
      body.pricing = body.pricing || {};
      body.pricing[key.slice("pricing.".length)] = out;
    } else body[key] = out;
  }
  if (inputs.api_key.value.trim()) body.api_key = inputs.api_key.value.trim();
  if (ui.clearKey.checked) body.clear_api_key = true;
  return body;
}

async function load() {
  try {
    render(await api("GET", "/api/settings"));
  } catch (e) {
    setStatus(ui.saveStatus, e.message, true);
  }
}

// detect asks the server for every supported agent's status, so the
// user sees which one is installed and logged in before choosing it.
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

async function save(ev) {
  ev.preventDefault();
  const body = changes();
  if (!Object.keys(body).length) {
    setStatus(ui.saveStatus, "没有改动");
    return;
  }
  ui.save.disabled = true;
  setStatus(ui.saveStatus, "正在保存…");
  try {
    render(await api("PUT", "/api/settings", body));
    setStatus(ui.saveStatus, "已保存；下一次烹制使用新设置");
  } catch (e) {
    setStatus(ui.saveStatus, e.message, true);
  } finally {
    ui.save.disabled = false;
  }
}

async function test() {
  if (Object.keys(changes()).length) {
    setStatus(ui.saveStatus, "有未保存的改动：测试连接使用已保存的设置，请先保存", true);
    return;
  }
  const agent = view && view.agent;
  const model = view ? view.fields.model.value : "";
  const base = view ? view.fields.base_url.value : "";
  const what = agent
    ? `在本机启动一次 ${agentName[agent.kind] || agent.kind}（模型 ${(view.fields.agent_model.value || "其默认")}），用它的订阅额度。`
    : `模型 ${model} @ ${base}\n按量计费（最多 512 个输出 token），经过花费守卫，记入 ~/.aliceloop/connection-test-spend.json（累计上限 $1）。`;
  if (!confirm(`发送一次测试请求？\n${what}`)) return;
  ui.test.disabled = true;
  ui.testPanel.classList.remove("hidden");
  setStatus(ui.testStatus, agent ? "正在启动助手…（首次可能需要十几秒）" : "正在请求模型…");
  ui.testReply.textContent = "";
  try {
    const r = await api("POST", "/api/settings/test", {});
    const used = r.usage ? `；输入 ${r.usage.input_tokens} / 输出 ${r.usage.output_tokens} token` : "";
    setStatus(ui.testStatus, `连接成功：${r.model}${r.base_url ? ` @ ${r.base_url}` : "（本机订阅）"}${used}`);
    ui.testReply.textContent = r.reply || (r.called ? `（模型调用了工具 ${r.called}，没有返回文本）` : "（模型没有返回文本）");
  } catch (e) {
    setStatus(ui.testStatus, `失败：${e.message}`, true);
    if (e.data && e.data.ledger) ui.testReply.textContent = `测试账本：$${e.data.ledger.charged_usd.toFixed(6)} / $${e.data.ledger.budget_usd}`;
  } finally {
    ui.test.disabled = false;
  }
}

ui.form.addEventListener("submit", save);
ui.test.addEventListener("click", test);
ui.detect.addEventListener("click", detect);
inputs.llm_provider.addEventListener("change", showMode);
load();

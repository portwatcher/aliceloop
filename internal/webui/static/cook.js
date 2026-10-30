// The Cook page: start the recipe cook harness (real, with caps,
// or the $0 dry run), follow its chat of model turns and tool calls,
// answer its questions, upload screenshots, and watch the recipe preview.
import { $, api, appendScrolling, badge, clear, clock, el, follow, pretty, setStatus, stateText } from "/common.js";
import { Preview, argsLine } from "/preview.js";

const ui = {
  form: $("#start"),
  dryRun: $("#dry-run"),
  name: $("#name"),
  dir: $("#dir"),
  task: $("#task"),
  game: $("#game"),
  attachments: $("#attachments"),
  resume: $("#resume"),
  budget: $("#budget"),
  calls: $("#calls"),
  inputs: $("#inputs"),
  minutes: $("#minutes"),
  startButton: $("#start-button"),
  startStatus: $("#start-status"),
  endpoint: $("#endpoint"),
  sessions: $("#sessions"),
  session: $("#session"),
  state: $("#cook-state"),
  stop: $("#stop"),
  meter: $("#meter"),
  status: $("#cook-status"),
  chat: $("#chat"),
  upload: $("#upload"),
  shot: $("#shot"),
  uploadStatus: $("#upload-status"),
  log: $("#log"),
  install: $("#install"),
};

const preview = new Preview({
  status: $("#preview-status"),
  report: $("#report"),
  pick: $("#frame-pick"),
  follow: $("#follow"),
  frame: $("#frame"),
  screens: $("#screens"),
  entries: $("#entries"),
  nodes: $("#nodes"),
  assumptions: $("#assumptions"),
  json: $("#dl-json"),
  zip: $("#dl-zip"),
});

let current = null;
let endpoint = null; // the model and base_url a real cook would use

// loadEndpoint shows the model a real cook would call, as the Settings
// page saved it, and takes the configured default budget.
async function loadEndpoint() {
  try {
    const v = await api("GET", "/api/settings");
    const f = v.fields;
    endpoint = { model: f.model.value, base_url: f.base_url.value };
    let line = `真实烹制将使用：模型 ${endpoint.model} @ ${endpoint.base_url}（${f.llm_api.value || "chat_completions"}）`;
    let warn = !!(v.error || v.price_error || !f.api_key.set);
    if (v.agent) {
      // A coding agent's subscription: no endpoint, no price.
      endpoint = { model: v.agent.kind + (f.agent_model.value ? "/" + f.agent_model.value : ""), base_url: "" };
      line = `真实烹制将使用：本机 ${v.agent.kind === "codex" ? "Codex" : "Claude Code"} 订阅（模型 ${f.agent_model.value || "其默认"}）`;
      warn = !!(v.error || v.agent.error);
      if (v.agent.error) line += ` · ${v.agent.error}`;
    } else if (!f.api_key.set) line += " · 未设置 API 密钥";
    if (v.error) line = `配置无效：${v.error}`;
    else if (!v.agent && v.price_error) line += " · 没有已知价格，烹制会被拒绝";
    setStatus(ui.endpoint, line, warn);
    if (f.budget_usd.value > 0) ui.budget.value = f.budget_usd.value;
  } catch (e) {
    setStatus(ui.endpoint, e.message, true);
  }
}
let stream = null;
const callNodes = new Map(); // seq → the call's chat element

// The dry run fixes its own task and recipe; the fields would mislead.
function syncDryRun() {
  for (const n of [ui.name, ui.dir, ui.task, ui.game, ui.resume]) n.disabled = ui.dryRun.checked;
  ui.startButton.textContent = ui.dryRun.checked ? "开始演练" : "开始烹制";
}

async function loadSessions(select) {
  const { cooks: builds } = await api("GET", "/api/cooks");
  clear(ui.sessions).append(el("option", { value: "" }, builds.length ? "选择…" : "（无）"));
  for (const b of builds) {
    ui.sessions.append(el("option", { value: b.id }, `${b.id}${b.dry_run ? " 演练" : ""} · ${stateText(b.state)}`));
  }
  const running = builds.find((b) => !b.ended);
  const id = select || (running && running.id);
  if (id) {
    ui.sessions.value = id;
    watch(id);
  }
}

async function start(ev) {
  ev.preventDefault();
  const body = {
    dry_run: ui.dryRun.checked,
    name: ui.name.value.trim(),
    dir: ui.dir.value.trim(),
    task: ui.task.value,
    game: ui.game.value.trim(),
    attachments: ui.attachments.value.split(/
?
/).map((l) => l.trim()).filter(Boolean),
    resume: ui.resume.checked,
    caps: { budget_usd: Number(ui.budget.value), max_tool_calls: Number(ui.calls.value), max_inputs: Number(ui.inputs.value), timeout_minutes: Number(ui.minutes.value) },
  };
  const using = endpoint ? `\n模型 ${endpoint.model}${endpoint.base_url ? ` @ ${endpoint.base_url}` : "（本机编程助手订阅）"}` : "";
  const cost = endpoint && !endpoint.base_url
    ? "订阅方式：账本不计费，费用是订阅计划的额度"
    : `模型请求按量计费，预算上限 $${body.caps.budget_usd}`;
  if (!body.dry_run && !confirm(`开始真实烹制？${using}\n${cost}；烹制会启动游戏并发送最多 ${body.caps.max_inputs} 次输入。`)) return;
  ui.startButton.disabled = true;
  setStatus(ui.startStatus, body.dry_run ? "正在准备演练（加载 Maa 运行时和 OCR）…" : "正在打开烹制会话…");
  try {
    const st = await api("POST", "/api/cooks", body);
    setStatus(ui.startStatus, "");
    await loadSessions(st.id);
  } catch (e) {
    setStatus(ui.startStatus, e.message, true);
  } finally {
    ui.startButton.disabled = false;
  }
}

function watch(id) {
  if (stream) stream.close();
  callNodes.clear();
  clear(ui.chat);
  clear(ui.log);
  ui.session.classList.remove("hidden");
  preview.attach(id);
  stream = follow(`/api/cooks/${id}/events`, {
    status: render,
    round: addRound,
    call: addCall,
    image: (d) => {
      addTurn("", el("span", { class: "small" }, `上传的截图已保存为 ${d.image.id}（${d.image.width}×${d.image.height}），模型可以对它 ocr 或 test_node。`));
      meter(d.meter);
      preview.follow(d.image.id);
      preview.soon();
    },
    upload: (d) => addTurn("", el("span", { class: "small muted" }, `已上传 ${d.name}（${d.width}×${d.height}），将在下一次模型请求前保存。`)),
    question: addQuestion,
    answered: (d) => {
      for (const form of ui.chat.querySelectorAll(`form[data-round="${d.round}"]`)) form.replaceWith(el("p", { class: "small muted" }, "已回答：" + d.answers.map(answerText).join("；")));
    },
    log: (d) => appendScrolling(ui.log, el("li", {}, el("time", {}, clock(d.at)), d.text)),
    meter,
  }, () => {
    api("GET", `/api/cooks/${id}`).then(render).catch(() => {});
    preview.refresh();
  });
}

function render(st) {
  current = st;
  const over = !!st.ended;
  clear(ui.state).append(badge(st.state), st.dry_run ? el("span", { class: "small muted" }, " 演练") : "");
  ui.stop.disabled = over;
  ui.upload.querySelector("button").disabled = over;
  let line = `会话 ${st.id}${st.model ? ` · 模型 ${st.model}` : ""}${st.base_url ? ` @ ${st.base_url}` : ""} ·${stateText(st.state)}`;
  if (st.cap) line += `（${st.cap}）`;
  if (st.reason) line += ` · ${st.reason}`;
  setStatus(ui.status, line, st.state === "engine_gap" || (over && st.state === "stopped"));
  meter({ counters: st.counters, caps: st.caps });
  if (over && !ui.chat.querySelector(".turn.end")) {
    addTurn("end", el("strong", {}, `烹制结束：${stateText(st.state)}`), st.reason ? el("div", { class: "small" }, st.reason) : "");
  }
}

function meter(m) {
  if (!m || !m.caps) return;
  const c = m.counters, k = m.caps;
  const bar = (label, used, cap, text) => {
    const pct = cap > 0 ? Math.min(100, (used / cap) * 100) : 0;
    return el("div", {},
      el("div", { class: "row small", style: "justify-content:space-between" }, el("span", {}, label), el("span", { class: "mono" }, text)),
      el("div", { class: "bar" + (pct > 85 ? " high" : ""), role: "meter", "aria-label": label, "aria-valuemin": "0", "aria-valuemax": String(cap), "aria-valuenow": String(used) }, el("span", { style: `width:${pct}%` })));
  };
  clear(ui.meter).append(
    bar("花费", c.spent_usd, k.budget_usd, `$${c.spent_usd.toFixed(4)} / $${k.budget_usd.toFixed(2)}`),
    bar("工具调用", c.tool_calls, k.max_tool_calls, `${c.tool_calls} / ${k.max_tool_calls}`),
    bar("输入", c.inputs, k.max_inputs, `${c.inputs} / ${k.max_inputs}`),
    el("div", { class: "small muted" }, `${c.requests} 次模型请求 · 本次时长上限 ${Math.round(k.timeout_s / 60)} 分钟`));
}

function addTurn(cls, ...children) {
  const node = el("div", { class: "turn " + cls }, ...children);
  appendScrolling(ui.chat, node, 3000);
  return node;
}

function addRound(r) {
  meter(r.meter);
  const head = el("div", { class: "small muted" }, `第 ${r.n} 轮 · ${clock(r.at)} · $${r.spend_usd.toFixed(4)}`);
  const turn = addTurn("model", head, r.text ? el("div", {}, r.text) : "");
  for (const c of r.calls) {
    const summary = el("summary", {}, `#${String(c.seq).padStart(4, "0")} ${c.name} ${argsLine(c.args)}`, el("span", { class: "muted" }, " → …"));
    const details = el("details", {}, summary, el("pre", {}, pretty(c.args)));
    callNodes.set(c.seq, { details, summary });
    turn.append(details);
  }
}

function addCall(c) {
  meter(c.meter);
  let node = callNodes.get(c.seq);
  if (!node) {
    const details = el("details", {}, el("summary", {}, `#${c.seq} ${c.name}`));
    addTurn("model", details);
    node = { details, summary: details.firstChild };
  }
  const flag = c.refused ? "拒绝" : c.failed ? "失败" : "";
  node.summary.lastChild.replaceWith(el("span", { class: c.refused || c.failed ? "error" : "muted" }, ` → ${flag ? flag + "：" : ""}${c.summary || ""}`));
  node.details.append(el("div", { class: "small muted" }, "结果"), el("pre", {}, pretty(c.result || "")));
  if (c.images && c.images.length) {
    const thumbs = el("div", { class: "thumbs" });
    for (const key of c.images) {
      const id = key.split("@")[0];
      thumbs.append(el("button", { type: "button", title: `在预览中显示 ${key}`, onclick: () => preview.select(id) },
        el("img", { src: `/api/cooks/${current.id}/images/${id}.png`, alt: key, loading: "lazy" })));
    }
    node.details.after(thumbs);
    preview.follow(c.images[c.images.length - 1].split("@")[0]);
  }
  preview.soon();
}

function answerText(a) {
  if (a.skipped) return `${a.id} 跳过`;
  return `${a.id}：${[...(a.selected || []), a.text].filter(Boolean).join("，")}`;
}

// addQuestion renders a question round as a form; a path question takes
// a file path the server checks before the cook sees it.
function addQuestion(q) {
  const form = el("form", { "data-round": String(q.round) });
  const fields = [];
  for (const item of q.questions) {
    const box = el("fieldset", { style: "border:0;padding:0;margin:0 0 10px" }, el("legend", {}, el("strong", {}, item.header ? item.header + "：" : ""), item.question));
    const opts = [];
    for (const o of item.options || []) {
      const input = el("input", { type: item.multi_select ? "checkbox" : "radio", name: `q-${q.round}-${item.id}`, value: o.label });
      opts.push(input);
      box.append(el("label", { class: "check", style: "display:flex" }, input, o.label, o.description ? el("span", { class: "muted small" }, " — " + o.description) : ""));
    }
    const text = el("input", { type: "text", class: item.kind === "path" ? "mono" : "", placeholder: item.kind === "path" ? "可执行文件的绝对路径，例如 C:\\Games\\Game\\Game.exe" : "回答（选填）", "aria-label": item.question });
    box.append(text);
    fields.push({ item, opts, text });
    form.append(box);
  }
  const err = el("p", { class: "error small", role: "alert" });
  const send = async (skip) => {
    const answers = fields.map(({ item, opts, text }) => ({
      id: item.id,
      selected: skip ? [] : opts.filter((o) => o.checked).map((o) => o.value),
      text: skip ? "" : text.value,
      skipped: skip,
    }));
    try {
      await api("POST", `/api/cooks/${current.id}/answer`, { round: q.round, answers });
    } catch (e) {
      err.textContent = e.message;
    }
  };
  form.addEventListener("submit", (e) => {
    e.preventDefault();
    send(false);
  });
  form.append(err, el("div", { class: "row" }, el("button", { type: "submit", class: "primary small" }, "回答"),
    el("button", { type: "button", class: "small", onclick: () => send(true) }, "跳过")));
  addTurn("question", q.reason ? el("p", { class: "small" }, q.reason) : "", form);
  form.querySelector("input")?.focus();
}

async function upload(ev) {
  ev.preventDefault();
  const file = ui.shot.files[0];
  if (!file || !current) return;
  const form = new FormData();
  form.append("file", file);
  try {
    await api("POST", `/api/cooks/${current.id}/upload`, form);
    setStatus(ui.uploadStatus, "已上传");
    ui.upload.reset();
  } catch (e) {
    setStatus(ui.uploadStatus, e.message, true);
  }
}

async function install() {
  if (!current) return;
  try {
    const r = await api("POST", `/api/cooks/${current.id}/install`);
    setStatus(ui.status, `已安装到配方库：${r.name}`);
  } catch (e) {
    if (e.message.includes("installed already") && confirm(`${e.message}\n替换已安装的版本？`)) {
      try {
        const r = await api("POST", `/api/cooks/${current.id}/install?force=1`);
        setStatus(ui.status, `已替换配方库中的 ${r.name}`);
      } catch (e2) {
        setStatus(ui.status, e2.message, true);
      }
    } else setStatus(ui.status, e.message, true);
  }
}

ui.dryRun.addEventListener("change", syncDryRun);
ui.form.addEventListener("submit", start);
ui.sessions.addEventListener("change", () => ui.sessions.value && watch(ui.sessions.value));
ui.stop.addEventListener("click", async () => {
  if (!current) return;
  ui.stop.disabled = true;
  try {
    render(await api("POST", `/api/cooks/${current.id}/stop`));
  } catch (e) {
    setStatus(ui.status, e.message, true);
  }
});
ui.upload.addEventListener("submit", upload);
ui.install.addEventListener("click", install);
syncDryRun();
loadEndpoint();
loadSessions().catch((e) => setStatus(ui.startStatus, e.message, true));

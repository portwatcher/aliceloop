// The Cook page's second stage: a cook session's chat of model turns and
// tool calls with the spend meter, its questions answered inline,
// screenshots uploaded to it, the progress log, and the recipe preview
// with download and install.
import { $, api, appendScrolling, badge, clear, clock, el, follow, pretty, setStatus, stateText } from "/common.js";
import { Preview, argsLine } from "/preview.js";

const ui = {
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
let stream = null;
const callNodes = new Map(); // seq → the call's chat element

// hide leaves the session view; the stream keeps no connection open.
export function hide() {
  if (stream) stream.close();
  stream = null;
  current = null;
  ui.session.classList.add("hidden");
}

export function watch(id) {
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
  let line = `会话 ${st.id}${st.profile ? ` · 配置 ${st.profile}` : ""}${st.model ? ` · 模型 ${st.model}` : ""}${st.base_url ? ` @ ${st.base_url}` : ""} ·${stateText(st.state)}`;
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

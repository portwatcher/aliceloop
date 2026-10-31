// The Cook page's first stage, in the terminal flow's order: what the
// recipe should do with its attachments, the game's executable, the caps
// with what the cook will cost, then start. Name and directory are
// secondary: the name follows the base recipe or the prompt until edited.
// The 继续 list continues a recent session instead.
import { $, api, badge, clear, dateTime, el, setStatus, stateText } from "/common.js";
import { Attachments } from "/cook_attach.js";

const ui = {
  panel: $("#start-panel"),
  form: $("#start"),
  task: $("#task"),
  chips: $("#chips"),
  attachStatus: $("#attach-status"),
  addFiles: $("#add-files"),
  addFolder: $("#add-folder"),
  fileInput: $("#file-input"),
  folderInput: $("#folder-input"),
  paths: $("#attachments"),
  addPaths: $("#add-paths"),
  base: $("#base"),
  games: $("#games"),
  gamePath: $("#game-path"),
  game: $("#game"),
  pickGame: $("#pick-game"),
  gameNote: $("#game-note"),
  provider: $("#provider"),
  endpoint: $("#endpoint"),
  cost: $("#cost"),
  budget: $("#budget"),
  calls: $("#calls"),
  inputs: $("#inputs"),
  minutes: $("#minutes"),
  dryRun: $("#dry-run"),
  dryNote: $("#dry-note"),
  name: $("#name"),
  dir: $("#dir"),
  whereLine: $("#where-line"),
  startButton: $("#start-button"),
  startStatus: $("#start-status"),
  continueList: $("#continue"),
};

let endpoint = null; // the model a real cook would use; base_url "" for a subscription
let profiles = []; // the provider profiles, from the Settings page's view
let games = []; // remembered executables from games.json
let nameEdited = false;
let gameTouched = false; // the person picked a game option themselves
let started = () => {};

const attachments = new Attachments(
  { chips: ui.chips, status: ui.attachStatus },
  { onChange: changed, onGame: (path) => chooseGame("type", path) },
);

// loadEndpoint lists the provider profiles, picks the one in use and
// takes the configured default budget.
async function loadEndpoint() {
  try {
    const v = await api("GET", "/api/settings");
    profiles = v.profiles || [];
    clear(ui.provider);
    for (const p of profiles) ui.provider.append(el("option", { value: p.name, selected: p.in_use }, p.in_use ? `${p.name}（启用中）` : p.name));
    ui.provider.disabled = profiles.length < 2;
    if (v.error && !profiles.some((p) => p.in_use)) setStatus(ui.endpoint, `配置无效：${v.error}`, true);
    else showProfile();
    if (v.fields.budget_usd.value > 0) ui.budget.value = v.fields.budget_usd.value;
  } catch (e) {
    setStatus(ui.endpoint, e.message, true);
  }
  costLine();
}

// picked is the profile the select names.
function picked() {
  return profiles.find((p) => p.name === ui.provider.value) || null;
}

// showProfile shows the model a real cook with the picked profile would
// call, as the Settings page saved it.
function showProfile() {
  const p = picked();
  endpoint = null;
  if (!p) return setStatus(ui.endpoint, "没有模型配置：在设置页新建一个。", true);
  if (p.error) {
    setStatus(ui.endpoint, `配置 ${p.name} 无法加载：${p.error}`, true);
  } else if (p.kind === "claude_code" || p.kind === "codex") {
    // A coding agent's subscription: no endpoint, no price.
    endpoint = { profile: p.name, model: p.use.model, base_url: "" };
    let line = `真实烹制将使用配置 ${p.name}：本机 ${p.kind === "codex" ? "Codex" : "Claude Code"} 订阅（模型 ${p.agent_model || "其默认"}）`;
    const out = p.signed_in === "no" || p.signed_in === "expired";
    if (out) line += ` · 未登录，请在终端运行 ${p.kind === "codex" ? "codex" : "claude"} login`;
    setStatus(ui.endpoint, line, out);
  } else {
    endpoint = { profile: p.name, model: p.use.model, base_url: p.use.base_url };
    let line = `真实烹制将使用配置 ${p.name}：模型 ${p.use.model} @ ${p.use.base_url}（${p.use.llm_api}）`;
    if (p.key !== "present") line += " · 未设置 API 密钥";
    if (p.price_error) line += " · 没有已知价格，烹制会被拒绝";
    setStatus(ui.endpoint, line, p.key !== "present" || !!p.price_error);
  }
  costLine();
}

// costLine says what the caps mean for this cook: simulated, a
// subscription's quota, or dollars on a per-token endpoint.
function costLine() {
  const caps = `最多 ${ui.calls.value} 次工具调用、${ui.inputs.value} 次输入、${ui.minutes.value} 分钟`;
  const using = endpoint ? `配置 ${endpoint.profile} · ` : "";
  if (ui.dryRun.checked) ui.cost.textContent = `演练：脚本模型在本机回环上回答，花费是模拟的，不计费；${caps}。`;
  else if (endpoint && !endpoint.base_url) ui.cost.textContent = `${using}订阅方式：账本不计费，花费是订阅计划的额度；预算 $${ui.budget.value} 仍是必填上限。烹制会启动游戏并发送点击和按键，${caps}。`;
  else ui.cost.textContent = `${using}按量计费：模型请求最多花 $${ui.budget.value}。烹制会启动游戏并发送点击和按键，${caps}。以上上限都会强制执行。`;
}

// --- step 2: the game ---

async function loadGames() {
  try {
    games = (await api("GET", "/api/games")).games.filter((g) => g.path && g.exists);
  } catch {
    games = [];
  }
  renderGames();
}

function renderGames() {
  const chosen = ui.games.querySelector("input:checked")?.value || "";
  const base = attachments.base();
  const baseGame = base && base.base ? base.base.game.id : "";
  clear(ui.games);
  const option = (value, label, note) =>
    el("label", {}, el("input", { type: "radio", name: "game-choice", value, onchange: () => {
      gameTouched = true;
      gameChanged();
    } }),
      el("span", { class: value.startsWith("exe:") ? "mono" : "" }, label), note ? el("span", { class: "small muted" }, note) : "");
  const list = [...games].sort((a, b) => (b.id === baseGame) - (a.id === baseGame));
  for (const g of list) ui.games.append(option("exe:" + g.path, g.path, `记住的 ${g.title || g.id}${g.id === baseGame ? "（基础配方的游戏）" : ""}`));
  ui.games.append(option("type", "输入可执行文件的路径…"), option("later", "稍后", "模型启动游戏时在对话里问"));
  // Until the person picks, the base recipe's remembered game is offered.
  const pick = chosen && ui.games.querySelector(`input[value="${CSS.escape(chosen)}"]`);
  const preferred = baseGame && ui.games.querySelector(`input[value="${CSS.escape("exe:" + (games.find((g) => g.id === baseGame) || {}).path)}"]`);
  ((gameTouched ? pick || preferred : preferred || pick) || ui.games.querySelector('input[value="later"]')).checked = true;
  gameChanged();
}

function chooseGame(value, path) {
  gameTouched = true;
  if (path) ui.game.value = path;
  const input = ui.games.querySelector(`input[value="${CSS.escape(value)}"]`);
  if (input) input.checked = true;
  gameChanged();
  if (path) setStatus(ui.gameNote, `附件中的 ${path.split(/[\\/]/).pop()} 作为游戏的可执行文件。`);
}

function gameChanged() {
  const v = ui.games.querySelector("input:checked")?.value || "later";
  ui.gamePath.classList.toggle("hidden", v !== "type");
  ui.pickGame.classList.toggle("hidden", !attachments.window);
  if (v === "later") setStatus(ui.gameNote, ui.dryRun.checked ? "演练会在对话里问可执行文件的路径（任意存在的 .exe 都行，演练不启动它）。" : "模型启动游戏时会在对话里问路径。");
  else if (v.startsWith("exe:")) setStatus(ui.gameNote, "烹制用这个可执行文件回答 ask_exe_dir。");
  else setStatus(ui.gameNote, attachments.window ? "粘贴路径，或点“浏览…”。" : "粘贴绝对路径；浏览器拿不到拖入文件的路径。");
}

function gameValue() {
  const v = ui.games.querySelector("input:checked")?.value || "later";
  if (v.startsWith("exe:")) return v.slice(4);
  return v === "type" ? ui.game.value.trim() : "";
}

// --- name, directory and base preview ---

// slug is the name a prompt suggests: its first ASCII words.
function slug(text) {
  const words = (text.match(/[A-Za-z0-9]+/g) || []).slice(0, 4).map((w) => w.toLowerCase());
  return words.join("_").slice(0, 40);
}

function suggestedName() {
  const base = attachments.base();
  if (base && base.base) return base.base.name + "_2";
  const s = slug(ui.task.value);
  if (s) return s;
  const d = new Date();
  return `cook_${d.getFullYear()}${String(d.getMonth() + 1).padStart(2, "0")}${String(d.getDate()).padStart(2, "0")}`;
}

let whereTimer = null;
function updateWhere() {
  clearTimeout(whereTimer);
  whereTimer = setTimeout(async () => {
    if (ui.dryRun.checked) return setStatus(ui.whereLine, "演练写入控制台的临时目录（menu_chain）");
    if (ui.dir.value.trim()) return setStatus(ui.whereLine, ui.dir.value.trim());
    if (!nameEdited) ui.name.value = suggestedName();
    const derive = attachments.base() ? "1" : "0";
    let name = ui.name.value.trim();
    try {
      let d = await api("GET", `/api/cooks/draft?name=${encodeURIComponent(name)}&derive=${derive}`);
      // An automatic name moves on to a free one.
      for (let n = 3; !nameEdited && d.state !== "new" && n < 10; n++) {
        name = suggestedName().replace(/_2$/, "") + "_" + n;
        d = await api("GET", `/api/cooks/draft?name=${encodeURIComponent(name)}&derive=${derive}`);
        ui.name.value = name;
      }
      const what = { new: "新配方", continue: "继续这个目录里的配方", refused: d.error }[d.state];
      setStatus(ui.whereLine, `${d.dir} · ${what}`, d.state === "refused");
    } catch (e) {
      setStatus(ui.whereLine, e.message, true);
    }
  }, 250);
}

function renderBase() {
  const a = attachments.base();
  const runs = attachments.runs().filter((r) => r.run);
  ui.base.classList.toggle("hidden", !a && !runs.length);
  clear(ui.base);
  for (const { run } of runs) {
    ui.base.append(el("div", {}, el("strong", {}, `修订自运行 ${run.id}`), " · ",
      run.passed ? "通过" : el("span", { class: "error" }, run.failed || run.error || "失败")));
  }
  if (runs.length) {
    ui.base.append(ui.dryRun.checked ? el("div", { class: "small error" }, "演练不读运行证据：脚本模型照常烹制模拟器菜单链。")
      : el("div", { class: "small muted" }, "模型从失败的 entry 读起：运行判定过的画面是游戏的实时画面，可以测量；运行的结果不算验证，每个 entry 都要在这次烹制里重新通过。"));
  }
  if (!a || !a.base) return;
  const b = a.base;
  ui.base.append(
    el("div", {}, el("strong", {}, `派生自 ${b.name}`), " ", el("span", { class: "small muted" }, `${b.game.title || b.game.id || ""} · ${b.nodes} 个节点`)),
    ui.dryRun.checked ? el("div", { class: "small error" }, "演练不派生基础配方：脚本模型照常烹制模拟器菜单链（参考图也不用）。") : el("div", { class: "small muted" }, "配方复制到新名称下，任务只需说要改什么；基础配方的验证不会带过来。"),
    el("div", { class: "small" }, "Entry："), el("ol", { class: "small" }, b.entries.map((e) => el("li", { title: e.description || "" }, el("span", { class: "mono" }, e.name), e.description ? ` — ${e.description}` : ""))),
    el("div", { class: "small" }, `画面（${b.screens.length}）：`, el("span", { class: "mono" }, b.screens.join("、") || "—")));
}

function changed() {
  renderBase();
  renderGames();
  updateWhere();
}

function syncDryRun() {
  const dry = ui.dryRun.checked;
  ui.dryNote.classList.toggle("hidden", !dry);
  for (const n of [ui.name, ui.dir]) n.disabled = dry;
  ui.startButton.textContent = dry ? "开始演练" : "开始烹制";
  costLine();
  gameChanged();
  renderBase();
  updateWhere();
}

// --- start and continue ---

// providerBody names the picked profile when it is not the one in use.
function providerBody() {
  const p = picked();
  return p && !p.in_use ? { provider: p.name } : {};
}

function capsBody() {
  return { budget_usd: Number(ui.budget.value), max_tool_calls: Number(ui.calls.value), max_inputs: Number(ui.inputs.value), timeout_minutes: Number(ui.minutes.value) };
}

function confirmReal(caps, what) {
  const using = endpoint ? `\n配置 ${endpoint.profile}：模型 ${endpoint.model}${endpoint.base_url ? ` @ ${endpoint.base_url}` : "（本机编程助手订阅）"}` : "";
  const cost = endpoint && !endpoint.base_url ? "订阅方式：账本不计费，费用是订阅计划的额度" : `模型请求按量计费，预算上限 $${caps.budget_usd}`;
  return confirm(`${what}？${using}\n${cost}；烹制会启动游戏并发送最多 ${caps.max_inputs} 次输入。`);
}

async function post(body, busy) {
  ui.startButton.disabled = true;
  setStatus(ui.startStatus, busy);
  try {
    const st = await api("POST", "/api/cooks", body);
    setStatus(ui.startStatus, "");
    return st;
  } catch (e) {
    setStatus(ui.startStatus, e.message, true);
    return null;
  } finally {
    ui.startButton.disabled = false;
  }
}

async function start(ev) {
  ev.preventDefault();
  if (attachments.busy()) return setStatus(ui.startStatus, "附件还在上传或识别，请稍候。", true);
  if (attachments.bad().length) return setStatus(ui.startStatus, "先移除标红的附件。", true);
  const body = { dry_run: ui.dryRun.checked, name: ui.name.value.trim(), dir: ui.dir.value.trim(), task: ui.task.value, game: gameValue(), ...attachments.body(), caps: capsBody(), ...providerBody() };
  if (body.dry_run) delete body.provider;
  if (!body.dry_run && !confirmReal(body.caps, "开始真实烹制")) return;
  const st = await post(body, body.dry_run ? "正在准备演练（加载 Maa 运行时和 OCR）…" : "正在打开烹制会话…");
  if (!st) return;
  // The next cook starts from an empty form.
  attachments.reset();
  ui.task.value = ui.name.value = "";
  nameEdited = gameTouched = false;
  changed();
  started(st.id);
}

async function loadContinue() {
  let list = [];
  try {
    list = (await api("GET", "/api/cooks/sessions")).sessions;
  } catch (e) {
    clear(ui.continueList).append(el("li", { class: "error" }, e.message));
    return;
  }
  clear(ui.continueList);
  if (!list.length) ui.continueList.append(el("li", { class: "muted" }, "还没有烹制会话。"));
  for (const v of list) {
    const go = v.live
      ? el("button", { type: "button", class: "small", onclick: () => started(v.id) }, "查看")
      : el("button", { type: "button", class: "small", onclick: () => resume(v) }, "继续");
    ui.continueList.append(el("li", {},
      el("div", { class: "row", style: "justify-content:space-between" },
        el("span", {}, el("strong", { class: "mono" }, v.recipe), " ", badge(v.live ? "running" : v.status), v.root === "builds" ? el("span", { class: "small muted" }, " 旧版") : ""), go),
      v.task ? el("div", { class: "small task" }, v.task) : "",
      el("div", { class: "small muted" }, `${dateTime(v.updated)} · $${v.spent_usd.toFixed(2)}${v.from ? ` · 派生自 ${v.from}` : ""}${v.cap ? ` · ${v.cap}` : ""}`)));
  }
}

async function resume(v) {
  const caps = capsBody();
  if (!confirmReal(caps, `继续 ${v.recipe} 的会话 ${v.id}（${stateText(v.status)}）`)) return;
  const st = await post({ session: v.key, caps, ...providerBody() }, `正在继续 ${v.recipe}…`);
  if (st) started(st.id);
}

// --- drop, paste and pick ---

function wireDrops() {
  let depth = 0;
  const hasFiles = (e) => [...(e.dataTransfer?.types || [])].includes("Files");
  ui.panel.addEventListener("dragenter", (e) => {
    if (!hasFiles(e)) return;
    depth++;
    ui.panel.classList.add("dragging");
  });
  ui.panel.addEventListener("dragleave", () => {
    if (--depth <= 0) {
      depth = 0;
      ui.panel.classList.remove("dragging");
    }
  });
  ui.panel.addEventListener("dragover", (e) => {
    if (!hasFiles(e)) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = "copy";
  });
  ui.panel.addEventListener("drop", (e) => {
    depth = 0;
    ui.panel.classList.remove("dragging");
    if (!hasFiles(e)) return;
    e.preventDefault();
    attachments.drop(e.dataTransfer);
  });
  // A drop next to the panel must not navigate away from the page.
  for (const t of ["dragover", "drop"]) window.addEventListener(t, (e) => hasFiles(e) && e.preventDefault());
  ui.panel.addEventListener("paste", (e) => {
    if (e.target === ui.game || e.target === ui.dir || e.target === ui.name) return;
    attachments.paste(e);
  });
  ui.addFiles.addEventListener("click", () => attachments.pick(false, ui.fileInput));
  ui.addFolder.addEventListener("click", () => attachments.pick(true, ui.folderInput));
  ui.fileInput.addEventListener("change", () => attachments.fromInput(ui.fileInput));
  ui.folderInput.addEventListener("change", () => attachments.fromInput(ui.folderInput));
  ui.addPaths.addEventListener("click", () => {
    const lines = ui.paths.value.split(/\r?\n/).map((l) => l.trim()).filter(Boolean);
    ui.paths.value = "";
    attachments.addPaths(lines);
  });
  ui.pickGame.addEventListener("click", async () => {
    try {
      const r = await api("POST", "/api/desktop/pick", { folder: false });
      if (r.paths.length) ui.game.value = r.paths[0];
    } catch (e) {
      setStatus(ui.gameNote, e.message, true);
    }
  });
}

// revisionTask is the task a 修订 link prefills: the run's failure to fix,
// or a passed run as reference.
function revisionTask(run) {
  if (run.passed) return `参考上次运行 ${run.id}（通过）的证据。`;
  if (run.entry) return `上次运行 ${run.id} 在 entry ${run.entry}${run.node ? ` 的节点 ${run.node}` : ""} 失败：${run.reason || run.error || "原因未记录"}。修复它，其余保持不变。`;
  if (run.reason) return `上次运行 ${run.id} 在起始画面检查失败：${run.reason}。修复它，其余保持不变。`;
  return `上次运行 ${run.id} 失败：${run.error || "原因未记录"}。修复它，其余保持不变。`;
}

// initStart wires the stage; onStarted(id) shows a cook. A ?base=REF
// (配方库's 派生) attaches that recipe and focuses the prompt; with
// &run=DIR (配方库's or the Run page's 修订) the run's evidence too, and an
// empty task is prefilled with its failure.
export function initStart(onStarted) {
  started = onStarted;
  wireDrops();
  ui.form.addEventListener("submit", start);
  ui.dryRun.addEventListener("change", syncDryRun);
  ui.provider.addEventListener("change", showProfile);
  for (const n of [ui.budget, ui.calls, ui.inputs, ui.minutes]) n.addEventListener("input", costLine);
  ui.name.addEventListener("input", () => {
    nameEdited = ui.name.value.trim() !== "";
    updateWhere();
  });
  ui.dir.addEventListener("input", updateWhere);
  ui.task.addEventListener("input", () => !nameEdited && !attachments.base() && updateWhere());
  syncDryRun();
  loadEndpoint();
  loadGames();
  loadContinue();
  const params = new URLSearchParams(location.search);
  const base = params.get("base");
  const run = params.get("run");
  if (run) {
    attachments.addPaths([base, run].filter(Boolean)).then(() => {
      const r = attachments.runs().find((a) => a.run);
      if (!r) return;
      // The name keeps following the base: only the task is prefilled.
      if (!ui.task.value.trim()) ui.task.value = revisionTask(r.run);
      setStatus(ui.attachStatus, `用运行 ${r.run.id} 的证据修订${base ? ` ${base.replace(/^example:/, "")}` : "配方"}：补充要修的地方，或直接开始。`);
    });
  } else if (base) {
    attachments.addPaths([base]);
    setStatus(ui.attachStatus, `从配方库派生 ${base.replace(/^example:/, "")}：描述要改什么。`);
  }
  ui.task.focus();
}

export function refreshStart() {
  loadContinue();
  loadGames();
}


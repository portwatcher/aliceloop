// The Run page: pick a recipe and the game's path, start and stop a run,
// and watch its entries, events, judged frames and blockers live; a failed
// run links to a cook that revises the recipe from its evidence.
import { $, api, appendScrolling, badge, clear, clock, el, follow, setStatus, stateText } from "/common.js";

const ui = {
  form: $("#setup"),
  recipe: $("#recipe"),
  info: $("#recipe-info"),
  game: $("#game"),
  gameLabel: $("#game-label"),
  gameInfo: $("#game-info"),
  saveGame: $("#save-game"),
  adb: $("#adb"),
  adbLabel: $("#adb-label"),
  entries: $("#entries"),
  stopOnBlocker: $("#stop-on-blocker"),
  start: $("#start"),
  stop: $("#stop"),
  status: $("#status"),
  revise: $("#revise"),
  blocker: $("#blocker"),
  entryList: $("#entry-list"),
  events: $("#events"),
  hideMaa: $("#hide-maa"),
  frameWrap: $("#frame-wrap"),
  caption: $("#frame-caption"),
  prev: $("#prev-frame"),
  next: $("#next-frame"),
  pos: $("#frame-pos"),
  followFrame: $("#follow-frame"),
};

let recipes = [];
let games = {};
let current = null; // the run being watched
let stream = null;
let frames = [];
let shown = 0;

const selected = () => recipes.find((r) => r.ref === ui.recipe.value);

async function load() {
  const [list, gameList, runs] = await Promise.all([api("GET", "/api/recipes"), api("GET", "/api/games"), api("GET", "/api/runs")]);
  recipes = list.recipes;
  games = Object.fromEntries(gameList.games.map((g) => [g.id, g]));
  clear(ui.recipe);
  const groups = { installed: el("optgroup", { label: "已安装" }), example: el("optgroup", { label: "示例" }) };
  for (const r of recipes) {
    const label = r.game.title ? `${r.name} — ${r.game.title}` : r.name;
    groups[r.source].append(el("option", { value: r.ref, disabled: !!r.error }, r.error ? `${r.name}（无法加载）` : label));
  }
  for (const g of Object.values(groups)) if (g.children.length) ui.recipe.append(g);
  const want = new URLSearchParams(location.search).get("recipe");
  if (want && recipes.some((r) => r.ref === want)) ui.recipe.value = want;
  showRecipe();
  if (runs.active) watch(runs.active);
  else setStatus(ui.status, recipes.length ? "选择配方，填写游戏路径，然后开始运行。" : "没有可用的配方：在“配方库”导入一个 zip。");
}

function showRecipe() {
  const r = selected();
  if (!r) return;
  const g = r.game;
  const size = r.client_size ? `${r.client_size[0]}×${r.client_size[1]}` : "任意";
  ui.info.textContent = `${g.title || g.id}（${g.platform}）· 窗口标题含“${g.window_title}” · 客户区 ${size} · ${r.entries.length} 个 entry${g.elevated ? " · 需要管理员权限" : ""}`;
  const android = g.platform === "android";
  for (const n of [ui.adb, ui.adbLabel]) n.classList.toggle("hidden", !android);
  for (const n of [ui.game, ui.gameLabel, ui.saveGame, ui.gameInfo]) n.classList.toggle("hidden", android);
  const known = games[g.id];
  ui.game.value = known ? known.path : "";
  ui.gameInfo.textContent = known && known.path
    ? known.exists ? `已记住 ${g.id} 的路径。` : `记住的路径已不存在：${known.path}`
    : "每个游戏只需填写一次；路径保存在 ~/.aliceloop/games.json。";
  ui.gameInfo.classList.toggle("error", !!(known && known.path && !known.exists));
  if (!current || isOver(current)) renderEntries(r.entries.map((e, i) => ({ index: i, name: e.name, optional: e.optional, state: "pending", passes: [] })));
}

async function saveGame() {
  const r = selected();
  if (!r) return;
  try {
    const g = await api("PUT", "/api/games", { id: r.game.id, path: ui.game.value });
    games[r.game.id] = { ...(games[r.game.id] || {}), ...g };
    ui.game.value = g.path;
    ui.gameInfo.textContent = `已记住 ${r.game.id} 的路径。`;
    ui.gameInfo.classList.remove("error");
  } catch (e) {
    ui.gameInfo.textContent = e.message;
    ui.gameInfo.classList.add("error");
  }
}

async function start(ev) {
  ev.preventDefault();
  const r = selected();
  if (!r) return;
  const body = {
    recipe: r.ref,
    stop_on_blocker: ui.stopOnBlocker.checked,
    entries: ui.entries.value.split(/[,\s]+/).filter(Boolean),
  };
  if (r.game.platform === "android") body.adb = ui.adb.value;
  else body.game = ui.game.value;
  ui.start.disabled = true;
  try {
    const st = await api("POST", "/api/runs", body);
    if (body.game) {
      games[r.game.id] = { id: r.game.id, path: ui.game.value.trim(), exists: true };
      ui.gameInfo.textContent = `已记住 ${r.game.id} 的路径。`;
      ui.gameInfo.classList.remove("error");
    }
    watch(st.id);
  } catch (e) {
    const running = e.data && e.data.running;
    setStatus(ui.status, running ? `${e.message}（运行 ${running}）` : e.message, true);
    if (running) watch(running);
    else ui.start.disabled = false;
  }
}

async function stop() {
  if (!current) return;
  ui.stop.disabled = true;
  try {
    render(await api("POST", `/api/runs/${current.id}/stop`));
  } catch (e) {
    setStatus(ui.status, e.message, true);
  }
}

const isOver = (st) => !!st.ended;

// watch follows a run from its first event, so a reload replays it.
function watch(id) {
  if (stream) stream.close();
  clear(ui.events);
  frames = [];
  shown = 0;
  stream = follow(`/api/runs/${id}/events`, {
    status: render,
    log: (d) => addLine(clock(d.at), d.text, "warn"),
    event: addEvent,
    entry: () => {},
    frame: addFrame,
    notice: () => {},
  }, () => api("GET", `/api/runs/${id}`).then(render).catch(() => {}));
}

function render(st) {
  current = st;
  const over = isOver(st);
  ui.start.disabled = !over;
  ui.stop.disabled = over || st.state === "stopping";
  if (ui.recipe.value !== st.recipe && recipes.some((r) => r.ref === st.recipe)) {
    ui.recipe.value = st.recipe;
    showRecipe();
  }
  let line = `${st.recipe_name} · ${stateText(st.state)}`;
  if (st.screen) line += ` · 画面 ${st.screen}`;
  if (st.report && st.report.start) line += ` · 起始画面 ${st.report.start.screen}`;
  if (st.error) line += ` · ${st.error}`;
  if (over && st.dir) line += ` · 证据 ${st.dir}`;
  setStatus(ui.status, line, st.state === "failed");
  const revise = over && st.state === "failed" && !!st.dir;
  ui.revise.classList.toggle("hidden", !revise);
  if (revise) ui.revise.href = `/cook.html?base=${encodeURIComponent(st.recipe)}&run=${encodeURIComponent(st.dir)}`;
  renderEntries(st.entries);
  renderBlocker(st.blocker, over);
}

function renderEntries(entries) {
  clear(ui.entryList);
  if (!entries.length) ui.entryList.append(el("li", {}, el("span", { class: "muted" }, "清单没有 entry")));
  for (const e of entries) {
    const passes = e.passes.length > 1 || (e.passes[0] && e.passes[0].pass > 1)
      ? e.passes.map((p) => `第 ${p.pass} 遍 ${stateText(p.state)}`).join("，") : "";
    const err = e.passes.map((p) => p.error).filter(Boolean).pop();
    ui.entryList.append(el("li", {},
      el("span", { class: "mono" }, String(e.index + 1).padStart(2, "0")),
      el("span", { class: "grow" }, el("strong", {}, e.name), e.optional ? el("span", { class: "muted small" }, "（可选）") : "",
        passes ? el("div", { class: "muted small" }, passes) : "", err ? el("div", { class: "error small" }, err) : ""),
      badge(e.state)));
  }
}

function renderBlocker(b, over) {
  ui.blocker.classList.toggle("hidden", !b);
  if (!b) return;
  clear(ui.blocker).append(
    el("strong", {}, b.waiting && !over ? "遇到阻碍，正在等待画面变化" : "阻碍"),
    el("p", {}, `${b.kind} · 节点 ${b.node}${b.screen ? ` · 画面 ${b.screen}` : ""}`),
    b.reason ? el("p", {}, b.reason) : "",
    el("p", { class: "muted small" }, b.waiting && !over
      ? "请在游戏中手动处理（例如关闭弹窗、登录），画面变化后运行会自动继续。不想等待可以点“停止”。"
      : b.message || ""));
}

function addLine(time, text, cls) {
  appendScrolling(ui.events, el("li", { class: cls }, el("time", {}, time), text));
}

function addEvent(e) {
  if (ui.hideMaa.checked && e.kind.startsWith("maa.")) return;
  let text = `${e.source === "run" ? "" : e.source.replace(/^entries\//, "") + " "}${e.kind}${e.node ? " " + e.node : ""}`;
  if (e.screen) text += ` → ${e.screen}`;
  if (e.error) text += `: ${e.error}`;
  const item = el("li", { class: e.error || !e.ok ? (e.error ? "bad" : "") : "" }, el("time", {}, clock(e.at)), text);
  if (e.frame) item.append(" ", el("a", { href: "#", onclick: (ev) => { ev.preventDefault(); ui.followFrame.checked = false; showFrame(e.frame); } }, `[帧 ${e.frame}]`));
  appendScrolling(ui.events, item);
}

function addFrame(f) {
  frames.push(f);
  if (ui.followFrame.checked || !shown) showFrame(f.n);
  else ui.pos.textContent = `${shown} / ${frames.length}`;
}

function showFrame(n) {
  const f = frames[n - 1];
  if (!f || !current) return;
  shown = n;
  clear(ui.frameWrap).append(el("img", { src: `/api/runs/${current.id}/frames/${n}.png`, alt: `判定画面 ${n}：${f.screen || f.kind}` }));
  ui.caption.textContent = `${clock(f.at)} · ${f.kind}${f.node ? " " + f.node : ""}${f.screen ? " · 画面 " + f.screen : ""}`;
  ui.pos.textContent = `${n} / ${frames.length}`;
}

ui.recipe.addEventListener("change", showRecipe);
ui.saveGame.addEventListener("click", saveGame);
ui.form.addEventListener("submit", start);
ui.stop.addEventListener("click", stop);
ui.prev.addEventListener("click", () => { ui.followFrame.checked = false; showFrame(Math.max(1, shown - 1)); });
ui.next.addEventListener("click", () => showFrame(Math.min(frames.length, shown + 1)));
ui.followFrame.addEventListener("change", () => ui.followFrame.checked && showFrame(frames.length));

load().catch((e) => setStatus(ui.status, e.message, true));

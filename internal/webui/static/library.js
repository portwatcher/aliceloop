// The Library page: installed recipes and examples with their manifests
// and last run, import and export as zip, 派生 (cook a new recipe from
// one), 修订 (cook a revision from the last run's evidence), removal, and
// the remembered game paths.
import { $, api, badge, clear, dateTime, el, setStatus } from "/common.js";

const ui = {
  form: $("#import"),
  zip: $("#zip"),
  force: $("#force"),
  importStatus: $("#import-status"),
  recipes: $("#recipes"),
  games: $("#games"),
  status: $("#status"),
};

async function load() {
  const [list, games] = await Promise.all([api("GET", "/api/recipes"), api("GET", "/api/games")]);
  renderRecipes(list.recipes);
  renderGames(games.games);
  setStatus(ui.status, `${list.recipes.filter((r) => r.source === "installed").length} 个已安装配方，${list.recipes.filter((r) => r.source === "example").length} 个示例。`);
}

function renderRecipes(list) {
  clear(ui.recipes);
  if (!list.length) ui.recipes.append(el("tr", {}, el("td", { colspan: 9, class: "muted" }, "还没有配方。")));
  for (const r of list) {
    const g = r.game || {};
    const run = r.last_run;
    const last = run
      ? el("span", {}, badge(run.passed ? "passed" : "failed"), " ", el("span", { class: "small muted" }, dateTime(run.ended || run.started)),
        run.failed || run.error ? el("div", { class: "small error" }, run.failed || run.error) : "")
      : el("span", { class: "muted" }, "—");
    const actions = el("td", {}, el("div", { class: "row" },
      el("a", { class: "button small", href: `/?recipe=${encodeURIComponent(r.ref)}` }, "运行"),
      r.error ? "" : el("a", { class: "button small", href: `/cook.html?base=${encodeURIComponent(r.ref)}`, title: `以 ${r.name} 为基础配方烹制一个新配方` }, "派生"),
      r.error || !run ? "" : el("a", { class: "button small", href: `/cook.html?base=${encodeURIComponent(r.ref)}&run=${encodeURIComponent(run.dir)}`, title: "用上次运行的证据修订配方" }, "修订"),
      r.error ? "" : el("a", { class: "button small", href: `/api/recipes/${encodeURIComponent(r.ref)}/export`, download: `${r.name}.zip` }, "导出"),
      r.source === "installed" ? el("button", { type: "button", class: "small danger", onclick: () => remove(r) }, "删除") : ""));
    ui.recipes.append(el("tr", {},
      el("td", {}, el("strong", {}, r.name), " ", r.source === "example" ? badge("", "示例") : "",
        r.error ? el("div", { class: "small error" }, r.error) : el("div", { class: "small muted" }, `${r.nodes} 个节点，${r.screens} 个画面`)),
      el("td", {}, g.title || g.id || "—", g.id ? el("div", { class: "small muted mono" }, g.id) : ""),
      el("td", {}, g.window_title || "—", g.process_name ? el("div", { class: "small muted mono" }, g.process_name) : ""),
      el("td", { class: "nowrap" }, g.platform || "—", g.elevated ? el("div", { class: "small muted" }, "需管理员") : ""),
      el("td", { class: "mono nowrap" }, r.client_size ? `${r.client_size[0]}×${r.client_size[1]}` : "—"),
      el("td", {}, entryList(r.entries)),
      el("td", { class: "small" }, r.installed_at ? dateTime(r.installed_at) : "—"),
      el("td", {}, last),
      actions));
  }
}

// entryList shows a short manifest inline and folds a long one.
function entryList(entries) {
  if (!entries.length) return "—";
  const list = el("ol", { class: "small", style: "margin:0;padding-inline-start:18px" },
    entries.map((e) => el("li", { title: e.description || "" }, el("span", { class: "mono" }, e.name), e.optional ? "（可选）" : "")));
  if (entries.length <= 4) return list;
  return el("details", {}, el("summary", { class: "small" }, `${entries.length} 个（${entries.filter((e) => e.optional).length} 个可选）`), list);
}

function renderGames(list) {
  clear(ui.games);
  if (!list.length) ui.games.append(el("tr", {}, el("td", { colspan: 4, class: "muted" }, "没有配方指向游戏。")));
  for (const g of list) {
    const input = el("input", { type: "text", class: "mono", value: g.path || "", placeholder: g.platform === "android" ? "安卓配方使用设备，不需要路径" : "C:\\…\\Game.exe", "aria-label": `${g.id} 的可执行文件` });
    const note = el("div", { class: "small" });
    if (g.path && !g.exists) {
      note.textContent = "文件不存在";
      note.className = "small error";
    }
    const save = async () => {
      try {
        const saved = await api("PUT", "/api/games", { id: g.id, path: input.value });
        input.value = saved.path;
        note.textContent = "已保存";
        note.className = "small muted";
      } catch (e) {
        note.textContent = e.message;
        note.className = "small error";
      }
    };
    input.addEventListener("keydown", (e) => e.key === "Enter" && save());
    ui.games.append(el("tr", {},
      el("td", { class: "mono" }, g.id),
      el("td", {}, g.title || "—", g.recipes.length ? el("div", { class: "small muted" }, g.recipes.join("，")) : ""),
      el("td", {}, input, note),
      el("td", {}, g.platform === "android" ? "" : el("button", { type: "button", class: "small", onclick: save }, "保存"))));
  }
}

async function importZip(ev) {
  ev.preventDefault();
  const file = ui.zip.files[0];
  if (!file) return;
  const form = new FormData();
  form.append("file", file);
  setStatus(ui.importStatus, `正在导入 ${file.name}…`);
  try {
    const r = await api("POST", `/api/recipes/import${ui.force.checked ? "?force=1" : ""}`, form);
    setStatus(ui.importStatus, `已安装 ${r.name}（${r.game.title || r.game.id}）。`);
    ui.form.reset();
    await load();
  } catch (e) {
    setStatus(ui.importStatus, e.status === 409 && !ui.force.checked ? `${e.message}。勾选“替换同名配方”后重试。` : e.message, true);
  }
}

async function remove(r) {
  if (!confirm(`删除已安装的配方 ${r.name}？\n${r.dir}\n运行证据保留在 ~/.aliceloop/runs。`)) return;
  try {
    await api("DELETE", `/api/recipes/${encodeURIComponent(r.ref)}`);
    setStatus(ui.status, `已删除 ${r.name}。`);
    await load();
  } catch (e) {
    setStatus(ui.status, e.message, true);
  }
}

ui.form.addEventListener("submit", importZip);
load().catch((e) => setStatus(ui.status, e.message, true));

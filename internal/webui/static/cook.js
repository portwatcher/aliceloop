// The Cook page: make a recipe in two stages. The start stage
// (cook_start.js) takes the prompt with dropped, pasted or picked
// attachments, the game, the caps and the cost, or continues a recent
// session; the session stage (cook_session.js) follows the cook's chat,
// questions, log and recipe preview until it ends and can be installed.
import { $, api, clear, el, setStatus, stateText } from "/common.js";
import { initStart, refreshStart } from "/cook_start.js";
import { hide, watch } from "/cook_session.js";

const ui = {
  start: $("#start-stage"),
  sessions: $("#sessions"),
  startStatus: $("#start-status"),
  newCook: $("#new-cook"),
};

// show switches to a cook's session stage, or back to the start stage.
function show(id) {
  ui.start.classList.toggle("hidden", !!id);
  if (id) {
    ui.sessions.value = id;
    watch(id);
    history.replaceState(null, "", `/cook.html?cook=${encodeURIComponent(id)}`);
  } else {
    hide();
    ui.sessions.value = "";
    history.replaceState(null, "", "/cook.html");
    refreshStart();
  }
}

// loadSessions lists this console's cooks; the selected one, else a
// running one unless the page came to derive, is shown.
async function loadSessions(select, deriving) {
  const { cooks } = await api("GET", "/api/cooks");
  clear(ui.sessions).append(el("option", { value: "" }, cooks.length ? "选择…" : "（无）"));
  for (const b of cooks) {
    ui.sessions.append(el("option", { value: b.id }, `${b.id}${b.dry_run ? " 演练" : ""} · ${stateText(b.state)}`));
  }
  const running = cooks.find((b) => !b.ended);
  const id = select || (!deriving && running && running.id);
  if (id && cooks.some((b) => b.id === id)) show(id);
}

initStart(async (id) => {
  await loadSessions(id).catch(() => {});
  show(id);
});
ui.sessions.addEventListener("change", () => ui.sessions.value && show(ui.sessions.value));
ui.newCook.addEventListener("click", () => show(""));
const params = new URLSearchParams(location.search);
loadSessions(params.get("cook"), params.has("base")).catch((e) => setStatus(ui.startStatus, e.message, true));

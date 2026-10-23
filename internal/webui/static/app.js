"use strict";
const $ = (id) => document.getElementById(id);
let loaded = false,
  running = false,
  readOnly = false;
function notice(message, error = false) {
  $("notice").textContent = message;
  $("notice").classList.toggle("error", error);
}
function controls() {
  $("run").disabled = !loaded || running || readOnly;
  $("stop").disabled = !running || readOnly;
  for (const id of ["load", "demo", "file"])
    $(id).disabled = running || readOnly;
  $("run-status").textContent = running ? "Running" : "Idle";
}
async function api(path, body) {
  const response = await fetch(path, {
    method: "POST",
    headers: { "Content-Type": "text/plain" },
    body,
  });
  if (!response.ok) throw new Error(await response.text());
  return response.json();
}
$("file").addEventListener("change", async () => {
  const f = $("file").files[0];
  if (f) {
    $("recipe").value = await f.text();
    loaded = false;
    controls();
    notice("File opened. Load it to validate the recipe.");
  }
});
$("demo").onclick = async () => {
  try {
    $("recipe").value = await (await fetch("/api/example")).text();
    await load();
  } catch (e) {
    notice(e.message, true);
  }
};
async function load() {
  try {
    const r = await api("/api/recipe", $("recipe").value);
    loaded = true;
    notice(
      `${r.name} · ${r.driver} · ${r.waypoints} waypoints · ${r.tasks} tasks`,
    );
    controls();
  } catch (e) {
    loaded = false;
    controls();
    notice(e.message, true);
  }
}
$("load").onclick = load;
$("recipe").oninput = () => {
  loaded = false;
  controls();
};
$("run").onclick = async () => {
  try {
    await api("/api/run", "{}");
    running = true;
    controls();
    notice("Actor started.");
  } catch (e) {
    notice(e.message, true);
  }
};
$("stop").onclick = async () => {
  try {
    await api("/api/stop", "");
    notice("Stopping after input release…");
  } catch (e) {
    notice(e.message, true);
  }
};
function log(text, date) {
  const li = document.createElement("li"),
    time = document.createElement("time");
  time.textContent = new Date(date || Date.now()).toLocaleTimeString();
  li.append(time, document.createTextNode(text));
  $("logs").prepend(li);
  while ($("logs").children.length > 100) $("logs").lastChild.remove();
}
const num = (n) => (Number.isFinite(n) ? n.toFixed(1) : "—");
function event(e, live = true) {
  if (e.message) log(e.message, e.time);
  if (live && (e.kind === "finished" || e.kind === "status")) {
    notice(e.message);
    sync();
  }
  if (!e.state) return;
  const s = e.state;
  $("tick").textContent = `Tick ${s.tick}`;
  $("position").textContent =
    `${num(s.position.x)} / ${num(s.position.y)} / ${num(s.position.z)}`;
  $("heading").textContent = s.heading_known
    ? `${num(s.heading_deg)}°`
    : "Probing…";
  $("distance").textContent = `${num(s.distance_to_waypoint)} m`;
  $("remaining").textContent = s.remaining_waypoints;
  $("waypoint").textContent = s.active_waypoint?.id || "Route complete";
  $("angle").textContent = `Angle error ${num(s.angle_error_deg)}°`;
  $("stuck").textContent = s.is_stuck ? "Obstacle detected" : "Moving freely";
  $("readings").replaceChildren();
  for (const [name, text] of Object.entries(s.roi_readings || {})) {
    const dt = document.createElement("dt"),
      dd = document.createElement("dd");
    dt.textContent = name;
    dd.textContent = text || "—";
    $("readings").append(dt, dd);
  }
  if (e.scores) {
    $("choices").replaceChildren();
    for (const score of e.scores) {
      const row = document.createElement("div"),
        label = document.createElement("div"),
        name = document.createElement("span"),
        value = document.createElement("span"),
        track = document.createElement("div"),
        bar = document.createElement("div");
      row.className = "choice";
      label.className = "choice-label";
      track.className = "track";
      bar.className = "bar";
      name.textContent = score.choice_id;
      value.textContent = `${(score.probability * 100).toFixed(1)}%`;
      bar.style.width = `${Math.min(100, Math.max(0, score.probability * 100))}%`;
      label.append(name, value);
      track.append(bar);
      row.append(label, track);
      $("choices").append(row);
    }
  }
  $("frame").src = `/frame.png?t=${Date.now()}`;
}
$("frame").onload = () => {
  $("frame").hidden = false;
  $("empty").hidden = true;
};
async function sync() {
  try {
    const r = await (await fetch("/api/status")).json();
    running = r.running;
    readOnly = !!r.read_only;
    controls();
    if (r.latest?.state) event({ ...r.latest, message: "" }, false);
  } catch (e) {
    notice("Cannot reach the local actor.", true);
  }
}
function connect() {
  const ws = new WebSocket(
    `${location.protocol === "https:" ? "wss" : "ws"}://${location.host}/ws`,
  );
  ws.onopen = () => {
    $("connection").textContent = "Live connection";
    sync();
  };
  ws.onmessage = (m) => {
    try {
      event(JSON.parse(m.data));
    } catch (e) {
      notice("Could not read telemetry.", true);
    }
  };
  ws.onclose = () => {
    $("connection").textContent = "Reconnecting…";
    setTimeout(connect, 1500);
  };
}
controls();
connect();

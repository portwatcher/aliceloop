"use strict";
const $ = (id) => document.getElementById(id);
let loaded = false,
  running = false,
  readOnly = false,
  connected = false,
  stopping = false,
  busy = "";
function notice(message, error = false) {
  $("notice").textContent = message;
  $("notice").classList.toggle("error", error);
}
function controls() {
  const locked = running || readOnly || !connected || !!busy;
  $("run").disabled = !loaded || locked;
  $("stop").disabled = !running || readOnly || !connected || !!busy || stopping;
  for (const id of ["load", "demo", "file"]) $(id).disabled = locked;
  $("recipe").readOnly = running || readOnly || !!busy;
  $("run-status").textContent = !connected
    ? "Offline"
    : stopping
      ? "Stopping…"
      : running
        ? "Running"
        : "Idle";
  $("control-help").textContent = readOnly
    ? "Read-only CLI session. Stop the run with Ctrl+C in its terminal."
    : !connected
      ? "Reconnecting automatically. Check that AliceLoop is still running."
      : stopping
        ? "Waiting for held input to be released."
        : running
          ? "Stop the run before changing its recipe."
          : !loaded
            ? "Load a recipe to enable Start run."
            : "Recipe ready. Start run to begin.";
  for (const id of ["load", "demo", "run", "stop"]) {
    if (busy === id) $(id).setAttribute("aria-busy", "true");
    else $(id).removeAttribute("aria-busy");
  }
  window.consoleHooks?.controls?.();
}
async function api(path, body) {
  const response = await fetch(path, {
    method: "POST",
    headers: { "Content-Type": "text/plain" },
    body,
  });
  if (!response.ok) {
    const error = new Error((await response.text()).trim());
    error.status = response.status;
    throw error;
  }
  return response.json();
}
async function perform(id, message, work, recovery, validation = false) {
  if (busy) return;
  busy = id;
  controls();
  notice(message);
  try {
    await work();
  } catch (e) {
    if (validation && e.status === 400) {
      $("recipe").setAttribute("aria-invalid", "true");
      $("recipe").focus();
    }
    notice(`${e.message} ${recovery}`, true);
  } finally {
    busy = "";
    controls();
  }
}
function edited() {
  loaded = false;
  $("recipe").removeAttribute("aria-invalid");
  controls();
}
$("file").addEventListener("change", () => {
  const f = $("file").files[0];
  if (!f) return;
  perform(
    "file",
    "Opening recipe…",
    async () => {
      $("recipe").value = await f.text();
      edited();
      notice("File opened. Load recipe to validate it.");
    },
    "Choose the file again, or paste its contents.",
  );
});
async function validateRecipe() {
  edited();
  const r = await api("/api/recipe", $("recipe").value);
  loaded = true;
  window.consoleHooks?.plan?.(r.plan);
  notice(
    `${r.name} loaded (${r.driver}). ${r.waypoints} waypoints, ${r.tasks} tasks.`,
  );
}
$("demo").onclick = () =>
  perform(
    "demo",
    "Loading simulation…",
    async () => {
      const response = await fetch("/api/example");
      if (!response.ok) throw new Error("Cannot load the simulation.");
      $("recipe").value = await response.text();
      await validateRecipe();
    },
    "Check the connection, then try the simulation again.",
    true,
  );
function load() {
  return perform(
    "load",
    "Validating recipe…",
    validateRecipe,
    "Correct the recipe, then choose Load recipe. If the server is unavailable, check that AliceLoop is running.",
    true,
  );
}
$("load").onclick = load;
$("recipe").oninput = () => {
  edited();
  notice("Recipe changed. Load recipe to validate it before starting.");
};
$("run").onclick = () =>
  perform(
    "run",
    "Starting run…",
    async () => {
      await api(
        "/api/run",
        JSON.stringify({ no_recovery: $("no-recovery").checked }),
      );
      running = true;
      stopping = false;
      notice("Run started. Stop releases input and ends this run.");
    },
    "Check the recipe and target connection, then try Start run again.",
  );
$("stop").onclick = () =>
  perform(
    "stop",
    "Stopping after input release…",
    async () => {
      const result = await api("/api/stop", "");
      stopping = result.stopping;
      await sync();
    },
    "Try Stop again. If the connection is lost, stop AliceLoop with Ctrl+C in its terminal.",
  );
function log(text, date) {
  $("logs-empty")?.remove();
  const li = document.createElement("li"),
    time = document.createElement("time");
  time.textContent = new Date(date || Date.now()).toLocaleTimeString();
  li.append(time, document.createTextNode(text));
  $("logs").prepend(li);
  while ($("logs").children.length > 100) $("logs").lastChild.remove();
}
const num = (n) => (Number.isFinite(n) ? n.toFixed(1) : "Unknown");
function event(e, live = true) {
  if (live) window.consoleHooks?.event?.(e);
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
  // Map legs measure map pixels and HUD markers their own readout.
  const units = { map_px: " px", readout: "" }[s.navigation?.units] ?? " m";
  $("distance").textContent = `${num(s.distance_to_waypoint)}${units}`;
  $("remaining").textContent = s.remaining_waypoints;
  $("waypoint").textContent =
    s.navigation?.target_id || s.active_waypoint?.id || "Route complete";
  $("angle").textContent = `Angle error ${num(s.angle_error_deg)}°`;
  $("stuck").textContent = s.is_stuck ? "Obstacle detected" : "Moving freely";
  $("readings").replaceChildren();
  for (const [name, text] of Object.entries(s.roi_readings || {})) {
    const dt = document.createElement("dt"),
      dd = document.createElement("dd");
    dt.textContent = name;
    dd.textContent = text || "No reading";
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
  $("frame").src = `${$("frame").dataset.src}?t=${Date.now()}`;
}
$("frame").onerror = () => {
  $("frame").hidden = true;
  $("empty").hidden = false;
  $("empty").querySelector("strong").textContent = "Screen unavailable";
  $("empty").querySelector("p").textContent =
    "Waiting for the next capture. If this continues, stop the run and check the target connection.";
};
$("frame").onload = () => {
  $("frame").hidden = false;
  $("empty").hidden = true;
};
async function sync() {
  try {
    const response = await fetch("/api/status");
    if (!response.ok) throw new Error("Status unavailable");
    const r = await response.json();
    connected = true;
    running = r.running;
    if (!running) stopping = false;
    readOnly = !!r.read_only;
    controls();
    window.consoleHooks?.status?.(r);
    if (r.latest?.state) event({ ...r.latest, message: "" }, false);
  } catch (e) {
    connected = false;
    controls();
    notice(
      "Cannot reach AliceLoop. Check that it is running, then reload this page.",
      true,
    );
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
      notice(
        "Could not read the run update. Reload this page to reconnect.",
        true,
      );
    }
  };
  ws.onclose = () => {
    connected = false;
    controls();
    $("connection").textContent = "Reconnecting…";
    setTimeout(connect, 1500);
  };
}
controls();
connect();

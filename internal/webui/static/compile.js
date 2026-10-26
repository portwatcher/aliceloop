"use strict";
// Natural-language compilation, planner questions, and the macro task tracker.
// Shares $, api, edited, and the connection state with app.js through the
// global scope; app.js calls back through window.consoleHooks.
(() => {
  let compiling = false,
    round = 0,
    shownRecipe = "",
    refreshed = false;
  function cnotice(message, error = false) {
    $("compile-notice").textContent = message;
    $("compile-notice").classList.toggle("error", error);
  }
  function compileControls() {
    $("compile").disabled = compiling || readOnly || !connected;
    $("compile-cancel").disabled = !compiling || readOnly || !connected;
    $("task").readOnly = compiling;
    $("use-base").disabled = compiling || !loaded;
    $("attach").readOnly = compiling;
    $("compile-status").textContent = !connected
      ? "Offline"
      : compiling
        ? round
          ? `Waiting for your answers (round ${round})`
          : "Planner working…"
        : "Planner idle";
    if (connected && !refreshed) {
      refreshed = true;
      refresh();
    }
  }
  async function attempt(button, work, recovery) {
    $(button).setAttribute("aria-busy", "true");
    try {
      await work();
    } catch (e) {
      cnotice(`${e.message} ${recovery}`, true);
    } finally {
      $(button).removeAttribute("aria-busy");
      compileControls();
    }
  }
  function renderQuestions(req) {
    round = req.round;
    $("clarify-round").textContent = `Round ${req.round}`;
    $("clarify-reason").textContent = req.reason || "";
    const form = $("clarify-form");
    form.replaceChildren();
    (req.questions || []).forEach((q, i) => {
      const set = document.createElement("fieldset"),
        legend = document.createElement("legend");
      set.dataset.id = q.id;
      legend.textContent = (q.header ? `${q.header} · ` : "") + q.question;
      set.append(legend);
      for (const o of q.options || []) {
        const label = document.createElement("label"),
          input = document.createElement("input"),
          text = document.createElement("span");
        label.className = "option";
        input.type = q.multi_select ? "checkbox" : "radio";
        input.name = `question-${i}`;
        input.value = o.label;
        text.textContent = o.label;
        label.append(input, text);
        if (o.description) {
          const small = document.createElement("small");
          small.textContent = o.description;
          label.append(small);
        }
        set.append(label);
      }
      const free = document.createElement("input");
      free.type = "text";
      free.className = "free-text";
      free.placeholder = q.options?.length
        ? "Or type another answer"
        : "Type your answer";
      free.setAttribute("aria-label", `Free-text answer for: ${q.question}`);
      set.append(free);
      form.append(set);
    });
    $("clarify-panel").hidden = false;
    form.querySelector("input")?.focus();
  }
  function collectAnswers(skipAll) {
    return [...$("clarify-form").querySelectorAll("fieldset")].map((set) => {
      const selected = skipAll
        ? []
        : [...set.querySelectorAll("input:checked")].map((i) => i.value);
      const text = skipAll ? "" : set.querySelector(".free-text").value.trim();
      return {
        id: set.dataset.id,
        selected,
        text,
        skipped: !selected.length && !text,
      };
    });
  }
  function submit(skipAll) {
    return attempt(
      skipAll ? "clarify-skip" : "clarify-submit",
      async () => {
        await api(
          "/api/answer",
          JSON.stringify({ round, answers: collectAnswers(skipAll) }),
        );
        $("clarify-panel").hidden = true;
        round = 0;
        cnotice(
          skipAll
            ? "Questions skipped. The planner continues on recorded assumptions."
            : "Answers sent. The planner is continuing…",
        );
      },
      "If the round expired, wait for the next question or compile again.",
    );
  }
  function renderPlan(plan) {
    const list = $("tracker");
    list.replaceChildren();
    if (!plan?.length) {
      const li = document.createElement("li");
      li.className = "subtle";
      li.textContent = "Load or compile a recipe to see its macro tasks.";
      list.append(li);
      $("tracker-summary").textContent = "No plan loaded";
      return;
    }
    const names = {
      pending: "Pending",
      in_progress: "In progress",
      completed: "Done",
    };
    let done = 0;
    for (const row of plan) {
      const li = document.createElement("li"),
        status = document.createElement("span"),
        title = document.createElement("strong");
      li.className = `task ${row.status}`;
      status.className = "status";
      status.textContent = names[row.status] || row.status;
      title.textContent = row.title;
      li.append(status, title);
      for (const [text, cls] of [
        [row.detail, ""],
        [row.evidence && `Evidence: ${row.evidence}`, "subtle"],
      ]) {
        if (!text) continue;
        const p = document.createElement("p");
        p.className = cls;
        p.textContent = text;
        li.append(p);
      }
      list.append(li);
      if (row.status === "completed") done++;
    }
    $("tracker-summary").textContent = `${done}/${plan.length} complete`;
  }
  // Assumptions are what the planner filled in instead of asking; each
  // names how to verify it on the device.
  function renderAssumptions(list) {
    const ul = $("assumptions");
    ul.replaceChildren();
    for (const a of list || []) {
      const li = document.createElement("li"),
        title = document.createElement("strong"),
        verify = document.createElement("p");
      title.textContent = `${a.assumption} (${a.basis}${a.source ? `, ${a.source}` : ""})`;
      verify.className = "subtle";
      verify.textContent = `Verify: ${a.verify}`;
      li.append(title, verify);
      ul.append(li);
    }
    ul.hidden = !list?.length;
  }
  async function refresh() {
    try {
      const response = await fetch("/api/compile");
      if (!response.ok) return;
      const r = await response.json();
      compiling = !!r.running;
      if (r.question) renderQuestions(r.question);
      else {
        $("clarify-panel").hidden = true;
        round = 0;
      }
      if (!r.running && r.recipe && r.recipe !== shownRecipe) {
        shownRecipe = r.recipe;
        $("recipe").value = r.recipe;
        edited();
        renderPlan(r.plan);
        renderAssumptions(r.assumptions);
        const n = r.assumptions?.length || 0;
        cnotice(
          n
            ? `Compiled ${r.name} on ${n} assumption${n === 1 ? "" : "s"}, listed below. Review them and the recipe, then choose Load recipe.`
            : `Compiled ${r.name}. Review the recipe, then choose Load recipe.`,
        );
      } else if (!r.running && r.error) {
        cnotice(`Compile failed: ${r.error}`, true);
      }
    } finally {
      compileControls();
    }
  }
  $("compile").onclick = () =>
    attempt(
      "compile",
      async () => {
        const prompt = $("task").value.trim();
        if (!prompt) throw new Error("Describe the task first.");
        await api(
          "/api/compile",
          JSON.stringify({
            prompt,
            use_base: $("use-base").checked,
            attach: $("attach").value.trim(),
          }),
        );
        compiling = true;
        round = 0;
        renderAssumptions([]);
        cnotice(
          "Planner working. Its questions appear in the Clarification panel.",
        );
      },
      "Check the planner configuration (ALICELOOP_API_KEY or base URL), then try again.",
    );
  $("compile-cancel").onclick = () =>
    attempt(
      "compile-cancel",
      async () => {
        await api("/api/compile/cancel", "");
        cnotice("Cancelling compilation…");
      },
      "Try Cancel again.",
    );
  $("clarify-submit").onclick = () => submit(false);
  $("clarify-skip").onclick = () => submit(true);
  window.consoleHooks = {
    controls: compileControls,
    plan: renderPlan,
    status: (r) => {
      if (r.plan) renderPlan(r.plan);
    },
    event: (e) => {
      if (e.kind === "question" && e.clarify) {
        compiling = true;
        renderQuestions(e.clarify);
        compileControls();
      } else if (e.kind === "compiled") {
        compiling = false;
        round = 0;
        $("clarify-panel").hidden = true;
        refresh();
      }
      if (e.plan) renderPlan(e.plan);
    },
  };
  compileControls();
})();

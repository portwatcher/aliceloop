# Control room review, 2026-10-23

## Scope and coverage

Applied [better-interface](https://github.com/jakubkrehel/skills/tree/4c66b1fa86e9ab70187b43d7da9b6fdb29f2ef63/skills/better-interface)
and [Hallmark 2.0.0](https://github.com/Nutlope/hallmark/tree/7ec868225c6caa040558c321ee0fefa0e73f83a8/skills/hallmark)
once to the control room at `/`. Both are installed in the local Codex skills
directory. The existing better-interface installation matched all three upstream
files; Hallmark was newly installed, with its 99 reference files validated.

The scope is recipe entry, validation, loading, start/stop, connection status,
live capture, spatial metrics, probabilities, perception, and activity. The
stack is Go-embedded HTML, CSS, and browser JavaScript, with no frontend runtime
dependency. Recon read `AGENTS.md`, `README.md`, and the existing console source;
`docs/design.md` supplies architectural context. No separate interface style
guide, component library, or logo asset exists in the repository.

Hallmark ran at **app scope, polish depth**. The dark palette, font stacks,
observation-first layout, API routes, and all 22 existing element IDs remain.
No theme, image, logo, metric, or testimonial was invented. Source snapshots are
relative to baseline `6efeddc`. All six better-interface domain skills loaded.

| Domain | Evidence inspected | Result |
| --- | --- | --- |
| Accessibility | `index.html` labels and live regions; `app.js` validation and pending states; browser accessibility tree, Tab path, skip link, focus rings | 2 findings resolved |
| Layout | `style.css` grids, wrapping, screen bounds; empty and populated layouts at 320–1920px, 200% text sizing | Clear after reflow verification |
| Writing | Every visible label, empty state, request error, connection and read-only hint in `index.html` and `app.js` | 2 findings resolved |
| Typography | Editor and control sizes, wrapping, numeric values, computed mobile input size | 1 finding resolved |
| Colors | Root tokens, computed foreground/background pairs, rendered field boundary | 2 findings resolved |
| UI polish | Default, hover, focus, pressed, disabled, pending, error, and success states; existing surfaces | 1 finding resolved |

## Findings

Locations refer to the final implementation; Before records the inspected
baseline. All findings below are resolved.

| Severity | Domain | Location | Before | After | Why |
| --- | --- | --- | --- | --- | --- |
| HIGH | Colors | `internal/webui/static/style.css:17`, `:278` | Recipe border `#273246` against panel `#151c28`: 1.33:1 | Control-edge token `#73839d`: 4.45:1 | The field boundary failed the 3:1 control contrast threshold. |
| HIGH | Accessibility | `internal/webui/static/app.js:54`; `internal/webui/static/index.html:96` | Rejected recipe produced raw text without field association, focus, or recovery guidance | Visible label, described error, `aria-invalid`, focus, and correction instructions; draft preserved | A failed submission must identify the affected field and a recovery path. |
| MEDIUM | Accessibility | `internal/webui/static/app.js:13`, `:54` | No pending state; requests could overlap while the editor changed | Stable draft during requests, native disabled controls, `aria-busy`, progress text, and read-only explanation | Users must know what is in progress and which recipe was validated. |
| MEDIUM | Typography | `internal/webui/static/style.css:272`, mobile media query | Editor text was 11px at every width | 14px desktop, 16px mobile, retained monospace and vertical resizing | Small editor text impeded reading and triggered mobile input zoom. |
| MEDIUM | Colors | `internal/webui/static/style.css:5` | Thirteen color declarations outside the token block and repeated font stacks | Shared semantic color, font, and size tokens | Central values keep the existing design consistent across states. |
| MEDIUM | Writing | `internal/webui/static/index.html:73`, `:120` | Empty decision copy implied no run had begun, even when reopening a completed run | Activity and probabilities explicitly describe what this tab received | Missing history in one tab must not contradict the observed run state. |
| LOW | Writing | `internal/webui/static/index.html:17`, `:40`; `internal/webui/static/app.js:101` | Tracked capitals, a figurative empty headline, and dot-separated recipe metadata | Sentence-case subtitle, actionable empty screen, and ordinary sentences | Concrete wording is easier to scan in a working console. |
| LOW | UI polish | `internal/webui/static/style.css:233` | No pressed treatment; disabled cursor stayed ordinary | Instant pressed feedback, touch-safe hover, and explicit disabled cursor on buttons/file control | Controls now distinguish interaction states without decorative motion. |

## Verification

Passed:

- `node --check internal/webui/static/app.js` and `git diff --check`.
- `node <hallmark>/scripts/sloplint.mjs internal/webui/static --genre modern-minimal --scope app --kept`: **0 FAIL, 0 REFLEX, 0 WARN**.
- Served-page check: `node <hallmark>/scripts/sloplint.mjs <absolute-style.css> --genre modern-minimal --scope app --render --kept --url http://127.0.0.1:7791`: **0 FAIL, 0 REFLEX, 0 WARN**. The before/after inventory retained both fields, six headings, and the capture image.
- Static HTML and served rendering were checked separately. This Go page uses root-relative assets; rendering the source as a `file:` URL produces an unstyled fallback, which was excluded from visual judgment.
- Keyboard: Tab through the skip link, activity region, file input, simulation, editor, and load control; Enter follows the skip link. Every stop has a visible focus ring. The accessibility tree exposes named controls and the editor label.
- Invalid recipe: submit rejected by the real server with HTTP 400; field marked invalid and focused, error describes recovery, entered text unchanged. This check failed on the baseline for the missing invalid state and passed after the fix.
- Loading: hold the real recipe request in the browser, attempt a second action, verify one submission, locked editor, disabled actions, and visible progress; release it and verify Start run becomes available.
- Run flow: edit a loaded recipe, confirm Start run becomes unavailable until revalidation, start the real simulator, receive capture, stop it, confirm the server is idle, and run again to zero remaining targets.
- Empty and populated screens fit at 320, 375, 414, 768, 1024, 1280, 1440, and 1920 CSS pixels. At a 720px viewport with doubled pixel density and 200% text sizing, controls still reflow; this is a zoom-equivalent layout check, not a browser-chrome zoom test.
- Reduced-motion emulation found no decorative animations. A read-only status-response fixture verifies the terminal stop instruction and unavailable editing controls; it does not claim a hardware run.
- Computed contrast: panel text 14.55:1, secondary text 7.26:1, editor text 12.54:1, field edge 4.45:1. No browser script errors in the real run flow.
- `CGO_ENABLED=0 go test ./...`, `CGO_ENABLED=0 go vet ./...`, `go test -race ./...`, native build, `selftest`, and `doctor` passed. CGO-free Windows/amd64, macOS/arm64, macOS/amd64, and Linux/amd64 builds passed.
- Hallmark's independent finish reviewer requested one per-tab empty-state correction. Both affected messages were corrected and the final capture checked. No structural redesign was recommended; no waivers or new media slots were needed.

Not verified: native screen-reader speech, Safari/iOS behavior on a physical
device, Windows forced-colors rendering, native browser-chrome zoom, and real
Android/Windows target input. Accessibility-tree checks do not replace those
platform checks.

## Verdict

**Approve** for the inspected control-room flow. No HIGH, MEDIUM, or LOW finding
remains open. This is a single application of the installed skills, not a new
automatic review requirement for future changes.

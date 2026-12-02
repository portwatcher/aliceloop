# Project guidance

## Scope and context

- AliceLoop is a general low-latency GUI agent in Go with an embedded web
  console: an LLM compiles recipes (`aliceloop cook`) that MaaFramework runs with
  no model on the happy path. Read `docs/design.md` for the architecture and
  `README.md` for supported workflows.
- Keep the core build CGO-free. Native MaaFramework support is loaded at runtime;
  ordinary builds and tests must work without Maa libraries, devices, or API keys.
- Reuse existing packages, web components, theme tokens, and official brand
  assets. Extend an existing component when its API is insufficient. Do not
  invent or redraw logos or icons that already have official assets.
- Update `README.md` or `docs` when a change makes their content outdated.

## Source size

- Prefer source files below 600 lines; 800 lines is the maximum. This applies to
  Go, tests, JavaScript, HTML, CSS, and scripts. Configuration files are exempt.
- Split oversized files into meaningful domain modules. Do not compress code,
  remove useful comments, or create arbitrary fragments to meet the limit.

## Worktrees and branches

- Make changes in a dedicated Codex-managed worktree unless the user explicitly
  asks to use the primary checkout. Reuse a suitable worktree already attached
  to the task; otherwise use the Codex app's managed worktree tools. Never create
  task worktrees under an operating-system temporary directory.
- Fetch the remote before starting. Start new work from the latest `origin/main`.
  If the remote has no branches yet, use the repository's existing initial commit.
- Keep a new managed worktree on detached HEAD until intentionally creating its
  task branch. Use `codex/<task-name>` for task branches. Never check out shared
  branches such as `main`, `master`, or `develop` in a temporary worktree.
- At session start and completion, audit this repository's managed worktrees
  and local and remote task branches. Remove only clean, inactive artifacts
  whose commits are contained in the latest `origin/main`. Preserve active or
  unmerged work and report its state. Never delete another task's work.

## Validation and integration

- Validate the behavior affected by the change. Use `README.md` and
  `.github/workflows/ci.yml` as the source of commands: CGO-free tests, vet,
  build, selftest, doctor, race tests, and the supported cross-compilation targets.
  Report device, native-runtime, or external-service checks that cannot run.
- For instruction-only changes, check paths, references, and consistency with
  the repository. An application rebuild is unnecessary unless code or build
  inputs also changed.
- Commit coherent changes with descriptive conventional commit messages. Inspect
  the complete diff and keep credentials and generated binaries out of commits.
- A coding task is complete after its task commit is integrated into remote
  `main`, verified, and cleaned up, unless the user requests a different stopping
  point. A commit, task branch, or pull request alone is not completion.
- Before integration, fetch again and incorporate the latest `origin/main` into
  the task branch. Resolve conflicts and rerun relevant checks for any resulting
  changes. Push the validated result to `main` without force. Direct integration
  may use `git push origin HEAD:main` from the task worktree; do not check out
  `main` there. Follow repository protection rules if a pull request is required.
- If the remote has no `main` yet, the first validated push may create it. A
  non-fast-forward rejection requires another fetch and integration, never a
  force push. Preserve the branch and worktree if integration is blocked by
  failing checks, unresolved requirements, conflicts that cannot safely be
  resolved, or access restrictions; report the exact blocker.
- Verify that remote `main` contains the task commit. Follow the affected GitHub
  Actions runs and report their final status accurately. Keep the primary
  checkout in sync when it can fast-forward without losing local changes.

## Long tasks and live experiments

- A task that iterates many times, such as live debugging or a multi-stage
  feature, commits locally in its worktree as it goes. Do not push intermediate
  commits, create remote branches, or wait for CI per commit. Before each local
  commit, run the tests of the affected packages; run the full validation from
  `.github/workflows/ci.yml` once, before integration.
- Integrate into `main` once, when the whole task is done or the user asks,
  following the integration rules above. One CI run then verifies the result.
- When a live run fails, fix task data first: assets, ROIs, the recipe, or the
  task book. Change engine code only when the same class of failure recurs
  after a data fix, or when the recipe schema cannot express what is needed.
  State which of the two applies in the commit message.
- Attempt the most uncertain stage first, such as combat before menus, so its
  unknowns are measured before time and API budget go into polishing the
  stages that already work.

## Recipe behavior

- Recipes imitate how a person plays, not a robot. Turn the camera in smooth,
  continuous motions rather than single jumps; walk and fight in the game's
  own rhythm; read the HUD a player reads (minimap, quest tracker, prompts)
  before choosing a direction; avoid repeating an action that visibly did
  nothing. When the owner reports that a recipe moves unnaturally, treat it as
  a defect to fix.
- Check what a key does in the game before binding it in a recipe, on foot
  and in each movement mode: Shift is Evasion on foot in Aion 2, and
  Ctrl+Shift+F12 is its immersion mode.

## Cleanup

- After remote integration, clean up task artifacts in the same session. Fetch
  the latest remote state and verify that the task commits are contained in
  `origin/main`, the worktree has no uncommitted or valuable untracked files,
  and no unfinished task is using it.
- Run cleanup from outside the target worktree. Move idle sessions to a stable
  directory or stop helpers and development servers owned exclusively by this
  task. Identify exact process IDs, commands, and ownership; use graceful
  termination first. Never stop another task's processes or the shared Codex host.
  An idle helper retaining the directory is a cleanup responsibility.
- Prefer Codex-managed worktree archival or removal. If removal is blocked only
  by disposable generated files or confirmed stale references, use forced
  removal after the safety checks. Preserve actual unmerged or valuable work.
- Delete merged local and remote task branches, prune stale worktree metadata,
  and verify the directory, registration, and task branches are gone. Never
  delete protected integration branches. Do not create a new task or worktree
  solely to perform cleanup.
- At session start, completion, and after worktree removal, check all accessible
  Codex tasks across projects for `Current working directory missing` or a
  confirmed nonexistent working directory on the owning host. Automatically
  archive every matching task with its exact task ID and host, and verify the
  archival. Preserve chat history and surviving files and branches. Do not
  recreate directories or start replacement tasks. An unavailable host or a
  permission error is not proof that a directory is missing; report those
  lookup or archival failures instead.

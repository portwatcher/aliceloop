"""Build a route map from a walkthrough video, stage by stage (docs/routemap.md).

  python tools/routemap/pipeline.py SPEC.toml                 run what is not done
  python tools/routemap/pipeline.py SPEC.toml tracks export   run these stages
  python tools/routemap/pipeline.py SPEC.toml --from tracks   run tracks and every stage after it (not dense)
  python tools/routemap/pipeline.py SPEC.toml --status        what is done, stale or missing

SPEC.toml describes the map (spec.py; tools/routemap/examples/). Intermediate
results go to the work directory (~/.aliceloop/routemap/<name>/ unless the
spec says otherwise), the map to ~/.aliceloop/maps/<name>/ (maps_root
moves it). A stage is done when it finished with the inputs it has now:
the spec sections it reads, its code (the stage's source files), for
frames the video file, and the very runs of the stages it reads from. Each
run gets an id and records the ids of the runs it consumed, so a stage run
or marked again makes everything after it stale, even when nothing in the
description changed. A stage is recorded as running before it starts: one
that was killed is "interrupted", not done with its earlier outputs.
work/state.json records that and each stage's numbers, and
work/logs/<stage>.log its output. Stages write their files whole or not at
all (atomicio.py).

Stages and where they run:

  frames    CPU, ffmpeg   cut the stretch, flag non-gameplay frames, keep the keyframes
  vggt      GPU, ~12 GB   VGGT-Omega poses and depth per window (resumes finished windows)
  features  GPU or CPU    ALIKED keypoints outside the HUD and actor boxes
  tracks    GPU or CPU    chain the windows, match frames near in time, fuse the points
  export    CPU           write the map for the console
  locdb     GPU           AnyLoc, and the keypoints for the model service
  check     CPU           is the map fit to navigate by (check.json)
  follow    CPU           the recipe's follow legs (follow.json)

  dense     CPU           optional, run by name only: a dense cloud for the Map page; export again after it

There is no segmentation, incremental reconstruction, bundle adjustment or
model merging: the cameras and the points' depth are VGGT-Omega's
(lightmap.py). A stage's outputs can be made elsewhere (a cloud GPU for vggt)
and copied into the work directory; --mark STAGE then records it as done.
"""
import argparse
import ast
import datetime
import hashlib
import importlib
import json
import os
import pathlib
import sys
import time
import traceback
import uuid

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import atomicio  # noqa: E402
import spec as specmod  # noqa: E402

# name -> (module, function, spec sections or section.key read, stages read from)
STAGES = {
    'frames': ('stage_frames', 'run', ('video', 'gameplay', 'segments', 'masks', 'keyframes'), ()),
    'vggt': ('stage_vggt', 'run', ('reconstruction.window', 'reconstruction.window_overlap'), ('frames',)),
    'features': ('stage_features', 'run', ('masks', 'reconstruction.keypoints', 'reconstruction.resize_max'), ('frames',)),
    'tracks': ('stage_tracks', 'run', ('reconstruction.pair_frames',
                                       'reconstruction.conf_quantile', 'reconstruction.max_depth_gradient',
                                       'reconstruction.verify_px', 'reconstruction.point_px',
                                       'reconstruction.point_frames'), ('vggt', 'features')),
    'dense': ('stage_map', 'run_dense', ('dense',), ('tracks',)),
    'export': ('stage_map', 'run_export', ('name', 'title', 'source', 'segments', 'events', 'export', 'masks',
                                           'locdb', 'maps_root'), ('tracks',)),
    'locdb': ('stage_map', 'run_locdb', ('locdb',), ('export',)),
    'check': ('stage_check', 'run_check', ('check', 'segments', 'locdb', 'keyframes', 'video.fps', 'maps_root'),
              ('tracks',)),
    'follow': ('stage_check', 'run_follow', ('name', 'maps_root', 'masks', 'segments', 'events', 'follow'),
               ('check', 'export')),
}
ORDER = list(STAGES)
# Run only when named: the Map page's dense cloud is not needed to navigate.
OPTIONAL = {'dense'}


def code_files(module, seen=None):
    """The stage's source files: its module and the local modules it imports, recursively."""
    seen = set() if seen is None else seen
    path = HERE / f'{module}.py'
    if module in seen or not path.exists():
        return seen
    seen.add(module)
    for node in ast.walk(ast.parse(path.read_text(encoding='utf-8'))):
        names = [a.name for a in node.names] if isinstance(node, ast.Import) else \
            [node.module] if isinstance(node, ast.ImportFrom) and node.module and node.level == 0 else []
        for n in names:
            code_files(n.split('.')[0], seen)
    return seen


def code_version(module):
    h = hashlib.sha256()
    for m in sorted(code_files(module)):
        h.update(m.encode() + b'\0' + (HERE / f'{m}.py').read_bytes() + b'\0')
    return h.hexdigest()[:16]


def video_identity(spec, state):
    """The video file by its size and the hash of three 1 MiB pieces (a copy
    elsewhere keeps it, a re-encode does not); what frames recorded when the
    file is not on this machine (vggt run on a cloud GPU with the frames)."""
    p = spec.video
    if not p.exists():
        return (state.get('frames') or {}).get('video') or 'absent'
    size = p.stat().st_size
    h = hashlib.sha256(str(size).encode())
    with open(p, 'rb') as fh:
        for at in sorted({0, max(0, size // 2 - (1 << 19)), max(0, size - (1 << 20))}):
            fh.seek(at)
            h.update(fh.read(1 << 20))
    return f'{size}:{h.hexdigest()[:16]}'


def digests(spec, state=None):
    """Each stage's digest: the sections it reads, its code and, for frames, the video."""
    out, state = {}, state or {}
    for name in ORDER:
        mod, _, sections, _ = STAGES[name]
        part = spec.digest(*sections) + '+' + code_version(mod)
        if name == 'frames':
            part += '+' + video_identity(spec, state)
        out[name] = hashlib.sha256(part.encode()).hexdigest()[:16]
    return out


def load_state(spec):
    p = spec.work / 'state.json'
    return json.loads(p.read_text(encoding='utf-8')) if p.exists() else {}


def save_state(spec, state):
    atomicio.write_json(spec.work / 'state.json', state, indent=1)


def status(spec, state, dig):
    """missing, interrupted (started and never finished), failed, stale (its
    inputs changed, or a stage it read from ran again or is not done) or done."""
    out = {}
    for name in ORDER:
        s = state.get(name)
        deps = STAGES[name][3]
        if not s:
            out[name] = 'missing'
        elif s.get('running'):
            out[name] = 'interrupted'
        elif not s.get('ok'):
            out[name] = 'failed'
        elif s.get('digest') != dig[name] or any(
                out[d] != 'done' or (s.get('inputs') or {}).get(d) != (state.get(d) or {}).get('run') for d in deps):
            out[name] = 'stale'
        else:
            out[name] = 'done'
    return out


def record(spec, state, name, dig, **fields):
    """A new run of a stage: its id, digest and the runs it consumed."""
    deps = STAGES[name][3]
    rec = dict(run=uuid.uuid4().hex[:12], digest=dig[name], inputs={d: (state.get(d) or {}).get('run') for d in deps},
               at=datetime.datetime.now().isoformat(timespec='seconds'), **fields)
    if name == 'frames':
        rec['video'] = video_identity(spec, state)
    return rec


def run_stage(spec, name, state, dig):
    mod, fn, _, _ = STAGES[name]
    logs = spec.work / 'logs'
    logs.mkdir(parents=True, exist_ok=True)
    with open(logs / f'{name}.log', 'w', encoding='utf-8') as lf:
        def log(msg):
            line = f'[{name}] {msg}'
            print(line, flush=True)
            lf.write(line + '\n')
            lf.flush()
        t0 = time.monotonic()
        rec = record(spec, state, name, dig, running=True, pid=os.getpid(), ok=False)
        state[name] = rec
        save_state(spec, state)              # a killed stage stays "interrupted", not done
        log(f'start {rec["at"]} (run {rec["run"]})')
        try:
            result = getattr(importlib.import_module(mod), fn)(spec, log)
            ok, err = True, None
        except Exception as e:  # recorded, then the pipeline stops
            ok, result, err = False, {}, f'{type(e).__name__}: {e}'
            lf.write(traceback.format_exc())
            log(f'FAILED {err}')
        rec.update(running=False, ok=ok, seconds=round(time.monotonic() - t0, 1), result=result, error=err)
        rec.pop('pid', None)
        save_state(spec, state)
        log(f'{"done" if ok else "failed"} in {rec["seconds"]} s')
        return ok


def plan(a, st):
    """The stages to run, in order: those named, --from a stage on (dense only
    when it is the stage named), or every one not done (dense never)."""
    if a.stages:
        return [s for s in ORDER if s in a.stages]
    if a.start:
        return [s for s in ORDER[ORDER.index(a.start):] if s not in OPTIONAL or s == a.start]
    return [s for s in ORDER if st[s] != 'done' and s not in OPTIONAL]


def main(argv=None):
    p = argparse.ArgumentParser(description=__doc__.split('\n\n')[0])
    p.add_argument('spec', type=pathlib.Path)
    p.add_argument('stages', nargs='*', metavar='STAGE', help=' '.join(ORDER))
    p.add_argument('--from', dest='start', choices=ORDER, help='run this stage and every one after it (not dense)')
    p.add_argument('--status', action='store_true', help='show what is done, stale, failed, interrupted or missing')
    p.add_argument('--mark', choices=ORDER, help='record a stage done whose outputs were made elsewhere')
    a = p.parse_args(argv)
    try:
        spec = specmod.load(a.spec)
    except (specmod.SpecError, OSError, ValueError) as e:
        sys.exit(f'{a.spec}: {e}')
    bad = [s for s in a.stages if s not in STAGES]
    if bad:
        sys.exit(f'unknown stages {bad}: {" ".join(ORDER)}')
    spec.work.mkdir(parents=True, exist_ok=True)
    state = load_state(spec)
    dig = digests(spec, state)
    st = status(spec, state, dig)
    if a.status:
        print(f'{spec.name}: work {spec.work}, map {spec.map_dir}')
        for name in ORDER:
            s = state.get(name, {})
            label = 'optional' if name in OPTIONAL and st[name] == 'missing' else st[name]
            print(f'  {name:<8} {label:<11} {s.get("at", ""):<20} {json.dumps(s.get("result", {}), ensure_ascii=False)[:90]}')
        return 0
    if a.mark:
        missing = [d for d in STAGES[a.mark][3] if st[d] != 'done']
        if missing:
            sys.exit(f'{a.mark} reads {", ".join(missing)}: mark or run them first (--status)')
        rec = record(spec, state, a.mark, dig, ok=True, seconds=0, result=dict(marked='outputs made elsewhere'), error=None)
        state[a.mark] = rec
        save_state(spec, state)
        print(f'{a.mark} marked done')
        return 0
    for name in plan(a, st):
        now = status(spec, state, dig)
        missing = [d for d in STAGES[name][3] if now[d] != 'done']
        if missing:
            sys.exit(f'{name} needs {", ".join(missing)} done first (--status)')
        if not run_stage(spec, name, state, dig):
            return 1
        dig = digests(spec, state)
    return 0


if __name__ == '__main__':
    sys.exit(main())

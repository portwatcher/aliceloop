"""Build a route map from a walkthrough video, stage by stage (docs/routemap.md).

  python tools/routemap/pipeline.py SPEC.toml                 run what is not done
  python tools/routemap/pipeline.py SPEC.toml tracks export   run these stages
  python tools/routemap/pipeline.py SPEC.toml --from tracks   run tracks and every stage after it
  python tools/routemap/pipeline.py SPEC.toml --status        what is done, stale or missing

SPEC.toml describes the map (spec.py; tools/routemap/examples/). Intermediate
results go to the work directory (~/.aliceloop/routemap/<name>/ unless the
spec says otherwise), the map to ~/.aliceloop/maps/<name>/. A stage is done
when it finished with the spec sections it reads, and every stage it reads
from, unchanged; work/state.json records that and each stage's numbers, and
work/logs/<stage>.log its output.

Stages and where they run:

  frames    CPU, ffmpeg   cut the stretch, flag non-gameplay frames, keep the keyframes
  vggt      GPU, ~12 GB   VGGT-Omega poses and depth per window
  features  GPU or CPU    ALIKED keypoints outside the HUD and actor boxes
  tracks    GPU or CPU    chain the windows, match frames near in time, fuse the points
  export    CPU           write the map for the console
  locdb     GPU           AnyLoc, and the keypoints for the model service
  check     CPU           is the map fit to navigate by (check.json)
  follow    CPU           the recipe's follow legs (follow.json)

  dense     CPU           optional, run by name: a dense cloud for the Map page; export again after it

There is no segmentation, incremental reconstruction, bundle adjustment or
model merging: the cameras and the points' depth are VGGT-Omega's
(lightmap.py). A stage's outputs can be made elsewhere (a cloud GPU for vggt)
and copied into the work directory; --mark STAGE then records it as done.
"""
import argparse
import datetime
import hashlib
import importlib
import json
import pathlib
import sys
import time
import traceback

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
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
    'export': ('stage_map', 'run_export', ('name', 'title', 'source', 'segments', 'events', 'export'), ('tracks',)),
    'locdb': ('stage_map', 'run_locdb', ('locdb',), ('export',)),
    'check': ('stage_check', 'run_check', ('check', 'segments', 'locdb'), ('tracks',)),
    'follow': ('stage_check', 'run_follow', ('masks', 'segments', 'events', 'follow'), ('check',)),
}
ORDER = list(STAGES)
# Run only when named: the Map page's dense cloud is not needed to navigate.
OPTIONAL = {'dense'}


def digests(spec):
    """Each stage's digest: its sections and its inputs' digests."""
    out = {}
    for name in ORDER:
        _, _, sections, deps = STAGES[name]
        out[name] = spec.digest(*sections) + '+' + '+'.join(out[d] for d in deps)
    return {k: hashlib.sha256(v.encode()).hexdigest()[:16] for k, v in out.items()}


def load_state(spec):
    p = spec.work / 'state.json'
    return json.loads(p.read_text(encoding='utf-8')) if p.exists() else {}


def save_state(spec, state):
    (spec.work / 'state.json').write_text(json.dumps(state, indent=1, ensure_ascii=False), encoding='utf-8')


def status(spec, state, dig):
    out = {}
    for name in ORDER:
        s = state.get(name)
        out[name] = 'missing' if not s else ('done' if s.get('digest') == dig[name] and s.get('ok') else
                                             ('failed' if not s.get('ok') else 'stale'))
    return out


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
        log(f'start {datetime.datetime.now().isoformat(timespec="seconds")}')
        try:
            result = getattr(importlib.import_module(mod), fn)(spec, log)
            ok, err = True, None
        except Exception as e:  # recorded, then the pipeline stops
            ok, result, err = False, {}, f'{type(e).__name__}: {e}'
            lf.write(traceback.format_exc())
            log(f'FAILED {err}')
        state[name] = dict(ok=ok, digest=dig[name], seconds=round(time.monotonic() - t0, 1),
                           at=datetime.datetime.now().isoformat(timespec='seconds'), result=result, error=err)
        save_state(spec, state)
        log(f'{"done" if ok else "failed"} in {state[name]["seconds"]} s')
        return ok


def main(argv=None):
    p = argparse.ArgumentParser(description=__doc__.split('\n\n')[0])
    p.add_argument('spec', type=pathlib.Path)
    p.add_argument('stages', nargs='*', metavar='STAGE', help=' '.join(ORDER))
    p.add_argument('--from', dest='start', choices=ORDER, help='run this stage and every one after it')
    p.add_argument('--status', action='store_true', help='show what is done, stale, failed or missing')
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
    state, dig = load_state(spec), digests(spec)
    st = status(spec, state, dig)
    if a.status:
        print(f'{spec.name}: work {spec.work}, map {spec.map_dir}')
        for name in ORDER:
            s = state.get(name, {})
            label = 'optional' if name in OPTIONAL and st[name] == 'missing' else st[name]
            print(f'  {name:<8} {label:<8} {s.get("at", ""):<20} {json.dumps(s.get("result", {}), ensure_ascii=False)[:90]}')
        return 0
    if a.mark:
        state[a.mark] = dict(ok=True, digest=dig[a.mark], seconds=0, at=datetime.datetime.now().isoformat(timespec='seconds'),
                             result=dict(marked='outputs made elsewhere'), error=None)
        save_state(spec, state)
        print(f'{a.mark} marked done')
        return 0
    if a.stages:
        todo = [s for s in ORDER if s in a.stages]
    elif a.start:
        todo = ORDER[ORDER.index(a.start):]
    else:
        todo = [s for s in ORDER if st[s] != 'done' and s not in OPTIONAL]
    for name in todo:
        missing = [d for d in STAGES[name][3] if status(spec, state, dig)[d] != 'done']
        if missing:
            sys.exit(f'{name} needs {", ".join(missing)} done first (--status)')
        if not run_stage(spec, name, state, dig):
            return 1
    return 0


if __name__ == '__main__':
    sys.exit(main())

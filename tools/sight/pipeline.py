"""Build a name-plate detector from recordings, stage by stage (docs/sight.md).

  python tools/sight/pipeline.py SPEC.toml                  run the stages not done yet
  python tools/sight/pipeline.py SPEC.toml plates dataset   run these stages
  python tools/sight/pipeline.py SPEC.toml --from plates    run plates and every stage after it
  python tools/sight/pipeline.py SPEC.toml --status         what is done
  python tools/sight/pipeline.py SPEC.toml refine           a second round of labels (see below)

SPEC.toml describes the detector (spec.py; tools/sight/examples/). The
results go to the work directory (~/.aliceloop/sight/<name>/ unless the
description says otherwise): frames, texts.jsonl, plates.jsonl with
names.json, dataset/, model/<name>.onnx, check.json with check/'s sheets.
A stage is done when its output is there; name it, or --from it, to run it
again after the description changed. state.json keeps each stage's numbers.

The stages (stages.py): frames and plates and dataset and check take
seconds to minutes on a CPU; texts reads about a frame a second and goes on
where it stopped; train wants a GPU. Its inputs are dataset/ alone, so it
can run elsewhere: copy the work directory's dataset/ there, run the train
stage, and copy model/ and preds.json back.

refine runs by name only. The text reader that labels the frames misses dim
and far names; the detector trained on its labels finds many of them. refine
reads each of the detector's boxes the labels lack, on a crop of the frame,
and adds the ones that read as names to the labels (added.jsonl). Then
--from dataset builds, trains and checks again on the fuller labels.
"""
import argparse
import json
import pathlib
import sys
import time

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import spec as specmod  # noqa: E402
import stages  # noqa: E402

ORDER = [s for s in stages.STAGES if s not in stages.OPTIONAL]
# Named together, refine comes before the dataset it adds labels to: it reads the last round's
# predictions.
ALL = ORDER[:ORDER.index('dataset')] + ['refine'] + ORDER[ORDER.index('dataset'):]


def plan(done, names, start):
    """The stages to run: those named; or from start on; or the first not
    done and every one after it."""
    if names:
        return [s for s in ALL if s in names]
    if start:
        return ORDER[ORDER.index(start):]
    for i, s in enumerate(ORDER):
        if s not in done:
            return ORDER[i:]
    return []


def main(argv=None):
    p = argparse.ArgumentParser(description=__doc__.split('\n\n')[0])
    p.add_argument('spec', type=pathlib.Path)
    p.add_argument('stages', nargs='*', help='the stages to run: ' + ', '.join(ALL))
    p.add_argument('--from', dest='start', choices=ORDER, help='run this stage and every one after it')
    p.add_argument('--status', action='store_true')
    a = p.parse_args(argv)
    if unknown := [s for s in a.stages if s not in ALL]:
        p.error(f'unknown stage {unknown[0]!r} (stages: {", ".join(ALL)})')
    try:
        spec = specmod.load(a.spec)
    except (specmod.SpecError, OSError) as e:
        print(f'{a.spec}: {e}', file=sys.stderr)
        return 2
    spec.work.mkdir(parents=True, exist_ok=True)
    state_path = spec.work / 'state.json'
    state = json.loads(state_path.read_text(encoding='utf-8')) if state_path.exists() else {}
    done = {s for s in ALL if (spec.work / stages.OUTPUTS[s]).exists()}
    if a.status:
        for s in ALL:
            print(f"{s:8s} {'done' if s in done else 'missing':8s} {json.dumps(state.get(s, {}).get('result', ''), ensure_ascii=False)}")
        return 0
    todo = plan(done, a.stages, a.start)
    if not todo:
        print('every stage is done; name one to run it again')
        return 0
    for s in todo:
        print(f'== {s}')
        start = time.monotonic()
        result = stages.STAGES[s](spec)
        state[s] = dict(result=result, seconds=round(time.monotonic() - start, 1), at=time.strftime('%Y-%m-%dT%H:%M:%S'))
        stages.write_json(state_path, state)
        print(f'   {json.dumps(result, ensure_ascii=False)}')
    return 0


if __name__ == '__main__':
    sys.exit(main())

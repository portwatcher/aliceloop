"""Stages check and follow: whether the map is fit to navigate by, and the
navigation block a recipe needs to follow it.

check measures what earlier runs showed to matter (docs/video-route.md §13.9):
the share of gameplay frames in the merged map per segment, the models left
out, frame-to-frame turns no camera makes (a flipped stretch), the
reprojection error, and the frames the model service would have too few
keypoints to match. The [check] section sets the limits. It writes
check.json beside the map and fails the pipeline when a limit is broken;
the map is still there, to look at on the Map page.

follow writes follow.json beside the map: AliceNavigate's follow leg over the
whole route (docs/follow.md §4.1), with the HUD boxes as frame fractions, the
map's field of view and the swum segments. The mouse gains must still be
measured in the game (aliceloop calibrate).
"""
import json

import numpy as np

from stage_frames import gameplay_rows


class CheckFailed(RuntimeError):
    pass


def run_check(spec, log):
    c = spec['check']
    a = json.loads((spec.work / 'analysis.json').read_text(encoding='utf-8'))
    merge = json.loads((spec.work / 'sfm' / 'merge.json').read_text(encoding='utf-8'))
    info = json.loads((spec.map_dir / 'loc' / 'locdb.json').read_text(encoding='utf-8'))
    with np.load(spec.work / 'loc' / 'kp3d.npz') as z:
        counts = np.diff(z['offsets'])
    model = a['models'][0]
    problems, segs = [], []
    for s in spec['segments']:
        r = a['segments'].get(s['label'])
        if not r:
            problems.append(f'segment {s["label"]}: no gameplay frames')
            continue
        share = r['registered'] / r['frames']
        segs.append(dict(segment=s['label'], frames=r['frames'], registered=r['registered'], share=round(share, 3),
                         turn_max=r['turn_max']))
        if share < c['min_registered']:
            problems.append(f'segment {s["label"]}: {share:.0%} of its frames are in the map (at least {c["min_registered"]:.0%})')
        if r['turn_max'] is not None and r['turn_max'] > c['max_jump_deg']:
            problems.append(f'segment {s["label"]}: the view turns {r["turn_max"]:.0f} degrees between two frames (a flipped stretch)')
    components = 1 + len(merge.get('left_out', []))
    if len(merge.get('left_out', [])) + 1 > c['max_components']:
        problems.append(f'{len(merge["left_out"])} models stayed out of the merged map')
    if model['reprojection_px'] > c['max_reprojection_px']:
        problems.append(f'reprojection error {model["reprojection_px"]} px (at most {c["max_reprojection_px"]})')
    weak = int((counts < c['min_locdb_keypoints']).sum())
    if weak > 0.05 * len(counts):
        problems.append(f'{weak} keyframes have fewer than {c["min_locdb_keypoints"]} keypoints to match')
    rows = gameplay_rows(spec)
    report = dict(map=spec.name, passed=not problems, problems=problems, segments=segs,
                  frames=dict(gameplay=len(rows), in_map=model['images']), models=components,
                  points=model['points'], reprojection_px=model['reprojection_px'], hfov=model['hfov'],
                  keypoints_per_keyframe=dict(median=int(np.median(counts)), least=int(counts.min()), weak=weak),
                  locdb=dict(keyframes=info['images'], keypoints=info['keypoints']), limits=c)
    for out in (spec.work / 'check.json', spec.map_dir / 'check.json'):
        out.write_text(json.dumps(report, indent=1, ensure_ascii=False), encoding='utf-8')
    log(f'{"segment":<12}{"frames":>8}{"in map":>8}{"share":>8}{"max turn":>10}')
    for s in segs:
        log(f'{s["segment"]:<12}{s["frames"]:>8}{s["registered"]:>8}{s["share"]:>8.0%}{s["turn_max"] or 0:>10.1f}')
    log(f'{model["images"]}/{len(rows)} frames, {model["points"]} points, reprojection {model["reprojection_px"]} px, '
        f'field of view {model["hfov"]} degrees, keypoints per keyframe median {report["keypoints_per_keyframe"]["median"]}')
    if problems:
        raise CheckFailed('; '.join(problems))
    return dict(passed=True)


def swim_spans(spec):
    """The swum segments, adjacent ones joined, as [from, to] source seconds."""
    spans = []
    for s in spec['segments']:
        if s['move'] != 'swim':
            continue
        if spans and abs(spans[-1][1] - s['from']) < 1e-6:
            spans[-1][1] = s['to']
        else:
            spans.append([s['from'], s['to']])
    return spans


def run_follow(spec, log):
    import cv2
    rows = gameplay_rows(spec)
    h, w = cv2.imread(str(spec.frames / rows[0]['name'])).shape[:2]
    hud = [[round(x / w, 4), round(y / h, 4), round(bw / w, 4), round(bh / h, 4)] for x, y, bw, bh in spec['masks']['hud']]
    check = json.loads((spec.map_dir / 'check.json').read_text(encoding='utf-8'))
    leg = {
        'localizer': {'kind': 'map3d', 'map3d': {'map': spec.name, 'hud': hud, 'hfov_deg': check['hfov']}},
        'target': {'kind': 'map_route', 'from': spec['segments'][0]['from']},
        'steering': 'follow',
        'follow': {'swim': swim_spans(spec)},
        'controls': {'forward': 'W', 'yaw_px_per_degree': 0, 'pitch_px_per_degree': 0},
        'arrival_radius': 1, 'max_steps': 3000, 'timeout_ms': 300000, 'progress_timeout_ms': 20000,
    }
    note = ('hfov_deg is the walkthrough camera\'s field of view; set the live game\'s if it differs. '
            'Measure yaw_px_per_degree and pitch_px_per_degree with aliceloop calibrate before running.')
    (spec.map_dir / 'follow.json').write_text(json.dumps(dict(note=note, navigate=leg), indent=1, ensure_ascii=False),
                                              encoding='utf-8')
    log(f'wrote {spec.map_dir / "follow.json"}: swim {leg["follow"]["swim"]}, field of view {check["hfov"]}')
    return dict(swim=leg['follow']['swim'])

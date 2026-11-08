"""Stages check and follow: whether the map is fit to navigate by, and the
navigation block a recipe needs to follow it.

check asks what a live run will ask of the map, with the map's own frames
(docs/video-route.md 13.13): each frame is localized from what the rest of
the map alone says about its keypoints (every track's position without the
frame's own ray, lightmap.points), and must come out where the map has it.
It reports, per segment, the share of frames that localize (at least
check.located_inliers inliers) and how far those poses are from the map's.
Frames that do not localize from the rest of the map will not localize a
live frame either: a run of them is a blind stretch (a splash, the water's
surface), written to check.json and passed on to the follow legs, where
the follower keeps going on the author's views and pace instead of waiting
for a fix (docs/follow.md). The check fails when too few frames localize
overall, when a blind stretch is longer than check.max_blind_s, when two
VGGT-Omega windows join badly, when the view turns between two frames as
no camera does (a flipped stretch), when the view moves far further between
two frames than the route's usual step (look-alike stretches folded onto
each other, check.max_step_ratio), or when too many keyframes have too few
keypoints to match. The [check] section sets the limits. check.json is
written beside the map either way; the map is still there, to look at on
the Map page.

follow writes follow.json beside the map: recipe nodes that walk the route
(docs/follow.md §4.1), split at its events. Each stretch between two events
is an AliceNavigate follow leg, with the HUD boxes as frame fractions, the
map's field of view and the swum segments; each event is a node between two
legs: the event's node when the description names one, else a placeholder
to replace with the fight, the interaction or the wait. A leg starts
wherever the event before it left the actor and walks back to the route
first. The mouse gains must still be measured in the game (aliceloop
calibrate).

Requirements: numpy, opencv-python.
"""
import json

import numpy as np

import lightmap


class CheckFailed(RuntimeError):
    pass


def pnp(p2, p3, focal, wh, max_px):
    """An absolute pose (R, centre, inliers) from 2D-3D matches, or None."""
    import cv2
    if len(p2) < 12:
        return None
    K = np.array([[focal, 0, wh[0] / 2], [0, focal, wh[1] / 2], [0, 0, 1]], np.float64)
    p2, p3 = np.ascontiguousarray(p2, np.float64), np.ascontiguousarray(p3, np.float64)
    ok, rvec, tvec, inl = cv2.solvePnPRansac(p3, p2, K, None, iterationsCount=2000, reprojectionError=float(max_px),
                                             confidence=0.9999, flags=cv2.SOLVEPNP_P3P)
    if not ok or inl is None or len(inl) < 6:
        return None
    inl = inl.ravel()
    rvec, tvec = cv2.solvePnPRefineLM(p3[inl], p2[inl], K, None, rvec, tvec)
    R = cv2.Rodrigues(rvec)[0]
    return R, -R.T @ tvec.ravel(), int(len(inl))


def self_check(lm, max_px):
    """Each frame localized from the rest of the map. Returns, per frame,
    the inliers, the distance to the map's pose as a share of the route's
    length, and the angle between the two views (NaN when no pose)."""
    n = len(lm['names'])
    wh = tuple(int(x) for x in lm['size'])
    mw = int(lm['hw'][1])
    off, kp, loo = lm['offsets'], lm['kp'].astype(np.float64), lm['loo'].astype(np.float64)
    order = np.argsort(lm['t'])
    length = float(np.linalg.norm(np.diff(lm['C'][order], axis=0), axis=1).sum())
    out = np.full((n, 3), np.nan)
    out[:, 0] = 0
    for q in range(n):
        g = np.arange(off[q], off[q + 1])
        g = g[np.isfinite(loo[g]).all(1)]
        res = pnp(kp[g] + 0.5, loo[g], float(lm['K'][q, 0, 0]) * wh[0] / mw, wh, max_px * wh[0] / 1920)
        if res is None:
            continue
        R, C, inl = res
        out[q] = inl, np.linalg.norm(C - lm['C'][q]) / length, lightmap.rot_deg(R, lm['R'][q].astype(np.float64))
    return out


def blind_runs(t, located, period, min_frames=3, pad=0.2):
    """Stretches of the route, as [from, to] source seconds, where frames do
    not localize: runs of at least min_frames such frames (one that does,
    alone between two that do not, does not end a run), padded by pad."""
    order = np.argsort(t)
    t, bad = np.asarray(t)[order], ~np.asarray(located)[order]
    for i in range(1, len(bad) - 1):
        if not bad[i] and bad[i - 1] and bad[i + 1]:
            bad[i] = True
    runs, i = [], 0
    while i < len(bad):
        if not bad[i]:
            i += 1
            continue
        j = i
        while j + 1 < len(bad) and bad[j + 1] and t[j + 1] - t[j] <= 3 * period:
            j += 1
        if j - i + 1 >= min_frames:
            runs.append([round(float(t[i] - pad), 2), round(float(t[j] + pad), 2)])
        i = j + 1
    return runs


def turns(lm, max_dt):
    """The angle between the views of consecutive frames at most max_dt apart."""
    order = np.argsort(lm['t'])
    t, R = lm['t'][order], lm['R'][order].astype(np.float64)
    out = np.full(len(t), np.nan)
    for i in range(1, len(t)):
        if t[i] - t[i - 1] <= max_dt:
            out[order[i]] = lightmap.rot_deg(R[i - 1], R[i])
    return out


def step_jumps(route, ratio, gap):
    """Steps between consecutive route frames (at most gap seconds apart)
    longer than ratio times the median moving step: [(t, times the median)]."""
    steps = [(b[0], float(np.linalg.norm(np.subtract(b[1:4], a[1:4]))))
             for a, b in zip(route, route[1:]) if b[0] - a[0] <= gap]
    moving = [d for _, d in steps if d > 1e-3]
    if not moving:
        return []
    med = float(np.median(moving))
    return [(round(float(t), 2), round(d / med, 1)) for t, d in steps if d > ratio * med]


def run_check(spec, log):
    c = spec['check']
    with np.load(spec.work / 'lightmap.npz') as z:
        lm = {k: z[k] for k in z.files}
    links = json.loads((spec.work / 'chain.json').read_text(encoding='utf-8'))['links']
    sc = self_check(lm, spec['locdb']['pose_max_error_px'])
    located = sc[:, 0] >= c['located_inliers']
    period = 1 / spec['video']['fps']
    turn = turns(lm, 1.5 * period)
    blind = blind_runs(lm['t'], located, period)
    order = np.argsort(lm['t'])
    jumps = step_jumps([[float(lm['t'][i]), *lm['C'][i]] for i in order], c['max_step_ratio'], 1.5 * period)
    counts = np.diff(lm['offsets'])
    hfov = np.degrees(2 * np.arctan(int(lm['hw'][1]) / 2 / lm['K'][:, 0, 0]))
    problems, segs = [], []
    for s in spec['segments']:
        sel = (lm['t'] >= s['from']) & (lm['t'] < s['to'])
        if not sel.any():
            problems.append(f'segment {s["label"]}: no gameplay frames')
            continue
        loc = sel & located
        tm = float(np.nanmax(turn[sel])) if np.isfinite(turn[sel]).any() else None
        row = dict(segment=s['label'], frames=int(sel.sum()), located=int(loc.sum()), share=round(float(loc.sum() / sel.sum()), 3),
                   inliers=int(np.median(sc[sel, 0])), turn_max=None if tm is None else round(tm, 1),
                   hfov=round(float(np.median(hfov[sel])), 1), keypoints=int(np.median(counts[sel])))
        if loc.any():
            row.update(position=round(float(np.median(sc[loc, 1])), 5), view=round(float(np.median(sc[loc, 2])), 2))
        segs.append(row)
        if tm is not None and tm > c['max_jump_deg']:
            problems.append(f'segment {s["label"]}: the view turns {tm:.0f} degrees between two frames (a flipped stretch)')
    share = float(located.mean())
    if share < c['min_located']:
        problems.append(f'{share:.0%} of the frames localize from the rest of the map (at least {c["min_located"]:.0%})')
    for a, b in blind:
        if b - a > c['max_blind_s']:
            problems.append(f'no frame localizes from {a} to {b} s of the video ({b - a:.1f} s; at most {c["max_blind_s"]} s blind)')
    for l in links:
        if l['rotation_residual'] > c['max_link_rotation_deg'] or l['scale_spread'] > c['max_link_scale_spread']:
            problems.append(f'window {l["window"]} joins the one before it badly: rotation residual {l["rotation_residual"]} '
                            f'degrees, scale spread {l["scale_spread"]}')
    if jumps:
        problems.append(f'the view jumps {max(r for _, r in jumps)} times its usual step between two frames at '
                        f'{", ".join(f"{t:.1f}" for t, _ in jumps[:5])} s (look-alike stretches folded together)')
    weak = int((counts < c['min_locdb_keypoints']).sum())
    if weak > 0.05 * len(counts):
        problems.append(f'{weak} keyframes have fewer than {c["min_locdb_keypoints"]} keypoints to match')
    report = dict(map=spec.name, passed=not problems, problems=problems, segments=segs, links=links, blind=blind, step_jumps=jumps,
                  frames=int(len(counts)), located=round(share, 3), points=int(lm['track'].max()) + 1 if len(lm['track']) else 0,
                  hfov=round(float(np.median(hfov)), 1),
                  keypoints_per_keyframe=dict(median=int(np.median(counts)), least=int(counts.min()), weak=weak), limits=c)
    spec.map_dir.mkdir(parents=True, exist_ok=True)
    for out in (spec.work / 'check.json', spec.map_dir / 'check.json'):
        out.write_text(json.dumps(report, indent=1, ensure_ascii=False), encoding='utf-8')
    log(f'{"segment":<12}{"frames":>8}{"located":>9}{"share":>7}{"inliers":>9}{"position":>10}{"view":>7}{"max turn":>10}{"hfov":>7}')
    for s in segs:
        log(f'{s["segment"]:<12}{s["frames"]:>8}{s["located"]:>9}{s["share"]:>7.0%}{s["inliers"]:>9}'
            f'{s.get("position", float("nan")):>10.5f}{s.get("view", float("nan")):>7.2f}{s["turn_max"] or 0:>10.1f}{s["hfov"]:>7.1f}')
    log(f'{report["frames"]} frames, {share:.0%} localize, {report["points"]} points, field of view {report["hfov"]} degrees, '
        f'keypoints per keyframe median {report["keypoints_per_keyframe"]["median"]}; blind stretches {blind}')
    if problems:
        raise CheckFailed('; '.join(problems))
    return dict(passed=True, located=round(share, 3), blind=blind)


def swim_spans(spec, move='swim'):
    """The segments swum (or flown, move 'fly'), adjacent ones joined, as
    [from, to] source seconds."""
    spans = []
    for s in spec['segments']:
        if s['move'] != move:
            continue
        if spans and abs(spans[-1][1] - s['from']) < 1e-6:
            spans[-1][1] = s['to']
        else:
            spans.append([s['from'], s['to']])
    return spans


def within(frm, to, **spans):
    """A leg's follow block: of each list of [from, to] stretches, those that
    reach into the leg; an empty list is left out, but swim is always there."""
    out = {}
    for k, v in spans.items():
        hit = [s for s in v if s[1] > frm and (not to or s[0] < to)]
        if hit or k == 'swim':
            out[k] = hit
    return out


def follow_block(spec, frm, to, swim, fly, blind):
    """A leg's follow block: its swum, flown and blind stretches, and the
    take-off key when it flies."""
    block = within(frm, to, swim=swim, fly=fly, blind=[list(b) for b in blind])
    if 'fly' in block:
        block['take_off'] = spec['follow']['take_off']
    return block


def follow_nodes(spec, hud, hfov, blind=()):
    """The recipe nodes: legs between the events, the events between the legs.
    blind lists the stretches where the map cannot place a frame (check)."""
    prefix = spec['follow']['prefix'] or spec.name.split('-')[0].capitalize()
    swim, fly = swim_spans(spec), swim_spans(spec, 'fly')
    bounds = [spec['segments'][0]['from']] + [e['at'] for e in spec['events']] + [0]
    legs, events, nodes = [], [], []
    for i in range(len(bounds) - 1):
        frm, to = bounds[i], bounds[i + 1]
        target = {'kind': 'map_route', 'from': frm}
        if to:
            target['to'] = to
        legs.append({'name': f'{prefix}.Leg{i + 1}', 'recognition': {'type': 'DirectHit'}, 'action': {
            'type': 'AliceNavigate', 'navigate': {
                'localizer': {'kind': 'map3d', 'map3d': {'map': spec.name, 'hud': hud, 'hfov_deg': hfov}},
                'target': target, 'steering': 'follow',
                'follow': follow_block(spec, frm, to, swim, fly, blind),
                'controls': {'forward': 'W', 'yaw_px_per_degree': 0, 'pitch_px_per_degree': 0},
                'arrival_radius': 1, 'max_steps': 3000, 'timeout_ms': 300000, 'progress_timeout_ms': 20000}}})
    for i, e in enumerate(spec['events']):
        name = e.get('node') or f'{prefix}.{e["kind"].capitalize()}{i + 1}'
        events.append(dict(node=name, kind=e['kind'], at=e['at'], label=e['label'], note=e.get('note', ''),
                           placeholder=not e.get('node')))
    for i, leg in enumerate(legs):
        nodes.append(leg)
        if i < len(events):
            leg['next'] = [{'node': events[i]['node']}]
            if events[i]['placeholder']:
                nodes.append({'name': events[i]['node'], 'recognition': {'type': 'DirectHit'},
                              'action': {'type': 'DoNothing'}, 'next': [{'node': legs[i + 1]['name']}]})
    return nodes, events


def run_follow(spec, log):
    with np.load(spec.work / 'lightmap.npz') as z:
        w, h = (int(x) for x in z['size'])
    hud = [[round(x / w, 4), round(y / h, 4), round(bw / w, 4), round(bh / h, 4)] for x, y, bw, bh in spec.boxes()]
    check = json.loads((spec.map_dir / 'check.json').read_text(encoding='utf-8'))
    nodes, events = follow_nodes(spec, hud, check['hfov'], check.get('blind', []))
    note = ('Recipe nodes for the route: put them in recipe.json and make the first leg an entry. Replace each '
            'placeholder event node with the fight, interaction or wait, ending in a next to the leg after it; a node '
            'the description names must do the same. hfov_deg is the walkthrough camera\'s field of view: set the '
            'live game\'s if it differs. Measure yaw_px_per_degree and pitch_px_per_degree with aliceloop calibrate.')
    (spec.map_dir / 'follow.json').write_text(json.dumps(dict(note=note, nodes=nodes, events=events), indent=1,
                                                         ensure_ascii=False), encoding='utf-8')
    legs = [n for n in nodes if n['action']['type'] == 'AliceNavigate']
    log(f'wrote {spec.map_dir / "follow.json"}: {len(legs)} legs, {len(events)} events '
        f'({sum(e["placeholder"] for e in events)} placeholders), field of view {check["hfov"]}')
    return dict(legs=len(legs), events=len(events))

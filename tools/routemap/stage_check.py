"""Stages check and follow: whether the map is fit to navigate by, and the
navigation block a recipe needs to follow it.

check asks what a live run will ask of the map, with the map's own frames
(docs/video-route.md 13.13): each frame is localized as a live frame there
would be, from its raw matches (before any check against its own pose) with
the frames within stage_tracks.CHECK_FRAMES of it, against the positions the
rest of the map gives their keypoints without this frame (stage tracks,
lightmap.points exclude), and must come out where the map has it: a frame
is located when it has check.located_inliers inliers (its own keypoints,
each counted once), its position is within check.max_position_share of the
route's length of the map's and its view within check.max_view_deg. It
reports, per segment, the share of frames that localize and how far those
poses are from the map's. Frames that do not localize from the rest of the
map will not localize a live frame either: a run of them is a blind stretch
(a splash, the water's surface), written to check.json and passed on to the
follow legs, where the follower keeps going on the author's views and pace
instead of waiting for a fix (docs/follow.md). The check fails when too few
frames localize overall, when a blind stretch is longer than
check.max_blind_s, when two VGGT-Omega windows join badly, when the view
turns between two frames faster than check.max_turn_deg_s (a flipped
stretch), when the view moves far faster between two frames than the
route's usual pace (look-alike stretches folded onto each other,
check.max_step_ratio), or when too many keyframes have too few keypoints to
match. Gaps are times, not frame counts: with thinned keyframes
(keyframes.min_shift) two frames of one gameplay stretch may be up to
keyframes.max_gap_s apart. The [check] section sets the limits. check.json
is written beside the map either way; the map is still there, to look at
on the Map page.

follow writes follow.json beside the map: recipe nodes that walk the route
(docs/follow.md §4.1), split at its events. Each stretch between two events
is an AliceNavigate follow leg, with the HUD boxes as frame fractions, the
map's field of view, its build (the leg refuses another build of the map)
and the swum segments; each event is a node between two legs: the event's
node when the description names one, else a placeholder to replace with the
fight, the interaction or the wait. A leg starts wherever the event before
it left the actor and walks back to the route first. The mouse gains must
still be measured in the game (aliceloop calibrate).

Requirements: numpy, opencv-python.
"""
import json

import numpy as np

import atomicio
import lightmap


class CheckFailed(RuntimeError):
    pass


def pnp(p2, p3, focal, wh, max_px):
    """An absolute pose (R, centre, inlier indices) from 2D-3D matches, or None."""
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
    return R, -R.T @ tvec.ravel(), inl


def route_length(lm):
    order = np.argsort(lm['t'])
    return float(np.linalg.norm(np.diff(lm['C'][order], axis=0), axis=1).sum())


def self_check(lm, max_px):
    """Each frame localized from its raw matches with its neighbours, against
    the map without it (the chk_* arrays of stage tracks). Returns, per
    frame, the inliers (its keypoints, each once), the distance to the map's
    pose as a share of the route's length, and the angle between the two
    views (NaN when no pose)."""
    if 'chk_frame' not in lm:
        raise CheckFailed('lightmap.npz has no check matches (chk_*): run stage tracks again')
    n = len(lm['names'])
    wh = tuple(int(x) for x in lm['size'])
    mw = int(lm['hw'][1])
    length = max(route_length(lm), 1e-12)
    fr, uv, xyz, kpi = lm['chk_frame'], lm['chk_uv'].astype(np.float64), lm['chk_xyz'].astype(np.float64), lm['chk_kp']
    order = np.argsort(fr, kind='stable')
    bounds = np.searchsorted(fr[order], np.arange(n + 1))
    out = np.full((n, 3), np.nan)
    out[:, 0] = 0
    for q in range(n):
        g = order[bounds[q]:bounds[q + 1]]
        res = pnp(uv[g] + 0.5, xyz[g], float(lm['K'][q, 0, 0]) * wh[0] / mw, wh, max_px * wh[0] / 1920)
        if res is None:
            continue
        R, C, inl = res
        out[q] = (len(np.unique(kpi[g][inl])), np.linalg.norm(C - lm['C'][q]) / length,
                  lightmap.rot_deg(R, lm['R'][q].astype(np.float64)))
    return out


def located(sc, c):
    """Which frames the self check located: enough inliers, near the map's pose."""
    with np.errstate(invalid='ignore'):
        return (sc[:, 0] >= c['located_inliers']) & (sc[:, 1] <= c['max_position_share']) & (sc[:, 2] <= c['max_view_deg'])


def max_gap(spec):
    """The longest time between two consecutive keyframes of one gameplay
    stretch: a frame period, or with thinned keyframes max_gap_s; longer
    gaps are frames that were not gameplay (a menu, a cut)."""
    period = 1 / spec['video']['fps']
    k = spec['keyframes']
    return (k['max_gap_s'] if k['min_shift'] > 0 else 0) + 1.5 * period


def blind_runs(t, located, gap, min_frames=3, pad=0.2):
    """Stretches of the route, as [from, to] source seconds, where frames do
    not localize: runs of at least min_frames such frames, consecutive ones
    at most gap seconds apart (one that does localize, alone between two
    that do not, does not end a run), padded by pad."""
    order = np.argsort(t)
    t, bad = np.asarray(t)[order], ~np.asarray(located)[order]
    for i in range(1, len(bad) - 1):
        if not bad[i] and bad[i - 1] and bad[i + 1] and t[i] - t[i - 1] <= gap and t[i + 1] - t[i] <= gap:
            bad[i] = True
    runs, i = [], 0
    while i < len(bad):
        if not bad[i]:
            i += 1
            continue
        j = i
        while j + 1 < len(bad) and bad[j + 1] and t[j + 1] - t[j] <= gap:
            j += 1
        if j - i + 1 >= min_frames:
            runs.append([round(float(t[i] - pad), 2), round(float(t[j] + pad), 2)])
        i = j + 1
    return runs


def turn_rates(lm, gap):
    """How fast, in degrees a second, the view turns from the frame before to
    each frame (NaN for the first of a gameplay stretch)."""
    order = np.argsort(lm['t'])
    t, R = lm['t'][order], lm['R'][order].astype(np.float64)
    out = np.full(len(t), np.nan)
    for i in range(1, len(t)):
        dt = t[i] - t[i - 1]
        if 0 < dt <= gap:
            out[order[i]] = lightmap.rot_deg(R[i - 1], R[i]) / dt
    return out


def unchecked_turns(lm, gap, limit):
    """Consecutive frames of one stretch so far apart that even a flip (at
    most 180 degrees between two views) stays under limit degrees a second."""
    t = np.sort(lm['t'])
    dt = np.diff(t)
    return int(((dt <= gap) & (dt > 180.0 / limit)).sum())


def step_jumps(route, ratio, gap):
    """Steps between consecutive route frames (at most gap seconds apart)
    whose speed is more than ratio times the median moving speed:
    [(t, times the median)]."""
    steps = [(b[0], float(np.linalg.norm(np.subtract(b[1:4], a[1:4]))) / (b[0] - a[0]))
             for a, b in zip(route, route[1:]) if 0 < b[0] - a[0] <= gap]
    moving = [v for _, v in steps if v > 1e-3]
    if not moving:
        return []
    med = float(np.median(moving))
    return [(round(float(t), 2), round(v / med, 1)) for t, v in steps if v > ratio * med]


def link_problems(links, c):
    """Links between two windows that join badly."""
    out = []
    for l in links:
        bad = []
        if l.get('rotation_residual_max') is None or l['rotation_residual_max'] > c['max_link_rotation_deg']:
            bad.append(f'rotation residual up to {l.get("rotation_residual_max")} degrees')
        if l['scale_spread'] > c['max_link_scale_spread']:
            bad.append(f'scale spread {l["scale_spread"]}')
        if len(l.get('outliers', [])) > c['max_link_outliers'] * l['shared']:
            bad.append(f'{len(l["outliers"])} of {l["shared"]} shared frames disagree')
        if bad:
            out.append(f'window {l["window"]} joins the one before it badly: {", ".join(bad)}')
    return out


def run_check(spec, log):
    c = spec['check']
    with np.load(spec.work / 'lightmap.npz') as z:
        lm = {k: z[k] for k in z.files}
    links = json.loads((spec.work / 'chain.json').read_text(encoding='utf-8'))['links']
    sc = self_check(lm, spec['locdb']['pose_max_error_px'])
    loc_ok = located(sc, c)
    gap = max_gap(spec)
    rate = turn_rates(lm, gap)
    blind = blind_runs(lm['t'], loc_ok, gap)
    order = np.argsort(lm['t'])
    jumps = step_jumps([[float(lm['t'][i]), *lm['C'][i]] for i in order], c['max_step_ratio'], gap)
    counts = np.diff(lm['offsets'])
    hfov = np.degrees(2 * np.arctan(int(lm['hw'][1]) / 2 / lm['K'][:, 0, 0]))
    problems, segs = [], []
    for s in spec['segments']:
        sel = (lm['t'] >= s['from']) & (lm['t'] < s['to'])
        if not sel.any():
            problems.append(f'segment {s["label"]}: no gameplay frames')
            continue
        loc = sel & loc_ok
        tm = float(np.nanmax(rate[sel])) if np.isfinite(rate[sel]).any() else None
        row = dict(segment=s['label'], frames=int(sel.sum()), located=int(loc.sum()), share=round(float(loc.sum() / sel.sum()), 3),
                   inliers=int(np.median(sc[sel, 0])), turn_max_deg_s=None if tm is None else round(tm, 1),
                   hfov=round(float(np.median(hfov[sel])), 1), keypoints=int(np.median(counts[sel])))
        posed = sel & np.isfinite(sc[:, 1])
        if posed.any():
            row.update(position=round(float(np.median(sc[posed, 1])), 5), position_max=round(float(np.max(sc[posed, 1])), 5),
                       view=round(float(np.median(sc[posed, 2])), 2), view_max=round(float(np.max(sc[posed, 2])), 2))
        segs.append(row)
        if tm is not None and tm > c['max_turn_deg_s']:
            problems.append(f'segment {s["label"]}: the view turns {tm:.0f} degrees a second between two frames '
                            f'(at most {c["max_turn_deg_s"]}: a flipped stretch)')
    share = float(loc_ok.mean())
    if share < c['min_located']:
        problems.append(f'{share:.0%} of the frames localize from the rest of the map (at least {c["min_located"]:.0%})')
    for a, b in blind:
        if b - a > c['max_blind_s']:
            problems.append(f'no frame localizes from {a} to {b} s of the video ({b - a:.1f} s; at most {c["max_blind_s"]} s blind)')
    problems += link_problems(links, c)
    if jumps:
        problems.append(f'the view moves {max(r for _, r in jumps)} times its usual speed between two frames at '
                        f'{", ".join(f"{t:.1f}" for t, _ in jumps[:5])} s (look-alike stretches folded together)')
    weak = int((counts < c['min_locdb_keypoints']).sum())
    if weak > 0.05 * len(counts):
        problems.append(f'{weak} keyframes have fewer than {c["min_locdb_keypoints"]} keypoints to match')
    unchecked = unchecked_turns(lm, gap, c['max_turn_deg_s'])
    report = dict(map=spec.name, passed=not problems, problems=problems, segments=segs, links=links, blind=blind, step_jumps=jumps,
                  frames=int(len(counts)), located=round(share, 3), points=int(lm['track'].max()) + 1 if len(lm['track']) else 0,
                  hfov=round(float(np.median(hfov)), 1), turn_steps_unchecked=unchecked,
                  keypoints_per_keyframe=dict(median=int(np.median(counts)), least=int(counts.min()), weak=weak), limits=c)
    for out in (spec.work / 'check.json', spec.map_dir / 'check.json'):
        atomicio.write_json(out, report, indent=1)
    log(f'{"segment":<12}{"frames":>8}{"located":>9}{"share":>7}{"inliers":>9}{"position":>10}{"view":>7}{"turn/s":>9}{"hfov":>7}')
    for s in segs:
        log(f'{s["segment"]:<12}{s["frames"]:>8}{s["located"]:>9}{s["share"]:>7.0%}{s["inliers"]:>9}'
            f'{s.get("position", float("nan")):>10.5f}{s.get("view", float("nan")):>7.2f}{s["turn_max_deg_s"] or 0:>9.0f}{s["hfov"]:>7.1f}')
    log(f'{report["frames"]} frames, {share:.0%} localize, {report["points"]} points, field of view {report["hfov"]} degrees, '
        f'keypoints per keyframe median {report["keypoints_per_keyframe"]["median"]}; blind stretches {blind}'
        + (f'; {unchecked} steps too long apart for the turn check' if unchecked else ''))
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


def follow_nodes(spec, hud, hfov, blind=(), build=None):
    """The recipe nodes: legs between the events, the events between the legs.
    blind lists the stretches where the map cannot place a frame (check);
    build is the map's build (map.json), which each leg names so that a
    rebuilt map with other coordinates is refused instead of followed."""
    map3d = {'map': spec.name, 'hud': hud, 'hfov_deg': hfov}
    if build:
        map3d['map_build'] = build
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
                'localizer': {'kind': 'map3d', 'map3d': dict(map3d)},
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
    build = json.loads((spec.map_dir / 'map.json').read_text(encoding='utf-8')).get('build')
    nodes, events = follow_nodes(spec, hud, check['hfov'], check.get('blind', []), build)
    note = ('Recipe nodes for the route: put them in recipe.json and make the first leg an entry. Replace each '
            'placeholder event node with the fight, interaction or wait, ending in a next to the leg after it; a node '
            'the description names must do the same. hfov_deg is the walkthrough camera\'s field of view: set the '
            'live game\'s if it differs. Measure yaw_px_per_degree and pitch_px_per_degree with aliceloop calibrate.')
    atomicio.write_json(spec.map_dir / 'follow.json', dict(note=note, map_build=build, nodes=nodes, events=events), indent=1)
    legs = [n for n in nodes if n['action']['type'] == 'AliceNavigate']
    log(f'wrote {spec.map_dir / "follow.json"}: {len(legs)} legs, {len(events)} events '
        f'({sum(e["placeholder"] for e in events)} placeholders), field of view {check["hfov"]}, map build {build}')
    return dict(legs=len(legs), events=len(events), map_build=build)

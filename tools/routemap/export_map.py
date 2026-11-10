"""Write a route map for the console's Map page and the model service.

From the light map of stage tracks (work/lightmap.npz, in the chain's frame)
this writes ~/.aliceloop/maps/<name>/:

- map.json: the author's camera route by segment, the events, notes, and
  "frame", the similarity from the chain's frame to the map's;
- points.bin: the cloud (int16 x, y, z scaled by map.json's q, then uint8
  r, g, b, then one uint8 segment index per point): the fused track points,
  or the dense cloud of the optional stage dense;
- loc/locdb.npz and loc/locdb.json (pack_locdb): per keyframe its camera,
  its keypoints with descriptors and 3D points, and its AnyLoc descriptor,
  all in the map's frame, so a live fix lands where the map draws the route.

The map has no metric scale: the route is scaled to about 100 units, centred
on the route, and turned so +Y is the mean camera "up" on the level segments
and -Z runs from the route's start to its end (a proper rotation, so camera
rotations stay rotations and nothing is mirrored).

Requirements: numpy.
"""
import json

import numpy as np

FORMAT_VERSION = 2
LOCDB_VERSION = 2
EVENT_KINDS = ('combat', 'interact', 'wait')


def events(specs, T, C):
    """The description's events, each placed on the route frame nearest its time."""
    out = []
    for s in specs:
        i = int(np.argmin(np.abs(T - s['at'])))
        e = dict(kind=s['kind'], t=float(s['at']), label=s['label'], at=[round(float(x), 2) for x in C[i]])
        if s.get('note'):
            e['note'] = s['note']
        out.append(e)
    return out


def map_frame(T, C, U, seg_of, level):
    """centre, rotation and scale with map = scale * rotation @ (chain - centre)."""
    on_level = np.array([seg_of(t) in level for t in T])
    up = U[on_level].mean(0) if on_level.any() else U.mean(0)
    up /= np.linalg.norm(up)
    fwd = C[-1] - C[0]
    fwd -= up * (fwd @ up)
    if np.linalg.norm(fwd) < 1e-9:
        raise ValueError('the route ends where it starts: it has no direction to lay the map along')
    fwd /= np.linalg.norm(fwd)
    rot = np.stack([np.cross(fwd, up), up, -fwd])
    assert np.linalg.det(rot) > 0, 'map frame must not mirror the scene'
    centre = C.mean(0)
    Cw = (C - centre) @ rot.T
    return centre, rot, float(100 / np.linalg.norm(Cw.max(0) - Cw.min(0)))


def track_points(lm):
    """One point per track, for the cloud: the mean of its keypoints'
    positions, colours and frame times."""
    track = lm['track']
    n = int(track.max()) + 1 if len(track) else 0
    cnt = np.bincount(track, minlength=n).astype(np.float64)
    mean = lambda v: np.stack([np.bincount(track, v[:, c].astype(np.float64), n) for c in range(v.shape[1])], 1) / cnt[:, None]
    t_kp = np.repeat(lm['t'], np.diff(lm['offsets']))
    return mean(lm['xyz']), np.clip(mean(lm['rgb']), 0, 255).astype(np.uint8), np.bincount(track, t_kp, n) / cnt


def export(spec, lm, dense, frames_total):
    """Write map.json and points.bin; returns the map's metadata."""
    segs = [(s['label'], float(s['from']), float(s['to'])) for s in spec['segments']]
    seg_of = lambda t: next((i for i, (_, a, b) in enumerate(segs) if a <= t < b), len(segs) - 1)
    order = np.argsort(lm['t'])
    T, C, R = lm['t'][order].astype(np.float64), lm['C'][order].astype(np.float64), lm['R'][order].astype(np.float64)
    V = np.einsum('nji,j->ni', R, np.array([0, 0, 1.0]))
    U = np.einsum('nji,j->ni', R, np.array([0, -1.0, 0]))
    labels = [s[0] for s in segs]
    lv = spec['export']['level']
    level = {0, len(segs) - 1} if lv == 'first,last' else {labels.index(x) for x in lv.split(',')}
    centre, rot, scale = map_frame(T, C, U, seg_of, level)
    Cw, Vw = (C - centre) @ rot.T * scale, V @ rot.T

    if dense is not None:
        P, rgb, pt = dense['xyz'].astype(np.float64), dense['rgb'].astype(np.uint8), dense['t']
    else:
        P, rgb, pt = track_points(lm)
    pseg = np.array([seg_of(float(t)) for t in pt], np.uint8)
    P = (P - centre) @ rot.T * scale
    if len(P):                           # far outliers from the route go
        near = np.full(len(P), np.inf)
        for c in Cw[::5]:
            near = np.minimum(near, np.linalg.norm(P - c, axis=1))
        keep = near < min(np.percentile(near, 99), 6 * np.median(near))
        P, rgb, pseg = P[keep], rgb[keep], pseg[keep]
    q = 32767 / np.abs(P).max() if len(P) else 1.0
    K, hw = lm['K'], lm['hw']
    hfov = np.degrees(2 * np.arctan(hw[1] / 2 / K[:, 0, 0]))
    out = dict(
        version=FORMAT_VERSION, title=spec.data.get('title', spec.name), source=spec.data.get('source', ''),
        notes=list(spec['export']['notes']),
        stats=dict(images=int(len(T)), frames=int(frames_total), points=int(lm['track'].max()) + 1 if len(lm['track']) else 0,
                   shown=int(len(P)), dense=dense is not None, hfov=round(float(np.median(hfov)), 1)),
        segments=[dict(label=s[0], start=s[1], end=s[2]) for s in segs],
        q=float(q), n=int(len(P)), points='points.bin', layout='i16 xyz, u8 rgb, u8 segment',
        route=[[round(float(t), 2), *[round(float(x), 2) for x in c], *[round(float(x), 3) for x in v], seg_of(t)]
               for t, c, v in zip(T, Cw, Vw)],
        overlays=[],
        events=events(spec['events'], T, Cw),
        # chain -> map: map = scale * rotation @ (chain - centre); pack_locdb moves the localization
        # data into this frame so live fixes land on the Map page as drawn
        frame=dict(centre=[float(x) for x in centre], rotation=[[float(x) for x in r] for r in rot], scale=scale),
    )
    dest = spec.map_dir
    dest.mkdir(parents=True, exist_ok=True)
    with open(dest / 'points.bin', 'wb') as fh:
        for part in (np.round(P * q).astype('<i2'), rgb, pseg):
            fh.write(np.ascontiguousarray(part).tobytes())
    # UTF-8 on every platform: the console serves map.json as UTF-8 (Windows defaults to the ANSI code page)
    (dest / 'map.json').write_text(json.dumps(out, ensure_ascii=False, separators=(',', ':')), encoding='utf-8')
    return out


def characters(spec, lm, frames, meta):
    """Write loc/characters.json: where the video's character stood at each
    keyframe, in the map's frame. A third-person camera hangs behind the
    character and swings around it, so a leg that walks waypoints follows
    the character, not the camera (pkg/node). The character is drawn inside
    the first [masks] actor box: its position is the middle of the depth
    lifts of a grid of pixels in the box's inner half. Returns the median
    distance from the camera, or None without an actor box."""
    boxes = spec['masks']['actor']
    if not boxes:
        return None
    x, y, w, h = boxes[0]
    gx, gy = np.meshgrid(np.linspace(x + w / 4, x + 3 * w / 4, 7), np.linspace(y + h / 4, y + 3 * h / 4, 11))
    grid = np.stack([gx.ravel(), gy.ravel()], 1)
    centre, rot, scale = np.array(meta['frame']['centre']), np.array(meta['frame']['rotation']), float(meta['frame']['scale'])
    size = tuple(int(v) for v in lm['size'])
    rows, arm = [], []
    for name, t in zip(lm['names'], lm['t']):
        f = frames[str(name)]
        X, ok, _ = f.lift(grid, size)
        if ok.sum() < 5:
            continue
        P = np.median(X[ok], 0)
        rows.append([round(float(t), 2), *[round(float(v), 3) for v in scale * rot @ (P - centre)]])
        arm.append(scale * float(np.linalg.norm(P - f.C)))
    out = spec.map_dir / 'loc'
    out.mkdir(parents=True, exist_ok=True)
    (out / 'characters.json').write_text(json.dumps(dict(version=1, frame='map.json', source='actor box and depth', character=rows),
                                                    separators=(',', ':')), encoding='utf-8')
    return float(np.median(arm)) if arm else None


def pack_locdb(spec, lm, anyloc, meta):
    """Write loc/locdb.npz and loc/locdb.json in the map's frame."""
    centre, rot, scale = np.array(meta['frame']['centre']), np.array(meta['frame']['rotation']), float(meta['frame']['scale'])
    R, C = lm['R'].astype(np.float64), lm['C'].astype(np.float64)
    # chain -> map: x_m = s rot (x_c - centre). A camera x_cam = R (x_c - C) is, scaled by s,
    # x_cam' = (R rot^T) (x_m - C_m) with C_m = s rot (C - centre).
    R_map = R @ rot.T
    C_map = scale * (C - centre) @ rot.T
    t_map = -np.einsum('nij,nj->ni', R_map, C_map)
    xyz = (scale * (lm['xyz'].astype(np.float64) - centre) @ rot.T).astype(np.float32)
    db = anyloc.astype(np.float32)
    db /= np.linalg.norm(db, axis=1, keepdims=True) + 1e-12
    w, h = (int(x) for x in lm['size'])
    mh, mw = (int(x) for x in lm['hw'])
    focal = lm['K'][:, 0, 0].astype(np.float64) * w / mw          # per keyframe, in image pixels
    out = spec.map_dir / 'loc'
    out.mkdir(parents=True, exist_ok=True)
    np.savez(out / 'locdb.npz', names=lm['names'], t=lm['t'], R=R_map, tvec=t_map, C=C_map, focal=focal,
             offsets=lm['offsets'], kp=lm['kp'].astype(np.float32), desc=lm['desc'].astype(np.float16), xyz=xyz,
             anyloc=db.astype(np.float16))
    info = dict(version=LOCDB_VERSION, images=int(len(lm['names'])), keypoints=int(lm['offsets'][-1]),
                camera=dict(model='SIMPLE_PINHOLE', width=w, height=h, focal=float(np.median(focal)), cx=w / 2, cy=h / 2),
                # the pose's RANSAC error, in pixels of a 1920-wide frame: points lifted by depth
                # reproject a few pixels off, where bundle-adjusted ones would sit within one
                pose=dict(max_error_px=float(spec['locdb']['pose_max_error_px']), at_width=1920),
                features=dict(extractor='aliked-n16', matcher='lightglue-aliked'),
                retrieval=dict(model='AnyLoc/DINO', backbone='DINOv2', domain='unstructured', input=[588, 336],
                               dim=int(db.shape[1])),
                frame='map.json')
    (out / 'locdb.json').write_text(json.dumps(info, indent=1), encoding='utf-8')
    return info

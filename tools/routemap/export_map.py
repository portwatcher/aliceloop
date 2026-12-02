"""Write a route map for the console's Map page and the model service.

From the light map of stage tracks (work/lightmap.npz, in the chain's frame)
this writes ~/.aliceloop/maps/<name>/:

- map.json: the author's camera route by segment, the events, notes,
  "frame", the similarity from the chain's frame to the map's, and
  "build", a content hash of what fixes the map's coordinates and its
  localization data (build_id), the same for an identical rebuild;
- points.bin: the cloud (int16 x, y, z scaled by map.json's q, then uint8
  r, g, b, then one uint8 segment index per point): the fused track points,
  or the dense cloud of the optional stage dense;
- loc/locdb.npz and loc/locdb.json (pack_locdb): per keyframe its camera,
  its keypoints with descriptors and 3D points, and its AnyLoc descriptor,
  all in the map's frame, so a live fix lands where the map draws the route;
  locdb.json carries the same build as map.json, and the model service
  refuses a loc/ whose build is not the map's. loc/ is built beside the map
  and swapped in whole, with loc/characters.json (characters) from the work
  directory.

The map has no metric scale: the route is scaled to about 100 units, centred
on the route, and turned so +Y is up and -Z runs from the route's start to
its end (a proper rotation, so camera rotations stay rotations and nothing
is mirrored). Up is the direction every camera's right axis is level with
(a game camera does not roll): the mean camera "up" would lean with the
camera's pitch, 17-20 degrees for a camera looking 20 degrees down.

Requirements: numpy.
"""
import hashlib
import json
import shutil

import numpy as np

import atomicio

FORMAT_VERSION = 2
LOCDB_VERSION = 3          # 3: the build id; the service still loads 2
# What fixes the map's coordinates and its localization data, for build_id.
BUILD_ARRAYS = ('names', 't', 'R', 'C', 'K', 'size', 'hw', 'offsets', 'kp', 'desc', 'xyz')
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


def up_axis(R, min_spread=0.01):
    """The map's up from cameras (R camera from chain, OpenCV axes) that do
    not roll: every camera's right axis is level, so up is the direction
    orthogonal to all of them, the smallest eigenvector of the sum of r r^T,
    on the side of the cameras' mean up. When the right axes barely turn
    (the eigenvalue after it under min_spread a camera: the view kept one
    heading) they fix only a plane, and up is the mean camera up within it."""
    right, cam_up = R[:, 0, :], -R[:, 1, :]
    mean_up = cam_up.mean(0)
    w, v = np.linalg.eigh(right.T @ right)
    if w[1] < min_spread * len(R):
        r = right.mean(0)
        r /= np.linalg.norm(r)
        up = mean_up - r * (mean_up @ r)
    else:
        up = v[:, 0]
    up = up / np.linalg.norm(up)
    return up if up @ mean_up >= 0 else -up


def map_frame(T, C, R, seg_of, level):
    """centre, rotation and scale with map = scale * rotation @ (chain - centre).
    Up comes from the cameras on the level segments (all when none is)."""
    on_level = np.array([seg_of(t) in level for t in T])
    up = up_axis(R[on_level] if on_level.sum() >= 2 else R)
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


def segment_of(segs):
    """t -> the index of its segment, or of the nearest one for a frame
    outside every segment (before the first, after the last, in a gap)."""
    def of(t):
        for i, (_, a, b) in enumerate(segs):
            if a <= t < b:
                return i
        return min(range(len(segs)), key=lambda i: max(segs[i][1] - t, t - segs[i][2], 0.0))
    return of


def build_id(spec, lm):
    """A short hash of what fixes the map's coordinates and its localization
    data: the light map's cameras, keypoints and points, the level segments
    the frame is laid by, the boxes AnyLoc leaves out and the locdb
    settings. An identical rebuild gives the same id; the follow legs carry
    it (map_build), and a leg is refused on a map of another build."""
    h = hashlib.sha256(f'aliceloop-map {FORMAT_VERSION} {LOCDB_VERSION}'.encode())
    h.update(json.dumps(dict(segments=[[x['label'], x['from'], x['to']] for x in spec['segments']],
                             level=spec['export']['level'], masks=spec['masks'], locdb=spec['locdb']),
                        sort_keys=True, ensure_ascii=False).encode())
    for k in BUILD_ARRAYS:
        a = np.ascontiguousarray(lm[k])
        h.update(f'{k} {a.dtype.str} {a.shape}'.encode())
        h.update(a.tobytes())
    return h.hexdigest()[:12]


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
    seg_of = segment_of(segs)
    order = np.argsort(lm['t'])
    T, C, R = lm['t'][order].astype(np.float64), lm['C'][order].astype(np.float64), lm['R'][order].astype(np.float64)
    V = np.einsum('nji,j->ni', R, np.array([0, 0, 1.0]))
    labels = [s[0] for s in segs]
    lv = spec['export']['level']
    level = {0, len(segs) - 1} if lv == 'first,last' else {labels.index(x) for x in lv.split(',')}
    centre, rot, scale = map_frame(T, C, R, seg_of, level)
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
        version=FORMAT_VERSION, build=build_id(spec, lm), title=spec.data.get('title', spec.name), source=spec.data.get('source', ''),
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
    # each file whole or not at all; map.json last, so a reader that has it finds its cloud
    atomicio.write_bytes(dest / 'points.bin', b''.join(np.ascontiguousarray(part).tobytes()
                                                       for part in (np.round(P * q).astype('<i2'), rgb, pseg)))
    atomicio.write_json(dest / 'map.json', out, separators=(',', ':'))
    return out


def characters(spec, lm, frames, meta):
    """Write work/characters.json (stage locdb puts it in loc/): where the
    video's character stood at each keyframe, in the map's frame. A third-person camera hangs behind the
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
    atomicio.write_json(spec.work / 'characters.json', dict(version=1, frame='map.json', build=meta.get('build'),
                                                             source='actor box and depth', character=rows),
                        separators=(',', ':'))
    return float(np.median(arm)) if arm else None


def pack_locdb(spec, lm, anyloc, meta):
    """Write loc/ in the map's frame: locdb.npz, locdb.json and the
    character's positions of export (when there is an actor box). loc/ is
    built beside the map and swapped in whole, so a failure leaves the old
    one, and its build must be map.json's."""
    build = build_id(spec, lm)
    if meta.get('build') != build:
        raise ValueError(f'map.json is build {meta.get("build")}, the light map gives {build}: run stage export again')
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
    dest = spec.map_dir / 'loc'
    out = atomicio.staging(dest)
    np.savez(out / 'locdb.npz', names=lm['names'], t=lm['t'], R=R_map, tvec=t_map, C=C_map, focal=focal,
             offsets=lm['offsets'], kp=lm['kp'].astype(np.float32), desc=lm['desc'].astype(np.float16), xyz=xyz,
             anyloc=db.astype(np.float16))
    info = dict(version=LOCDB_VERSION, build=build, images=int(len(lm['names'])), keypoints=int(lm['offsets'][-1]),
                camera=dict(model='SIMPLE_PINHOLE', width=w, height=h, focal=float(np.median(focal)), cx=w / 2, cy=h / 2),
                # the pose's RANSAC error, in pixels of a 1920-wide frame: points lifted by depth
                # reproject a few pixels off, where bundle-adjusted ones would sit within one
                pose=dict(max_error_px=float(spec['locdb']['pose_max_error_px']), at_width=1920),
                features=dict(extractor='aliked-n16', matcher='lightglue-aliked'),
                retrieval=dict(model='AnyLoc/DINO', backbone='DINOv2', domain='unstructured', input=[588, 336],
                               dim=int(db.shape[1])),
                frame='map.json')
    (out / 'locdb.json').write_text(json.dumps(info, indent=1), encoding='utf-8')
    chars = spec.work / 'characters.json'
    if chars.exists() and json.loads(chars.read_text(encoding='utf-8')).get('build') == build:
        shutil.copyfile(chars, out / 'characters.json')
    atomicio.swap_in(out, dest)
    return info

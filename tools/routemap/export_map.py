"""Export a COLMAP route map for the console's Map page.

Reads a COLMAP reconstruction of a walkthrough video (docs/video-route.md),
splits its camera route into named time segments, optionally adds overlays
from a registration result (frames of another video localized in the map),
and writes ~/.aliceloop/maps/<name>/: map.json (route, segments, overlays,
notes) and points.bin (the cloud: int16 x, y, z scaled by map.json's q, then
uint8 r, g, b, then one uint8 segment index per point), which the console
serves to its Map page.

The map has no metric scale: the route is scaled to about 100 units, centred
on the route, and turned so +Y is the mean camera "up" on the level segments.
map.json keeps that transform as "frame", for build_locdb.py.

Requirements: Python 3.10+, numpy, pycolmap (non-commercial models are not
involved; both are BSD-licensed). Example:

  python tools/routemap/export_map.py --model sfm/v2merge/model --name clione-v2 \
    --title "Clione 前段" --source "Hyperion 教学视频 31:23–32:50" \
    --segment 岸边:1883:1924 --segment 入水:1924:1926 --segment 水下:1926:1944 \
    --segment 出水:1944:1948 --segment 陆地洞穴:1948:1976 --frames 545 \
    --register sfm/v1q/register.json --overlay =正确路线 \
    --overlay surface_idle=在水面游、不知道要潜 --overlay wrong_turn_2=第二次走错方向 \
    --note "入水和出水两处由 VGGT-Ω 窗口桥接"

For platforms and passages drawn as fine grains instead of sparse clumps, fuse
the per-frame depth first (fuse_depth.py) and pass its output with --points.
"""
import argparse
import json
import pathlib
import re
import sys

import numpy as np
import pycolmap

FORMAT_VERSION = 1


def parse_args(argv):
    p = argparse.ArgumentParser(description=__doc__.split('\n\n')[0])
    p.add_argument('--model', required=True, type=pathlib.Path, help='COLMAP model directory (cameras/images/points3D)')
    p.add_argument('--name', required=True, help='map name: the directory under the maps root')
    p.add_argument('--title', help='title shown on the Map page (default: the name)')
    p.add_argument('--source', default='', help='one line on where the map comes from')
    p.add_argument('--segment', action='append', default=[], metavar='LABEL:START:END',
                   help='route segment by source-video seconds, [START, END); repeat in order')
    p.add_argument('--level', default='first,last',
                   help='segments whose mean camera up defines +Y: comma-separated labels, or first,last')
    p.add_argument('--time-pattern', default=r'_(\d+)\.\w+$',
                   help='regex whose first group is the frame time in the image name')
    p.add_argument('--time-scale', type=float, default=0.1, help='seconds per unit of that number')
    p.add_argument('--frames', type=int, help='frames given to the reconstruction, for the registered count')
    p.add_argument('--points', type=pathlib.Path,
                   help='dense points from fuse_depth.py (xyz, rgb, t) to draw instead of the sparse ones')
    p.add_argument('--max-error', type=float, default=2.0, help='drop points with a larger reprojection error (px)')
    p.add_argument('--min-track', type=int, default=3, help='drop points seen by fewer images')
    p.add_argument('--register', type=pathlib.Path, help='registration result (results[].C, ok, inliers, wrong)')
    p.add_argument('--overlay', action='append', default=[], metavar='KEY=LABEL',
                   help="overlay of registered frames whose 'wrong' field is KEY (empty KEY: frames without one)")
    p.add_argument('--overlay-note', action='append', default=[], metavar='KEY=NOTE')
    p.add_argument('--min-inliers', type=int, default=100, help='registered frames below this are left out')
    p.add_argument('--note', action='append', default=[], help='note shown under the map; repeat')
    p.add_argument('--event', action='append', default=[], metavar='KIND:SECONDS:LABEL[:NOTE]',
                   help='a point where the route is split for a fight, an interaction or a wait '
                        '(combat, interact, wait); repeat')
    p.add_argument('--root', type=pathlib.Path, default=pathlib.Path.home()/'.aliceloop'/'maps')
    a = p.parse_args(argv)
    if not re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9._-]{0,99}', a.name):
        p.error('--name: letters, digits, dot, dash and underscore only')
    if not a.segment:
        p.error('give at least one --segment')
    return a


EVENT_KINDS = ('combat', 'interact', 'wait')


def events(specs, T, C):
    """The --event points, each placed on the route frame nearest its time."""
    out = []
    for s in specs:
        parts = s.split(':', 3)
        if len(parts) < 3 or parts[0] not in EVENT_KINDS:
            sys.exit(f'--event {s!r}: KIND:SECONDS:LABEL[:NOTE] with KIND one of {", ".join(EVENT_KINDS)}')
        t = float(parts[1])
        i = int(np.argmin(np.abs(T - t)))
        e = dict(kind=parts[0], t=t, label=parts[2], at=[round(float(x), 2) for x in C[i]])
        if len(parts) == 4 and parts[3]:
            e['note'] = parts[3]
        out.append(e)
    return out


def segments(specs):
    out = []
    for s in specs:
        label, start, end = s.rsplit(':', 2)
        out.append((label, float(start), float(end)))
    return out


def pose(image):
    t = image.cam_from_world() if callable(getattr(image, 'cam_from_world', None)) else image.cam_from_world
    return t.rotation.matrix(), np.asarray(t.translation)


def main(argv=None):
    a = parse_args(argv)
    segs = segments(a.segment)
    seg_of = lambda t: next((i for i, (_, s, e) in enumerate(segs) if s <= t < e), len(segs)-1)
    pat = re.compile(a.time_pattern)

    def time_of(name):
        m = pat.search(name)
        if not m:
            sys.exit(f'image {name!r} does not match --time-pattern')
        return int(m.group(1)) * a.time_scale

    rec = pycolmap.Reconstruction(a.model)
    cams = []
    for im in rec.images.values():
        rm, t = pose(im)
        cams.append((time_of(im.name), -rm.T @ t, rm.T @ [0, 0, 1], rm.T @ [0, -1, 0]))
    cams.sort(key=lambda c: c[0])
    T = np.array([c[0] for c in cams])
    C = np.array([c[1] for c in cams])
    V = np.array([c[2] for c in cams])
    U = np.array([c[3] for c in cams])

    # frame: +Y = mean camera up on the level segments, -Z = start-to-end direction,
    # +X = Y x Z so the frame stays right-handed (a proper rotation, no mirror image)
    labels = [s[0] for s in segs]
    level = {0, len(segs)-1} if a.level == 'first,last' else {labels.index(x) for x in a.level.split(',')}
    on_level = np.array([seg_of(t) in level for t in T])
    up = U[on_level].mean(0) if on_level.any() else U.mean(0)
    up /= np.linalg.norm(up)
    fwd = C[-1] - C[0]
    fwd -= up * (fwd @ up)
    fwd /= np.linalg.norm(fwd)
    rot = np.stack([np.cross(fwd, up), up, -fwd])
    assert np.linalg.det(rot) > 0, 'map frame must not mirror the scene'
    centre = C.mean(0)
    Cw = (C - centre) @ rot.T
    scale = 100 / np.linalg.norm(Cw.max(0) - Cw.min(0))
    Cw *= scale
    Vw = V @ rot.T

    # points: dense ones from fuse_depth.py, or the sparse ones without high-error
    # and short tracks; then far outliers from the route either way
    if a.points:
        d = np.load(a.points)
        P, rgb = d['xyz'].astype(np.float64), d['rgb'].astype(np.uint8)
        pseg = np.array([seg_of(float(t)) for t in d['t']], np.uint8)
    else:
        t_of_image = {im.image_id: time_of(im.name) for im in rec.images.values()}
        P, rgb, pseg = [], [], []
        for p in rec.points3D.values():
            if p.track.length() < a.min_track or p.error > a.max_error:
                continue
            P.append(p.xyz)
            rgb.append(p.color)
            pseg.append(seg_of(float(np.median([t_of_image[e.image_id] for e in p.track.elements]))))
        P, rgb, pseg = np.array(P), np.array(rgb, np.uint8), np.array(pseg, np.uint8)
    P = (P - centre) @ rot.T * scale
    near = np.full(len(P), np.inf)
    for c in Cw[::5]:
        near = np.minimum(near, np.linalg.norm(P - c, axis=1))
    keep = near < min(np.percentile(near, 99), 6 * np.median(near))
    P, rgb, pseg = P[keep], rgb[keep], pseg[keep]
    q = 32767 / np.abs(P).max()

    overlays = []
    if a.register:
        reg = json.loads(a.register.read_text(encoding='utf-8'))
        notes = dict(x.split('=', 1) for x in a.overlay_note)
        for spec in a.overlay:
            key, label = spec.split('=', 1)
            items = []
            for r in reg['results']:
                if (r.get('wrong') or '') != key or not r.get('ok') or r.get('inliers', 0) < a.min_inliers:
                    continue
                c = (np.array(r['C']) - centre) @ rot.T * scale
                items.append([round(r['t'], 1), *[round(float(x), 2) for x in c], int(r['inliers'])])
            overlays.append(dict(key=key, label=label, note=notes.get(key, ''), items=items))

    out = dict(
        version=FORMAT_VERSION, title=a.title or a.name, source=a.source, notes=a.note,
        stats=dict(images=rec.num_reg_images(), frames=a.frames, points=rec.num_points3D(), shown=int(len(P)),
                   dense=bool(a.points),
                   reproj=round(rec.compute_mean_reprojection_error(), 2)),
        segments=[dict(label=s[0], start=s[1], end=s[2]) for s in segs],
        q=float(q), n=int(len(P)), points='points.bin', layout='i16 xyz, u8 rgb, u8 segment',
        route=[[round(float(t), 2), *[round(float(x), 2) for x in c], *[round(float(x), 3) for x in v], seg_of(t)]
               for t, c, v in zip(T, Cw, Vw)],
        overlays=overlays,
        events=events(a.event, T, Cw),
        # model -> map: map = scale * rotation @ (model - centre); build_locdb.py moves the
        # localization data into this frame so live fixes land on the Map page as drawn
        frame=dict(centre=[float(x) for x in centre], rotation=[[float(x) for x in r] for r in rot],
                   scale=float(scale)),
    )
    if out['stats']['frames'] is None:
        del out['stats']['frames']
    dest = a.root / a.name
    dest.mkdir(parents=True, exist_ok=True)
    with open(dest / 'points.bin', 'wb') as fh:
        for part in (np.round(P * q).astype('<i2'), rgb, pseg):
            fh.write(np.ascontiguousarray(part).tobytes())
    # UTF-8 on every platform: the console serves map.json as UTF-8 (Windows defaults to the ANSI code page)
    (dest / 'map.json').write_text(json.dumps(out, ensure_ascii=False, separators=(',', ':')), encoding='utf-8')
    print(f"wrote {dest/'map.json'}: {len(P)} points, {len(T)} route frames, {len(overlays)} overlays")


if __name__ == '__main__':
    main()

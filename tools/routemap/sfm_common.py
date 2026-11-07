"""COLMAP helpers the reconstruction stages and the check share."""
import json

import numpy as np


def load_models(model_dir):
    """The models hloc wrote, largest first: it moves the largest to model_dir
    itself and leaves the rest under models/*."""
    import pycolmap
    out = []
    for p in [model_dir] + sorted((model_dir / 'models').glob('*')):
        if (p / 'images.bin').exists():
            out.append(pycolmap.Reconstruction(p))
    return sorted(out, key=lambda m: -m.num_reg_images())


def pose(im):
    """R (cam from world) and the camera centre of a COLMAP image."""
    T = im.cam_from_world() if callable(getattr(im, 'cam_from_world', None)) else im.cam_from_world
    Rm, t = T.rotation.matrix(), np.asarray(T.translation)
    return Rm, -Rm.T @ t


def rotdeg(Ra, Rb):
    c = (np.trace(Ra.T @ Rb) - 1) / 2
    return float(np.degrees(np.arccos(np.clip(c, -1, 1))))


def hfov(cam):
    return float(np.degrees(2 * np.arctan(cam.width / 2 / cam.params[0])))


def analyse(spec, rows, model_dir, out):
    """Registration, components and frame-to-frame turns per segment."""
    models = load_models(model_dir)
    comp, poses, info = {}, {}, []
    for ci, rec in enumerate(models):
        for im in rec.images.values():
            if im.name not in comp:
                comp[im.name] = ci
                poses[im.name] = pose(im)
        cam = list(rec.cameras.values())[0]
        info.append(dict(component=ci, images=rec.num_reg_images(), points=rec.num_points3D(),
                         reprojection_px=round(rec.compute_mean_reprojection_error(), 3), hfov=round(hfov(cam), 2)))
    per, summary = [], {}
    for i, r in enumerate(rows):
        n, seg = r['name'], spec.segment(r['t'])
        rec = dict(name=n, t=r['t'], segment=seg['label'] if seg else '', registered=n in poses, component=comp.get(n, -1))
        p = rows[i - 1]['name'] if i else None
        if p in poses and n in poses and comp[n] == comp[p]:
            rec['turn_deg'] = round(rotdeg(poses[p][0], poses[n][0]), 2)
            rec['dt'] = round(r['t'] - rows[i - 1]['t'], 3)
        per.append(rec)
        s = summary.setdefault(rec['segment'], dict(frames=0, registered=0, components=set(), turns=[]))
        s['frames'] += 1
        s['registered'] += rec['registered']
        if rec['registered']:
            s['components'].add(rec['component'])
        if 'turn_deg' in rec and rec['dt'] <= 1.5 / spec['video']['fps']:
            s['turns'].append(rec['turn_deg'])
    for s in summary.values():
        s['components'] = sorted(s['components'])
        t = s.pop('turns')
        s['turn_median'] = round(float(np.median(t)), 2) if t else None
        s['turn_max'] = round(float(np.max(t)), 2) if t else None
    res = dict(models=info, segments=summary, frames=per)
    json.dump(res, open(out, 'w', encoding='utf-8'), indent=1, ensure_ascii=False)
    return res

"""Stage merge: join the second pass's models into one map, bridged by
VGGT-Omega windows, then triangulate and adjust it as a whole.

Where the surface of the water leaves too few good matches, the second pass
breaks into several models. For every (window, model) sharing at least
merge_min_shared frames, a similarity maps the window's camera centres onto
the model's; a link whose rotations then disagree with the model's by more
than merge_max_rotation_residual degrees (median) is rejected: that model's
geometry is wrong inside (a reflection), and its frames stay out. Models are
chained to the largest one through the window sharing most frames with both.
The merged poses, with the second pass's fixed camera, are re-triangulated
from the filtered matches and bundle-adjusted: sfm/model.

Requirements: numpy, pycolmap, hloc.
"""
import json
import shutil

import numpy as np

from sfm_common import analyse, load_models, pose
from stage_frames import gameplay_rows
from stage_vggt import windows


def umeyama(src, dst):
    mu_s, mu_d = src.mean(0), dst.mean(0)
    xs, xd = src - mu_s, dst - mu_d
    U, S, Vt = np.linalg.svd(xd.T @ xs / len(src))
    D = np.eye(3)
    D[2, 2] = np.sign(np.linalg.det(U @ Vt))
    Rm = U @ D @ Vt
    s = np.trace(np.diag(S) @ D) / (xs ** 2).sum(1).mean()
    return s, Rm, mu_d - s * Rm @ mu_s


def compose(a, b):
    return dict(s=a['s'] * b['s'], R=a['R'] @ b['R'], t=a['s'] * a['R'] @ b['t'] + a['t'])


def inverse(a):
    Ri = a['R'].T
    return dict(s=1 / a['s'], R=Ri, t=-(1 / a['s']) * Ri @ a['t'])


def links(spec, cpose, log):
    r = spec['reconstruction']
    out, rejected = {}, []
    for wf in windows(spec):
        w = np.load(wf)
        vC = {str(n): -E[:, :3].T @ E[:, 3] for n, E in zip(w['names'], w['extrinsic'])}
        vR = {str(n): E[:, :3] for n, E in zip(w['names'], w['extrinsic'])}
        for ci, d in enumerate(cpose):
            shared = [n for n in vC if n in d]
            if len(shared) < r['merge_min_shared']:
                continue
            s, Rm, t = umeyama(np.array([vC[n] for n in shared]), np.array([d[n][1] for n in shared]))
            res = float(np.median([np.degrees(np.arccos(np.clip((np.trace(d[n][0] @ (vR[n] @ Rm.T).T) - 1) / 2, -1, 1)))
                                   for n in shared]))
            if res <= r['merge_max_rotation_residual']:
                out[(wf.stem, ci)] = dict(s=s, R=Rm, t=t, n=len(shared), rot_res=res)
            else:
                rejected.append(f'{wf.stem}->model {ci} ({res:.0f} degrees)')
    if rejected:
        log(f'rejected links: {rejected}')
    return out


def run(spec, log):
    import pycolmap
    from hloc import triangulation
    from hloc.utils.io import get_keypoints
    d = spec.work / 'sfm'
    models = load_models(d / 'pass2')
    if not models:
        raise RuntimeError('the second pass built no model: run the sfm stage')
    cam = list(models[0].cameras.values())[0]
    cpose = [{im.name: pose(im) for im in rec.images.values()} for rec in models]
    log(f'models {[len(c) for c in cpose]}')
    ln = links(spec, cpose, log)
    to0 = {0: dict(s=1.0, R=np.eye(3), t=np.zeros(3))}
    bridges, changed = {}, True
    while changed:
        changed = False
        for ci in range(len(cpose)):
            if ci in to0:
                continue
            best = None
            for (wn, cj), lj in ln.items():
                if cj not in to0 or (wn, ci) not in ln:
                    continue
                li = ln[(wn, ci)]
                score = min(li['n'], lj['n'])
                if best is None or score > best[0]:
                    best = (score, wn, cj, compose(to0[cj], compose(lj, inverse(li))))
            if best:
                to0[ci] = best[3]
                bridges[ci] = dict(window=best[1], via=best[2], shared=best[0])
                changed = True
    unlinked = [c for c in range(len(cpose)) if c not in to0]
    log(f'bridges {bridges}; left out models {unlinked} ({sum(len(cpose[c]) for c in unlinked)} frames)')
    merged = {}
    for ci in sorted(to0):
        T = to0[ci]
        for n, (Rm, C) in cpose[ci].items():
            if n not in merged:
                C0 = T['s'] * T['R'] @ C + T['t']
                R0 = Rm @ T['R'].T
                merged[n] = (R0, -R0 @ C0)
    txt = d / 'merged_txt'
    shutil.rmtree(txt, ignore_errors=True)
    txt.mkdir(parents=True)
    f, cx, cy = cam.params[:3]
    (txt / 'cameras.txt').write_text(f'1 SIMPLE_PINHOLE {cam.width} {cam.height} {f} {cx} {cy}\n')
    lines = []
    for i, (n, (Rm, t)) in enumerate(sorted(merged.items()), start=1):
        q = pycolmap.Rotation3d(Rm).quat  # x, y, z, w
        kp = get_keypoints(d / 'feats.h5', n) + 0.5  # hloc's order and COLMAP's pixel convention
        lines.append(f'{i} {q[3]} {q[0]} {q[1]} {q[2]} {t[0]} {t[1]} {t[2]} 1 {n}\n'
                     + ' '.join(f'{x:.3f} {y:.3f} -1' for x, y in kp) + '\n')
    (txt / 'images.txt').write_text(''.join(lines))
    (txt / 'points3D.txt').write_text('')
    keep = [l for l in (d / 'pairs_filtered.txt').read_text().splitlines() if l.strip() and all(x in merged for x in l.split())]
    (d / 'pairs_merged.txt').write_text('\n'.join(keep))
    # hloc writes verified two-view geometries without a configuration, which
    # COLMAP 4 skips when triangulating: mark those with inliers calibrated.
    tvg = pycolmap.TwoViewGeometry

    def calibrated(*a, **kw):
        g = tvg(*a, **kw)
        if 'inlier_matches' in kw:
            g.config = pycolmap.TwoViewGeometryConfiguration.CALIBRATED
        return g
    pycolmap.TwoViewGeometry = calibrated
    try:
        shutil.rmtree(d / 'model', ignore_errors=True)
        rec = triangulation.main(d / 'model', txt, spec.frames, d / 'pairs_merged.txt', d / 'feats.h5', d / 'matches.h5', verbose=False)
    finally:
        pycolmap.TwoViewGeometry = tvg
    before = rec.compute_mean_reprojection_error()
    ba = pycolmap.BundleAdjustmentOptions()
    for k in ('refine_focal_length', 'refine_principal_point', 'refine_extra_params'):
        if hasattr(ba, k):
            setattr(ba, k, False)
    pycolmap.bundle_adjustment(rec, ba)
    rec.write(d / 'model')
    log(f'merged: {rec.num_reg_images()} frames, {rec.num_points3D()} points, reprojection '
        f'{before:.3f} -> {rec.compute_mean_reprojection_error():.3f} px')
    json.dump(dict(bridges={str(k): v for k, v in bridges.items()}, left_out=unlinked,
                   links={f'{k[0]}->{k[1]}': dict(n=v['n'], rot_res=round(v['rot_res'], 2), scale=v['s']) for k, v in ln.items()}),
              open(d / 'merge.json', 'w'), indent=1)
    analyse(spec, gameplay_rows(spec), d / 'model', spec.work / 'analysis.json')
    return dict(frames=rec.num_reg_images(), points=rec.num_points3D(),
                reprojection_px=round(rec.compute_mean_reprojection_error(), 3), left_out_models=len(unlinked))

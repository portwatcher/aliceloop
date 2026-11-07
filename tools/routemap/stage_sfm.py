"""Stage sfm: COLMAP reconstruction of the gameplay frames, in two passes.

1. ALIKED keypoints (reconstruction.keypoints, frames scaled to at most
   resize_max) outside the keep-masks, LightGlue matches between frames at
   most pair_seconds or pair_frames apart (so pairs also bridge the dropped
   menu gaps), and an incremental reconstruction with one SIMPLE_RADIAL
   camera. Its largest model measures the field of view, unless
   reconstruction.hfov gives it.
2. Pairs whose two-view rotation (essential matrix of the matches)
   disagrees with VGGT-Omega's by more than max_pair_rotation_deviation
   degrees are dropped: water-surface reflections otherwise flip whole
   stretches. A second reconstruction runs with that field of view fixed
   (one SIMPLE_PINHOLE camera).

The second pass may leave several models (the surface is where matches go
missing); the merge stage joins them. pycolmap's mapper runs in a child
process with retries: it crashed intermittently on long sequences.

Requirements: torch, hloc (github.com/cvg/Hierarchical-Localization),
LightGlue, pycolmap, h5py, opencv-python.
"""
import json
import pathlib
import shutil
import subprocess
import sys

import cv2
import h5py
import numpy as np

import spec as specmod
from sfm_common import analyse, hfov, load_models
from stage_frames import gameplay_rows
from stage_vggt import windows


def mask_features(spec, src, dst, names):
    """Keep the keypoints on kept mask pixels; the share kept."""
    shares = []
    with h5py.File(src, 'r') as fi, h5py.File(dst, 'w') as fo:
        for n in names:
            g = fi[n]
            kp = g['keypoints'][()]
            m = cv2.imread(str(spec.masks / n), cv2.IMREAD_GRAYSCALE)
            if m is None:
                raise FileNotFoundError(f'no keep-mask for {n} under {spec.masks}')
            x = np.clip(np.round(kp[:, 0]).astype(int), 0, m.shape[1] - 1)
            y = np.clip(np.round(kp[:, 1]).astype(int), 0, m.shape[0] - 1)
            keep = m[y, x] > 0
            go = fo.create_group(n)
            for k in g.keys():
                d = g[k][()]
                if k in ('keypoints', 'keypoint_scores'):
                    d = d[keep]
                elif k == 'descriptors':
                    d = d[:, keep]
                go.create_dataset(k, data=d)
            for k, v in g.attrs.items():
                go.attrs[k] = v
            shares.append(float(keep.mean()))
    return float(np.mean(shares))


def time_pairs(rows, seconds, frames):
    pairs = []
    for i, a in enumerate(rows):
        for j in range(i + 1, len(rows)):
            if rows[j]['t'] - a['t'] <= seconds or j - i <= frames:
                pairs.append((a['name'], rows[j]['name']))
            else:
                break
    return pairs


def vggt_rotations(spec):
    """name -> [(window, R cam from world)] over every window holding it."""
    out = {}
    for wf in windows(spec):
        w = np.load(wf)
        for n, E in zip(w['names'], w['extrinsic']):
            out.setdefault(str(n), []).append((wf.stem, E[:, :3]))
    return out


def angle(Rm):
    return float(np.degrees(np.arccos(np.clip((np.trace(Rm) - 1) / 2, -1, 1))))


def filter_pairs(spec, d, focal, size, log):
    from hloc.utils.io import get_keypoints, get_matches
    vg = vggt_rotations(spec)
    if not vg:
        raise RuntimeError('no VGGT-Omega windows: run the vggt stage first')
    W, H = size
    K = np.array([[focal, 0, W / 2], [0, focal, H / 2], [0, 0, 1]])
    limit = spec['reconstruction']['max_pair_rotation_deviation']
    keep, dropped = [], {}
    for line in (d / 'pairs.txt').read_text().splitlines():
        a, b = line.split()
        m, _ = get_matches(d / 'matches.h5', a, b)
        dev = 0.0
        if len(m) >= 15:
            ka, kb = get_keypoints(d / 'feats.h5', a)[m[:, 0]], get_keypoints(d / 'feats.h5', b)[m[:, 1]]
            E, inl = cv2.findEssentialMat(ka, kb, K, cv2.RANSAC, 0.999, 1.0)
            if E is not None and E.shape == (3, 3):
                _, Rr, _, _ = cv2.recoverPose(E, ka, kb, K, mask=inl)
                common = dict(vg.get(a, []))
                devs = [angle(Rb @ common[wb].T @ Rr.T) for wb, Rb in vg.get(b, []) if wb in common]
                dev = min(devs) if devs else 0.0
        if dev <= limit:
            keep.append(line)
        else:
            t = float(pathlib.Path(b).stem.rsplit('_', 1)[1]) * specmod.TIME_SCALE
            seg = spec.segment(t)
            k = seg['label'] if seg else ''
            dropped[k] = dropped.get(k, 0) + 1
    (d / 'pairs_filtered.txt').write_text('\n'.join(keep))
    log(f'pair filter: kept {len(keep)}, dropped by segment {dropped}')
    return dict(pairs_kept=len(keep), pairs_dropped=sum(dropped.values()))


def map_child(spec_path, which, focal):
    """One mapping pass (in a child process)."""
    import pycolmap
    from hloc import reconstruction
    spec = specmod.load(spec_path)
    d = spec.work / 'sfm'
    names = (d / 'images.txt').read_text().split('\n')
    if which == 'pass1':
        reconstruction.main(d / 'pass1', spec.frames, d / 'pairs.txt', d / 'feats.h5', d / 'matches.h5',
                            camera_mode=pycolmap.CameraMode.SINGLE, image_list=names,
                            image_options=dict(camera_model='SIMPLE_RADIAL'), verbose=False)
        return
    W, H = json.loads((d / 'size.json').read_text())
    fixed = dict(ba_refine_focal_length=False, ba_refine_principal_point=False, ba_refine_extra_params=False)
    probe = pycolmap.IncrementalPipelineOptions()
    reconstruction.main(d / 'pass2', spec.frames, d / 'pairs_filtered.txt', d / 'feats.h5', d / 'matches.h5',
                        camera_mode=pycolmap.CameraMode.SINGLE, image_list=names,
                        image_options=dict(camera_model='SIMPLE_PINHOLE', camera_params=f'{focal},{W / 2},{H / 2}'),
                        mapper_options={k: v for k, v in fixed.items() if hasattr(probe, k)}, verbose=False)


def mapping(spec, which, focal, log):
    shutil.rmtree(spec.work / 'sfm' / which, ignore_errors=True)
    for attempt in range(4):
        p = subprocess.run([sys.executable, __file__, '--map', str(spec.path), which, str(focal)])
        log(f'{which} mapping attempt {attempt}: exit {p.returncode}')
        if p.returncode == 0:
            return
    raise RuntimeError(f'{which} mapping failed four times')


def run(spec, log):
    from hloc import extract_features, match_features
    r = spec['reconstruction']
    d = spec.work / 'sfm'
    d.mkdir(parents=True, exist_ok=True)
    rows = gameplay_rows(spec)
    names = [x['name'] for x in rows]
    (d / 'images.txt').write_text('\n'.join(names))
    h, w = cv2.imread(str(spec.frames / names[0])).shape[:2]
    (d / 'size.json').write_text(json.dumps([w, h]))
    conf = dict(extract_features.confs['aliked-n16'])
    conf['model'] = dict(conf['model'], max_num_keypoints=r['keypoints'])
    conf['preprocessing'] = dict(conf['preprocessing'], resize_max=r['resize_max'])
    raw = d / 'feats_raw.h5'
    raw.unlink(missing_ok=True)
    extract_features.main(conf, spec.frames, image_list=names, feature_path=raw)
    log(f'kept keypoint share {mask_features(spec, raw, d / "feats.h5", names):.3f}')
    raw.unlink()
    pairs = time_pairs(rows, r['pair_seconds'], r['pair_frames'])
    (d / 'pairs.txt').write_text('\n'.join(f'{a} {b}' for a, b in pairs))
    (d / 'matches.h5').unlink(missing_ok=True)
    match_features.main(match_features.confs['aliked+lightglue'], d / 'pairs.txt', d / 'feats.h5', matches=d / 'matches.h5')
    log(f'{len(names)} frames, {len(pairs)} pairs')
    mapping(spec, 'pass1', 0, log)
    first = load_models(d / 'pass1')
    if not first:
        raise RuntimeError('the first pass built no model')
    fov = r['hfov'] or hfov(list(first[0].cameras.values())[0])
    focal = w / 2 / np.tan(np.radians(fov) / 2)
    log(f'pass 1: models {[m.num_reg_images() for m in first]}; field of view {fov:.1f} degrees')
    res = filter_pairs(spec, d, focal, (w, h), log)
    mapping(spec, 'pass2', focal, log)
    second = load_models(d / 'pass2')
    log(f'pass 2: models {[m.num_reg_images() for m in second]}')
    analyse(spec, rows, d / 'pass2', d / 'pass2_analysis.json')
    return dict(frames=len(names), pairs=len(pairs), hfov=round(fov, 2), focal=round(focal, 2),
                pass1_models=[m.num_reg_images() for m in first], pass2_models=[m.num_reg_images() for m in second], **res)


if __name__ == '__main__' and len(sys.argv) == 5 and sys.argv[1] == '--map':
    map_child(sys.argv[2], sys.argv[3], float(sys.argv[4]))

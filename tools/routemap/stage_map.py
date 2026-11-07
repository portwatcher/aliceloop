"""Stages dense, export and locdb: the map the console and the model service
read, from the merged reconstruction.

- dense: fuse_depth.py fuses the VGGT-Omega depth along the map's poses into
  a dense cloud (work/dense.npz); the [dense] section passes its options.
- export: export_map.py writes ~/.aliceloop/maps/<name>/ (map.json with the
  route, the segments and the frame, points.bin), and the build description
  is copied beside it as routemap.toml, so the map says how it was made.
- locdb: the map-side keypoints that have a 3D point and an AnyLoc
  descriptor per frame (keep-masked patch tokens), packed by build_locdb.py
  into the map's loc/ for the model service.

Requirements: numpy, pycolmap, Pillow, h5py; locdb also torch with the AnyLoc
model from torch.hub (about 4.5 GB on first use) and opencv-python.
"""
import shutil

import h5py
import numpy as np

import build_locdb
import export_map
import fuse_depth
from spec import TIME_PATTERN, TIME_SCALE
from stage_frames import gameplay_rows


def run_dense(spec, log):
    args = ['--model', str(spec.work / 'sfm' / 'model'), '--depth', str(spec.work / 'vggt'), '--images', str(spec.frames),
            '--masks', str(spec.masks), '--out', str(spec.work / 'dense.npz'),
            '--time-pattern', TIME_PATTERN, '--time-scale', str(TIME_SCALE)]
    for k, v in spec['dense'].items():
        args += [f'--{k.replace("_", "-")}', str(v)]
    log('fuse_depth ' + ' '.join(args))
    fuse_depth.main(args)
    with np.load(spec.work / 'dense.npz') as z:
        return dict(points=int(len(z['xyz'])))


def run_export(spec, log):
    e = spec['export']
    args = ['--model', str(spec.work / 'sfm' / 'model'), '--name', spec.name, '--title', spec.data.get('title', spec.name),
            '--source', spec.data.get('source', ''), '--frames', str(len(gameplay_rows(spec))),
            '--level', e['level'], '--root', str(spec.maps_root),
            '--time-pattern', TIME_PATTERN, '--time-scale', str(TIME_SCALE)]
    if (spec.work / 'dense.npz').exists():
        args += ['--points', str(spec.work / 'dense.npz')]
    for s in spec['segments']:
        args += ['--segment', f'{s["label"]}:{s["from"]}:{s["to"]}']
    for n in e['notes']:
        args += ['--note', n]
    for ev in spec['events']:
        args += ['--event', f'{ev["kind"]}:{ev["at"]}:{ev["label"]}:{ev.get("note", "")}']
    log('export_map ' + ' '.join(args))
    export_map.main(args)
    shutil.copyfile(spec.path, spec.map_dir / 'routemap.toml')
    return dict(map=str(spec.map_dir))


def map_keypoints(spec, rec, out):
    """For each map image, its keypoints that have a 3D point (fp16 descriptors)."""
    names, kps, descs, p3s, offs = [], [], [], [], [0]
    with h5py.File(spec.work / 'sfm' / 'feats.h5', 'r') as fh:
        for im in sorted(rec.images.values(), key=lambda im: im.name):
            g = fh[im.name]
            p3 = np.array([p.point3D_id if p.has_point3D() else -1 for p in im.points2D], np.int64)
            has = p3 >= 0
            names.append(im.name)
            kps.append(g['keypoints'][()][has].astype(np.float32))
            descs.append(g['descriptors'][()].T[has].astype(np.float16))
            p3s.append(p3[has])
            offs.append(offs[-1] + int(has.sum()))
    np.savez(out, names=np.array(names), offsets=np.array(offs), kp=np.concatenate(kps),
             desc=np.concatenate(descs), p3=np.concatenate(p3s))
    return names, np.diff(offs)


def anyloc(spec, names, out, log):
    """AnyLoc-VLAD-DINOv2 descriptors of the map images, without the patches
    under the keep-mask: the HUD and the character must not drive retrieval."""
    import cv2
    import torch
    model = torch.hub.load('AnyLoc/DINO', 'get_vlad_model', domain='unstructured', backbone='DINOv2', device='cuda')
    H, W = 336, 588
    mean = torch.tensor([0.485, 0.456, 0.406]).view(3, 1, 1)
    std = torch.tensor([0.229, 0.224, 0.225]).view(3, 1, 1)
    descs = []
    for n in names:
        img = cv2.cvtColor(cv2.imread(str(spec.frames / n)), cv2.COLOR_BGR2RGB)
        x = torch.from_numpy(cv2.resize(img, (W, H), interpolation=cv2.INTER_AREA)).permute(2, 0, 1).float() / 255
        x = ((x - mean) / std)[None].cuda()
        m = cv2.imread(str(spec.masks / n), cv2.IMREAD_GRAYSCALE)
        keep = cv2.resize((m > 0).astype(np.float32), (W // 14, H // 14), interpolation=cv2.INTER_AREA).reshape(-1) > 0.5
        with torch.inference_mode():
            tok = model.dino_extractor(x)[0]
            g = model.vlad.generate(tok[torch.from_numpy(keep).cuda()]).float().cpu().numpy().reshape(-1)
        descs.append(g / (np.linalg.norm(g) + 1e-12))
    np.savez(out, db=np.stack(descs), db_names=np.array(names))
    log(f'AnyLoc: {len(names)} descriptors of {descs[0].shape[0]} values')


def run_locdb(spec, log):
    import pycolmap
    rec = pycolmap.Reconstruction(spec.work / 'sfm' / 'model')
    loc = spec.work / 'loc'
    loc.mkdir(parents=True, exist_ok=True)
    names, counts = map_keypoints(spec, rec, loc / 'kp3d.npz')
    log(f'map keypoints with a 3D point: median {int(np.median(counts))}, least {int(counts.min())} per frame')
    anyloc(spec, names, loc / 'anyloc.npz', log)
    build_locdb.main(['--model', str(spec.work / 'sfm' / 'model'), '--map', str(spec.map_dir), '--kp3d', str(loc / 'kp3d.npz'),
                      '--anyloc', str(loc / 'anyloc.npz'), '--time-pattern', TIME_PATTERN, '--time-scale', str(TIME_SCALE)])
    return dict(keyframes=len(names), keypoints_median=int(np.median(counts)), keypoints_least=int(counts.min()))

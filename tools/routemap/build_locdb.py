"""Pack what live localization needs into a route map: <map dir>/loc/locdb.npz.

The model service (pkg/map3d, docs/video-route.md §5) localizes a live frame in
a route map by AnyLoc retrieval of nearby keyframes, ALIKED + LightGlue
matching against them, and an absolute pose from the 2D-3D matches. It needs,
per keyframe of the reconstruction:

  - the camera pose,
  - the ALIKED keypoints that have a 3D point, their descriptors and 3D points,
  - the AnyLoc descriptor,

all in the Map page's frame (map.json's "frame", written by export_map.py), so
a live fix is drawn where the map draws the route. The frame is a similarity,
so camera rotations stay rotations and positions scale with the map.

The keypoints come from --kp3d (13_export_map_features.py of the stage-1
experiments: names, offsets, kp, desc fp16, p3 point ids) and the descriptors
from --anyloc (db, db_names: AnyLoc-VLAD-DINOv2 ViT-G/14 layer 31 value,
'unstructured' vocabulary, 588x336 input). Both must cover exactly the
model's images. Pixel coordinates are those of the model's camera.

Requirements: Python 3.10+, numpy, pycolmap. Example:

  python tools/routemap/build_locdb.py --model sfm/v2merge/model \
    --map ~/.aliceloop/maps/clione-v2 --kp3d sfm/map_kp3d.npz --anyloc sfm/v1q/anyloc.npz
"""
import argparse
import json
import pathlib
import re
import sys

import numpy as np
import pycolmap

LOCDB_VERSION = 1


def parse_args(argv):
    p = argparse.ArgumentParser(description=__doc__.split('\n\n')[0])
    p.add_argument('--model', required=True, type=pathlib.Path, help='COLMAP model the map was exported from')
    p.add_argument('--map', required=True, type=pathlib.Path, help='map directory with map.json (export_map.py)')
    p.add_argument('--kp3d', required=True, type=pathlib.Path, help='map-side keypoints with 3D points (.npz)')
    p.add_argument('--anyloc', required=True, type=pathlib.Path, help='AnyLoc descriptors of the map images (.npz)')
    p.add_argument('--time-pattern', default=r'_(\d+)\.\w+$')
    p.add_argument('--time-scale', type=float, default=0.1)
    return p.parse_args(argv)


def pose(image):
    t = image.cam_from_world() if callable(getattr(image, 'cam_from_world', None)) else image.cam_from_world
    return t.rotation.matrix(), np.asarray(t.translation)


def main(argv=None):
    a = parse_args(argv)
    meta = json.loads((a.map / 'map.json').read_text(encoding='utf-8'))
    if 'frame' not in meta:
        sys.exit(f'{a.map}/map.json has no "frame": export it again with the current export_map.py')
    centre = np.array(meta['frame']['centre'])
    rot = np.array(meta['frame']['rotation'])
    scale = float(meta['frame']['scale'])
    if np.linalg.det(rot) <= 0:
        sys.exit('map frame is a reflection: export the map again with the current export_map.py')

    rec = pycolmap.Reconstruction(str(a.model))
    images = sorted(rec.images.values(), key=lambda im: im.name)
    names = [im.name for im in images]
    pat = re.compile(a.time_pattern)
    times = []
    for n in names:
        m = pat.search(n)
        if not m:
            sys.exit(f'image {n!r} does not match --time-pattern')
        times.append(int(m.group(1)) * a.time_scale)
    cams = {c.camera_id: c for c in rec.cameras.values()}
    if len({im.camera_id for im in images}) != 1:
        sys.exit('the map must have one shared camera')
    cam = cams[images[0].camera_id]

    # world -> map: x_m = s * rot @ (x_w - c). A camera x_c = R x_w + t becomes, scaled by s,
    # x_c' = (R rot^T) x_m + s (R c + t).
    R_map, t_map, C_map = [], [], []
    for im in images:
        R, t = pose(im)
        R_map.append(R @ rot.T)
        t_map.append(scale * (R @ centre + t))
        C_map.append(scale * rot @ (-R.T @ t - centre))
    R_map, t_map, C_map = np.array(R_map), np.array(t_map), np.array(C_map)
    residual = np.abs(np.einsum('nij,nj->ni', R_map, C_map) + t_map).max()
    assert residual < 1e-6 * max(1.0, np.abs(C_map).max()), residual

    kz = np.load(a.kp3d)
    if [str(n) for n in kz['names']] != names:
        sys.exit(f'{a.kp3d}: its images are not the model\'s')
    xyz_w = np.array([rec.points3D[int(i)].xyz for i in kz['p3']])
    xyz = (scale * (xyz_w - centre) @ rot.T).astype(np.float32)

    az = np.load(a.anyloc)
    if [str(n) for n in az['db_names']] != names:
        sys.exit(f'{a.anyloc}: its images are not the model\'s')
    db = az['db'].astype(np.float32)
    db /= np.linalg.norm(db, axis=1, keepdims=True) + 1e-12

    out = a.map / 'loc'
    out.mkdir(exist_ok=True)
    np.savez(out / 'locdb.npz', names=np.array(names), t=np.array(times), R=R_map, tvec=t_map, C=C_map,
             offsets=kz['offsets'], kp=kz['kp'].astype(np.float32), desc=kz['desc'].astype(np.float16), xyz=xyz,
             anyloc=db.astype(np.float16))
    info = dict(version=LOCDB_VERSION, images=len(names), keypoints=int(kz['offsets'][-1]),
                camera=dict(model=cam.model.name if hasattr(cam.model, 'name') else str(cam.model),
                            width=int(cam.width), height=int(cam.height),
                            focal=float(cam.focal_length), cx=float(cam.principal_point_x),
                            cy=float(cam.principal_point_y)),
                features=dict(extractor='aliked-n16', matcher='lightglue-aliked'),
                retrieval=dict(model='AnyLoc/DINO', backbone='DINOv2', domain='unstructured', input=[588, 336],
                               dim=int(db.shape[1])),
                frame='map.json')
    (out / 'locdb.json').write_text(json.dumps(info, indent=1), encoding='utf-8')
    print(f'wrote {out}/locdb.npz: {len(names)} keyframes, {info["keypoints"]} keypoints, '
          f'AnyLoc dim {db.shape[1]}, focal {info["camera"]["focal"]:.1f}')


if __name__ == '__main__':
    main()

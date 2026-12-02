"""Stage features: ALIKED keypoints of every gameplay frame.

features/<frame>.npz holds the keypoints (image pixels, centres at integers),
their descriptors (fp16) and the colour under each; keypoints inside the HUD
and actor boxes of [masks] are dropped here, so no later stage matches the
interface or the player's own character. No segmentation model runs: what
moves with the camera fails the geometric check of stage tracks.

Requirements: torch and LightGlue (github.com/cvg/LightGlue); a GPU helps
but is not needed (about a second a frame on a CPU).
"""
import sys

import numpy as np

from stage_frames import gameplay_rows


def torch_device():
    import torch
    if torch.cuda.is_available():
        return 'cuda'
    if getattr(torch.backends, 'mps', None) is not None and torch.backends.mps.is_available():
        return 'mps'
    return 'cpu'


def lightglue():
    """The LightGlue package. On macOS its optional pycolmap import brings a
    second OpenMP runtime into the process, which aborts beside torch's."""
    if sys.platform == 'darwin':
        sys.modules.setdefault('pycolmap', None)
    import lightglue as lg
    return lg


def outside(kp, boxes):
    """Which keypoints lie outside every [x, y, width, height] box."""
    keep = np.ones(len(kp), bool)
    for x, y, w, h in boxes:
        keep &= ~((kp[:, 0] >= x) & (kp[:, 0] < x + w) & (kp[:, 1] >= y) & (kp[:, 1] < y + h))
    return keep


def feature_path(spec, name):
    return spec.work / 'features' / (name.replace('/', '_').rsplit('.', 1)[0] + '.npz')


def load(spec, name):
    z = np.load(feature_path(spec, name))
    return z['kp'], z['desc'], z['rgb'], tuple(int(x) for x in z['size'])


def run(spec, log):
    import torch
    lg = lightglue()
    from lightglue.utils import load_image
    r = spec['reconstruction']
    dev = torch_device()
    ext = lg.ALIKED(max_num_keypoints=r['keypoints']).eval().to(dev)
    out = spec.work / 'features'
    out.mkdir(parents=True, exist_ok=True)
    for f in out.glob('*.npz'):
        f.unlink()
    boxes, counts, size = spec.boxes(), [], None
    rows = gameplay_rows(spec)
    with torch.inference_mode():
        for i, row in enumerate(rows):
            img = load_image(spec.frames / row['name'])
            size = (int(img.shape[2]), int(img.shape[1]))
            f = ext.extract(img.to(dev), resize=r['resize_max'])
            kp = f['keypoints'][0].float().cpu().numpy()
            keep = outside(kp, boxes)
            kp = kp[keep]
            px = np.clip(np.round(kp).astype(int), 0, [size[0] - 1, size[1] - 1])
            rgb = (img[:, px[:, 1], px[:, 0]].T * 255).round().byte().numpy()
            np.savez(feature_path(spec, row['name']), kp=kp.astype(np.float32),
                     desc=f['descriptors'][0][torch.from_numpy(keep).to(dev)].float().cpu().numpy().astype(np.float16),
                     rgb=rgb, size=np.array(size))
            counts.append(len(kp))
            if i % 100 == 0:
                log(f'{i}/{len(rows)} {row["name"]}: {len(kp)} keypoints outside the boxes')
    counts = np.array(counts)
    log(f'{len(rows)} frames on {dev}; keypoints per frame median {int(np.median(counts))}, least {int(counts.min())}')
    return dict(frames=len(rows), keypoints_median=int(np.median(counts)), keypoints_least=int(counts.min()), device=dev)

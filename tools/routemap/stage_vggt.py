"""Stage vggt: VGGT-Omega on overlapping windows of consecutive gameplay frames.

Feed-forward camera poses and depth for every frame: they are the map's
cameras and the depth its points are lifted by (lightmap.py), and the depth
the optional dense cloud fuses. Raw frames go in, without masks: blacking
out the HUD or the character makes the model worse (docs/video-route.md
13.8). Windows of reconstruction.window frames overlap by
reconstruction.window_overlap; stage tracks chains them through the frames
they share. Each vggt/winNNN.npz holds names, t, extrinsic (cam from world,
OpenCV), intrinsic, image_hw, and depth and depth_conf (fp16) at every
DEPTH_STRIDE-th pixel of the model's image: the map takes its points'
positions from triangulation and uses depth only where the camera stood,
so the full grid would be four times the data to write and read for nothing.

Windows are kept short (40 frames by default): a window is cheaper per frame
the shorter it is, and one that spans the shore and the water at once came out
with one field of view for both and poses that no longer agreed with the next
window's (docs/video-route.md 13.13).

Requirements: a CUDA GPU (80-frame windows peaked at 12 GB), torch and
VGGT-Omega (github.com/facebookresearch/vggt-omega, weights
facebook/VGGT-Omega, gated: request access on Hugging Face first).
"""
import json
import time

import numpy as np

from stage_frames import gameplay_rows

DEPTH_STRIDE = 2


def windows(spec):
    return sorted((spec.work / 'vggt').glob('win*.npz'))


def run(spec, log):
    import torch
    from huggingface_hub import hf_hub_download
    from vggt_omega.models import VGGTOmega
    from vggt_omega.utils.load_fn import load_and_preprocess_images
    from vggt_omega.utils.pose_enc import encoding_to_camera

    r = spec['reconstruction']
    win, ovl = r['window'], r['window_overlap']
    rows = gameplay_rows(spec)
    out = spec.work / 'vggt'
    out.mkdir(parents=True, exist_ok=True)
    for f in out.glob('win*.npz'):
        f.unlink()
    t_load = time.monotonic()
    model = VGGTOmega().to('cuda').eval()
    model.load_state_dict(torch.load(hf_hub_download('facebook/VGGT-Omega', 'vggt_omega_1b_512.pt'), map_location='cpu'))
    log(f'model loaded in {time.monotonic() - t_load:.1f} s; {len(rows)} keyframes')
    done, k = [], DEPTH_STRIDE
    for wi, s in enumerate(range(0, max(1, len(rows) - ovl), win - ovl)):
        sel = rows[s:s + win]
        if len(sel) < 8:
            continue
        t0 = time.monotonic()
        imgs = load_and_preprocess_images([str(spec.frames / x['name']) for x in sel], image_resolution=512).to('cuda')
        with torch.inference_mode(), torch.autocast('cuda', dtype=torch.bfloat16):
            pred = model(imgs)
        ext, intr = encoding_to_camera(pred['pose_enc'], pred['images'].shape[-2:])
        np.savez(out / f'win{wi:03d}.npz', names=np.array([x['name'] for x in sel]),
                 t=np.array([x['t'] for x in sel]),
                 extrinsic=ext.float().cpu().numpy()[0], intrinsic=intr.float().cpu().numpy()[0],
                 depth=pred['depth'][0, :, ::k, ::k, 0].float().cpu().numpy().astype(np.float16),
                 depth_conf=pred['depth_conf'][0, :, ::k, ::k].float().cpu().numpy().astype(np.float16),
                 depth_stride=np.array(k), image_hw=np.array(pred['images'].shape[-2:]))
        done.append(dict(window=wi, frames=len(sel), t0=sel[0]['t'], t1=sel[-1]['t'], seconds=round(time.monotonic() - t0, 1)))
        log(str(done[-1]))
        del pred, imgs
        torch.cuda.empty_cache()
    json.dump(dict(windows=done), open(out / 'log.json', 'w'), indent=1)
    return dict(windows=len(done))

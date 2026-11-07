"""Stage vggt: VGGT-Omega on overlapping windows of consecutive gameplay frames.

Feed-forward camera poses and depth for every frame, used three times
downstream: to drop image pairs whose matched geometry disagrees with them
(water-surface reflections), to bridge the reconstruction across stretches
that match poorly (entering and leaving the water), and as the depth the
dense map fuses. Raw frames go in, without masks. Windows of
reconstruction.window frames overlap by reconstruction.window_overlap.
Each vggt/winNNN.npz holds names, t, extrinsic (cam from world, OpenCV),
intrinsic, depth and depth_conf (fp16) and image_hw.

Requirements: a CUDA GPU with about 20 GB, torch and VGGT-Omega
(github.com/facebookresearch/vggt-omega, weights facebook/VGGT-Omega).
"""
import json
import time

import numpy as np

from stage_frames import gameplay_rows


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
    model = VGGTOmega().to('cuda').eval()
    model.load_state_dict(torch.load(hf_hub_download('facebook/VGGT-Omega', 'vggt_omega_1b_512.pt'), map_location='cpu'))
    done = []
    for wi, s in enumerate(range(0, max(1, len(rows) - ovl), win - ovl)):
        sel = rows[s:s + win]
        if len(sel) < 8:
            continue
        t0 = time.monotonic()
        imgs = load_and_preprocess_images([str(spec.frames / x['name']) for x in sel], image_resolution=512).to('cuda')
        with torch.inference_mode(), torch.autocast('cuda', dtype=torch.bfloat16):
            pred = model(imgs)
        ext, intr = encoding_to_camera(pred['pose_enc'], pred['images'].shape[-2:])
        np.savez_compressed(out / f'win{wi:03d}.npz', names=np.array([x['name'] for x in sel]),
                            t=np.array([x['t'] for x in sel]),
                            extrinsic=ext.float().cpu().numpy()[0], intrinsic=intr.float().cpu().numpy()[0],
                            depth=pred['depth'].float().cpu().numpy()[0, ..., 0].astype(np.float16),
                            depth_conf=pred['depth_conf'].float().cpu().numpy()[0].astype(np.float16),
                            image_hw=np.array(pred['images'].shape[-2:]))
        done.append(dict(window=wi, frames=len(sel), t0=sel[0]['t'], t1=sel[-1]['t'], seconds=round(time.monotonic() - t0, 1)))
        log(str(done[-1]))
        del pred, imgs
        torch.cuda.empty_cache()
    json.dump(dict(windows=done), open(out / 'log.json', 'w'), indent=1)
    return dict(windows=len(done))

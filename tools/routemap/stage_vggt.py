"""Stage vggt: VGGT-Omega on overlapping windows of consecutive gameplay frames.

Feed-forward camera poses and depth for every frame: they are the map's
cameras and the depth its points are lifted by (lightmap.py), and the depth
the optional dense cloud fuses. Raw frames go in, without masks: blacking
out the HUD or the character makes the model worse (docs/video-route.md
13.8). Windows of reconstruction.window frames overlap by
reconstruction.window_overlap (plan); the last one ends at the last frame
and is as long as the others. Stage tracks chains them through the frames
they share. Each vggt/winNNN.npz holds names, t, extrinsic (cam from world,
OpenCV), intrinsic, image_hw, and depth and depth_conf (fp16) at every
DEPTH_STRIDE-th pixel of the model's image: the map takes its points'
positions from triangulation and uses depth only where the camera stood,
so the full grid would be four times the data to write and read for nothing.

A window file is written whole (atomicio) with the key of what it was made
from (the frames' names and sizes, the stride, the model); a run that was
stopped resumes from the windows already done. A window that does not fit
in the GPU's memory is split into two that overlap by window_overlap
(winNNNa, winNNNb, which sort between their neighbours), down to
MIN_SPLIT frames.

Windows are kept short (40 frames by default): a window is cheaper per frame
the shorter it is, and one that spans the shore and the water at once came out
with one field of view for both and poses that no longer agreed with the next
window's (docs/video-route.md 13.13).

Requirements: a CUDA GPU (80-frame windows peaked at 12 GB), torch and
VGGT-Omega (github.com/facebookresearch/vggt-omega, weights
facebook/VGGT-Omega, gated: request access on Hugging Face first).
"""
import hashlib
import time

import numpy as np

import atomicio
from stage_frames import gameplay_rows

DEPTH_STRIDE = 2
RESOLUTION = 512
WEIGHTS = ('facebook/VGGT-Omega', 'vggt_omega_1b_512.pt')
MIN_SPLIT = 16          # a window is not split below this many frames (two halves of at least 8)


def windows(spec):
    return sorted((spec.work / 'vggt').glob('win*.npz'))


def plan(n, win, ovl):
    """[start, end) of each window over n frames: win frames, each starting
    win - ovl after the one before, the last ending at n (moved back to be
    a full window when the frames allow, so no window is a short tail)."""
    if n <= win:
        return [(0, n)]
    step = win - ovl
    out = [(s, s + win) for s in range(0, n - win + 1, step)]
    if out[-1][1] < n:
        out.append((max(0, n - win), n))
    return out


def split(lo, hi, ovl):
    """Two halves of [lo, hi) that overlap by ovl."""
    mid = (lo + hi + ovl) // 2
    return (lo, mid), (mid - ovl, hi)


def key(spec, rows):
    """What a window file was made from: its frames (names and file sizes), the stride and the model."""
    h = hashlib.sha256(f'{DEPTH_STRIDE} {RESOLUTION} {WEIGHTS}'.encode())
    for r in rows:
        p = spec.frames / r['name']
        h.update(f'{r["name"]} {r["t"]} {p.stat().st_size if p.exists() else -1}\n'.encode())
    return h.hexdigest()[:16]


def current(spec, path, by_name):
    """Whether a window file is whole and was made from the frames there are now."""
    try:
        with np.load(path) as z:
            names, k = [str(n) for n in z['names']], str(z['key']) if 'key' in z.files else None
    except (OSError, ValueError, KeyError, EOFError):     # missing, torn or foreign: made again
        return False
    if k is None or any(n not in by_name for n in names):
        return False
    return key(spec, [by_name[n] for n in names]) == k


def run(spec, log):
    import torch
    from huggingface_hub import hf_hub_download
    from vggt_omega.models import VGGTOmega
    from vggt_omega.utils.load_fn import load_and_preprocess_images
    from vggt_omega.utils.pose_enc import encoding_to_camera

    model = []

    def predict(paths):
        if not model:                       # loaded only when a window is left to compute
            t_load = time.monotonic()
            m = VGGTOmega().to('cuda').eval()
            m.load_state_dict(torch.load(hf_hub_download(*WEIGHTS), map_location='cpu'))
            model.append(m)
            log(f'model loaded in {time.monotonic() - t_load:.1f} s')
        imgs = load_and_preprocess_images(paths, image_resolution=RESOLUTION).to('cuda')
        with torch.inference_mode(), torch.autocast('cuda', dtype=torch.bfloat16):
            pred = model[0](imgs)
        ext, intr = encoding_to_camera(pred['pose_enc'], pred['images'].shape[-2:])
        k = DEPTH_STRIDE
        out = dict(extrinsic=ext.float().cpu().numpy()[0], intrinsic=intr.float().cpu().numpy()[0],
                   depth=pred['depth'][0, :, ::k, ::k, 0].float().cpu().numpy().astype(np.float16),
                   depth_conf=pred['depth_conf'][0, :, ::k, ::k].float().cpu().numpy().astype(np.float16),
                   image_hw=np.array(pred['images'].shape[-2:]))
        del pred, imgs
        torch.cuda.empty_cache()
        return out

    return compute(spec, log, predict, torch.cuda.OutOfMemoryError, torch.cuda.empty_cache)


def compute(spec, log, predict, oom=MemoryError, free=lambda: None):
    """The windows of the plan that are not done yet, by predict(frame paths)
    -> the window's arrays; a window that raises oom is split in two."""
    r = spec['reconstruction']
    win, ovl = r['window'], r['window_overlap']
    rows = gameplay_rows(spec)
    out = spec.work / 'vggt'
    out.mkdir(parents=True, exist_ok=True)
    spans = plan(len(rows), win, ovl)
    by_name = {x['name']: x for x in rows}
    keep, todo = set(), []
    for wi, (lo, hi) in enumerate(spans):
        stem = f'win{wi:03d}'
        if current(spec, out / f'{stem}.npz', by_name):
            keep.add(stem)
            continue
        # a window split in an earlier run: its halves count when they are current and hold all its frames
        parts = sorted(p for p in out.glob(f'{stem}*.npz') if p.stem != stem)
        if parts and all(current(spec, p, by_name) for p in parts) and _parts_cover(parts, rows[lo:hi]):
            keep |= {p.stem for p in parts}
            continue
        todo.append((stem, lo, hi))
    for f in out.glob('win*.npz'):                  # windows of another plan, other frames, or torn
        if f.stem not in keep:
            f.unlink()
    log(f'{len(rows)} keyframes in {len(spans)} windows; {len(spans) - len(todo)} already done')
    done = []

    def infer(stem, lo, hi):
        sel = rows[lo:hi]
        t0 = time.monotonic()
        try:
            arrays = predict([str(spec.frames / x['name']) for x in sel])
        except oom:
            free()
            if hi - lo < max(MIN_SPLIT, 2 * ovl):
                raise
            a, b = split(lo, hi, ovl)
            log(f'{stem}: {hi - lo} frames do not fit in the GPU; splitting into {a[1] - a[0]} and {b[1] - b[0]}')
            infer(stem + 'a', *a)
            infer(stem + 'b', *b)
            return
        atomicio.save_npz(out / f'{stem}.npz', names=np.array([x['name'] for x in sel]), t=np.array([x['t'] for x in sel]),
                          depth_stride=np.array(DEPTH_STRIDE), key=np.array(key(spec, sel)), **arrays)
        done.append(dict(window=stem, frames=len(sel), t0=sel[0]['t'], t1=sel[-1]['t'],
                         seconds=round(time.monotonic() - t0, 1)))
        log(str(done[-1]))

    for stem, lo, hi in todo:
        infer(stem, lo, hi)
    atomicio.write_json(out / 'log.json', dict(windows=done), indent=1)
    return dict(windows=len(windows(spec)), computed=len(done), resumed=len(spans) - len(todo))


def _parts_cover(parts, sel):
    """Whether split windows hold every frame of a planned one."""
    names = set()
    for p in parts:
        with np.load(p) as z:
            names |= {str(n) for n in z['names']}
    return names >= {x['name'] for x in sel}

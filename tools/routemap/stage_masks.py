"""Stage masks: a keep-mask per gameplay frame (255 keep, 0 exclude).

What moves with the camera, not with the world, must not become map
geometry: the HUD (masks.hud boxes, in video pixels), the character and
what it carries, found with SAM 3 on every frame (masks.character and
masks.carried text prompts; the instance overlapping the previous frame's
box, else the one nearest the screen centre, else the previous box as a
box prompt), and optionally the overhead name plate (a red bar above the
character, masks.nameplate) and a swim or oxygen arc beside it
(masks.swim_arc). Masks are applied to keypoints and depth downstream,
never painted into the frames: feed-forward models do worse on blacked-out
images.

Requirements: a CUDA GPU, torch, Pillow, opencv-python and SAM 3
(github.com/facebookresearch/sam3, weights facebook/sam3 on Hugging Face,
which asks to accept its license first).
"""
import json
import time

import cv2
import numpy as np

from stage_frames import gameplay_rows


def bbox(m):
    ys, xs = np.nonzero(m)
    return None if len(xs) == 0 else np.array([xs.min(), ys.min(), xs.max(), ys.max()], float)


def iou(a, b):
    if a is None or b is None:
        return 0.0
    ix = max(0., min(a[2], b[2]) - max(a[0], b[0]))
    iy = max(0., min(a[3], b[3]) - max(a[1], b[1]))
    inter = ix * iy
    return inter / max((a[2] - a[0]) * (a[3] - a[1]) + (b[2] - b[0]) * (b[3] - b[1]) - inter, 1.)


def nameplate(hsv, b, W):
    """The lowest red bar (an HP bar, with the name above it) over the character."""
    cx = (b[0] + b[2]) / 2
    x0, x1, y1 = int(max(0, cx - 260)), int(min(W, cx + 260)), int(max(1, b[1] + 20))
    roi = hsv[0:y1, x0:x1]
    red = (((roi[..., 0] < 10) | (roi[..., 0] > 170)) & (roi[..., 1] > 120) & (roi[..., 2] > 110)).astype(np.uint8) * 255
    red = cv2.morphologyEx(red, cv2.MORPH_OPEN, np.ones((2, 30), np.uint8))
    cs, _ = cv2.findContours(red, cv2.RETR_EXTERNAL, cv2.CHAIN_APPROX_SIMPLE)
    bars = [cv2.boundingRect(c) for c in cs]
    bars = [(x, y, w, h) for x, y, w, h in bars if 40 <= w <= 160 and 2 <= h <= 16]
    if not bars:
        return []
    x, y, w, h = max(bars, key=lambda a: a[1])
    return [(x0 + x - 20, y - 40, w + 40, h + 56)]


def swim_arc(hsv, b, W, H):
    """Tall, narrow purple strokes beside the character (a swim or oxygen gauge)."""
    zx0, zx1 = int(max(0, b[0] - 200)), int(min(W, b[2] + 120))
    zy0, zy1 = int(max(0, b[1] - 250)), int(min(H, b[3] + 150))
    z = hsv[zy0:zy1, zx0:zx1]
    pur = ((z[..., 0] >= 130) & (z[..., 0] <= 165) & (z[..., 1] > 90) & (z[..., 2] > 110)).astype(np.uint8) * 255
    pur = cv2.morphologyEx(pur, cv2.MORPH_OPEN, np.ones((3, 3), np.uint8))
    cs, _ = cv2.findContours(pur, cv2.RETR_EXTERNAL, cv2.CHAIN_APPROX_SIMPLE)
    out = []
    for c in cs:
        x, y, w, h = cv2.boundingRect(c)
        if h >= 60 and w <= 80:
            out.append((zx0 + x - 12, zy0 + y - 12, w + 24, h + 24))
    return out


def run(spec, log):
    import torch
    from huggingface_hub import hf_hub_download
    from PIL import Image
    from sam3.model.sam3_image_processor import Sam3Processor
    from sam3.model_builder import build_sam3_image_model

    m = spec['masks']
    rows = gameplay_rows(spec)
    first = np.asarray(Image.open(spec.frames / rows[0]['name']))
    H, W = first.shape[:2]
    centre = np.array([W / 2, H * 0.555])
    hud = np.full((H, W), 255, np.uint8)
    for x, y, w, h in m['hud']:
        hud[y:y + h, x:x + w] = 0
    ckpt = hf_hub_download('facebook/sam3', 'sam3.pt')
    model = build_sam3_image_model(checkpoint_path=ckpt, load_from_HF=False, enable_inst_interactivity=True)
    proc = Sam3Processor(model, confidence_threshold=0.3)
    max_share = m['max_character_share']

    def text_masks(state, prompt):
        proc.reset_all_prompts(state)
        r = proc.set_text_prompt(prompt=prompt, state=state)
        ms = r['masks'].detach().cpu().numpy().reshape(-1, H, W) > 0
        return ms, r['scores'].detach().float().cpu().numpy().reshape(-1)

    def nearest_centre(cands):
        best, bd = None, 1e9
        for mm in cands:
            b = bbox(mm)
            d = np.linalg.norm(np.array([(b[0] + b[2]) / 2, (b[1] + b[3]) / 2]) - centre)
            if d < bd and d < 0.22 * W:
                best, bd = mm, d
        return best

    spec.masks.joinpath('main').mkdir(parents=True, exist_ok=True)
    out, prev, prev_t, prev_share, hows = [], None, None, 1.0, {}
    t0 = time.monotonic()
    for r in rows:
        img = np.asarray(Image.open(spec.frames / r['name']).convert('RGB'))
        recent = prev is not None and r['t'] - prev_t < 3.5 / spec['video']['fps']
        how = 'text'
        with torch.inference_mode(), torch.autocast('cuda', dtype=torch.bfloat16):
            state = proc.set_image(Image.fromarray(img))
            ms, sc = text_masks(state, m['character'])
            ok = [mm for mm, s in zip(ms, sc) if s >= 0.3 and 0 < mm.mean() < max_share]
            char = None
            if ok and recent:
                ious = [iou(bbox(mm), prev) for mm in ok]
                if max(ious) > 0.1:
                    char = ok[int(np.argmax(ious))]
            if char is None and ok:
                char = nearest_centre(ok)
            if char is None and recent:
                how = 'box'
                ims, isc, _ = model.predict_inst(state, point_coords=None, point_labels=None,
                                                 box=prev[None].astype(np.float32), multimask_output=False)
                cand = np.squeeze(np.asarray(ims)) > 0
                if 0 < cand.mean() < min(max_share, 1.5 * prev_share) and float(np.max(isc)) > 0.5:
                    char = cand
            if char is None:
                how = 'fallback_box'
                char = np.zeros((H, W), bool)
                char[int(.35 * H):int(.76 * H), int(.43 * W):int(.57 * W)] = True
            near = cv2.dilate(char.astype(np.uint8), np.ones((121, 121), np.uint8)) > 0
            for prompt in m['carried']:
                ws, wsc = text_masks(state, prompt)
                for wm, s in zip(ws, wsc):
                    if s > 0.35 and wm.mean() < 0.02 and (wm & near).sum() > 0.3 * wm.sum():
                        char = char | wm
        b = bbox(char)
        keep = hud.copy()
        keep[cv2.dilate(char.astype(np.uint8), np.ones((17, 17), np.uint8)) > 0] = 0
        hsv = cv2.cvtColor(img, cv2.COLOR_RGB2HSV)
        extras = (nameplate(hsv, b, W) if m['nameplate'] else []) + (swim_arc(hsv, b, W, H) if m['swim_arc'] else [])
        for x, y, w, h in extras:
            keep[max(0, y):y + h, max(0, x):x + w] = 0
        Image.fromarray(keep).save(spec.masks / r['name'])
        out.append(dict(name=r['name'], t=r['t'], how=how, bbox=[int(x) for x in b],
                        character_share=round(float(char.mean()), 4), excluded=round(float((keep == 0).mean()), 4)))
        hows[how] = hows.get(how, 0) + 1
        if how != 'fallback_box':
            prev, prev_t, prev_share = b, r['t'], float(char.mean())
    json.dump(dict(frames=out, seconds=round(time.monotonic() - t0, 1)), open(spec.work / 'masks.json', 'w'), indent=1)
    log(f'{len(out)} masks; character found by {hows}')
    return dict(masks=len(out), **{f'how_{k}': v for k, v in hows.items()})

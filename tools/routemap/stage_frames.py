"""Stage frames: cut the route's stretch of the video into frames and flag
the ones that are not gameplay.

The video is a file whose first frame is source second video.offset (a clip
cut from a longer walkthrough keeps the walkthrough's clock). Frames from
video.start to video.end at video.fps go to frames/main/. A frame is gameplay
when every gameplay region (the skill bar, the minimap: HUD parts that only
gameplay shows) looks like the same region of the reference frame, by the
normalized cross-correlation of their edge maps; full-screen menus, loading
screens and side panels fail one of them. frames.csv lists every frame with
its scores and the verdict; later stages read only the gameplay frames.

Requirements: ffmpeg on PATH, numpy, opencv-python.
"""
import csv
import subprocess

import cv2
import numpy as np

from spec import VIDEO_ID


def edges(img, box):
    x, y, w, h = box
    g = cv2.cvtColor(img[y:y + h, x:x + w], cv2.COLOR_BGR2GRAY)
    g = cv2.GaussianBlur(g, (3, 3), 0)
    return cv2.GaussianBlur(cv2.Canny(g, 40, 120).astype(np.float32), (9, 9), 0)


def ncc(a, b):
    a, b = a - a.mean(), b - b.mean()
    d = np.sqrt((a * a).sum() * (b * b).sum())
    return float((a * b).sum() / d) if d > 0 else 0.0


def gameplay_rows(spec):
    """The gameplay frames of frames.csv, in time order: name, t, segment."""
    rows = []
    with open(spec.work / 'frames.csv', newline='', encoding='utf-8') as fh:
        for r in csv.DictReader(fh):
            if r['gameplay'] == '1':
                rows.append(dict(name=r['name'], t=float(r['t'])))
    rows.sort(key=lambda r: r['t'])
    return rows


def run(spec, log):
    v = spec['video']
    out = spec.frames / VIDEO_ID
    out.mkdir(parents=True, exist_ok=True)
    for f in out.glob('*.png'):
        f.unlink()
    tmp = spec.work / 'frames_tmp'
    tmp.mkdir(parents=True, exist_ok=True)
    for f in tmp.glob('*.png'):
        f.unlink()
    ss, dur = v['start'] - v['offset'], v['end'] - v['start']
    subprocess.run(['ffmpeg', '-v', 'error', '-y', '-ss', f'{ss:.3f}', '-i', str(spec.video), '-t', f'{dur:.3f}',
                    '-vf', f'fps={v["fps"]}', '-compression_level', '1', '-start_number', '0',
                    str(tmp / '%05d.png')], check=True)
    regions = spec['gameplay']['regions']
    ref_edges = {}
    if regions:
        refp = spec.work / 'gameplay_reference.png'
        subprocess.run(['ffmpeg', '-v', 'error', '-y', '-ss', f"{spec['gameplay']['reference'] - v['offset']:.3f}",
                        '-i', str(spec.video), '-frames:v', '1', str(refp)], check=True)
        ref = cv2.imread(str(refp))
        ref_edges = {r['name']: edges(ref, r['box']) for r in regions}
    rows, size = [], None
    for i, f in enumerate(sorted(tmp.glob('*.png'))):
        t = round(v['start'] + i / v['fps'], 3)
        name = spec.frame_name(t)
        dst = spec.frames / name
        f.replace(dst)
        img = cv2.imread(str(dst))
        size = size or [img.shape[1], img.shape[0]]
        scores = {r['name']: round(ncc(edges(img, r['box']), ref_edges[r['name']]), 3) for r in regions}
        ok = all(scores[r['name']] > r['min'] for r in regions)
        seg = spec.segment(t)
        rows.append(dict(name=name, t=t, segment=seg['label'] if seg else '', gameplay='1' if ok else '0', **scores))
    tmp.rmdir()
    if not rows:
        raise RuntimeError(f'ffmpeg cut no frames from {spec.video}')
    with open(spec.work / 'frames.csv', 'w', newline='', encoding='utf-8') as fh:
        w = csv.DictWriter(fh, fieldnames=list(rows[0]))
        w.writeheader()
        w.writerows(rows)
    kept = sum(r['gameplay'] == '1' for r in rows)
    log(f'{len(rows)} frames {size[0]}x{size[1]}, {kept} gameplay')
    for r in regions:
        s = np.array([x[r['name']] for x in rows])
        log(f'  {r["name"]} similarity percentiles 5/25/50/75: {np.percentile(s, [5, 25, 50, 75]).round(3).tolist()}')
    return dict(frames=len(rows), gameplay=kept, size=size)

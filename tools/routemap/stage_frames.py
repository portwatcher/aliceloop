"""Stage frames: cut the route's stretch of the video into frames, flag the
ones that are not gameplay, and keep the keyframes.

The video is a file whose first frame is source second video.offset (a clip
cut from a longer walkthrough keeps the walkthrough's clock). Frames from
video.start to video.end at video.fps go to frames/main/ as JPEGs of the
highest quality (4:4:4), which cost a third of a PNG's time to write.

A frame is gameplay when every gameplay region (the skill bar, the minimap:
HUD parts that only gameplay shows) looks like the same region of the
reference frame, by the normalized cross-correlation of their edge maps;
full-screen menus, loading screens and side panels fail one of them.
Frames within a gameplay.exclude stretch are not gameplay either: a
scripted camera while the HUD fades, a flash that whites out the view.

Every later stage pays for each frame, so the map takes no more than it
needs. By default that is every gameplay frame at 5 frames a second
(video.fps), which localized another video as often as 10 a second did, in
a third of the time (docs/video-route.md 13.13). With keyframes.min_shift
above 0 the frames are thinned further, for a video whose author stands
about: a gameplay frame is then a keyframe only when the scene has moved by
that share of the frame's width since the last keyframe (the median
displacement of corners tracked between the two, outside the HUD and actor
boxes), when keyframes.max_gap_s have passed, when it is the first after
frames that were not gameplay, or when too few corners could be followed
to tell (a splash, a cut). Thinned to 2% it did as well as 5 frames a
second and saved little; at 4% the map no longer held together. frames.csv
lists every frame with its scores and the verdicts; later stages read only
the keyframes, and the other frames' files are removed.

Requirements: ffmpeg on PATH, numpy, opencv-python.
"""
import csv
import subprocess

import cv2
import numpy as np

from spec import VIDEO_ID

FLOW_WIDTH = 480      # frames are compared at this width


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
    """The map's frames, in time order: the gameplay frames kept as keyframes
    (name, t)."""
    rows = []
    with open(spec.work / 'frames.csv', newline='', encoding='utf-8') as fh:
        for r in csv.DictReader(fh):
            if r['gameplay'] == '1' and r.get('keyframe', '1') == '1':
                rows.append(dict(name=r['name'], t=float(r['t'])))
    rows.sort(key=lambda r: r['t'])
    return rows


class Motion:
    """How far the scene has moved between two frames: the median
    displacement, as a share of the frame's width, of corners of the first
    followed into the second (Lucas-Kanade), outside the boxes. None when too
    few corners can be followed to say."""

    def __init__(self, boxes, size):
        self.scale = FLOW_WIDTH / size[0]
        self.hw = (int(round(size[1] * self.scale)), FLOW_WIDTH)
        self.mask = np.full(self.hw, 255, np.uint8)
        for x, y, w, h in boxes:
            x0, y0 = int(x * self.scale), int(y * self.scale)
            self.mask[y0:int(np.ceil((y + h) * self.scale)), x0:int(np.ceil((x + w) * self.scale))] = 0

    def gray(self, img):
        return cv2.cvtColor(cv2.resize(img, (self.hw[1], self.hw[0]), interpolation=cv2.INTER_AREA), cv2.COLOR_BGR2GRAY)

    def corners(self, gray):
        return cv2.goodFeaturesToTrack(gray, maxCorners=400, qualityLevel=0.01, minDistance=7, mask=self.mask)

    def shift(self, gray_a, corners_a, gray_b):
        if corners_a is None or len(corners_a) < 20:
            return None
        nxt, st, _ = cv2.calcOpticalFlowPyrLK(gray_a, gray_b, corners_a, None, winSize=(21, 21), maxLevel=3)
        back, st2, _ = cv2.calcOpticalFlowPyrLK(gray_b, gray_a, nxt, None, winSize=(21, 21), maxLevel=3)
        ok = (st.ravel() == 1) & (st2.ravel() == 1) & (np.linalg.norm((back - corners_a).reshape(-1, 2), axis=1) < 1.0)
        if ok.sum() < max(20, 0.25 * len(corners_a)):
            return None
        return float(np.median(np.linalg.norm((nxt - corners_a).reshape(-1, 2)[ok], axis=1)) / self.hw[1])


def select(times, gameplay, shifts_from, min_shift, max_gap):
    """Which frames are keyframes. shifts_from(k, i) is the scene's shift
    from keyframe k to frame i, or None when it cannot be told."""
    key, last = [False] * len(times), None
    for i, (t, ok) in enumerate(zip(times, gameplay)):
        if not ok:
            last = None                 # the next gameplay frame starts anew
            continue
        if last is None or t - times[last] >= max_gap:
            key[i], last = True, i
            continue
        s = shifts_from(last, i)
        if s is None or s >= min_shift:
            key[i], last = True, i
    return key


def run(spec, log):
    v, k = spec['video'], spec['keyframes']
    out = spec.frames / VIDEO_ID
    out.mkdir(parents=True, exist_ok=True)
    for f in out.glob('*.*'):
        f.unlink()
    tmp = spec.work / 'frames_tmp'
    tmp.mkdir(parents=True, exist_ok=True)
    for f in tmp.glob('*.*'):
        f.unlink()
    ss, dur = v['start'] - v['offset'], v['end'] - v['start']
    subprocess.run(['ffmpeg', '-v', 'error', '-y', '-ss', f'{ss:.3f}', '-i', str(spec.video), '-t', f'{dur:.3f}',
                    '-vf', f'fps={v["fps"]}', '-q:v', '1', '-pix_fmt', 'yuvj444p', '-start_number', '0',
                    str(tmp / '%05d.jpg')], check=True)
    regions = spec['gameplay']['regions']
    ref_edges = {}
    if regions:
        refp = spec.work / 'gameplay_reference.png'
        subprocess.run(['ffmpeg', '-v', 'error', '-y', '-ss', f"{spec['gameplay']['reference'] - v['offset']:.3f}",
                        '-i', str(spec.video), '-frames:v', '1', str(refp)], check=True)
        ref = cv2.imread(str(refp))
        ref_edges = {r['name']: edges(ref, r['box']) for r in regions}
    rows, grays, size, motion = [], [], None, None
    for i, f in enumerate(sorted(tmp.glob('*.jpg'))):
        t = round(v['start'] + i / v['fps'], 3)
        name = spec.frame_name(t)
        f.replace(spec.frames / name)
        img = cv2.imread(str(spec.frames / name))
        if size is None:
            size = [img.shape[1], img.shape[0]]
            motion = Motion(spec.boxes(), size)
        scores = {r['name']: round(ncc(edges(img, r['box']), ref_edges[r['name']]), 3) for r in regions}
        excluded = any(a <= t < b for a, b in spec['gameplay']['exclude'])
        ok = all(scores[r['name']] > r['min'] for r in regions) and not excluded
        seg = spec.segment(t)
        rows.append(dict(name=name, t=t, segment=seg['label'] if seg else '', gameplay='1' if ok else '0', keyframe='0', **scores))
        grays.append(motion.gray(img) if ok else None)
    tmp.rmdir()
    if not rows:
        raise RuntimeError(f'ffmpeg cut no frames from {spec.video}')
    corners = {}

    def shift(a, b):
        if a not in corners:
            corners[a] = motion.corners(grays[a])
        return motion.shift(grays[a], corners[a], grays[b])

    key = select([r['t'] for r in rows], [r['gameplay'] == '1' for r in rows], shift, k['min_shift'], k['max_gap_s'])
    for r, is_key in zip(rows, key):
        r['keyframe'] = '1' if is_key else '0'
        if not is_key:
            (spec.frames / r['name']).unlink()
    with open(spec.work / 'frames.csv', 'w', newline='', encoding='utf-8') as fh:
        w = csv.DictWriter(fh, fieldnames=list(rows[0]))
        w.writeheader()
        w.writerows(rows)
    gameplay, kept = sum(r['gameplay'] == '1' for r in rows), sum(key)
    log(f'{len(rows)} frames {size[0]}x{size[1]}, {gameplay} gameplay, {kept} keyframes')
    for r in regions:
        s = np.array([x[r['name']] for x in rows])
        log(f'  {r["name"]} similarity percentiles 5/25/50/75: {np.percentile(s, [5, 25, 50, 75]).round(3).tolist()}')
    for s in spec['segments']:
        n = sum(is_key and s['from'] <= r['t'] < s['to'] for r, is_key in zip(rows, key))
        log(f'  {s["label"]}: {n} keyframes over {s["to"] - s["from"]:.0f} s')
    if kept < 2:
        raise RuntimeError('fewer than two keyframes: check the gameplay regions and the keyframe settings')
    return dict(frames=len(rows), gameplay=gameplay, keyframes=kept, size=size)

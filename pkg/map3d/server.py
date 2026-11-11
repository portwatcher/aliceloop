"""AliceLoop's local model service: live localization in a 3D route map.

Started by pkg/map3d (aliceloop locate, the console) as its own process, so the
core binary stays CGO-free and the GPU models stay out of it
(docs/video-route.md §5, §12). It listens on loopback only; clients are served
on their own threads, one frame at a time through the models:

  GET  /health              the map, its build, the device, whether the models are loaded
  POST /config   (JSON)     HUD boxes (fractions of the frame), horizontal FOV, thresholds
  POST /reset               forget the tracked pose (a teleport, a respawn)
  POST /locate?w=W&h=H[&t=T] one frame: raw RGBA bytes (or a PNG/JPEG body with its
                            Content-Type); answers JSON. T, optional, is the route
                            time the client expects the frame near (its progress).

Per frame: ALIKED keypoints outside the HUD boxes; candidate keyframes near the
last pose while tracking, else AnyLoc retrieval over the whole map; LightGlue
against each candidate's keypoints that have a 3D point. The candidates are
grouped by route time: a route that passes one place twice brings keyframes
of both passes, and their points need not agree to the pixel, so each group
gets its own absolute pose (pycolmap), and the group near the expected
progress wins over a far one that is not clearly better. Inliers count live
keypoints, not matches: a keypoint matched in five keyframes is one inlier.
A tracked pose with too few inliers to be located is tried again by
retrieval, and the better of the two counts. The answer is "located",
"uncertain" or "lost" (§5: the service may say it does not know). A located
pose that jumps farther than max_jump from the last one, or the first one
after the track was lost, is uncertain until a second frame agrees.

The map is <map dir>/loc/locdb.npz from tools/routemap (export_map.pack_locdb),
already in the Map page's frame (+Y up, -Z along the route, +X to its right),
so positions are map units and yaw is degrees to the right of -Z.

Requirements: Python 3.10+, PyTorch with CUDA, numpy, OpenCV, pycolmap,
LightGlue (github.com/cvg/LightGlue); AnyLoc and DINOv2 come through torch.hub
on first use (about 4.5 GB). Weights are never part of AliceLoop.
Tests: python -m unittest discover -s pkg/map3d -p "test_*.py" (no models).
"""
import argparse
import contextlib
import json
import math
import pathlib
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

import cv2
import numpy as np

try:
    import torch
except ImportError:  # the tests run the localization logic without the models
    torch = None

VERSION = 2
MAX_BODY = 64 << 20
LOCDB_VERSIONS = (2, 3)       # 3 adds the build id; 2 maps still load
FEATURES = dict(extractor='aliked-n16', matcher='lightglue-aliked')
MIN_CORRESPONDENCES = 12
PREFER_SHARE = 0.6            # a group near the expected progress wins with this share of the best's inliers
DEVICE_DESC_BUDGET = 1 << 30  # keyframe descriptors above this many bytes stay on the CPU
SOCKET_TIMEOUT_S = 300        # a connection idle this long is closed (a stalled client frees its thread)


def parse_args(argv):
    p = argparse.ArgumentParser(description=__doc__.split('\n\n')[0])
    p.add_argument('--map', required=True, type=pathlib.Path, help='route map directory (with loc/locdb.npz)')
    p.add_argument('--host', default='127.0.0.1')
    p.add_argument('--port', type=int, default=0, help='0 picks a free port; the ready line reports it')
    p.add_argument('--device', default='cuda')
    p.add_argument('--anyloc-fp32', action='store_true', help='run DINOv2 in fp32 (about 2.3 GB more GPU memory)')
    return p.parse_args(argv)


DEFAULTS = dict(
    hud=[],                 # [[x, y, w, h], ...] as fractions of the frame
    hfov_deg=None,          # the live camera's horizontal FOV; None: the candidate keyframes' own
    width=1280,             # frames are resized to this width before features; replaying the
    max_keypoints=2048,     # player's recording, 1280/2048 located as many frames as 1920/4096
                            # in about 100 ms instead of 150-190 ms, with 2 GB less GPU memory
    track_keyframes=5,      # candidates near the last pose while tracking
    retrieve_keyframes=10,  # AnyLoc candidates when lost
    located_inliers=100,    # stage 1: confident poses had at least 100 inliers
    uncertain_inliers=30,
    max_jump=8.0,           # map units (the route spans about 100)
    track_frames=10,        # a located pose seeds tracking for this many frames
    cluster_gap_s=3.0,      # candidate keyframes further apart in route time are separate passes
    expect_window_s=15.0,   # a group within this many route seconds of the expected progress is preferred
    confirm=True,           # a located pose without a recent fix needs a second frame that agrees
)
# key: (type, least, most); None bounds are open, a type of bool or list is checked as such
RULES = dict(width=(int, 160, 3840), max_keypoints=(int, 64, 16384), track_keyframes=(int, 1, 256),
             retrieve_keyframes=(int, 1, 256), located_inliers=(int, 1, None), uncertain_inliers=(int, 1, None),
             max_jump=(float, 1e-6, None), track_frames=(int, 1, None), cluster_gap_s=(float, 1e-6, None),
             expect_window_s=(float, 0, None), hfov_deg=(float, 20, 150), confirm=(bool, None, None))


def validate_config(body):
    """The full configuration from a /config body, or ValueError saying what is wrong."""
    if not isinstance(body, dict):
        raise ValueError('the configuration is a JSON object')
    unknown = set(body) - set(DEFAULTS)
    if unknown:
        raise ValueError(f'unknown config keys: {sorted(unknown)}')
    cfg = dict(DEFAULTS)
    cfg.update(body)
    hud = cfg['hud']
    if not isinstance(hud, list):
        raise ValueError('hud is a list of [x, y, w, h] boxes')
    for box in hud:
        if (not isinstance(box, list) or len(box) != 4 or not all(_number(v) for v in box)
                or not all(0 <= v <= 1 for v in box) or box[0] + box[2] > 1 or box[1] + box[3] > 1):
            raise ValueError('hud boxes are [x, y, w, h] fractions of the frame, inside it')
    cfg['hud'] = [[float(v) for v in b] for b in hud]
    for k, (kind, lo, hi) in RULES.items():
        v = cfg[k]
        if v is None and k == 'hfov_deg':
            continue
        if kind is bool:
            if not isinstance(v, bool):
                raise ValueError(f'{k} is true or false')
            continue
        if not _number(v) or (kind is int and float(v) != int(v)):
            raise ValueError(f'{k} is {"an integer" if kind is int else "a number"}, got {v!r}')
        v = kind(v)
        if (lo is not None and v < lo) or (hi is not None and v > hi):
            raise ValueError(f'{k} must be between {lo} and {hi if hi is not None else "any"}, got {v}')
        cfg[k] = v
    if cfg['uncertain_inliers'] > cfg['located_inliers']:
        raise ValueError('uncertain_inliers must not exceed located_inliers')
    return cfg


def _number(v):
    return isinstance(v, (int, float)) and not isinstance(v, bool) and math.isfinite(v)


class MapError(RuntimeError):
    pass


class Map:
    """The localization database, numpy only: keyframe cameras, keypoints,
    descriptors, 3D points and AnyLoc descriptors."""

    def __init__(self, root):
        root = pathlib.Path(root)
        info = json.loads((root / 'loc' / 'locdb.json').read_text(encoding='utf-8'))
        if info.get('version') not in LOCDB_VERSIONS:
            raise MapError(f'loc/locdb.json version {info.get("version")} is not one of {LOCDB_VERSIONS}: rebuild the map')
        feats = info.get('features', {})
        for k, v in FEATURES.items():
            if feats.get(k) != v:
                raise MapError(f'loc/ was built with {k} {feats.get(k)!r}; this service runs {v!r}: rebuild stage locdb')
        self.build = info.get('build')
        mp = root / 'map.json'
        built = json.loads(mp.read_text(encoding='utf-8')).get('build') if mp.exists() else None
        if built and built != self.build:           # older maps have no build on either side
            raise MapError(f'map.json is build {built} but loc/ is build {self.build}: run stage locdb again')
        with np.load(root / 'loc' / 'locdb.npz') as z:
            self.names = [str(n) for n in z['names']]
            self.t = z['t'].astype(np.float64)
            self.C = z['C'].astype(np.float64)
            self.R = z['R'].astype(np.float64)
            off = z['offsets'].astype(np.int64)
            xyz, kp, desc = z['xyz'], z['kp'], z['desc']        # read each member once
            self.anyloc = z['anyloc']                           # fp16, 49152 dims a keyframe
            cam = info['camera']
            n = len(self.names)
            self.focal = (z['focal'].astype(np.float64) if 'focal' in z.files else np.full(n, float(cam['focal'])))
        self.offsets = off
        self.kp_all, self.desc_all = kp.astype(np.float32), desc
        self.xyz = [xyz[off[i]:off[i + 1]].astype(np.float64) for i in range(n)]
        self.view = np.einsum('nji,j->ni', self.R, np.array([0, 0, 1.0]))  # R^T e_z
        self.camera = cam
        self.size = (int(cam['width']), int(cam['height']))  # the map images' pixels (the keypoints')
        # the pose's RANSAC error in pixels at a reference width: a map whose points were lifted by
        # depth says 16 at 1920, the bundle-adjusted maps of before said nothing (8 at 1920)
        pose = info.get('pose', {})
        self.max_error, self.error_width = float(pose.get('max_error_px', 8.0)), float(pose.get('at_width', 1920))
        order = np.argsort(self.t)
        self.route_C, self.route_t = self.C[order], self.t[order]
        self.extent = float(np.linalg.norm(self.C.max(0) - self.C.min(0)))

    def __len__(self):
        return len(self.names)

    def nearest(self, C, view, k):
        d = np.linalg.norm(self.C - C, axis=1) + 0.2 * self.extent * (1 - self.view @ view)
        return [int(i) for i in np.argsort(d)[:k]]

    def progress(self, c):
        """Route time of the closest point on the keyframe polyline, and the distance to it."""
        if len(self.route_C) < 2:
            return float(self.route_t[0]), float(np.linalg.norm(self.route_C[0] - c))
        a, b = self.route_C[:-1], self.route_C[1:]
        ab = b - a
        L = np.maximum((ab * ab).sum(1), 1e-12)
        u = np.clip(((c - a) * ab).sum(1) / L, 0, 1)
        p = a + u[:, None] * ab
        d = np.linalg.norm(p - c, axis=1)
        i = int(np.argmin(d))
        return float(self.route_t[i] + u[i] * (self.route_t[i + 1] - self.route_t[i])), float(d[i])

    def groups(self, cand, gap):
        """The candidates split where their route times are more than gap apart."""
        cand = sorted(set(cand), key=lambda j: self.t[j])
        out = []
        for j in cand:
            if out and self.t[j] - self.t[out[-1][-1]] <= gap:
                out[-1].append(j)
            else:
                out.append([j])
        return out


def pycolmap_pose(p2, p3, w, h, focal, max_error):
    """An absolute pose: (R camera from map, centre, inlier mask), or None."""
    import pycolmap
    cam = pycolmap.Camera(model='SIMPLE_PINHOLE', width=w, height=h, params=[focal, w / 2, h / 2])
    est = pycolmap.AbsolutePoseEstimationOptions()
    est.ransac.max_error = max_error
    r = pycolmap.estimate_and_refine_absolute_pose(p2, p3, cam, est, pycolmap.AbsolutePoseRefinementOptions())
    if r is None:
        return None
    get = (lambda k: r[k]) if isinstance(r, dict) else (lambda k: getattr(r, k))
    T = get('cam_from_world')
    R, t = T.rotation.matrix(), np.asarray(T.translation)
    return R, -R.T @ t, np.asarray(get('inlier_mask'), bool)


class Solution:
    """One group's pose and what it rests on."""

    def __init__(self, R, C, inliers, raw, group, t_range, focal):
        self.R, self.C, self.inliers, self.raw = R, C, inliers, raw
        self.group, self.t_range, self.focal = group, t_range, focal


class Localizer:
    """The localization logic. models extracts, retrieves and matches (Models,
    or a stub in the tests); solve_pose is pycolmap_pose unless replaced."""

    def __init__(self, map_, models, solve_pose=pycolmap_pose):
        self.map, self.models, self.solve_pose = map_, models, solve_pose
        self.cfg = dict(DEFAULTS)
        self.reset()

    def reset(self):
        self.last = None        # dict(C, view, frame, t) of the last located pose
        self.pending = None     # dict(C, frame): a located pose waiting for a second frame
        self.frame = 0

    def configure(self, body):
        cfg = validate_config(body)
        if cfg['max_keypoints'] != self.cfg['max_keypoints']:
            self.models.set_max_keypoints(cfg['max_keypoints'])
        self.cfg = cfg
        self.reset()
        return cfg

    def keep_mask(self, w, h):
        keep = np.ones((h, w), bool)
        for x, y, bw, bh in self.cfg['hud']:
            keep[int(y * h):int(math.ceil((y + bh) * h)), int(x * w):int(math.ceil((x + bw) * w))] = False
        return keep

    def focal(self, w, group):
        """The live camera's focal at width w: the configured field of view,
        else the group's keyframes' own (median), scaled to w."""
        if self.cfg['hfov_deg'] is not None:
            return (w / 2) / math.tan(math.radians(float(self.cfg['hfov_deg'])) / 2)
        return float(np.median(self.map.focal[group])) * w / self.map.size[0]

    def correspond(self, query, cand):
        """2D-3D correspondences with the candidates: pixels, points, the live
        keypoint of each and the keyframe of each."""
        p2, p3, qi, kf = [], [], [], []
        for j in cand:
            m = self.models.match(query, j)
            if len(m):
                p2.append(query.kp[m[:, 0]] + 0.5)
                p3.append(self.map.xyz[j][m[:, 1]])
                qi.append(m[:, 0])
                kf.append(np.full(len(m), j))
        if not p2:
            return np.zeros((0, 2)), np.zeros((0, 3)), np.zeros(0, np.int64), np.zeros(0, np.int64)
        return (np.concatenate(p2).astype(np.float64), np.concatenate(p3), np.concatenate(qi).astype(np.int64),
                np.concatenate(kf).astype(np.int64))

    def solve(self, corr, cand, w, h):
        """A pose per group of candidates, best first by unique inliers."""
        p2, p3, qi, kf = corr
        cfg, out = self.cfg, []
        max_error = self.map.max_error * w / self.map.error_width
        for group in self.map.groups(cand, cfg['cluster_gap_s']):
            sel = np.isin(kf, group)
            if sel.sum() < MIN_CORRESPONDENCES:
                continue
            f = self.focal(w, group)
            res = self.solve_pose(p2[sel], p3[sel], w, h, f, max_error)
            if res is None:
                continue
            R, C, mask = res
            unique = int(len(np.unique(qi[sel][mask])))
            ts = self.map.t[group]
            out.append(Solution(R, C, unique, int(mask.sum()), group, (float(ts.min()), float(ts.max())), f))
        out.sort(key=lambda s: -s.inliers)
        return out

    def choose(self, sols, expect):
        """The solution to trust and whether another, as strong, puts the frame
        elsewhere (the route passes the place twice and nothing tells them apart)."""
        if not sols:
            return None, False
        cfg, best = self.cfg, sols[0]
        floor = max(cfg['uncertain_inliers'], PREFER_SHARE * best.inliers)
        chosen, by_expectation = best, False
        if expect is not None:
            near = [s for s in sols if s.inliers >= floor and _t_distance(s.t_range, expect) <= cfg['expect_window_s']]
            if near:
                chosen, by_expectation = near[0], True
        rivals = [s for s in sols if s is not chosen and s.inliers >= PREFER_SHARE * chosen.inliers
                  and np.linalg.norm(s.C - chosen.C) > cfg['max_jump']]
        return chosen, bool(rivals) and not by_expectation

    def locate(self, rgb, expect_t=None):
        cfg, ms = self.cfg, {}
        t0 = time.perf_counter()
        self.frame += 1
        h0, w0 = rgb.shape[:2]
        w = int(cfg['width'])
        h = max(1, int(round(h0 * w / w0)))
        if (w, h) != (w0, h0):
            rgb = cv2.resize(rgb, (w, h), interpolation=cv2.INTER_AREA)
        keep = self.keep_mask(w, h)
        query = self.models.features(rgb, keep)
        ms['features'] = (time.perf_counter() - t0) * 1e3

        tracking = self.recent()
        expect = expect_t if expect_t is not None else (self.last['t'] if tracking else None)
        modes = ['track', 'retrieve'] if tracking else ['retrieve']
        n = len(self.map)
        # A tracked pose that is not located is tried again by retrieval, and the one with
        # more inliers counts: the keyframes near the last pose are near one another, and a
        # view they share little with (the actor turned, or left the route) may still match
        # keyframes elsewhere. Only the weak frames pay for the second try.
        best = dict(sol=None, mode=modes[0], corr=0, ambiguous=False, groups=0)
        for mode in modes:
            t1 = time.perf_counter()
            if mode == 'track':
                cand = self.map.nearest(self.last['C'], self.last['view'], min(int(cfg['track_keyframes']), n))
            else:
                cand = self.models.retrieve(rgb, keep, min(int(cfg['retrieve_keyframes']), n))
                ms['retrieve'] = (time.perf_counter() - t1) * 1e3
            t2 = time.perf_counter()
            corr = self.correspond(query, cand)
            ms[f'match_{mode}'] = (time.perf_counter() - t2) * 1e3
            t3 = time.perf_counter()
            sols = self.solve(corr, cand, w, h)
            sol, ambiguous = self.choose(sols, expect)
            ms[f'pose_{mode}'] = (time.perf_counter() - t3) * 1e3
            inl = sol.inliers if sol else 0
            if best['sol'] is None or inl > best['sol'].inliers:
                best = dict(sol=sol, mode=mode, corr=len(corr[0]), ambiguous=ambiguous, groups=len(sols))
            if inl >= cfg['located_inliers'] and not ambiguous:
                break
        ms['total'] = (time.perf_counter() - t0) * 1e3
        return self.judge(best, len(query.kp), ms, w)

    def recent(self):
        return self.last is not None and self.frame - self.last['frame'] <= self.cfg['track_frames']

    def judge(self, best, n_kp, ms, w):
        cfg, sol = self.cfg, best['sol']
        out = dict(state='lost', mode=best['mode'], inliers=0, correspondences=best['corr'], keypoints=n_kp,
                   frame=self.frame, focal=round(sol.focal if sol else self.focal(w, list(range(len(self.map)))), 1),
                   groups=best['groups'], ms={k: round(v, 1) for k, v in ms.items()})
        if sol is None:
            return out
        R, C = sol.R, sol.C
        view = R.T @ np.array([0, 0, 1.0])
        up = -(R.T @ np.array([0, 1.0, 0]))
        t, offset = self.map.progress(C)
        out.update(inliers=sol.inliers, inliers_raw=sol.raw, keyframe_t=[round(x, 2) for x in sol.t_range],
                   position=[round(float(x), 3) for x in C], forward=[round(float(x), 4) for x in view],
                   up=[round(float(x), 4) for x in up],
                   yaw_deg=round(math.degrees(math.atan2(view[0], -view[2])), 2),
                   pitch_deg=round(math.degrees(math.asin(max(-1.0, min(1.0, view[1])))), 2),
                   route_t=round(t, 2), route_offset=round(offset, 3))
        if sol.inliers < cfg['uncertain_inliers']:
            return out
        if sol.inliers < cfg['located_inliers']:
            out['state'] = 'uncertain'
            return out
        if best['ambiguous']:
            out.update(state='uncertain', reason='ambiguous')
            return out
        reason = None
        if self.recent():
            jump = float(np.linalg.norm(C - self.last['C']))
            if jump > cfg['max_jump']:
                reason = 'jump'
                out['jump'] = round(jump, 2)
        elif cfg['confirm']:
            reason = 'confirm'          # the first fix after the track was lost (or of a session)
        if reason and not self.agrees(C):
            self.pending = dict(C=C, frame=self.frame)
            out.update(state='uncertain', reason=reason)
            return out
        out['state'] = 'located'
        self.last, self.pending = dict(C=C, view=view, frame=self.frame, t=t), None
        return out

    def agrees(self, C):
        """Whether a pending pose, a few frames back, puts the frame where C does."""
        p, cfg = self.pending, self.cfg
        if p is None:
            return False
        frames = self.frame - p['frame']
        if frames > cfg['track_frames']:
            return False
        return float(np.linalg.norm(C - p['C'])) <= min(cfg['max_jump'], cfg['max_jump'] / 4 * max(1, frames))


def _t_distance(rng, t):
    return max(0.0, rng[0] - t, t - rng[1])


class Query:
    """A live frame's keypoints (numpy, frame pixels) and the models' handle on them."""

    def __init__(self, kp, handle):
        self.kp, self.handle = kp, handle


class Models:
    """ALIKED, LightGlue and AnyLoc on a torch device, with the map's keyframe
    features uploaded (or kept on the CPU for a map too large for the GPU)."""

    def __init__(self, map_, dev, fp32):
        from lightglue import ALIKED, LightGlue
        self.dev, self.map = dev, map_
        self.ALIKED = ALIKED
        self.extractor = ALIKED(max_num_keypoints=DEFAULTS['max_keypoints'], detection_threshold=0.0).eval().to(dev)
        self.matcher = LightGlue(features='aliked').eval().to(dev)
        self.anyloc = torch.hub.load('AnyLoc/DINO', 'get_vlad_model', domain='unstructured', backbone='DINOv2',
                                     device=dev, trust_repo=True, verbose=False)
        self.half = not fp32
        if self.half:
            self.anyloc.dino_extractor.dino_model.half()
        self.mean = torch.tensor([0.485, 0.456, 0.406], device=dev).view(3, 1, 1)
        self.std = torch.tensor([0.229, 0.224, 0.225], device=dev).view(3, 1, 1)
        off = map_.offsets
        on_device = map_.desc_all.nbytes <= DEVICE_DESC_BUDGET or not dev.startswith('cuda')
        self.desc_device = dev if on_device else 'cpu'
        kp = torch.from_numpy(map_.kp_all).to(dev)
        desc = torch.from_numpy(map_.desc_all).to(self.desc_device)    # fp16 at rest; widened per keyframe
        if self.desc_device == 'cpu' and dev.startswith('cuda'):
            desc = desc.pin_memory()
        self.kp = [kp[off[i]:off[i + 1]][None] for i in range(len(map_))]
        self.desc = [desc[off[i]:off[i + 1]][None] for i in range(len(map_))]
        self.db = torch.from_numpy(map_.anyloc).to(dev)
        self.map_size = torch.tensor([list(map_.size)], device=dev, dtype=torch.float32)
        self.size = None

    def set_max_keypoints(self, n):
        self.extractor = self.ALIKED(max_num_keypoints=int(n), detection_threshold=0.0).eval().to(self.dev)

    def sync(self):
        if self.dev.startswith('cuda'):
            torch.cuda.synchronize()

    def features(self, rgb, keep):
        h, w = keep.shape
        img = torch.from_numpy(np.ascontiguousarray(rgb)).to(self.dev).permute(2, 0, 1).float() / 255
        with torch.inference_mode():
            feat = self.extractor.extract(img[None], resize=None)
        kp = feat['keypoints'][0]
        ix = kp.long()
        sel = torch.from_numpy(keep).to(self.dev)[ix[:, 1].clamp(0, h - 1), ix[:, 0].clamp(0, w - 1)]
        qkp, qdesc = kp[sel][None], feat['descriptors'][0][sel][None]
        size = torch.tensor([[w, h]], device=self.dev, dtype=torch.float32)
        self.sync()
        return Query(qkp[0].float().cpu().numpy(), dict(keypoints=qkp, descriptors=qdesc, image_size=size))

    def match(self, query, j):
        if query.kp.shape[0] == 0 or self.kp[j].shape[1] == 0:
            return np.zeros((0, 2), np.int64)
        with torch.inference_mode(), torch.autocast('cuda', dtype=torch.float16, enabled=self.dev.startswith('cuda')):
            desc = self.desc[j].to(self.dev, non_blocking=True).float()
            # each side is normalized by its own image's size: the map's keypoints are in the
            # map images' pixels (1920 wide), the live ones in the resized frame's
            out = self.matcher({'image0': query.handle,
                                'image1': {'keypoints': self.kp[j], 'descriptors': desc, 'image_size': self.map_size}})
        return out['matches'][0].cpu().numpy().astype(np.int64)

    def retrieve(self, rgb, keep, k):
        x = torch.from_numpy(cv2.resize(rgb, (588, 336), interpolation=cv2.INTER_AREA)).to(self.dev)
        x = ((x.permute(2, 0, 1).float() / 255 - self.mean) / self.std)[None]
        tok_keep = torch.from_numpy(cv2.resize(keep.astype(np.float32), (42, 24), interpolation=cv2.INTER_AREA)
                                    .reshape(-1) > 0.5).to(self.dev)
        with torch.inference_mode():
            tok = self.anyloc.dino_extractor(x.half() if self.half else x)[0].float()
            g = self.anyloc.vlad.generate(tok[tok_keep]).float().reshape(-1)
            g = g / g.norm()
            return torch.topk(self.db @ g.to(self.db.dtype), k).indices.tolist()

    def warm_up(self, width, height):
        """One pass through every model, so the first frame does not pay for
        kernel selection and allocation (and a broken install fails here)."""
        rng = np.random.default_rng(0)
        rgb = cv2.GaussianBlur((rng.random((height, width, 3)) * 255).astype(np.uint8), (0, 0), 1.5)
        keep = np.ones((height, width), bool)
        q = self.features(rgb, keep)
        cand = self.retrieve(rgb, keep, 1)
        self.match(q, cand[0])
        self.sync()


def gpu_memory():
    if torch is None or not torch.cuda.is_available():
        return None
    mb = lambda b: round(b / 2**20)
    return dict(allocated=mb(torch.cuda.memory_allocated()), reserved=mb(torch.cuda.memory_reserved()),
                peak=mb(torch.cuda.max_memory_allocated()))


def content_length(headers):
    raw = headers.get('Content-Length')
    if raw is None:
        return 0
    try:
        n = int(raw)
    except ValueError:
        raise ValueError(f'Content-Length {raw!r} is not a number') from None
    if n < 0:
        raise ValueError('Content-Length is negative')
    if n > MAX_BODY:
        raise ValueError(f'body too large ({n} bytes, at most {MAX_BODY})')
    return n


def decode(ctype, query, body):
    """A /locate body as an RGB array, and the expected route time if given."""
    ctype = (ctype or '').split(';')[0].strip().lower()
    q = parse_qs(query)
    expect = None
    if 't' in q:
        try:
            expect = float(q['t'][0])
        except ValueError:
            raise ValueError(f't={q["t"][0]!r} is not a route time') from None
        if not math.isfinite(expect):
            raise ValueError('t must be finite')
    if ctype in ('image/png', 'image/jpeg'):
        img = cv2.imdecode(np.frombuffer(body, np.uint8), cv2.IMREAD_COLOR)
        if img is None:
            raise ValueError('the image does not decode')
        return cv2.cvtColor(img, cv2.COLOR_BGR2RGB), expect
    try:
        w, h = int(q['w'][0]), int(q['h'][0])
    except (KeyError, ValueError):
        raise ValueError('a raw frame needs ?w=WIDTH&h=HEIGHT') from None
    if w <= 0 or h <= 0 or len(body) != w * h * 4:
        raise ValueError(f'expected {w}x{h} RGBA ({w * h * 4} bytes), got {len(body)} bytes')
    if w < 16 or h < 16:
        raise ValueError(f'a {w}x{h} frame is too small to localize')
    return np.ascontiguousarray(np.frombuffer(body, np.uint8).reshape(h, w, 4)[:, :, :3]), expect


def handler_for(loc, info):
    lock = threading.Lock()         # one frame at a time through the models and the tracking state

    class Handler(BaseHTTPRequestHandler):
        protocol_version = 'HTTP/1.1'
        timeout = SOCKET_TIMEOUT_S

        def log_message(self, *args):
            pass

        def reply(self, code, obj):
            b = json.dumps(obj, ensure_ascii=False).encode()
            self.send_response(code)
            self.send_header('Content-Type', 'application/json; charset=utf-8')
            self.send_header('Content-Length', str(len(b)))
            if self.close_connection:
                self.send_header('Connection', 'close')
            self.end_headers()
            self.wfile.write(b)

        def do_GET(self):
            if urlparse(self.path).path == '/health':
                return self.reply(200, dict(info, config=loc.cfg, gpu_memory_mb=gpu_memory()))
            self.reply(404, dict(error='not found'))

        def do_POST(self):
            url = urlparse(self.path)
            try:
                n = content_length(self.headers)
            except ValueError as e:
                self.close_connection = True     # the body was not read: the connection cannot carry on
                return self.reply(400, dict(error=str(e)))
            body = self.rfile.read(n)
            if len(body) != n:
                self.close_connection = True
                return self.reply(400, dict(error='the body ended early'))
            try:
                if url.path == '/locate':
                    rgb, expect = decode(self.headers.get('Content-Type'), url.query, body)
                    with lock:
                        return self.reply(200, loc.locate(rgb, expect))
                if url.path == '/config':
                    cfg = json.loads(body or b'{}')
                    with lock:
                        return self.reply(200, dict(config=loc.configure(cfg)))
                if url.path == '/reset':
                    with lock:
                        loc.reset()
                    return self.reply(200, dict(ok=True))
                self.reply(404, dict(error='not found'))
            except (ValueError, KeyError) as e:          # json.JSONDecodeError is a ValueError
                self.reply(400, dict(error=str(e)))
            except Exception as e:  # keep serving; the client sees the failure
                self.reply(500, dict(error=f'{type(e).__name__}: {e}'))

    return Handler


class Server(ThreadingHTTPServer):
    daemon_threads = True


def main(argv=None):
    a = parse_args(argv)
    if a.host not in ('127.0.0.1', '::1', 'localhost'):
        sys.exit('the model service listens on loopback only')
    if torch is None:
        sys.exit('the model service needs PyTorch in model_python')
    import pycolmap  # noqa: F401  (fail now, not at the first frame)
    dev = a.device if torch.cuda.is_available() or not a.device.startswith('cuda') else 'cpu'
    t0 = time.monotonic()
    try:
        mp = Map(a.map)
    except (MapError, OSError, KeyError) as e:
        sys.exit(f'map {a.map}: {e}')
    # stdout carries only the ready line: torch.hub and AnyLoc print while loading
    with contextlib.redirect_stdout(sys.stderr):
        models = Models(mp, dev, a.anyloc_fp32)
        w = DEFAULTS['width']
        models.warm_up(w, int(round(w * mp.size[1] / mp.size[0])))
    loc = Localizer(mp, models)
    info = dict(service='aliceloop-map3d', version=VERSION, map=str(a.map), build=mp.build, keyframes=len(mp),
                device=dev, anyloc_fp16=models.half, descriptors_on=models.desc_device,
                load_s=round(time.monotonic() - t0, 1), gpu=torch.cuda.get_device_name(0) if dev.startswith('cuda') else None)
    srv = Server((a.host, a.port), handler_for(loc, info))
    print(json.dumps(dict(info, ready=True, port=srv.server_address[1])), flush=True)
    try:
        srv.serve_forever()
    except KeyboardInterrupt:
        pass


if __name__ == '__main__':
    main()

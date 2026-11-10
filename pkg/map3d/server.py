"""AliceLoop's local model service: live localization in a 3D route map.

Started by pkg/map3d (aliceloop locate, the console) as its own process, so the
core binary stays CGO-free and the GPU models stay out of it
(docs/video-route.md §5, §12). It listens on loopback only and serves one
client at a time:

  GET  /health              the map, the device, whether the models are loaded
  POST /config   (JSON)     HUD boxes (fractions of the frame), horizontal FOV, thresholds
  POST /reset               forget the tracked pose (a teleport, a respawn)
  POST /locate?w=W&h=H      one frame: raw RGBA bytes (or a PNG/JPEG body with its
                            Content-Type); answers JSON

Per frame: ALIKED keypoints outside the HUD boxes; candidate keyframes near the
last pose while tracking, else AnyLoc retrieval over the whole map; LightGlue
against each candidate's keypoints that have a 3D point; an absolute pose by
pycolmap. A tracked pose with too few inliers to be located is tried again by
retrieval, and the better of the two counts. The answer is "located",
"uncertain" or "lost" (§5: the service may say it does not know). A located
pose that jumps farther than max_jump from the last one is uncertain until a
second frame agrees.

The map is <map dir>/loc/locdb.npz from tools/routemap (export_map.pack_locdb), already
in the Map page's frame (+Y up, -Z along the route, +X to its right), so
positions are map units and yaw is degrees to the right of -Z.

Requirements: Python 3.10+, PyTorch with CUDA, numpy, OpenCV, pycolmap,
LightGlue (github.com/cvg/LightGlue); AnyLoc and DINOv2 come through torch.hub
on first use (about 4.5 GB). Weights are never part of AliceLoop.
"""
import argparse
import contextlib
import json
import math
import pathlib
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, HTTPServer
from urllib.parse import parse_qs, urlparse

import cv2
import numpy as np
import pycolmap
import torch

VERSION = 1
MAX_BODY = 64 << 20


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
    hfov_deg=None,          # the live camera's horizontal FOV; None: the map camera's
    width=1280,             # frames are resized to this width before features; replaying the
    max_keypoints=2048,     # player's recording, 1280/2048 located as many frames as 1920/4096
                            # in about 100 ms instead of 150-190 ms, with 2 GB less GPU memory
    track_keyframes=5,      # candidates near the last pose while tracking
    retrieve_keyframes=10,  # AnyLoc candidates when lost
    located_inliers=100,    # stage 1: confident poses had at least 100 inliers
    uncertain_inliers=30,
    max_jump=8.0,           # map units (the route spans about 100)
    track_frames=10,        # a located pose seeds tracking for this many frames
)


class Map:
    def __init__(self, root, dev):
        z = np.load(root / 'loc' / 'locdb.npz')
        info = json.loads((root / 'loc' / 'locdb.json').read_text(encoding='utf-8'))
        self.names = [str(n) for n in z['names']]
        self.t = z['t'].astype(np.float64)
        self.C = z['C'].astype(np.float64)
        self.R = z['R'].astype(np.float64)
        self.view = np.einsum('nji,j->ni', self.R, np.array([0, 0, 1.0]))  # R^T e_z
        off = z['offsets']
        self.xyz = [z['xyz'][off[i]:off[i + 1]].astype(np.float64) for i in range(len(self.names))]
        kp = torch.from_numpy(z['kp']).float().to(dev)
        desc = torch.from_numpy(z['desc']).to(dev)  # fp16 at rest; match() widens one keyframe at a time
        self.kp = [kp[off[i]:off[i + 1]][None] for i in range(len(self.names))]
        self.desc = [desc[off[i]:off[i + 1]][None] for i in range(len(self.names))]
        self.anyloc = torch.from_numpy(z['anyloc']).to(dev)  # fp16, 49152 dims a keyframe
        self.camera = info['camera']
        # the pose's RANSAC error in pixels at a reference width: a map whose points were lifted by
        # depth says 16 at 1920, the bundle-adjusted maps of before said nothing (8 at 1920)
        pose = info.get('pose', {})
        self.max_error, self.error_width = float(pose.get('max_error_px', 8.0)), float(pose.get('at_width', 1920))
        order = np.argsort(self.t)
        self.route_C, self.route_t = self.C[order], self.t[order]
        self.extent = float(np.linalg.norm(self.C.max(0) - self.C.min(0)))

    def nearest(self, C, view, k):
        d = np.linalg.norm(self.C - C, axis=1) + 0.02 * self.extent * 10 * (1 - self.view @ view)
        return [int(i) for i in np.argsort(d)[:k]]

    def progress(self, c):
        """Route time of the closest point on the keyframe polyline, and the distance to it."""
        a, b = self.route_C[:-1], self.route_C[1:]
        ab = b - a
        L = np.maximum((ab * ab).sum(1), 1e-12)
        u = np.clip(((c - a) * ab).sum(1) / L, 0, 1)
        p = a + u[:, None] * ab
        d = np.linalg.norm(p - c, axis=1)
        i = int(np.argmin(d))
        return float(self.route_t[i] + u[i] * (self.route_t[i + 1] - self.route_t[i])), float(d[i])


class Localizer:
    def __init__(self, root, dev, fp32):
        from lightglue import ALIKED, LightGlue
        self.dev = dev
        self.map = Map(root, dev)
        self.cfg = dict(DEFAULTS)
        self.extractor = ALIKED(max_num_keypoints=self.cfg['max_keypoints'], detection_threshold=0.0).eval().to(dev)
        self.matcher = LightGlue(features='aliked').eval().to(dev)
        self.anyloc = torch.hub.load('AnyLoc/DINO', 'get_vlad_model', domain='unstructured', backbone='DINOv2',
                                     device=dev, trust_repo=True, verbose=False)
        self.half = not fp32
        if self.half:
            self.anyloc.dino_extractor.dino_model.half()
        self.mean = torch.tensor([0.485, 0.456, 0.406], device=dev).view(3, 1, 1)
        self.std = torch.tensor([0.229, 0.224, 0.225], device=dev).view(3, 1, 1)
        self.reset()

    def reset(self):
        self.last = None        # (C, view, frame number) of the last located pose
        self.pending = None     # a located pose that jumped, waiting for a second frame
        self.frame = 0

    def configure(self, body):
        unknown = set(body) - set(DEFAULTS)
        if unknown:
            raise ValueError(f'unknown config keys: {sorted(unknown)}')
        cfg = dict(DEFAULTS)
        cfg.update(body)
        for box in cfg['hud']:
            if len(box) != 4 or not all(0 <= float(v) <= 1 for v in box):
                raise ValueError('hud boxes are [x, y, w, h] fractions of the frame')
        if cfg['hfov_deg'] is not None and not 20 <= float(cfg['hfov_deg']) <= 150:
            raise ValueError('hfov_deg must be between 20 and 150')
        if cfg['max_keypoints'] != self.cfg['max_keypoints']:
            from lightglue import ALIKED
            self.extractor = ALIKED(max_num_keypoints=int(cfg['max_keypoints']), detection_threshold=0.0).eval().to(self.dev)
        self.cfg = cfg
        self.reset()
        return cfg

    def keep_mask(self, w, h):
        keep = np.ones((h, w), bool)
        for x, y, bw, bh in self.cfg['hud']:
            keep[int(y * h):int(math.ceil((y + bh) * h)), int(x * w):int(math.ceil((x + bw) * w))] = False
        return keep

    def retrieve(self, rgb, keep, k):
        x = torch.from_numpy(cv2.resize(rgb, (588, 336), interpolation=cv2.INTER_AREA)).to(self.dev)
        x = ((x.permute(2, 0, 1).float() / 255 - self.mean) / self.std)[None]
        tok_keep = torch.from_numpy(cv2.resize(keep.astype(np.float32), (42, 24), interpolation=cv2.INTER_AREA)
                                    .reshape(-1) > 0.5).to(self.dev)
        with torch.inference_mode():
            tok = self.anyloc.dino_extractor(x.half() if self.half else x)[0].float()
            g = self.anyloc.vlad.generate(tok[tok_keep]).float().reshape(-1)
            g = g / g.norm()
            return torch.topk(self.map.anyloc @ g.to(self.map.anyloc.dtype), k).indices.tolist()

    def match(self, qkp, qdesc, size, cand):
        p2, p3 = [], []
        with torch.inference_mode(), torch.autocast('cuda', dtype=torch.float16, enabled=self.dev.startswith('cuda')):
            for j in cand:
                out = self.matcher({'image0': {'keypoints': qkp, 'descriptors': qdesc, 'image_size': size},
                                    'image1': {'keypoints': self.map.kp[j], 'descriptors': self.map.desc[j].float(),
                                               'image_size': size}})
                m = out['matches'][0].cpu().numpy()
                if len(m):
                    p2.append(qkp[0][m[:, 0]].float().cpu().numpy() + 0.5)
                    p3.append(self.map.xyz[j][m[:, 1]])
        if not p2:
            return np.zeros((0, 2)), np.zeros((0, 3))
        return np.concatenate(p2), np.concatenate(p3)

    def pose(self, p2, p3, w, h):
        if len(p2) < 12:
            return None
        f = self.focal(w)
        cam = pycolmap.Camera(model='SIMPLE_PINHOLE', width=w, height=h, params=[f, w / 2, h / 2])
        est = pycolmap.AbsolutePoseEstimationOptions()
        est.ransac.max_error = self.map.max_error * w / self.map.error_width
        r = pycolmap.estimate_and_refine_absolute_pose(p2, p3, cam, est, pycolmap.AbsolutePoseRefinementOptions())
        if r is None:
            return None
        get = (lambda k: r[k]) if isinstance(r, dict) else (lambda k: getattr(r, k))
        T = get('cam_from_world')
        R, t = T.rotation.matrix(), np.asarray(T.translation)
        return R, -R.T @ t, int(get('num_inliers'))

    def focal(self, w):
        if self.cfg['hfov_deg'] is not None:
            return (w / 2) / math.tan(math.radians(float(self.cfg['hfov_deg'])) / 2)
        return self.map.camera['focal'] * w / self.map.camera['width']

    def locate(self, rgb):
        cfg, ms = self.cfg, {}
        t0 = time.perf_counter()
        self.frame += 1
        h0, w0 = rgb.shape[:2]
        w = int(cfg['width'])
        h = int(round(h0 * w / w0))
        if (w, h) != (w0, h0):
            rgb = cv2.resize(rgb, (w, h), interpolation=cv2.INTER_AREA)
        keep = self.keep_mask(w, h)
        img = torch.from_numpy(rgb).to(self.dev).permute(2, 0, 1).float() / 255
        with torch.inference_mode():
            feat = self.extractor.extract(img[None], resize=None)
        kp = feat['keypoints'][0]
        ix = kp.long()
        sel = torch.from_numpy(keep).to(self.dev)[ix[:, 1].clamp(0, h - 1), ix[:, 0].clamp(0, w - 1)]
        qkp, qdesc = kp[sel][None], feat['descriptors'][0][sel][None]
        size = torch.tensor([[w, h]], device=self.dev)
        self.sync()
        ms['features'] = (time.perf_counter() - t0) * 1e3

        tracking = self.last is not None and self.frame - self.last[2] <= cfg['track_frames']
        modes = (['track', 'retrieve'] if tracking else ['retrieve'])
        # A tracked pose that is not located is tried again by retrieval, and the one with
        # more inliers counts: the keyframes near the last pose are near one another, and a
        # view they share little with (the actor turned, or left the route) may still match
        # keyframes elsewhere. Only the weak frames pay for the second try.
        best = (None, modes[0], 0, 0)
        for mode in modes:
            t1 = time.perf_counter()
            if mode == 'track':
                cand = self.map.nearest(self.last[0], self.last[1], int(cfg['track_keyframes']))
            else:
                cand = self.retrieve(rgb, keep, int(cfg['retrieve_keyframes']))
                ms['retrieve'] = (time.perf_counter() - t1) * 1e3
            t2 = time.perf_counter()
            p2, p3 = self.match(qkp, qdesc, size, cand)
            ms[f'match_{mode}'] = (time.perf_counter() - t2) * 1e3
            t3 = time.perf_counter()
            res = self.pose(p2, p3, w, h)
            ms[f'pose_{mode}'] = (time.perf_counter() - t3) * 1e3
            inl = res[2] if res else 0
            if best[0] is None or inl > best[3]:
                best = (res, mode, len(p2), inl)
            if inl >= cfg['located_inliers']:
                break
        res, mode, n_corr, _ = best
        ms['total'] = (time.perf_counter() - t0) * 1e3
        return self.judge(res, mode, n_corr, int(qkp.shape[1]), ms, w)

    def judge(self, res, mode, n_corr, n_kp, ms, w):
        cfg = self.cfg
        out = dict(state='lost', mode=mode, inliers=0, correspondences=n_corr, keypoints=n_kp,
                   frame=self.frame, focal=round(self.focal(w), 1), ms={k: round(v, 1) for k, v in ms.items()})
        if res is None:
            return out
        R, C, inl = res
        view = R.T @ np.array([0, 0, 1.0])
        up = -(R.T @ np.array([0, 1.0, 0]))
        t, offset = self.map.progress(C)
        out.update(inliers=inl, position=[round(float(x), 3) for x in C], forward=[round(float(x), 4) for x in view],
                   up=[round(float(x), 4) for x in up],
                   yaw_deg=round(math.degrees(math.atan2(view[0], -view[2])), 2),
                   pitch_deg=round(math.degrees(math.asin(max(-1.0, min(1.0, view[1])))), 2),
                   route_t=round(t, 2), route_offset=round(offset, 3))
        if inl < cfg['uncertain_inliers']:
            return out
        state = 'located' if inl >= cfg['located_inliers'] else 'uncertain'
        if state == 'located' and self.last is not None and self.frame - self.last[2] <= cfg['track_frames']:
            jump = float(np.linalg.norm(C - self.last[0]))
            if jump > cfg['max_jump']:
                agree = self.pending is not None and np.linalg.norm(C - self.pending) <= cfg['max_jump'] / 4
                self.pending = None if agree else C
                if not agree:
                    out.update(state='uncertain', jump=round(jump, 2))
                    return out
        out['state'] = state
        if state == 'located':
            self.last, self.pending = (C, view, self.frame), None
        return out

    def sync(self):
        if self.dev.startswith('cuda'):
            torch.cuda.synchronize()


def gpu_memory():
    if not torch.cuda.is_available():
        return None
    mb = lambda b: round(b / 2**20)
    return dict(allocated=mb(torch.cuda.memory_allocated()), reserved=mb(torch.cuda.memory_reserved()),
                peak=mb(torch.cuda.max_memory_allocated()))


def decode(handler, body):
    ctype = handler.headers.get('Content-Type', '')
    if ctype in ('image/png', 'image/jpeg'):
        img = cv2.imdecode(np.frombuffer(body, np.uint8), cv2.IMREAD_COLOR)
        if img is None:
            raise ValueError('the image does not decode')
        return cv2.cvtColor(img, cv2.COLOR_BGR2RGB)
    q = parse_qs(urlparse(handler.path).query)
    w, h = int(q['w'][0]), int(q['h'][0])
    if w <= 0 or h <= 0 or len(body) != w * h * 4:
        raise ValueError(f'expected {w}x{h} RGBA ({w * h * 4} bytes), got {len(body)} bytes')
    return np.ascontiguousarray(np.frombuffer(body, np.uint8).reshape(h, w, 4)[:, :, :3])


def handler_for(loc, info):
    lock = threading.Lock()

    class Handler(BaseHTTPRequestHandler):
        protocol_version = 'HTTP/1.1'

        def log_message(self, *args):
            pass

        def reply(self, code, obj):
            b = json.dumps(obj, ensure_ascii=False).encode()
            self.send_response(code)
            self.send_header('Content-Type', 'application/json; charset=utf-8')
            self.send_header('Content-Length', str(len(b)))
            self.end_headers()
            self.wfile.write(b)

        def body(self):
            n = int(self.headers.get('Content-Length', '0'))
            if n > MAX_BODY:
                raise ValueError('body too large')
            return self.rfile.read(n)

        def do_GET(self):
            if urlparse(self.path).path == '/health':
                return self.reply(200, dict(info, config=loc.cfg, gpu_memory_mb=gpu_memory()))
            self.reply(404, dict(error='not found'))

        def do_POST(self):
            path = urlparse(self.path).path
            try:
                body = self.body()
                with lock:
                    if path == '/locate':
                        return self.reply(200, loc.locate(decode(self, body)))
                    if path == '/config':
                        return self.reply(200, dict(config=loc.configure(json.loads(body or b'{}'))))
                    if path == '/reset':
                        loc.reset()
                        return self.reply(200, dict(ok=True))
                self.reply(404, dict(error='not found'))
            except (ValueError, KeyError, json.JSONDecodeError) as e:
                self.reply(400, dict(error=str(e)))
            except Exception as e:  # keep serving; the client sees the failure
                self.reply(500, dict(error=f'{type(e).__name__}: {e}'))

    return Handler


def main(argv=None):
    a = parse_args(argv)
    if a.host not in ('127.0.0.1', '::1', 'localhost'):
        sys.exit('the model service listens on loopback only')
    dev = a.device if torch.cuda.is_available() or not a.device.startswith('cuda') else 'cpu'
    t0 = time.monotonic()
    # stdout carries only the ready line: torch.hub and AnyLoc print while loading
    with contextlib.redirect_stdout(sys.stderr):
        loc = Localizer(a.map, dev, a.anyloc_fp32)
    info = dict(service='aliceloop-map3d', version=VERSION, map=str(a.map), keyframes=len(loc.map.names),
                device=dev, anyloc_fp16=loc.half, load_s=round(time.monotonic() - t0, 1),
                gpu=torch.cuda.get_device_name(0) if dev.startswith('cuda') else None)
    srv = HTTPServer((a.host, a.port), handler_for(loc, info))
    print(json.dumps(dict(info, ready=True, port=srv.server_address[1])), flush=True)
    try:
        srv.serve_forever()
    except KeyboardInterrupt:
        pass


if __name__ == '__main__':
    main()

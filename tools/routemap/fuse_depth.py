"""Fuse per-frame depth maps into a dense, cleaned point cloud for a route map.

A COLMAP model from a walkthrough video has only the matched keypoints, so its
platforms and passages show as sparse clumps. This script back-projects a
depth map per registered frame (VGGT-Omega windows, docs/video-route.md §4.4)
with the model's poses and keeps only what several views agree on:

1. Each frame's depth is put into the model's units by one scale: the median
   ratio of the model's sparse depth to the depth map at the frame's own
   observed points (frames without enough points take their time
   neighbours'). The scales are then refined jointly, so that overlapping
   frames agree on depth, with the sparse ratios as a prior: per-window depth
   scales otherwise drift by a few percent across a fast turn.
2. Pixels are dropped under the keep-mask (HUD, character), at low depth
   confidence, and at depth discontinuities (flying pixels between objects).
3. Each remaining point is projected into its neighbours: the nearest frames in
   time and the frames that share most sparse points with it (the right views
   across a fast turn). It is kept when at least --min-agree of them see a
   surface at that depth and fewer than --free-ratio of that many see straight
   through it. Floaters such as bubbles, fish and light shafts in the free
   space the camera moved through are seen through by most views and go; one
   noisy view (a splash, the water surface) no longer vetoes a good point.
4. The points are merged on a voxel grid, keeping voxels seen from at least
   --min-views frames, with the mean colour of the frames.

Writes an .npz with xyz (model coordinates), rgb, t (mean frame time) and
views; export_map.py --points uses it in place of the sparse points.

Requirements: Python 3.10+, numpy, pycolmap, Pillow.
"""
import argparse
import pathlib
import re
import sys

import numpy as np
import pycolmap
from PIL import Image


def parse_args(argv):
    p = argparse.ArgumentParser(description=__doc__.split('\n\n')[0])
    p.add_argument('--model', required=True, type=pathlib.Path, help='COLMAP model (the route map)')
    p.add_argument('--depth', required=True, type=pathlib.Path,
                   help='directory of VGGT-Omega window files win*.npz (names, depth, depth_conf, image_hw)')
    p.add_argument('--images', required=True, type=pathlib.Path, help='root the model image names are relative to')
    p.add_argument('--masks', type=pathlib.Path,
                   help='root of keep-masks: <root>/<dir of name>/<stem>.png, 0 = exclude')
    p.add_argument('--out', required=True, type=pathlib.Path)
    p.add_argument('--time-pattern', default=r'_(\d+)\.\w+$')
    p.add_argument('--time-scale', type=float, default=0.1)
    p.add_argument('--conf-quantile', type=float, default=0.25, help='drop this lowest share of confidence per frame')
    p.add_argument('--max-grad', type=float, default=0.06, help='max |grad log depth| per depth pixel')
    p.add_argument('--tolerance', type=float, default=0.03, help='relative depth agreement between views')
    p.add_argument('--near', type=int, default=3, help='neighbours on each side in time')
    p.add_argument('--covisible', type=int, default=4, help='extra neighbours sharing most sparse points')
    p.add_argument('--min-agree', type=int, default=2)
    p.add_argument('--free-ratio', type=float, default=0.5,
                   help='a point goes when see-through views reach this share of agreeing views')
    p.add_argument('--scale-iters', type=int, default=3, help='joint depth-scale refinement rounds (0: off)')
    p.add_argument('--scale-prior', type=float, default=0.3, help='weight of the sparse-point scale in the refinement')
    p.add_argument('--voxel', type=float, default=1/2500, help='voxel edge as a share of the route extent')
    p.add_argument('--min-views', type=int, default=2)
    return p.parse_args(argv)


def pose(image):
    t = image.cam_from_world() if callable(getattr(image, 'cam_from_world', None)) else image.cam_from_world
    return t.rotation.matrix(), np.asarray(t.translation)


class Frame:
    """One registered frame: pose, intrinsics at depth resolution, depth, validity, colour."""

    def __init__(self, image, camera, depth, conf, hw):
        self.name = image.name
        self.R, self.tv = pose(image)
        h, w = depth.shape
        self.sx, self.sy = w / camera.width, h / camera.height
        f, cx, cy = camera.params[:3]
        self.fx, self.fy = f * self.sx, f * self.sy
        self.cx, self.cy = (cx + 0.5) * self.sx - 0.5, (cy + 0.5) * self.sy - 0.5
        self.raw, self.conf, self.h, self.w = depth.astype(np.float32), conf.astype(np.float32), h, w
        self.scale = np.nan
        self.image = image

    def sparse_scale(self, rec):
        z, d = [], []
        for p in self.image.points2D:
            if not p.has_point3D():
                continue
            zc = (self.R @ rec.points3D[p.point3D_id].xyz + self.tv)[2]
            u = int((p.xy[0] + 0.0) * self.sx)
            v = int((p.xy[1] + 0.0) * self.sy)
            if zc > 0 and 0 <= u < self.w and 0 <= v < self.h and self.raw[v, u] > 0:
                z.append(zc)
                d.append(self.raw[v, u])
        if len(z) >= 30:
            self.scale = float(np.median(np.array(z) / np.array(d)))
        return len(z)

    def project(self, X):
        Xc = X @ self.R.T + self.tv
        z = Xc[:, 2]
        with np.errstate(divide='ignore', invalid='ignore'):
            u = self.fx * Xc[:, 0] / z + self.cx
            v = self.fy * Xc[:, 1] / z + self.cy
        return u, v, z


def backproject(f, sel):
    z = f.depth[sel]
    vv, uu = np.nonzero(sel)
    x = (uu - f.cx) / f.fx * z
    y = (vv - f.cy) / f.fy * z
    return (np.stack([x, y, z], 1) - f.tv) @ f.R  # R^T (Xc - t), row form


def observe(X, g):
    """Projected depth of X in frame g and g's own depth there (NaN where g has none)."""
    u, v, zp = g.project(X)
    ui, vi = np.round(u).astype(np.int64), np.round(v).astype(np.int64)
    inb = (zp > 0) & (ui >= 0) & (ui < g.w) & (vi >= 0) & (vi < g.h)
    obs = np.full(len(X), np.nan, np.float32)
    obs[inb] = np.where(g.valid[vi[inb], ui[inb]], g.depth[vi[inb], ui[inb]], np.nan)
    return zp, obs


def neighbours(frames, near, covisible):
    seen = [{p.point3D_id for p in f.image.points2D if p.has_point3D()} for f in frames]
    out = []
    for i in range(len(frames)):
        nb = [i + o for o in range(-near, near + 1) if o and 0 <= i + o < len(frames)]
        rank = sorted((j for j in range(len(frames)) if j != i and j not in nb), key=lambda j: -len(seen[i] & seen[j]))
        out.append(nb + [j for j in rank[:covisible] if seen[i] & seen[j]])
    return out


def refine_scales(frames, nbrs, iters, prior, rng):
    """Solve log-scale corrections c so that c_i - c_j matches each overlapping pair's depth ratio."""
    n = len(frames)
    for it in range(iters):
        rows, rhs, w = [], [], []
        for i, f in enumerate(frames):
            idx = np.flatnonzero(f.valid)
            if len(idx) == 0:
                continue
            pick = np.zeros(f.valid.size, bool)
            pick[rng.choice(idx, min(3000, len(idx)), replace=False)] = True
            X = backproject(f, pick.reshape(f.valid.shape))
            for j in nbrs[i]:
                zp, obs = observe(X, frames[j])
                r = np.log(zp / obs)
                r = r[np.isfinite(r) & (np.abs(r) < 0.15)]
                if len(r) >= 100:
                    rows.append((i, j)); rhs.append(float(np.median(r))); w.append(np.sqrt(len(r)))
        A = np.zeros((len(rows) + n, n)); b = np.zeros(len(rows) + n); W = np.zeros(len(rows) + n)
        for k, ((i, j), m, wk) in enumerate(zip(rows, rhs, w)):
            A[k, i], A[k, j], b[k], W[k] = 1, -1, -m, wk
        A[len(rows):, :] = np.eye(n); W[len(rows):] = prior * np.median(w)  # stay near the sparse scales
        c, *_ = np.linalg.lstsq(A * W[:, None], b * W, rcond=None)
        for f, ci in zip(frames, c):
            f.depth = f.depth * np.exp(ci)
        print(f'scale refinement {it + 1}: {len(rows)} pairs, median |pair log ratio| before '
              f'{np.median(np.abs(rhs)):.4f}, correction range {c.min():+.3f}..{c.max():+.3f}', flush=True)


def load_depths(folder):
    """name -> (depth, conf, image_hw) from the window where the frame sits most centrally."""
    best = {}
    for f in sorted(folder.glob('win*.npz')):
        w = np.load(f)
        n = len(w['names'])
        for i, name in enumerate(w['names']):
            centrality = min(i, n - 1 - i)
            if name not in best or centrality > best[name][0]:
                best[str(name)] = (centrality, f, i)
    out, cache = {}, {}
    for name, (_, f, i) in best.items():
        if f not in cache:
            cache[f] = np.load(f)
        w = cache[f]
        out[name] = (w['depth'][i], w['depth_conf'][i], tuple(w['image_hw']))
    return out


def main(argv=None):
    a = parse_args(argv)
    pat = re.compile(a.time_pattern)
    rec = pycolmap.Reconstruction(a.model)
    cam = list(rec.cameras.values())[0]
    depths = load_depths(a.depth)
    images = sorted((im for im in rec.images.values() if im.name in depths),
                    key=lambda im: int(pat.search(im.name).group(1)))
    frames = [Frame(im, cam, *depths[im.name]) for im in images]
    times = np.array([int(pat.search(f.name).group(1)) * a.time_scale for f in frames])
    print(f'{len(frames)} registered frames with depth', flush=True)

    # 1. per-frame scale, filled from time neighbours where a frame has too few points
    for f in frames:
        f.sparse_scale(rec)
    s = np.array([f.scale for f in frames])
    ok = np.isfinite(s)
    s[~ok] = np.interp(times[~ok], times[ok], s[ok])
    for f, v in zip(frames, s):
        f.scale = v
        f.depth = f.raw * v
    print(f'scales from sparse points: {ok.sum()}/{len(frames)}', flush=True)

    # 2. per-frame validity: keep-mask, confidence, depth discontinuities
    for f in frames:
        valid = (f.raw > 0) & (f.conf >= np.quantile(f.conf, a.conf_quantile))
        gy, gx = np.gradient(np.log(np.maximum(f.raw, 1e-6)))
        valid &= np.hypot(gx, gy) < a.max_grad
        if a.masks:
            m = Image.open(a.masks / pathlib.Path(f.name).parent / (pathlib.Path(f.name).stem + '.png')).convert('L')
            valid &= np.asarray(m.resize((f.w, f.h), Image.NEAREST)) > 0
        f.valid = valid

    nbrs = neighbours(frames, a.near, a.covisible)
    if a.scale_iters:
        refine_scales(frames, nbrs, a.scale_iters, a.scale_prior, np.random.default_rng(0))

    # 3. back-project, check against neighbouring views, 4. accumulate on voxels.
    # Each frame is reduced to one row per voxel it touches (sums and counts),
    # so memory follows the voxels, not the tens of millions of pixels.
    C = np.array([-f.R.T @ f.tv for f in frames])
    extent = np.linalg.norm(C.max(0) - C.min(0))
    voxel = extent * a.voxel
    origin = C.min(0) - 2 * extent
    dims = np.ceil((C.max(0) + 2 * extent - origin) / voxel).astype(np.int64) + 1
    rows = {k: [] for k in ('key', 'n', 'xyz', 'rgb', 't')}
    ratio = []
    fused = 0
    for i, f in enumerate(frames):
        sel = f.valid
        X = backproject(f, sel)
        agree = np.zeros(len(X), np.int32)
        free = np.zeros(len(X), np.int32)
        for j in nbrs[i]:
            zp, obs = observe(X, frames[j])
            seen = np.isfinite(obs)
            rel = (zp - obs) / np.where(seen, obs, 1)
            agree += seen & (np.abs(rel) < a.tolerance)
            free += seen & (rel < -a.tolerance)
        keep = (agree >= a.min_agree) & (free < a.free_ratio * agree)
        k = np.floor((X - origin) / voxel).astype(np.int64)
        keep &= np.all((k >= 0) & (k < dims), axis=1)
        ratio.append(keep.mean() if len(keep) else 0.0)
        if not keep.any():
            continue
        img = Image.open(a.images / f.name).convert('RGB').resize((f.w, f.h), Image.BOX)
        col = np.asarray(img)[sel][keep].astype(np.float64)
        k, Xk = k[keep], X[keep]
        flat = (k[:, 0] * dims[1] + k[:, 1]) * dims[2] + k[:, 2]
        uniq, inv, cnt = np.unique(flat, return_inverse=True, return_counts=True)
        m = len(uniq)
        rows['key'].append(uniq)
        rows['n'].append(cnt.astype(np.int32))
        rows['xyz'].append(np.stack([np.bincount(inv, Xk[:, c], m) for c in range(3)], 1))
        rows['rgb'].append(np.stack([np.bincount(inv, col[:, c], m) for c in range(3)], 1).astype(np.float32))
        rows['t'].append(np.full(m, times[i], np.float32))
        fused += len(Xk)
        if i % 50 == 0:
            print(f'frame {i}/{len(frames)}: kept {keep.sum()} of {len(X)} valid pixels', flush=True)
    ratio = np.array(ratio)
    print(f'kept share of valid pixels per frame: median {np.median(ratio):.2f}, p10 {np.percentile(ratio, 10):.2f}, '
          f'frames under 30%: {int((ratio < 0.3).sum())}', flush=True)

    # 4. voxel merge: one point per voxel, mean position, colour and time; each row
    # is one (voxel, frame), so a voxel's row count is the number of frames that saw it
    key = np.concatenate(rows['key'])
    uniq, inv, views = np.unique(key, return_inverse=True, return_counts=True)
    del key
    n = len(uniq)
    cnt = np.bincount(inv, np.concatenate(rows['n']).astype(np.float64), n)
    total = lambda part: np.stack([np.bincount(inv, part[:, c], n) for c in range(part.shape[1])], 1)
    xyz = total(np.concatenate(rows['xyz'])) / cnt[:, None]
    rgb = total(np.concatenate(rows['rgb']).astype(np.float64)) / cnt[:, None]
    t = np.bincount(inv, np.concatenate(rows['t']).astype(np.float64), n) / views
    keep = views >= a.min_views
    out = dict(xyz=xyz[keep].astype(np.float32), rgb=np.clip(rgb[keep], 0, 255).astype(np.uint8),
               t=t[keep].astype(np.float32), views=views[keep].astype(np.int32))
    a.out.parent.mkdir(parents=True, exist_ok=True)
    np.savez_compressed(a.out, **out)
    print(f'{fused} fused points -> {n} voxels -> {keep.sum()} seen from >= {a.min_views} frames '
          f'(voxel {voxel:.4f} model units); wrote {a.out}')

if __name__ == '__main__':
    sys.exit(main())

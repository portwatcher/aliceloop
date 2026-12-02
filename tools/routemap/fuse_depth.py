"""Fuse per-frame depth maps into a dense, cleaned point cloud for a route map.

The map's own points are the matched keypoints, so its platforms and passages
show as sparse clumps on the Map page. This optional stage back-projects the
VGGT-Omega depth of every frame with the map's poses (lightmap.py) and keeps
only what several views agree on:

1. Each frame's depth is already in the map's units by its window's scale in
   the chain. The scales are refined jointly, so that overlapping frames agree
   on depth, with the chain's scales as a prior: a window's depth scale
   otherwise drifts by a few percent across a fast turn.
2. Pixels are dropped inside the HUD and actor boxes, at low depth confidence,
   and at depth discontinuities (flying pixels between objects).
3. Each remaining point is projected into its neighbours: the nearest frames
   in time and the frames that share most tracks with it (the right views
   across a fast turn). It is kept when at least min_agree of them see a
   surface at that depth and fewer than free_ratio of that many see straight
   through it. Floaters such as bubbles, fish and light shafts in the free
   space the camera moved through are seen through by most views and go; one
   noisy view (a splash, the water surface) no longer vetoes a good point.
4. The points are merged on a voxel grid, keeping voxels seen from at least
   min_views frames, with the mean colour of the frames.

fuse() returns xyz (the chain's frame), rgb, t (mean frame time) and views.

Requirements: numpy, Pillow.
"""
import numpy as np
from PIL import Image

OPTIONS = dict(tolerance=0.03,      # relative depth agreement between views
               near=3,              # neighbours on each side in time
               covisible=4,         # extra neighbours sharing most tracks
               min_agree=2,
               free_ratio=0.5,      # a point goes when see-through views reach this share of agreeing views
               scale_iters=3,       # joint depth-scale refinement rounds (0: off)
               scale_prior=0.3,     # weight of the chain's scale in the refinement
               voxel=1 / 2500,      # voxel edge as a share of the route extent
               min_views=2)


class View:
    """One frame at its depth map's resolution: pose, intrinsics, depth, validity."""

    def __init__(self, frame, image_wh, boxes):
        self.name, self.t = frame.name, frame.t
        self.R, self.tv = frame.R, -frame.R @ frame.C
        self.h, self.w = frame.depth.shape
        K, k = frame.K, frame.stride                # grid pixel i is model pixel i * stride
        self.fx, self.fy = K[0, 0] / k, K[1, 1] / k
        self.cx, self.cy = K[0, 2] / k, K[1, 2] / k
        self.depth = frame.depth.astype(np.float32)
        valid = frame.valid.copy()
        for x, y, bw, bh in boxes:      # image pixels to the depth grid
            x0, x1 = int(np.floor(x * self.w / image_wh[0])), int(np.ceil((x + bw) * self.w / image_wh[0]))
            y0, y1 = int(np.floor(y * self.h / image_wh[1])), int(np.ceil((y + bh) * self.h / image_wh[1]))
            valid[max(y0, 0):y1, max(x0, 0):x1] = False
        self.valid = valid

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
    """Projected depth of X in view g and g's own depth there (NaN where g has none)."""
    u, v, zp = g.project(X)
    with np.errstate(invalid='ignore'):
        ui, vi = np.round(np.nan_to_num(u, nan=-1, posinf=-1, neginf=-1)).astype(np.int64), \
                 np.round(np.nan_to_num(v, nan=-1, posinf=-1, neginf=-1)).astype(np.int64)
    inb = (zp > 0) & (ui >= 0) & (ui < g.w) & (vi >= 0) & (vi < g.h)
    obs = np.full(len(X), np.nan, np.float32)
    obs[inb] = np.where(g.valid[vi[inb], ui[inb]], g.depth[vi[inb], ui[inb]], np.nan)
    return zp, obs


def neighbours(n, tracks_of, near, covisible):
    """For each view: its time neighbours, then the views sharing most tracks
    with it. tracks_of[i] is the set of track ids view i observes."""
    out = []
    for i in range(n):
        nb = [i + o for o in range(-near, near + 1) if o and 0 <= i + o < n]
        rank = sorted((j for j in range(n) if j != i and j not in nb), key=lambda j: -len(tracks_of[i] & tracks_of[j]))
        out.append(nb + [j for j in rank[:covisible] if tracks_of[i] & tracks_of[j]])
    return out


def refine_scales(views, nbrs, iters, prior, rng, log):
    """Solve log-scale corrections c so that c_i - c_j matches each overlapping pair's depth ratio."""
    n = len(views)
    for it in range(iters):
        rows, rhs, w = [], [], []
        for i, f in enumerate(views):
            idx = np.flatnonzero(f.valid)
            if len(idx) == 0:
                continue
            pick = np.zeros(f.valid.size, bool)
            pick[rng.choice(idx, min(3000, len(idx)), replace=False)] = True
            X = backproject(f, pick.reshape(f.valid.shape))
            for j in nbrs[i]:
                zp, obs = observe(X, views[j])
                with np.errstate(divide='ignore', invalid='ignore'):
                    r = np.log(zp / obs)
                r = r[np.isfinite(r) & (np.abs(r) < 0.15)]
                if len(r) >= 100:
                    rows.append((i, j)); rhs.append(float(np.median(r))); w.append(np.sqrt(len(r)))
        if not rows:
            return
        A = np.zeros((len(rows) + n, n)); b = np.zeros(len(rows) + n); W = np.zeros(len(rows) + n)
        for k, ((i, j), m, wk) in enumerate(zip(rows, rhs, w)):
            A[k, i], A[k, j], b[k], W[k] = 1, -1, -m, wk
        A[len(rows):, :] = np.eye(n); W[len(rows):] = prior * np.median(w)  # stay near the chain's scales
        c, *_ = np.linalg.lstsq(A * W[:, None], b * W, rcond=None)
        for f, ci in zip(views, c):
            f.depth = f.depth * np.exp(ci)
        log(f'scale refinement {it + 1}: {len(rows)} pairs, median |pair log ratio| before '
            f'{np.median(np.abs(rhs)):.4f}, correction range {c.min():+.3f}..{c.max():+.3f}')


def fuse(frames, tracks_of, images, image_wh, boxes, log, **options):
    """frames: lightmap.Frame list in time order; tracks_of: per frame, the
    set of track ids it observes; images: the root the frame names are under."""
    o = dict(OPTIONS)
    unknown = set(options) - set(o)
    if unknown:
        raise ValueError(f'dense: unknown options {sorted(unknown)}; known: {sorted(o)}')
    o.update(options)
    views = [View(f, image_wh, boxes) for f in frames]
    nbrs = neighbours(len(views), tracks_of, int(o['near']), int(o['covisible']))
    if o['scale_iters']:
        refine_scales(views, nbrs, int(o['scale_iters']), o['scale_prior'], np.random.default_rng(0), log)

    # back-project, check against neighbouring views, accumulate on voxels. Each view is
    # reduced to one row per voxel it touches (sums and counts), so memory follows the
    # voxels, not the tens of millions of pixels.
    C = np.array([-f.R.T @ f.tv for f in views])
    extent = np.linalg.norm(C.max(0) - C.min(0))
    voxel = extent * o['voxel']
    origin = C.min(0) - 2 * extent
    dims = np.ceil((C.max(0) + 2 * extent - origin) / voxel).astype(np.int64) + 1
    rows = {k: [] for k in ('key', 'n', 'xyz', 'rgb', 't')}
    ratio, fused = [], 0
    for i, f in enumerate(views):
        sel = f.valid
        X = backproject(f, sel)
        agree, free = np.zeros(len(X), np.int32), np.zeros(len(X), np.int32)
        for j in nbrs[i]:
            zp, obs = observe(X, views[j])
            seen = np.isfinite(obs)
            rel = (zp - obs) / np.where(seen, obs, 1)
            agree += seen & (np.abs(rel) < o['tolerance'])
            free += seen & (rel < -o['tolerance'])
        keep = (agree >= o['min_agree']) & (free < o['free_ratio'] * agree)
        k = np.floor((X - origin) / voxel).astype(np.int64)
        keep &= np.all((k >= 0) & (k < dims), axis=1)
        ratio.append(keep.mean() if len(keep) else 0.0)
        if not keep.any():
            continue
        img = Image.open(images / f.name).convert('RGB').resize((f.w, f.h), Image.BOX)
        col = np.asarray(img)[sel][keep].astype(np.float64)
        k, Xk = k[keep], X[keep]
        flat = (k[:, 0] * dims[1] + k[:, 1]) * dims[2] + k[:, 2]
        uniq, inv, cnt = np.unique(flat, return_inverse=True, return_counts=True)
        m = len(uniq)
        rows['key'].append(uniq)
        rows['n'].append(cnt.astype(np.int32))
        rows['xyz'].append(np.stack([np.bincount(inv, Xk[:, c], m) for c in range(3)], 1))
        rows['rgb'].append(np.stack([np.bincount(inv, col[:, c], m) for c in range(3)], 1).astype(np.float32))
        rows['t'].append(np.full(m, f.t, np.float32))
        fused += len(Xk)
        if i % 50 == 0:
            log(f'frame {i}/{len(views)}: kept {int(keep.sum())} of {len(X)} valid pixels')
    if not rows['key']:
        raise RuntimeError('dense: no pixel was confirmed by a neighbouring view')
    ratio = np.array(ratio)
    log(f'kept share of valid pixels per frame: median {np.median(ratio):.2f}, p10 {np.percentile(ratio, 10):.2f}, '
        f'frames under 30%: {int((ratio < 0.3).sum())}')

    # voxel merge: one point per voxel, mean position, colour and time; each row is one
    # (voxel, frame), so a voxel's row count is the number of frames that saw it
    key = np.concatenate(rows['key'])
    uniq, inv, nviews = np.unique(key, return_inverse=True, return_counts=True)
    n = len(uniq)
    cnt = np.bincount(inv, np.concatenate(rows['n']).astype(np.float64), n)
    total = lambda part: np.stack([np.bincount(inv, part[:, c], n) for c in range(part.shape[1])], 1)
    xyz = total(np.concatenate(rows['xyz'])) / cnt[:, None]
    rgb = total(np.concatenate(rows['rgb']).astype(np.float64)) / cnt[:, None]
    t = np.bincount(inv, np.concatenate(rows['t']).astype(np.float64), n) / nviews
    keep = nviews >= o['min_views']
    log(f'{fused} fused points -> {n} voxels -> {int(keep.sum())} seen from >= {o["min_views"]} frames '
        f'(voxel {voxel:.4f} map units)')
    return dict(xyz=xyz[keep].astype(np.float32), rgb=np.clip(rgb[keep], 0, 255).astype(np.uint8),
                t=t[keep].astype(np.float32), views=nviews[keep].astype(np.int32))

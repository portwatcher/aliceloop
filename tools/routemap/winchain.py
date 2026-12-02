"""VGGT-Omega windows and their chain into one frame (lightmap.py uses it).

The model runs on overlapping windows, each with its own world and scale.
Two consecutive windows share frames, and for a shared frame both hold a
pose and a depth map of the same picture. A pixel of a shared frame lifted
by its depth in each window is one scene point in two worlds, so the
frames shared by a link give thousands of corresponding 3D points, and one
similarity (Sim(3): scale, rotation, translation) takes the later window's
world to the earlier one's. It is estimated robustly: RANSAC over minimal
samples, then least squares (Umeyama) on the points that agree within
link_tolerance of their depth, twice. A shared frame whose pose or depth
one window got wrong (a splash, a flash) puts its points elsewhere, so they
fall out as outliers instead of turning the whole chain, which an average of
per-frame rotations did (4.9 degrees for one bad frame of five, with every
later window turned with it). When the shared frames have too little
confident depth, the link falls back to the cameras alone: a robust
rotation mean, the scale from the distances between the camera centres (or
the depth ratio when the camera barely moved) and the median translation.

Each link reports what its shared frames measured: per frame the rotation
residual (the angle between the link's rotation and that frame's two
poses), the share of its points that agree, and the frames that disagree
(outliers), which lightmap.frames does not blend.

Why no pose graph over the windows: with window_overlap below half the
window (10 of 40 by default) only consecutive windows share frames, so the
windows form a chain without loops, and a pose graph without loops is the
chain. A route that comes back to a place it passed could close a loop, but
the runtime matches a live frame against keyframes near one another, which
the chain keeps consistent, and the service tells two passes apart by route
time instead of needing them to coincide (pkg/map3d/server.py).
"""
import glob
import pathlib

import numpy as np


class ChainError(RuntimeError):
    pass


class Window:
    """One VGGT-Omega window file (stage_vggt.py)."""

    def __init__(self, path):
        z = np.load(path)
        self.path = pathlib.Path(path)
        self.names = [str(n) for n in z['names']]
        self.t = z['t'].astype(np.float64)
        ext = z['extrinsic'].astype(np.float64)
        self.R, self.tv = ext[:, :, :3], ext[:, :, 3]          # camera from window world, OpenCV axes
        self.K = z['intrinsic'].astype(np.float64)             # for the model's image, image_hw
        self.depth = z['depth'].astype(np.float32)             # z-depth, at every stride-th pixel of the model's image
        self.conf = z['depth_conf'].astype(np.float32)
        self.hw = tuple(int(x) for x in z['image_hw'])
        self.stride = int(z['depth_stride']) if 'depth_stride' in z.files else max(1, round(self.hw[1] / self.depth.shape[2]))

    def centre(self, i):
        return -self.R[i].T @ self.tv[i]

    def lift(self, i, sel):
        """The depth-grid cells sel (flat indices) of frame i as points in the window's world, and their depth."""
        dh, dw = self.depth.shape[1:]
        gy, gx = np.divmod(sel, dw)
        u, v = gx * self.stride, gy * self.stride
        z = self.depth[i].reshape(-1)[sel].astype(np.float64)
        K = self.K[i]
        cam = np.stack([(u - K[0, 2]) / K[0, 0] * z, (v - K[1, 2]) / K[1, 1] * z, z], 1)
        return cam @ self.R[i] + self.centre(i), z


def load_windows(directory):
    paths = sorted(glob.glob(str(pathlib.Path(directory) / 'win*.npz')))
    if not paths:
        raise ChainError(f'no VGGT-Omega windows in {directory}')
    return [Window(p) for p in paths]


def rot_mean(Rs, weights=None):
    """The rotation closest to a set of rotations (chordal mean), optionally weighted."""
    w = np.ones(len(Rs)) if weights is None else np.asarray(weights, np.float64)
    u, _, vt = np.linalg.svd(np.einsum('n,nij->ij', w, np.asarray(Rs)))
    return u @ np.diag([1, 1, np.linalg.det(u @ vt)]) @ vt


def rot_deg(a, b):
    return float(np.degrees(np.arccos(np.clip((np.trace(a.T @ b) - 1) / 2, -1, 1))))


def robust_rot_mean(Rs, iters=10, floor_deg=0.5):
    """A rotation mean that one far-off rotation does not pull (iteratively
    reweighted towards the geodesic median)."""
    R = rot_mean(Rs)
    for _ in range(iters):
        res = np.array([rot_deg(R, r) for r in Rs])
        R = rot_mean(Rs, 1 / np.maximum(res, floor_deg))
    return R


def umeyama(src, dst, weights=None):
    """The similarity (s, R, t) with dst ~ s R src + t (weighted least squares)."""
    w = np.ones(len(src)) if weights is None else np.asarray(weights, np.float64)
    w = w / w.sum()
    mu_s, mu_d = w @ src, w @ dst
    cs, cd = src - mu_s, dst - mu_d
    u, d, vt = np.linalg.svd((cd * w[:, None]).T @ cs)
    sg = np.diag([1, 1, np.sign(np.linalg.det(u @ vt)) or 1.0])
    R = u @ sg @ vt
    var = float(w @ (cs ** 2).sum(1))
    s = float(np.trace(np.diag(d) @ sg) / var) if var > 0 else 1.0
    return s, R, mu_d - s * R @ mu_s


def shared_points(a, b, ia, ib, per_frame, rng):
    """Pixels of the shared frames with confident depth in both windows,
    lifted in each: points in a's world, in b's, a's depth, the frame of
    each, and per frame the median depth ratio a/b."""
    Pa, Pb, za, fid, ratios = [], [], [], [], []
    for k, (x, y) in enumerate(zip(ia, ib)):
        if a.depth[x].shape != b.depth[y].shape or a.stride != b.stride:
            ratios.append(np.nan)
            continue
        ok = ((a.depth[x] > 0) & (b.depth[y] > 0) & (a.conf[x] >= np.median(a.conf[x]))
              & (b.conf[y] >= np.median(b.conf[y]))).reshape(-1)
        sel = np.flatnonzero(ok)
        if not len(sel):
            ratios.append(np.nan)
            continue
        ratios.append(float(np.median(a.depth[x].reshape(-1)[sel] / b.depth[y].reshape(-1)[sel])))
        if len(sel) > per_frame:
            sel = np.sort(rng.choice(sel, per_frame, replace=False))
        pa, da = a.lift(x, sel)
        pb, _ = b.lift(y, sel)
        Pa.append(pa); Pb.append(pb); za.append(da); fid.append(np.full(len(sel), k))
    if not Pa:
        return None, np.array(ratios)
    return (np.concatenate(Pa), np.concatenate(Pb), np.concatenate(za), np.concatenate(fid)), np.array(ratios)


def ransac_sim3(Pa, Pb, za, tol, rng, iters=300):
    """Sim(3) b -> a over corresponding points, with inliers within tol of a's depth."""
    n = len(Pa)
    best, best_count = None, -1
    for _ in range(iters):
        S = rng.choice(n, 4, replace=False)
        s, R, t = umeyama(Pb[S], Pa[S])
        if not np.isfinite(s) or s <= 0:
            continue
        inl = np.linalg.norm(s * Pb @ R.T + t - Pa, axis=1) <= tol * za
        c = int(inl.sum())
        if c > best_count:
            best, best_count = inl, c
    if best is None or best_count < 4:
        return None
    inl = best
    for _ in range(3):                  # least squares on the inliers, which then change a little
        s, R, t = umeyama(Pb[inl], Pa[inl])
        res = np.linalg.norm(s * Pb @ R.T + t - Pa, axis=1) / za
        new = res <= tol
        if new.sum() < 4:
            break
        inl = new
    return s, R, t, inl, res


def link(a, b, ia, ib, tol=0.05, per_frame=400, min_points=200, seed=0):
    """The similarity taking b's world to a's, x_a = s R x_b + t, and what it measured."""
    rng = np.random.default_rng(seed)
    pts, ratios = shared_points(a, b, ia, ib, per_frame, rng)
    Ra_b = np.array([a.R[x].T @ b.R[y] for x, y in zip(ia, ib)])     # each shared frame's own b -> a rotation
    Ca, Cb = np.array([a.centre(x) for x in ia]), np.array([b.centre(y) for y in ib])
    sim, method, frame_share, point_res = None, 'poses', np.full(len(ia), np.nan), np.nan
    if pts is not None and len(pts[0]) >= min_points:
        Pa, Pb, za, fid = pts
        est = ransac_sim3(Pa, Pb, za, tol, rng)
        if est is not None and est[3].mean() >= 0.3:
            s, R, t, inl, res = est
            frame_share = np.array([inl[fid == k].mean() if (fid == k).any() else np.nan for k in range(len(ia))])
            # the camera centres of the frames that agree are corresponding points too, at the far
            # end of a lever from the scene: with half the weight they tie the rotation to the
            # translation, which points on far surfaces alone leave loose
            agree = frame_share >= 0.5
            if agree.any():
                w = np.concatenate([np.ones(int(inl.sum())), np.full(int(agree.sum()), inl.sum() / agree.sum())])
                s, R, t = umeyama(np.concatenate([Pb[inl], Cb[agree]]), np.concatenate([Pa[inl], Ca[agree]]), w)
                res = np.linalg.norm(s * Pb @ R.T + t - Pa, axis=1) / za
                inl = res <= tol
                frame_share = np.array([inl[fid == k].mean() if (fid == k).any() else np.nan for k in range(len(ia))])
            sim, method = (s, R, t), 'depth'
            point_res = float(np.median(res[inl])) if inl.any() else np.nan
    if sim is None:
        if not np.isfinite(ratios).any() and len(ia) < 2:
            raise ChainError(f'{b.path.name}: neither depth nor cameras tie it to {a.path.name}')
        R = robust_rot_mean(Ra_b)
        s = _centre_scale(Ca, Cb)
        if s is None:
            if not np.isfinite(ratios).any():
                raise ChainError(f'{b.path.name}: no confident depth on the frames shared with {a.path.name}, '
                                 'and the camera barely moved')
            s = float(np.nanmedian(ratios))
        t = np.median(Ca - s * Cb @ R.T, 0)
        sim = (s, R, t)
    s, R, t = sim
    rot_res = np.array([rot_deg(R, r) for r in Ra_b])
    extent = float(np.linalg.norm(Ca.max(0) - Ca.min(0)))
    centre_res = np.linalg.norm(s * Cb @ R.T + t - Ca, axis=1)
    # a frame disagrees when most of its points do not fit the link, or (without depth) its rotation is far off
    out = (frame_share < 0.5) if method == 'depth' else (rot_res > max(3 * np.median(rot_res), 2.0))
    good = ~out
    logr = np.log(ratios[good & np.isfinite(ratios)]) if np.isfinite(ratios[good]).any() else np.zeros(1)
    info = dict(shared=len(ia), method=method, scale=round(float(s), 4),
                scale_spread=round(float(np.std(logr)), 4),
                rotation_residual=round(float(np.median(rot_res[good])), 2) if good.any() else None,
                rotation_residual_max=round(float(np.max(rot_res[good])), 2) if good.any() else None,
                translation_residual=round(float(np.median(centre_res[good]) / extent), 4) if extent > 0 and good.any() else 0.0,
                point_residual=None if not np.isfinite(point_res) else round(point_res, 4),
                inlier_share=None if method != 'depth' else round(float(np.nanmean(frame_share)), 3),
                outliers=[b.names[ib[k]] for k in np.flatnonzero(out)])
    return sim, info


def _centre_scale(Ca, Cb, min_share=0.02):
    """The scale from the distances between the shared frames' camera centres,
    when the camera moved enough (a share of a's depth-free extent) to tell."""
    i, j = np.triu_indices(len(Ca), 1)
    da, db = np.linalg.norm(Ca[i] - Ca[j], axis=1), np.linalg.norm(Cb[i] - Cb[j], axis=1)
    if not len(da) or db.max() <= 0:
        return None
    use = db > max(min_share * db.max(), 1e-9)
    if use.sum() < 3 or da.max() <= 0:
        return None
    return float(np.median(da[use] / db[use]))


def chain(windows, min_shared=5, tol=0.05):
    """Similarities (s, R, t) taking each window's world to the first one's,
    x_0 = s R x_k + t, and what each link between two windows measured."""
    sims, links = [(1.0, np.eye(3), np.zeros(3))], []
    for k in range(1, len(windows)):
        a, b = windows[k - 1], windows[k]
        shared = [n for n in b.names if n in a.names]
        if len(shared) < min_shared:
            raise ChainError(f'{b.path.name} shares {len(shared)} frames with {a.path.name} (at least {min_shared})')
        ia, ib = [a.names.index(n) for n in shared], [b.names.index(n) for n in shared]
        (s, Rm, t), info = link(a, b, ia, ib, tol)
        links.append(dict(window=k, **info))
        s0, R0, t0 = sims[-1]
        sims.append((s0 * s, R0 @ Rm, s0 * (R0 @ t) + t0))
    return sims, links

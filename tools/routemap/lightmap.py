"""The light route map's geometry: VGGT-Omega windows chained into one frame,
and tracks of matched keypoints triangulated into points.

A route map needs three things from a walkthrough video (docs/routemap.md):
the author's camera along the route, 3D positions for the keypoints a live
frame is matched against, and one frame for both. VGGT-Omega gives a pose
and a depth map per frame, so no incremental reconstruction, bundle
adjustment or model merging is needed:

- Windows. The model runs on overlapping windows, each with its own world
  and scale. Two consecutive windows share frames, and pixels of a shared
  frame lifted by its depth in each window are one point in two worlds: a
  robust similarity over those points chains the windows (winchain.py).
  A frame both windows hold takes a blend of its two poses, weighted by how
  centrally it sits in each, so the seam between windows is continuous.
- Tracks. Keypoints matched between frames near in time are the same point
  when the two cameras' poses agree: the one lies on the other's epipolar
  line, or their depth lifts land on each other (verify). Where the camera
  barely moved for the depth it sees, epipolar lines say nothing and the
  rotation between the cameras must carry the one keypoint onto the other.
  That drops what moves against the scene and most wrong matches. Matches
  joined across frames are a track.
- Points. A keypoint's position is triangulated from the rays of its
  track's keypoints near it in time and the cameras' poses (points): the
  depth is not needed where the camera moved, and that is where depth is
  least reliable, on thin things in front of a far background and at edges.
  Where the camera stood, or only turned, the rays do not cross and the
  keypoint takes the mean of those keypoints' depth lifts instead (lift).
  The cameras are not adjusted, so a track seconds long does not have one
  position to the pixel; each keypoint's is right for the frames near its
  own, which are the ones a live frame is matched against together. A
  keypoint that reprojects far from its position leaves the track; one no
  other frame confirms is left out.

Measured on the Clione front section (docs/video-route.md 13.13): frames of
another video localize in such a map as often, and as steadily, as in the
bundle-adjusted COLMAP map, with a pose error threshold twice as wide.

Everything here is numpy; the models run in the stages that call it.
"""
import numpy as np

from winchain import ChainError, Window, chain, load_windows, rot_deg, rot_mean, umeyama  # noqa: F401  (lightmap's API)


class Frame:
    """A frame of the map: its camera in the chain's frame and its depth."""

    def __init__(self, name, t, window, R, C, K, depth, valid, hw, stride=1):
        self.name, self.t, self.window = name, t, window
        self.R, self.C, self.K = R, C, K                # camera from map; centre; intrinsics for hw
        self.depth, self.valid, self.hw, self.stride = depth, valid, hw, stride
        self._near = None

    @property
    def near_depth(self):
        """A near depth of what the frame sees (the 25th percentile of its
        valid depth), NaN without any: how far a point is that moves most
        in the picture when the camera moves."""
        if self._near is None:
            d = self.depth[self.valid]
            self._near = float(np.percentile(d, 25)) if d.size else float('nan')
        return self._near

    @property
    def view(self):
        return self.R.T @ np.array([0.0, 0.0, 1.0])

    @property
    def up(self):
        return self.R.T @ np.array([0.0, -1.0, 0.0])

    def hfov(self):
        return float(np.degrees(2 * np.arctan(self.hw[1] / 2 / self.K[0, 0])))

    def image_K(self, image_wh):
        """The intrinsics in image pixels (centres at integers)."""
        h, w = self.hw
        sx, sy = image_wh[0] / w, image_wh[1] / h
        K = self.K
        return np.array([[K[0, 0] * sx, 0, (K[0, 2] + 0.5) * sx - 0.5], [0, K[1, 1] * sy, (K[1, 2] + 0.5) * sy - 0.5], [0, 0, 1]])

    def _model_px(self, kp, image_wh):
        """Image pixels (centres at integers) to the model image's pixels."""
        h, w = self.hw
        return (kp[:, 0] + 0.5) * w / image_wh[0] - 0.5, (kp[:, 1] + 0.5) * h / image_wh[1] - 0.5

    def lift(self, kp, image_wh):
        """Keypoints (image pixels) to map positions, their validity and depth."""
        u, v = self._model_px(np.asarray(kp, np.float64), image_wh)
        dh, dw = self.depth.shape
        x, y = u / self.stride, v / self.stride                # the depth grid holds every stride-th model pixel
        x0, y0 = np.clip(np.floor(x).astype(int), 0, dw - 2), np.clip(np.floor(y).astype(int), 0, dh - 2)
        ax, ay = np.clip(x - x0, 0, 1), np.clip(y - y0, 0, 1)
        d, ok = self.depth, self.valid
        z = d[y0, x0] * (1 - ax) * (1 - ay) + d[y0, x0 + 1] * ax * (1 - ay) + d[y0 + 1, x0] * (1 - ax) * ay + d[y0 + 1, x0 + 1] * ax * ay
        good = ok[y0, x0] & ok[y0, x0 + 1] & ok[y0 + 1, x0] & ok[y0 + 1, x0 + 1]
        good &= (x >= -0.5) & (x <= dw - 0.5) & (y >= -0.5) & (y <= dh - 0.5)      # inside the picture
        K = self.K
        cam = np.stack([(u - K[0, 2]) / K[0, 0] * z, (v - K[1, 2]) / K[1, 1] * z, z], 1)
        return cam @ self.R + self.C, good, z

    def project(self, X, image_wh):
        """Map positions to image pixels and their depth in this camera."""
        cam = (np.asarray(X, np.float64) - self.C) @ self.R.T
        z = cam[:, 2]
        safe = np.where(np.abs(z) > 1e-12, z, 1e-12)
        K, (h, w) = self.K, self.hw
        u, v = K[0, 0] * cam[:, 0] / safe + K[0, 2], K[1, 1] * cam[:, 1] / safe + K[1, 2]
        return np.stack([(u + 0.5) * image_wh[0] / w - 0.5, (v + 0.5) * image_wh[1] / h - 0.5], 1), z


def frames(windows, sims, conf_quantile=0.25, max_grad=0.06, links=()):
    """Every frame once, in the chain's frame. A frame in one window takes
    that window's camera; one in two (the overlap) a blend of both, each
    weighted by how centrally the frame sits in its window (rotations by a
    weighted chordal mean, centres linearly), so the poses do not step at
    the seam. A frame a link found the two windows disagree on is not
    blended. Depth and intrinsics come from the window where the frame sits
    most centrally; depth is invalid below the frame's conf_quantile of
    confidence and where log depth changes by more than max_grad a pixel
    of the model's image (the depth grid holds every stride-th one)."""
    disagree = {n for l in links for n in l.get('outliers', [])}
    seen = {}
    for k, w in enumerate(windows):
        s, Rk, tk = sims[k]
        n = len(w.names)
        for i, name in enumerate(w.names):
            weight = min(i, n - 1 - i) + 1
            seen.setdefault(name, []).append((weight, k, i, w.R[i] @ Rk.T, s * (Rk @ w.centre(i)) + tk))
    out = {}
    for name, occ in seen.items():
        if name in disagree and len(occ) > 1:
            # the windows disagree on this frame: take it from the one where it turns least
            # against its neighbours, the other one got it wrong
            occ = [min(occ, key=lambda o: _kink(windows[o[1]], o[2]))]
        weight, k, i, R, C = max(occ, key=lambda o: o[0])     # the most central; the earlier window on a tie
        if len(occ) > 1:
            wts = np.array([o[0] for o in occ], np.float64)
            R = rot_mean(np.array([o[3] for o in occ]), wts)
            C = (wts[:, None] * np.array([o[4] for o in occ])).sum(0) / wts.sum()
        w = windows[k]
        s = sims[k][0]
        d = w.depth[i]
        gy, gx = np.gradient(np.log(np.maximum(d, 1e-6)))
        valid = (d > 0) & (w.conf[i] >= np.quantile(w.conf[i], conf_quantile)) & (np.hypot(gx, gy) / w.stride < max_grad)
        out[name] = Frame(name, float(w.t[i]), k, R, C, w.K[i], d * s, valid, w.hw, w.stride)
    return dict(sorted(out.items(), key=lambda kv: kv[1].t))


def _kink(w, i):
    """How far frame i of window w turns from the mean of the frames beside it (degrees)."""
    nb = [j for j in (i - 1, i + 1) if 0 <= j < len(w.names)]
    return rot_deg(w.R[i], rot_mean(w.R[nb])) if nb else 0.0


def near_pairs(n, frames):
    """Pairs (i, j) of the n frames, in time order, at most `frames` apart.
    Keyframes are spaced by how far the scene moved, so frames near in order
    are the ones that see the same things; across a dropped menu the pair
    still joins the two sides."""
    return [(i, j) for i in range(n) for j in range(i + 1, min(n, i + frames + 1))]


def epipolar(fa, fb, kpa, kpb, image_wh):
    """How far, in image pixels, each kpb lies from the epipolar line of its
    kpa under the two frames' poses, and each kpa from its kpb's: the larger."""
    Ka, Kb = fa.image_K(image_wh), fb.image_K(image_wh)
    R, t = fb.R @ fa.R.T, fb.R @ (fa.C - fb.C)                 # camera b from camera a
    E = np.array([[0, -t[2], t[1]], [t[2], 0, -t[0]], [-t[1], t[0], 0]]) @ R
    F = np.linalg.inv(Kb).T @ E @ np.linalg.inv(Ka)
    ha = np.concatenate([kpa, np.ones((len(kpa), 1))], 1)
    hb = np.concatenate([kpb, np.ones((len(kpb), 1))], 1)
    lb, la = ha @ F.T, hb @ F
    num = np.abs((hb * lb).sum(1))
    with np.errstate(divide='ignore', invalid='ignore'):
        d = np.maximum(num / np.hypot(lb[:, 0], lb[:, 1]), num / np.hypot(la[:, 0], la[:, 1]))
    return np.where(np.isfinite(d), d, np.inf)


def rotation_error(fa, fb, kpa, kpb, image_wh):
    """How far, in image pixels, each kpb lies from where the rotation
    between the two cameras alone carries its kpa (the homography of a pure
    rotation), and each kpa from its kpb's: the larger."""
    Ka, Kb = fa.image_K(image_wh), fb.image_K(image_wh)
    H = Kb @ fb.R @ fa.R.T @ np.linalg.inv(Ka)
    Hi = np.linalg.inv(H)

    def carry(M, p):
        q = np.concatenate([p, np.ones((len(p), 1))], 1) @ M.T
        with np.errstate(divide='ignore', invalid='ignore'):
            return q[:, :2] / q[:, 2:3], q[:, 2]

    pb, zb = carry(H, kpa)
    pa, za = carry(Hi, kpb)
    d = np.maximum(np.linalg.norm(pb - kpb, axis=1), np.linalg.norm(pa - kpa, axis=1))
    return np.where(np.isfinite(d) & (zb > 0) & (za > 0), d, np.inf)


def parallax_px(fa, fb, image_wh):
    """How far, in image pixels, the cameras' translation moves a point at
    the frames' near depth: below the verification limit the epipolar lines
    are noise (they all but pass through every pixel), and the rotation decides."""
    f = 0.5 * (fa.image_K(image_wh)[0, 0] + fb.image_K(image_wh)[0, 0])
    base = float(np.linalg.norm(fa.C - fb.C))
    near = np.nanmin([fa.near_depth, fb.near_depth])
    if base == 0:
        return 0.0
    return f * base / near if np.isfinite(near) and near > 0 else float('inf')


def verify(fa, fb, kpa, kpb, lift_a, lift_b, image_wh, max_px):
    """Which matched keypoints (kpa[i] with kpb[i]) are one point of the
    scene: a valid depth lift of each lands within max_px of its partner in
    the other frame, or, where the camera moved, the pair lies within max_px
    of each other's epipolar lines, or, where it barely moved for the depth
    it sees (parallax_px under max_px), the rotation between the cameras
    carries each within max_px of the other. lift_x is (positions, valid)."""
    (Xa, oka), (Xb, okb) = lift_a, lift_b
    pb, zb = fb.project(Xa, image_wh)
    pa, za = fa.project(Xb, image_wh)
    ea = np.where(oka, np.where(zb > 0, np.linalg.norm(pb - kpb, axis=1), np.inf), 0.0)
    eb = np.where(okb, np.where(za > 0, np.linalg.norm(pa - kpa, axis=1), np.inf), 0.0)
    lifted = (oka | okb) & (ea <= max_px) & (eb <= max_px)
    if parallax_px(fa, fb, image_wh) < max_px:
        return lifted | (rotation_error(fa, fb, kpa, kpb, image_wh) <= max_px)
    return lifted | (epipolar(fa, fb, kpa, kpb, image_wh) <= max_px)


class Tracks:
    """Tracks of keypoints (numbered globally) joined by verified matches.

    A track holds at most one keypoint of an image: a match that would join
    two tracks sharing an image is refused. Without that, the few wrong
    matches that pass the check (anything along an epipolar line does) chain
    different points into one track, and a track can keep only one keypoint
    per image. Join the most reliable matches first (frames nearest in
    time): later ones that contradict them are the ones refused.
    """

    def __init__(self, image_of):
        self.image_of = [int(i) for i in image_of]
        self.parent = list(range(len(self.image_of)))
        self.images = {}                 # root -> the images of a track with more than one keypoint
        self.refused = 0

    def find(self, x):
        p = self.parent
        root = x
        while p[root] != root:
            root = p[root]
        while p[x] != root:
            p[x], x = root, p[x]
        return root

    def join(self, a, b):
        img, images, parent = self.image_of, self.images, self.parent
        for x, y in zip(a.tolist(), b.tolist()):
            rx, ry = self.find(x), self.find(y)
            if rx == ry:
                continue
            sx, sy = images.get(rx) or {img[rx]}, images.get(ry) or {img[ry]}
            if len(sx) < len(sy):
                rx, ry, sx, sy = ry, rx, sy, sx
            if not sx.isdisjoint(sy):
                self.refused += 1
                continue
            sx |= sy
            parent[ry] = rx
            images[rx] = sx
            images.pop(ry, None)

    def labels(self):
        return np.array([self.find(i) for i in range(len(self.parent))], np.int64)


def cameras(frame_list, image_wh):
    """The frames' cameras as arrays, in image pixels: R (camera from map),
    C, and fx, fy, cx, cy."""
    K = np.array([f.image_K(image_wh) for f in frame_list])
    return dict(R=np.array([f.R for f in frame_list]), C=np.array([f.C for f in frame_list]),
                f=K[:, [0, 1], [0, 1]], c=K[:, [0, 1], [2, 2]])


def _project(cams, image_of, X):
    cam = np.einsum('nij,nj->ni', cams['R'][image_of], X - cams['C'][image_of])
    with np.errstate(divide='ignore', invalid='ignore'):
        uv = cams['f'][image_of] * cam[:, :2] / cam[:, 2:3] + cams['c'][image_of]
    return uv, cam[:, 2]


def points(labels, image_of, rank, kp, cams, lift_xyz, lift_ok, max_px, window, min_parallax=1.5e-4, rounds=2,
           exclude=None):
    """Each keypoint's position, from its track, and which keypoints stay.

    The cameras come from a feed-forward model and are not adjusted, so two
    frames seconds apart do not agree on a point to the pixel, while frames
    near in time do. A live frame is matched against keyframes near one
    another, so a keypoint's position is fixed by its track's keypoints
    within `window` frames of its own (rank orders the frames in time): the
    point nearest those rays, when they cross at an angle (the smallest
    eigenvalue of the rays' mean I - d d^T, about a quarter of the squared
    angle, is at least min_parallax: 1.4 degrees), otherwise the mean of
    their valid depth lifts.

    A keypoint leaves its track when it lies farther than max_px from where
    the others put it (its position without its own ray and lift), behind
    its camera, or when it is the worse of two keypoints of one image. The
    others' positions are themselves pulled by a keypoint that does not
    belong, so that is settled in passes, the limit at four, two and one
    times max_px: the gross ones go first, and a keypoint is judged again
    in every pass by those that are left.

    Returns, per keypoint: xyz; keep, whether it stays (in a track of at
    least two); size, its track's size; tri, whether it was triangulated;
    track, a track number; and loo, its position without its own ray and
    lift (NaN when the others do not fix it).

    exclude, optional, is (p, q): keypoint numbers and image numbers. Then
    also without: each keypoint p's position without the keypoint of image q
    in its track (if any is within its window), what the map says of p when
    frame q is left out of it, for stage check (NaN where p does not stay).
    """
    n = len(labels)
    _, tid = np.unique(labels, return_inverse=True)
    T = int(tid.max()) + 1 if n else 0
    nf = len(cams['C'])
    uvn = (kp - cams['c'][image_of]) / cams['f'][image_of]
    d = np.concatenate([uvn, np.ones((n, 1))], 1)
    d /= np.linalg.norm(d, axis=1, keepdims=True)
    d = np.einsum('nji,nj->ni', cams['R'][image_of], d)        # the rays in the map's frame
    A_kp = np.eye(3)[None] - d[:, :, None] * d[:, None, :]
    b_kp = np.einsum('nij,nj->ni', A_kp, cams['C'][image_of])
    L_kp = np.where(lift_ok[:, None], lift_xyz, 0.0)
    c_kp = lift_ok.astype(np.float64)
    key = tid.astype(np.int64) * (nf + 2 * window + 2) + rank[image_of].astype(np.int64) + window    # by track, then time
    dup = tid.astype(np.int64) * nf + image_of
    pre = lambda v: np.concatenate([np.zeros((1,) + v.shape[1:]), np.cumsum(v, 0)])

    def place(A, b, L, c, m):
        X = np.full((len(m), 3), np.nan)
        tri = (m >= 2) & (np.linalg.eigvalsh(A)[:, 0] / np.maximum(m, 1) >= min_parallax)
        X[tri] = np.linalg.solve(A[tri], b[tri][:, :, None])[:, :, 0]
        lifted = ~tri & (c > 0)
        X[lifted] = L[lifted] / c[lifted][:, None]
        return X, tri

    def solve(g, active):
        """The keypoints g placed by the active keypoints of their tracks within the window:
        with their own ray and lift, and without."""
        idx = np.flatnonzero(active)
        idx = idx[np.argsort(key[idx], kind='stable')]
        k = key[idx]
        PA, Pb, PL, Pc = pre(A_kp[idx]), pre(b_kp[idx]), pre(L_kp[idx]), pre(c_kp[idx])
        lo, hi = np.searchsorted(k, key[g] - window, 'left'), np.searchsorted(k, key[g] + window, 'right')
        own = active[g].astype(np.float64)
        A, b, L, c, m = PA[hi] - PA[lo], Pb[hi] - Pb[lo], PL[hi] - PL[lo], Pc[hi] - Pc[lo], (hi - lo) - own
        A, b, L, c = (A - own[:, None, None] * A_kp[g], b - own[:, None] * b_kp[g], L - own[:, None] * L_kp[g],
                      c - own * c_kp[g])                          # the others'
        without, _ = place(A, b, L, c, m)
        with_own, tri = place(A + A_kp[g], b + b_kp[g], L + L_kp[g], c + c_kp[g], m + 1)
        return with_own, tri, without

    def error(g, X):
        uv, z = _project(cams, image_of[g], X)
        return np.where(np.isfinite(z) & (z > 0), np.linalg.norm(uv - kp[g], axis=1), np.inf)

    cand = np.flatnonzero(np.bincount(tid, minlength=T)[tid] >= 2)
    active = np.zeros(n, bool)
    active[cand] = True
    for factor in (4, 2, 1)[-(rounds + 1):]:
        if not len(cand):
            break
        with_own, _, without = solve(cand, active)
        # judged by the others where they fix the point, else by the track with it
        err = error(cand, np.where(np.isfinite(without), without, with_own))
        ok = err <= factor * max_px
        # of two keypoints of one image in a track, the nearer to its position stays
        order = np.lexsort((err, dup[cand]))
        first = np.zeros(len(cand), bool)
        first[order[np.r_[True, dup[cand][order][1:] != dup[cand][order][:-1]]]] = True
        ok &= first
        active[:] = False
        active[cand[ok]] = True
        active &= np.bincount(tid, active, T)[tid] >= 2
    g = np.flatnonzero(active)
    xyz, tri, loo = np.full((n, 3), np.nan), np.zeros(n, bool), np.full((n, 3), np.nan)
    if len(g):
        xyz[g], tri[g], loo[g] = solve(g, active)
        active[g[error(g, xyz[g]) > max_px]] = False
        active &= np.bincount(tid, active, T)[tid] >= 2
    xyz[~active], loo[~active] = np.nan, np.nan
    out = dict(xyz=xyz, keep=active, size=np.bincount(tid, active, T)[tid].astype(np.int32), tri=tri & active, track=tid, loo=loo)
    if exclude is not None:
        out['without'] = _without(exclude, active, tid, image_of, rank, window, key, nf, A_kp, b_kp, L_kp, c_kp, pre, place)
    return out


def _without(exclude, active, tid, image_of, rank, window, key, nf, A_kp, b_kp, L_kp, c_kp, pre, place):
    """points(exclude=...): keypoint p's position from the active keypoints
    of its track within its window, less the one of image q."""
    p, q = (np.asarray(x, np.int64) for x in exclude)
    X = np.full((len(p), 3), np.nan)
    use = np.flatnonzero(active[p]) if len(p) else np.zeros(0, np.int64)
    idx = np.flatnonzero(active)
    if not len(use) or not len(idx):
        return X
    pu = p[use]
    idx = idx[np.argsort(key[idx], kind='stable')]
    k = key[idx]
    PA, Pb, PL, Pc = pre(A_kp[idx]), pre(b_kp[idx]), pre(L_kp[idx]), pre(c_kp[idx])
    lo, hi = np.searchsorted(k, key[pu] - window, 'left'), np.searchsorted(k, key[pu] + window, 'right')
    A, b, L, c, m = PA[hi] - PA[lo], Pb[hi] - Pb[lo], PL[hi] - PL[lo], Pc[hi] - Pc[lo], (hi - lo).astype(np.float64)
    # the keypoint of image q in p's track, if it is active: a track holds one keypoint of an image
    act = np.flatnonzero(active)
    tk = tid[act].astype(np.int64) * nf + image_of[act]
    srt = np.argsort(tk)
    want = tid[pu].astype(np.int64) * nf + q[use]
    at = np.clip(np.searchsorted(tk[srt], want), 0, max(len(act) - 1, 0))
    found = (tk[srt][at] == want) & (q[use] >= 0) & (q[use] < nf)
    kq = act[srt][at]
    near = np.abs(rank[image_of[kq]].astype(np.int64) - rank[image_of[pu]].astype(np.int64)) <= window
    sub = (found & near & (kq != pu)).astype(np.float64)
    A, b = A - sub[:, None, None] * A_kp[kq], b - sub[:, None] * b_kp[kq]
    L, c, m = L - sub[:, None] * L_kp[kq], c - sub * c_kp[kq], m - sub
    X[use], _ = place(A, b, L, c, m)
    return X

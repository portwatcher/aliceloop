"""Stage tracks: the map's 3D points, from matches between frames near in time.

The VGGT-Omega windows are chained into one frame (lightmap.py, winchain.py).
LightGlue matches keyframes at most reconstruction.pair_frames apart; a
match counts when the two keypoints agree with the two cameras' poses within
reconstruction.verify_px (epipolar lines, depth lifts, or the rotation
between the cameras where they barely moved), which drops what moves against
the scene (fish, reflections on the water) and most wrong matches. Verified matches join
into tracks, the frames nearest in time first, and never two keypoints of
one frame into one track. Each keypoint's position is triangulated from
its track's keypoints within reconstruction.point_frames frames of its
own, or taken from their depth where the camera stood; a keypoint farther
than reconstruction.point_px from its position's projection is dropped.

Writes work/lightmap.npz, the map in the chain's frame: the frames'
cameras and, per kept keypoint, its pixel, descriptor, colour, position and
track; and work/chain.json, what each link between two windows measured.
For stage check it also keeps every raw match of a frame with the frames
within CHECK_FRAMES of it, before verification, each with the position of
the partner keypoint as the map gives it without that frame (chk_*): what a
live frame there would be matched against.

Requirements: torch and LightGlue; a GPU helps (about 0.05 s a pair on one).
"""
import numpy as np

import atomicio
import lightmap
import stage_features
from stage_frames import gameplay_rows

CHECK_FRAMES = 3     # stage check matches a frame with this many frames on each side (the service tracks with 5 keyframes)


def build(spec):
    """The chained frames of the map, by name, and the chain's links."""
    r = spec['reconstruction']
    wins = lightmap.load_windows(spec.work / 'vggt')
    sims, links = lightmap.chain(wins)
    return lightmap.frames(wins, sims, r['conf_quantile'], r['max_depth_gradient'], links), links


def run(spec, log):
    import torch
    lg = stage_features.lightglue()
    r = spec['reconstruction']
    rows = gameplay_rows(spec)
    fr, links = build(spec)
    missing = [x['name'] for x in rows if x['name'] not in fr]
    if missing:
        raise RuntimeError(f'{len(missing)} gameplay frames have no VGGT-Omega pose (first {missing[0]}): rerun stage vggt')
    for l in links:
        log(f'link to window {l["window"]} by {l["method"]}: {l["shared"]} shared frames, scale {l["scale"]} (spread '
            f'{l["scale_spread"]}), rotation residual {l["rotation_residual"]} (max {l["rotation_residual_max"]}) degrees, '
            f'points agreeing {l["inlier_share"]}, frames that disagree {l["outliers"]}')

    names = [x['name'] for x in rows]             # in time order: a frame's index is its rank
    kps, descs, rgbs, size = [], [], [], None
    for n in names:
        kp, desc, rgb, size = stage_features.load(spec, n)
        kps.append(kp); descs.append(desc); rgbs.append(rgb)
    off = np.concatenate([[0], np.cumsum([len(k) for k in kps])])
    N = int(off[-1])
    kp = np.concatenate(kps).astype(np.float64)
    image_of = np.repeat(np.arange(len(names)), np.diff(off)).astype(np.int32)
    xyz, ok = np.full((N, 3), np.nan), np.zeros(N, bool)
    for j, n in enumerate(names):
        xyz[off[j]:off[j + 1]], ok[off[j]:off[j + 1]], _ = fr[n].lift(kp[off[j]:off[j + 1]], size)

    dev = stage_features.torch_device()
    matcher = lg.LightGlue(features='aliked').eval().to(dev)
    wh = torch.tensor([[float(size[0]), float(size[1])]], device=dev)
    feats = [None] * len(names)

    def feat(j):
        if feats[j] is None:
            feats[j] = {'keypoints': torch.from_numpy(kps[j])[None].to(dev),
                        'descriptors': torch.from_numpy(descs[j].astype(np.float32))[None].to(dev), 'image_size': wh}
        return feats[j]

    pairs = lightmap.near_pairs(len(names), int(r['pair_frames']))
    scale = size[0] / 1920
    good, raw, matched, verified = [], [], 0, 0
    with torch.inference_mode():
        for n, (a, b) in enumerate(pairs):
            m0 = matcher({'image0': feat(a), 'image1': feat(b)})['matches0'][0].cpu().numpy()
            ia = np.flatnonzero(m0 > -1)
            if len(ia):
                ga, gb = off[a] + ia, off[b] + m0[ia]
                v = lightmap.verify(fr[names[a]], fr[names[b]], kp[ga], kp[gb], (xyz[ga], ok[ga]), (xyz[gb], ok[gb]), size,
                                    r['verify_px'] * scale)
                good.append((b - a, ga[v], gb[v]))
                if b - a <= CHECK_FRAMES:
                    raw.append((ga, gb))
                matched += len(ia); verified += int(v.sum())
            if n + 1 == len(pairs) or pairs[n + 1][0] != a:
                feats[a] = None          # the pairs are ordered by their first frame: it is not needed again
            if n % 1000 == 0:
                log(f'{n}/{len(pairs)} pairs, {verified}/{matched} matches verified')
    if matched == 0:
        raise RuntimeError('no matches between the frames: check the features and the pair settings')
    tracks = lightmap.Tracks(image_of)
    for _, ga, gb in sorted(good, key=lambda g: g[0]):       # the frames nearest in time first
        tracks.join(ga, gb)
    del good
    ra = np.concatenate([g[0] for g in raw]) if raw else np.zeros(0, np.int64)
    rb = np.concatenate([g[1] for g in raw]) if raw else np.zeros(0, np.int64)
    del raw
    # each raw match checks both of its frames: (the frame's keypoint, the partner)
    chk_k, chk_p = np.concatenate([ra, rb]), np.concatenate([rb, ra])
    pt = lightmap.points(tracks.labels(), image_of, np.arange(len(names)), kp, lightmap.cameras([fr[n] for n in names], size),
                         xyz, ok, r['point_px'] * scale, int(r['point_frames']), exclude=(chk_p, image_of[chk_k]))
    keep = pt['keep']
    chk = np.isfinite(pt['without']).all(1)
    per = np.array([int(keep[off[j]:off[j + 1]].sum()) for j in range(len(names))])
    _, track = np.unique(pt['track'][keep], return_inverse=True)
    n_tracks = int(track.max()) + 1 if len(track) else 0
    log(f'{verified}/{matched} matches verified within {r["verify_px"] * scale:.0f} px, {tracks.refused} refused (two keypoints of '
        f'one frame); {int(keep.sum())}/{N} keypoints kept in {n_tracks} tracks, {pt["tri"][keep].mean():.0%} triangulated; '
        f'per frame median {int(np.median(per))}, least {int(per.min())}')

    desc = np.concatenate(descs)
    atomicio.save_npz(spec.work / 'lightmap.npz', names=np.array(names), t=np.array([fr[n].t for n in names]),
             R=np.array([fr[n].R for n in names]), C=np.array([fr[n].C for n in names]),
             K=np.array([fr[n].K for n in names]), hw=np.array(fr[names[0]].hw), window=np.array([fr[n].window for n in names]),
             size=np.array(size), offsets=np.concatenate([[0], np.cumsum(per)]), kp=kp[keep].astype(np.float32),
             desc=desc[keep], rgb=np.concatenate(rgbs)[keep], xyz=pt['xyz'][keep].astype(np.float32),
             tri=pt['tri'][keep], track=track.astype(np.int32), track_size=pt['size'][keep],
             chk_frame=image_of[chk_k[chk]].astype(np.int32), chk_kp=chk_k[chk].astype(np.int64),
             chk_uv=kp[chk_k[chk]].astype(np.float32), chk_xyz=pt['without'][chk].astype(np.float32))
    atomicio.write_json(spec.work / 'chain.json', dict(links=links), indent=1)
    return dict(pairs=len(pairs), matches=matched, verified=round(verified / matched, 3), refused=tracks.refused,
                keypoints=int(keep.sum()), tracks=n_tracks, triangulated=round(float(pt['tri'][keep].mean()), 3),
                per_frame_median=int(np.median(per)), per_frame_least=int(per.min()), check_matches=int(chk.sum()), device=dev)

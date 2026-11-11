"""Stages export, locdb and dense: the map the console and the model service
read, from the light map of stage tracks.

- export: export_map.py writes ~/.aliceloop/maps/<name>/ (map.json with the
  route, the segments, the events, the frame and the build; points.bin),
  and the build description is copied beside it as routemap.toml, so the
  map says how it was made. The cloud is the track points, or the dense one
  when stage dense has run on the current light map (dense.npz names the
  light map it was fused from; an older one is not used). With an actor box
  it also writes work/characters.json, the character's position at each
  keyframe, for legs that walk waypoints; locdb puts it in loc/.
- locdb: an AnyLoc descriptor per frame (the patches under the HUD and
  actor boxes left out), packed with the keyframes' cameras, keypoints and
  3D points into the map's loc/ for the model service. loc/ is built
  beside the map and swapped in whole; it carries map.json's build, and
  the service refuses a loc/ of another build (a locdb that failed after a
  new export leaves the old loc/, which the service then refuses).
- dense (optional, run by name, also not by --from): fuse_depth.py fuses
  the VGGT-Omega depth along the map's poses into a dense cloud
  (work/dense.npz) for the Map page; the [dense] section passes its
  options. Run export again after it.

Requirements: numpy, Pillow; locdb also torch with the AnyLoc model from
torch.hub (about 4.5 GB on first use) and opencv-python.
"""
import hashlib
import json

import numpy as np

import atomicio
import export_map
import fuse_depth
import stage_features
import stage_tracks
from stage_frames import gameplay_rows


ANYLOC_BATCH = 8


def load_lightmap(spec):
    with np.load(spec.work / 'lightmap.npz') as z:
        return {k: z[k] for k in z.files}


def frames_total(spec):
    return len(gameplay_rows(spec))


def file_digest(path):
    """The sha256 of a file, read in pieces (the light map is hundreds of MB)."""
    h = hashlib.sha256()
    with open(path, 'rb') as fh:
        for block in iter(lambda: fh.read(1 << 22), b''):
            h.update(block)
    return h.hexdigest()[:16]


def fresh_dense(spec, log):
    """dense.npz when it was fused from the current light map, else None."""
    p = spec.work / 'dense.npz'
    if not p.exists():
        return None
    with np.load(p) as z:
        dense = {k: z[k] for k in z.files}
    source = str(dense.pop('lightmap', ''))
    if source != file_digest(spec.work / 'lightmap.npz'):
        log('dense.npz was fused from an older light map: the track points are drawn (run dense, then export, again)')
        return None
    return dense


def run_dense(spec, log):
    source = file_digest(spec.work / 'lightmap.npz')
    lm = load_lightmap(spec)
    fr, _ = stage_tracks.build(spec)
    names = [str(n) for n in lm['names']]
    off = lm['offsets']
    tracks_of = [set(lm['track'][off[i]:off[i + 1]].tolist()) for i in range(len(names))]
    out = fuse_depth.fuse([fr[n] for n in names], tracks_of, spec.frames, tuple(int(x) for x in lm['size']),
                          spec.boxes(), log, **spec['dense'])
    atomicio.save_npz(spec.work / 'dense.npz', compressed=True, lightmap=np.array(source), **out)
    return dict(points=int(len(out['xyz'])))


def run_export(spec, log):
    lm = load_lightmap(spec)
    dense = fresh_dense(spec, log)
    meta = export_map.export(spec, lm, dense, frames_total(spec))
    atomicio.copy_file(spec.path, spec.map_dir / 'routemap.toml')
    log(f'wrote {spec.map_dir / "map.json"} (build {meta["build"]}): {meta["n"]} points '
        f'({"dense" if dense is not None else "track points"}), {len(meta["route"])} route frames, {len(meta["events"])} events')
    arm = export_map.characters(spec, lm, stage_tracks.build(spec)[0], meta)
    if arm is not None:
        log(f'wrote work/characters.json: the character stands {arm:.1f} map units from the camera at the median')
    return dict(map=str(spec.map_dir), build=meta['build'], points=meta['n'], dense=dense is not None,
                camera_arm=arm and round(arm, 2))


def box_tokens(boxes, image_wh, grid_wh):
    """Which patch tokens of a grid_wh grid lie mostly outside the boxes."""
    import cv2
    keep = np.ones((image_wh[1], image_wh[0]), np.float32)
    for x, y, w, h in boxes:
        keep[max(int(y), 0):int(y + h), max(int(x), 0):int(x + w)] = 0
    return cv2.resize(keep, grid_wh, interpolation=cv2.INTER_AREA).reshape(-1) > 0.5


def anyloc(spec, names, image_wh, log):
    """AnyLoc-VLAD-DINOv2 descriptors of the map images, without the patches
    under the boxes: the HUD and the character must not drive retrieval."""
    import cv2
    import torch
    dev = stage_features.torch_device()
    model = torch.hub.load('AnyLoc/DINO', 'get_vlad_model', domain='unstructured', backbone='DINOv2', device=dev,
                           trust_repo=True, verbose=False)
    H, W = 336, 588
    mean = torch.tensor([0.485, 0.456, 0.406]).view(3, 1, 1)
    std = torch.tensor([0.229, 0.224, 0.225]).view(3, 1, 1)
    keep = torch.from_numpy(box_tokens(spec.boxes(), image_wh, (W // 14, H // 14))).to(dev)
    half = dev == 'cuda'                # as the model service runs it (pkg/map3d/server.py)
    if half:
        model.dino_extractor.dino_model.half()
    descs = []
    for i in range(0, len(names), ANYLOC_BATCH):
        xs = []
        for n in names[i:i + ANYLOC_BATCH]:
            img = cv2.cvtColor(cv2.imread(str(spec.frames / n)), cv2.COLOR_BGR2RGB)
            x = torch.from_numpy(cv2.resize(img, (W, H), interpolation=cv2.INTER_AREA)).permute(2, 0, 1).float() / 255
            xs.append((x - mean) / std)
        x = torch.stack(xs).to(dev)
        with torch.inference_mode():
            toks = model.dino_extractor(x.half() if half else x).float()
            for tok in toks:
                g = model.vlad.generate(tok[keep]).float().cpu().numpy().reshape(-1)
                descs.append(g / (np.linalg.norm(g) + 1e-12))
    log(f'AnyLoc: {len(names)} descriptors of {descs[0].shape[0]} values on {dev}')
    return np.stack(descs)


def _npy(a):
    import io
    b = io.BytesIO()
    np.save(b, a)
    return b.getvalue()


def run_locdb(spec, log):
    lm = load_lightmap(spec)
    meta = json.loads((spec.map_dir / 'map.json').read_text(encoding='utf-8'))
    build = export_map.build_id(spec, lm)
    if meta.get('build') != build:          # before the GPU work: pack_locdb would refuse it after
        raise RuntimeError(f'map.json is build {meta.get("build")}, the light map gives {build}: run stage export again')
    names = [str(n) for n in lm['names']]
    db = anyloc(spec, names, tuple(int(x) for x in lm['size']), log)
    atomicio.write_bytes(spec.work / 'anyloc.npy', _npy(db.astype(np.float16)))
    info = export_map.pack_locdb(spec, lm, db, meta)
    counts = np.diff(lm['offsets'])
    log(f'wrote {spec.map_dir / "loc"} (build {info["build"]}): {info["images"]} keyframes, {info["keypoints"]} keypoints '
        f'(median {int(np.median(counts))}, least {int(counts.min())} a frame), pose error {info["pose"]["max_error_px"]} px')
    return dict(build=info['build'], keyframes=info['images'], keypoints=info['keypoints'], keypoints_median=int(np.median(counts)),
                keypoints_least=int(counts.min()))

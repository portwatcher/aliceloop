"""A synthetic scene for the route map's tests: a wall 10 units in front of
a camera that walks and turns, the VGGT-Omega window files it would give
(optionally with noise and a frame one window got wrong), and a minimal
build description. Not a test module itself (the tests import it).
"""
import tempfile

import numpy as np

HW, IMG = (96, 160), (320, 192)           # the model's image (h, w); the video frame (w, h)
FOCAL = 140.0
K = np.array([[FOCAL, 0, HW[1] / 2 - 0.5], [0, FOCAL, HW[0] / 2 - 0.5], [0, 0, 1]])

MINIMAL = '''name = "m"
work = "{work}"
[video]
file = "v.mkv"
start = 10
end = 20
[[segments]]
label = "a"
from = 10
to = 15
[[segments]]
label = "b"
from = 15
to = 20
move = "swim"
'''


def write(text):
    f = tempfile.NamedTemporaryFile('w', suffix='.toml', delete=False, encoding='utf-8')
    f.write(text)
    f.close()
    return f.name


def rot(axis, deg):
    a = np.radians(deg)
    axis = np.asarray(axis, float) / np.linalg.norm(axis)
    Kx = np.array([[0, -axis[2], axis[1]], [axis[2], 0, -axis[0]], [-axis[1], axis[0], 0]])
    return np.eye(3) + np.sin(a) * Kx + (1 - np.cos(a)) * Kx @ Kx


def rot_y(deg):
    a = np.radians(deg)
    return np.array([[np.cos(a), 0, np.sin(a)], [0, 1, 0], [-np.sin(a), 0, np.cos(a)]])


def camera(i):
    """Frame i's pose in the scene: R (camera from scene) and the centre."""
    return rot_y(1.5 * i).T, np.array([0.4 * i, 0.05 * i, 0.1 * i])


def wall_depth(R, C):
    """The z-depth of the wall z = 10 through every pixel of the model image."""
    v, u = np.mgrid[0:HW[0], 0:HW[1]].astype(float)
    rays = np.stack([(u - K[0, 2]) / K[0, 0], (v - K[1, 2]) / K[1, 1], np.ones_like(u)], -1) @ R   # scene rays, row form
    return ((10 - C[2]) / rays[..., 2]).astype(np.float32)


def window(path, frames, scale=1.0, R0=np.eye(3), t0=np.zeros(3), noise=None, bad=None, camera_of=camera):
    """A window file whose world is the scene moved by x = scale R0 x_w + t0.
    noise=(degrees, units, depth share, seed) perturbs each frame's pose and
    depth as a model would; bad=(frame, degrees) turns one frame's camera
    without its depth, a frame the window got wrong."""
    rng = np.random.default_rng(noise[3] if noise else 0)
    ext, depth = [], []
    for i in frames:
        R, C = camera_of(i)
        d = wall_depth(R, C)
        if noise:
            R = rot(rng.normal(size=3), rng.normal(0, noise[0])) @ R
            C = C + rng.normal(0, noise[1], 3)
            d = d * (1 + rng.normal(0, noise[2], d.shape)).astype(np.float32)
        if bad and bad[0] == i:
            R = rot([0, 1, 0], bad[1]) @ R
        ext.append(np.concatenate([R @ R0, (R @ (t0 - C) / scale)[:, None]], 1))
        depth.append(d / scale)
    np.savez(path, names=np.array([f'main/f{i:03d}.png' for i in frames]), t=np.array([i / 10 for i in frames]),
             extrinsic=np.array(ext), intrinsic=np.array([K] * len(frames)), depth=np.array(depth),
             depth_conf=np.ones((len(frames), *HW), np.float32), image_hw=np.array(HW))


def to_image(u, v):
    """Model pixels to video-frame pixels (centres at integers)."""
    return np.stack([(u + 0.5) * IMG[0] / HW[1] - 0.5, (v + 0.5) * IMG[1] / HW[0] - 0.5], -1)


def see(i, X, camera_of=camera):
    """Where frame i sees scene points X, in video-frame pixels."""
    R, C = camera_of(i)
    cam = (X - C) @ R.T
    return to_image(K[0, 0] * cam[:, 0] / cam[:, 2] + K[0, 2], K[1, 1] * cam[:, 1] / cam[:, 2] + K[1, 2])

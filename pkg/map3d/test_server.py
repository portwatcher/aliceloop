"""Tests of the model service's logic (server.py) without its models.

The models (ALIKED, LightGlue, AnyLoc) are replaced by a stub that matches
by point identity on a synthetic scene; the pose is pycolmap's when it is
installed, else OpenCV's. PyTorch is kept out of the process: on macOS it
and pycolmap bring two OpenMP runtimes, which abort together.

  python -m unittest discover -s pkg/map3d -p "test_*.py"

Requirements: numpy, opencv-python; pycolmap optional.
"""
import http.client
import json
import pathlib
import socket
import sys
import tempfile
import threading
import unittest

import cv2
import numpy as np

sys.modules['torch'] = None           # server.py runs its logic without torch
sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import server  # noqa: E402

try:
    import pycolmap  # noqa: F401
    HAVE_PYCOLMAP = True
except ImportError:
    HAVE_PYCOLMAP = False

MAP_W, MAP_H, MAP_F = 1920, 1080, 1400.0


def cv2_pose(p2, p3, w, h, focal, max_error):
    """server.pycolmap_pose's contract with OpenCV (pixel centres at 0.5)."""
    K = np.array([[focal, 0, w / 2], [0, focal, h / 2], [0, 0, 1]])
    ok, rvec, tvec, inl = cv2.solvePnPRansac(np.ascontiguousarray(p3), np.ascontiguousarray(p2), K, None,
                                             iterationsCount=500, reprojectionError=float(max_error), confidence=0.999,
                                             flags=cv2.SOLVEPNP_EPNP)
    if not ok or inl is None:
        return None
    R = cv2.Rodrigues(rvec)[0]
    mask = np.zeros(len(p2), bool)
    mask[inl.ravel()] = True
    return R, -R.T @ tvec.ravel(), mask


SOLVER = server.pycolmap_pose if HAVE_PYCOLMAP else cv2_pose


def look(C, yaw_deg):
    """Camera from map for a camera at C looking along -Z turned yaw degrees right (OpenCV axes)."""
    a = np.radians(yaw_deg)
    fwd = np.array([np.sin(a), 0, -np.cos(a)])
    right = np.cross(fwd, [0, 1, 0])
    return np.stack([right, np.cross(fwd, right), fwd]), np.asarray(C, float)


def project(R, C, X, f, w, h):
    cam = (X - C) @ R.T
    uv = f * cam[:, :2] / cam[:, 2:3] + [w / 2, h / 2] - 0.5
    inside = (cam[:, 2] > 0.5) & (uv[:, 0] >= 0) & (uv[:, 0] < w) & (uv[:, 1] >= 0) & (uv[:, 1] < h)
    return uv, inside


class Scene:
    """Points on walls along a corridor down -Z, and keyframes walking it."""

    def __init__(self, n_points=3000, seed=0):
        rng = np.random.default_rng(seed)
        z = rng.uniform(-120, 10, n_points)
        side = rng.integers(0, 3, n_points)
        x = np.where(side == 0, -6.0, np.where(side == 1, 6.0, rng.uniform(-6, 6, n_points)))
        y = np.where(side == 2, 4.0, rng.uniform(-2, 4, n_points))
        self.X = np.stack([x, y, z], 1)


def write_map(root, keyframes, scene, version=3, build='abc123def456', focal=None, map_build=None, features=None,
              point_offset=None):
    """A loc/ directory: keyframes is a list of (t, R, C); each keyframe's
    keypoints are the scene points it sees, its xyz those points (moved by
    point_offset[j] for keyframe j: a pass the map placed elsewhere)."""
    root = pathlib.Path(root)
    (root / 'loc').mkdir(parents=True, exist_ok=True)
    kp, xyz, ids, off = [], [], [], [0]
    for j, (t, R, C) in enumerate(keyframes):
        uv, inside = project(R, C, scene.X, MAP_F, MAP_W, MAP_H)
        sel = np.flatnonzero(inside)
        kp.append(uv[sel])
        pts = scene.X[sel] + (point_offset[j] if point_offset is not None else 0)
        xyz.append(pts)
        ids.append(sel)
        off.append(off[-1] + len(sel))
    n = len(keyframes)
    arrays = dict(names=np.array([f'main/k{j:03d}.jpg' for j in range(n)]), t=np.array([k[0] for k in keyframes], float),
                  R=np.array([k[1] for k in keyframes]), C=np.array([k[2] for k in keyframes]),
                  tvec=np.array([-k[1] @ k[2] for k in keyframes]), offsets=np.array(off),
                  kp=np.concatenate(kp).astype(np.float32), desc=np.zeros((off[-1], 4), np.float16),
                  xyz=np.concatenate(xyz).astype(np.float32), anyloc=np.eye(n, 8).astype(np.float16))
    if focal is not None:
        arrays['focal'] = np.asarray(focal, float)
    np.savez(root / 'loc' / 'locdb.npz', **arrays)
    info = dict(version=version, images=n, keypoints=off[-1],
                camera=dict(model='SIMPLE_PINHOLE', width=MAP_W, height=MAP_H, focal=MAP_F, cx=MAP_W / 2, cy=MAP_H / 2),
                pose=dict(max_error_px=8.0, at_width=1920), features=features or dict(server.FEATURES))
    if version >= 3:
        info['build'] = build
    (root / 'loc' / 'locdb.json').write_text(json.dumps(info), encoding='utf-8')
    if map_build is not None:
        (root / 'map.json').write_text(json.dumps(dict(version=2, build=map_build)), encoding='utf-8')
    return np.concatenate(ids)


class StubModels:
    """Features, retrieval and matching by point identity. frame() sets the
    live frame: the scene points a camera sees, in the live frame's pixels,
    each keypoint repeated `dup` times nowhere (only real ones match)."""

    def __init__(self, map_, ids, scene, width=1280, height=720):
        self.map, self.scene, self.w, self.h = map_, scene, width, height
        self.ids = [ids[map_.offsets[j]:map_.offsets[j + 1]] for j in range(len(map_))]
        self.retrieved, self.k_asked, self.max_keypoints = [], [], None

    def frame(self, R, C, focal, retrieve=None):
        uv, inside = project(R, C, self.scene.X, focal, self.w, self.h)
        self.q_ids = np.flatnonzero(inside)
        self.q_kp = uv[self.q_ids]
        self.retrieved = retrieve if retrieve is not None else list(range(len(self.map)))
        return np.zeros((self.h, self.w, 3), np.uint8)

    def features(self, rgb, keep):
        return server.Query(self.q_kp.copy(), None)

    def retrieve(self, rgb, keep, k):
        self.k_asked.append(k)
        return self.retrieved[:k]

    def match(self, query, j):
        pos = {int(p): i for i, p in enumerate(self.ids[j])}
        m = [(qi, pos[int(p)]) for qi, p in enumerate(self.q_ids) if int(p) in pos]
        return np.array(m, np.int64).reshape(-1, 2)

    def set_max_keypoints(self, n):
        self.max_keypoints = n


def corridor(n=12, step=2.0, t0=0.0):
    return [(t0 + 0.2 * j, *look([0, 1, -step * j], 0)) for j in range(n)]


class ConfigTest(unittest.TestCase):
    def test_a_configuration_is_checked_before_it_is_taken(self):
        cfg = server.validate_config(dict(hfov_deg=74, width=1920, max_jump=5, hud=[[0, 0, 0.2, 0.1]]))
        self.assertEqual((cfg['hfov_deg'], cfg['width'], cfg['max_jump']), (74.0, 1920, 5.0))
        self.assertIsInstance(cfg['max_jump'], float)
        bad = {
            'unknown config keys': dict(widht=1280),
            'width is an integer': dict(width='1280'),
            'width must be between': dict(width=10),
            'max_keypoints is an integer': dict(max_keypoints=100.5),
            'retrieve_keyframes must be between': dict(retrieve_keyframes=0),
            'located_inliers is an integer': dict(located_inliers=True),
            'hfov_deg must be between': dict(hfov_deg=5),
            'hud boxes': dict(hud=[[0.9, 0, 0.2, 0.1]]),
            'hud is a list': dict(hud='top'),
            'uncertain_inliers must not exceed': dict(located_inliers=20, uncertain_inliers=30),
            'confirm is true or false': dict(confirm=1),
            'JSON object': [1, 2],
        }
        for want, body in bad.items():
            with self.subTest(want), self.assertRaises(ValueError) as e:
                server.validate_config(body)
            self.assertIn(want, str(e.exception))


class RequestTest(unittest.TestCase):
    def test_a_body_length_is_checked(self):
        self.assertEqual(server.content_length({}), 0)
        self.assertEqual(server.content_length({'Content-Length': '12'}), 12)
        for raw, want in (('-1', 'negative'), ('x', 'not a number'), (str(server.MAX_BODY + 1), 'too large')):
            with self.subTest(raw), self.assertRaises(ValueError) as e:
                server.content_length({'Content-Length': raw})
            self.assertIn(want, str(e.exception))

    def test_a_raw_frame_and_an_image_decode(self):
        px = np.arange(32 * 20 * 4, dtype=np.uint32).astype(np.uint8)
        rgb, expect = server.decode('application/octet-stream', 'w=32&h=20&t=12.5', px.tobytes())
        self.assertEqual(rgb.shape, (20, 32, 3))
        self.assertEqual(rgb[0, 1].tolist(), px[4:7].tolist())
        self.assertEqual(expect, 12.5)
        ok, png = cv2.imencode('.png', np.full((20, 32, 3), (10, 20, 30), np.uint8))
        rgb, expect = server.decode('image/png', '', png.tobytes())
        self.assertEqual((rgb[0, 0].tolist(), expect), ([30, 20, 10], None))
        for ctype, query, body, want in (('', 'w=32&h=20', b'123', 'expected 32x20 RGBA'), ('', '', b'', 'needs ?w='),
                                         ('', 'w=4&h=4', bytes(64), 'too small'), ('', 'w=32&h=20&t=soon', b'', 'route time'),
                                         ('image/jpeg', '', b'notjpeg', 'does not decode')):
            with self.subTest(want), self.assertRaises(ValueError) as e:
                server.decode(ctype, query, body)
            self.assertIn(want, str(e.exception))


class MapTest(unittest.TestCase):
    def setUp(self):
        self.scene = Scene()
        self.root = pathlib.Path(tempfile.mkdtemp())

    def test_an_old_map_loads_and_a_foreign_one_does_not(self):
        write_map(self.root, corridor(4), self.scene, version=2)
        m = server.Map(self.root)
        self.assertIsNone(m.build)
        self.assertEqual(m.focal.tolist(), [MAP_F] * 4)       # without per-keyframe focal: the camera's
        self.assertEqual(m.size, (MAP_W, MAP_H))
        for kwargs, want in ((dict(version=1), 'version 1'), (dict(features=dict(extractor='superpoint')), 'extractor'),
                             (dict(map_build='other'), 'run stage locdb again'),
                             (dict(version=2, map_build='abc123def456'), 'loc/ is build None')):
            root = pathlib.Path(tempfile.mkdtemp())
            write_map(root, corridor(4), self.scene, **kwargs)
            with self.subTest(want), self.assertRaises(server.MapError) as e:
                server.Map(root)
            self.assertIn(want, str(e.exception))
        write_map(self.root, corridor(4), self.scene, map_build='abc123def456', focal=[1000, 1100, 1200, 1300])
        m = server.Map(self.root)
        self.assertEqual((m.build, m.focal.tolist()), ('abc123def456', [1000, 1100, 1200, 1300]))

    def test_candidates_split_by_route_time(self):
        kfs = corridor(3) + corridor(3, t0=60)
        write_map(self.root, kfs, self.scene)
        m = server.Map(self.root)
        self.assertEqual(m.groups([4, 0, 1, 3, 2], 3.0), [[0, 1, 2], [3, 4]])


class LocalizerTest(unittest.TestCase):
    def setUp(self):
        self.scene = Scene()
        self.root = pathlib.Path(tempfile.mkdtemp())

    def make(self, keyframes, **kw):
        ids = write_map(self.root, keyframes, self.scene, **kw)
        m = server.Map(self.root)
        self.models = StubModels(m, ids, self.scene)
        return server.Localizer(m, self.models, SOLVER)

    def test_inliers_count_live_keypoints_not_matches(self):
        loc = self.make(corridor(12))
        loc.configure(dict(confirm=False, track_keyframes=5))
        f = MAP_F * 1280 / MAP_W
        out = loc.locate(self.models.frame(*look([0, 1, -9.0], 0), f))
        self.assertEqual(out['state'], 'located')
        n_live = len(self.models.q_ids)
        self.assertLessEqual(out['inliers'], n_live)
        self.assertGreater(out['inliers_raw'], 2 * out['inliers'])     # each keypoint matched in several keyframes
        np.testing.assert_allclose(out['position'], [0, 1, -9], atol=0.05)
        # a frame that sees too few points to be located by its unique keypoints
        loc.configure(dict(confirm=False, located_inliers=n_live + 1))
        out = loc.locate(self.models.frame(*look([0, 1, -9.0], 0), f))
        self.assertEqual(out['state'], 'uncertain')

    def test_the_focal_is_the_candidates_own_unless_configured(self):
        kfs = corridor(12)
        loc = self.make(kfs, focal=[MAP_F] * 12)
        loc.configure(dict(confirm=False))
        out = loc.locate(self.models.frame(*look([0, 1, -9.0], 0), MAP_F * 1280 / MAP_W))
        self.assertAlmostEqual(out['focal'], MAP_F * 1280 / MAP_W, places=0)
        self.assertEqual(out['state'], 'located')
        loc = self.make(kfs, focal=[MAP_F * 1.1] * 12)       # the keyframes' own focal, not the median camera's
        self.assertAlmostEqual(loc.focal(1280, [0, 1]), MAP_F * 1.1 * 1280 / MAP_W)
        loc.configure(dict(hfov_deg=90))
        self.assertAlmostEqual(loc.focal(1280, [0, 1]), 640.0)

    def test_a_relocalization_waits_for_a_second_frame_and_a_jump_too(self):
        loc = self.make(corridor(20))
        f = MAP_F * 1280 / MAP_W
        first = loc.locate(self.models.frame(*look([0, 1, -9.0], 0), f))
        self.assertEqual((first['state'], first['reason']), ('uncertain', 'confirm'))
        second = loc.locate(self.models.frame(*look([0, 1, -9.5], 0), f))
        self.assertEqual(second['state'], 'located')
        self.assertEqual(second['mode'], 'retrieve')
        third = loc.locate(self.models.frame(*look([0, 1, -10.0], 0), f))
        self.assertEqual((third['state'], third['mode']), ('located', 'track'))
        # a pose 20 units on: uncertain until a second frame agrees
        jump = loc.locate(self.models.frame(*look([0, 1, -30.0], 0), f))
        self.assertEqual((jump['state'], jump['reason']), ('uncertain', 'jump'))
        self.assertAlmostEqual(jump['jump'], 20.0, delta=0.2)
        again = loc.locate(self.models.frame(*look([0, 1, -30.4], 0), f))
        self.assertEqual(again['state'], 'located')
        # lost for longer than track_frames: the next fix needs a second frame again
        loc.frame += loc.cfg['track_frames'] + 1
        self.assertEqual(loc.locate(self.models.frame(*look([0, 1, -31.0], 0), f))['reason'], 'confirm')

    def test_more_candidates_than_keyframes_are_clamped(self):
        loc = self.make(corridor(6))
        loc.configure(dict(retrieve_keyframes=50))
        loc.locate(self.models.frame(*look([0, 1, -4.0], 0), MAP_F * 1280 / MAP_W))
        self.assertEqual(self.models.k_asked, [6])

    def test_a_place_passed_twice_is_told_apart_by_the_expected_progress(self):
        # the route passes the start twice; the map placed the second pass 12 units off
        kfs = corridor(6) + corridor(6, t0=60)
        offset = [np.zeros(3)] * 6 + [np.array([12.0, 0, 0])] * 6
        loc = self.make(kfs, point_offset=offset)
        for j in range(6, 12):
            loc.map.C[j] += offset[j]
        loc.configure(dict(confirm=False, retrieve_keyframes=12))
        f = MAP_F * 1280 / MAP_W
        out = loc.locate(self.models.frame(*look([0, 1, -5.0], 0), f))
        self.assertEqual((out['state'], out['reason'], out['groups']), ('uncertain', 'ambiguous', 2))
        loc.reset()
        out = loc.locate(self.models.frame(*look([0, 1, -5.0], 0), f), expect_t=61.0)
        self.assertEqual(out['state'], 'located')
        np.testing.assert_allclose(out['position'], [12, 1, -5], atol=0.05)
        self.assertEqual(out['keyframe_t'], [60.0, 61.0])
        loc.reset()
        out = loc.locate(self.models.frame(*look([0, 1, -5.0], 0), f), expect_t=0.5)
        np.testing.assert_allclose(out['position'], [0, 1, -5], atol=0.05)


class HTTPTest(unittest.TestCase):
    def setUp(self):
        scene = Scene()
        root = pathlib.Path(tempfile.mkdtemp())
        ids = write_map(root, corridor(6), scene)
        m = server.Map(root)
        self.models = StubModels(m, ids, scene)
        self.loc = server.Localizer(m, self.models, SOLVER)
        self.srv = server.Server(('127.0.0.1', 0), server.handler_for(self.loc, dict(service='aliceloop-map3d')))
        threading.Thread(target=self.srv.serve_forever, daemon=True).start()
        self.port = self.srv.server_address[1]

    def tearDown(self):
        self.srv.shutdown()
        self.srv.server_close()

    def test_a_held_connection_does_not_block_another_client(self):
        held = http.client.HTTPConnection('127.0.0.1', self.port, timeout=5)
        held.request('GET', '/health')
        self.assertEqual(held.getresponse().read() and 200, 200)      # kept alive, idle
        other = http.client.HTTPConnection('127.0.0.1', self.port, timeout=5)
        other.request('POST', '/config', body=json.dumps(dict(width=1280)), headers={'Content-Type': 'application/json'})
        r = other.getresponse()
        self.assertEqual(r.status, 200)
        self.assertEqual(json.loads(r.read())['config']['width'], 1280)
        other.request('POST', '/config', body=json.dumps(dict(width='wide')))
        r = other.getresponse()
        self.assertEqual((r.status, 'width is an integer' in json.loads(r.read())['error']), (400, True))
        held.close()
        other.close()

    def test_a_negative_length_is_refused_and_the_connection_closed(self):
        s = socket.create_connection(('127.0.0.1', self.port), timeout=5)
        s.sendall(b'POST /reset HTTP/1.1\r\nHost: x\r\nContent-Length: -5\r\n\r\n')
        data = b''
        while True:
            chunk = s.recv(4096)
            if not chunk:
                break
            data += chunk
        s.close()
        self.assertIn(b'400', data.split(b'\r\n')[0])
        self.assertIn(b'negative', data)

    def test_a_frame_is_located_over_http(self):
        rgb = self.models.frame(*look([0, 1, -4.0], 0), MAP_F * 1280 / MAP_W)
        rgba = np.concatenate([rgb, np.full(rgb.shape[:2] + (1,), 255, np.uint8)], 2)
        c = http.client.HTTPConnection('127.0.0.1', self.port, timeout=5)
        c.request('POST', '/config', body=json.dumps(dict(confirm=False)))
        c.getresponse().read()
        c.request('POST', f'/locate?w={rgb.shape[1]}&h={rgb.shape[0]}&t=0.8', body=rgba.tobytes())
        r = c.getresponse()
        out = json.loads(r.read())
        self.assertEqual((r.status, out['state']), (200, 'located'))
        np.testing.assert_allclose(out['position'], [0, 1, -4], atol=0.05)
        c.close()


if __name__ == '__main__':
    unittest.main()

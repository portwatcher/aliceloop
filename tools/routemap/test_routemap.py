"""Tests of the route map pipeline's logic that needs no GPU, video or model:
the build description, stage bookkeeping, pairing, the light map's geometry
on a synthetic scene, the export and the follow block.

  python -m unittest discover -s tools/routemap -p "test_*.py"

Requirements: Python 3.11+, numpy, opencv-python, Pillow.
"""
import json
import pathlib
import sys
import tempfile
import unittest

import numpy as np

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import export_map  # noqa: E402
import lightmap  # noqa: E402
import pipeline  # noqa: E402
import spec as specmod  # noqa: E402
import stage_check  # noqa: E402
from stage_check import follow_nodes, step_jumps, swim_spans  # noqa: E402
import stage_frames  # noqa: E402
from stage_features import outside  # noqa: E402

EXAMPLE = pathlib.Path(__file__).resolve().parent / 'examples' / 'clione-v2.toml'


def write(text):
    f = tempfile.NamedTemporaryFile('w', suffix='.toml', delete=False, encoding='utf-8')
    f.write(text)
    f.close()
    return f.name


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


class SpecTest(unittest.TestCase):
    def test_the_example_loads(self):
        s = specmod.load(EXAMPLE)
        self.assertEqual(s.name, 'clione-v2')
        self.assertEqual(s.frame_name(1883.1), 'main/main_1883100.jpg')
        self.assertEqual(s.segment(1930)['label'], '水下')
        self.assertEqual(swim_spans(s), [[1924, 1948]])
        self.assertEqual(s['reconstruction']['keypoints'], 4096)  # a default
        self.assertEqual(s['keyframes'], {'min_shift': 0.0, 'max_gap_s': 2.0})
        self.assertEqual((s['video']['fps'], s['reconstruction']['window'], s['reconstruction']['window_overlap']), (5, 40, 10))
        self.assertEqual(len(s.boxes()), len(s['masks']['hud']) + 1)  # the HUD and the actor

    def test_bad_descriptions_say_what_is_wrong(self):
        cases = {
            'name: lowercase': MINIMAL.replace('name = "m"', 'name = "Bad Name"'),
            'video.file is required': MINIMAL.replace('file = "v.mkv"\n', ''),
            'offset <= start < end': MINIMAL.replace('end = 20', 'end = 5'),
            'in order and do not overlap': MINIMAL.replace('from = 15\nto = 20', 'from = 12\nto = 20'),
            'move ground, swim or fly': MINIMAL.replace('move = "swim"', 'move = "glide"'),
            'a box is [x, y, width, height]': MINIMAL + '[masks]\nactor = [[0, 0, 10]]\n',
            'character no longer exist': MINIMAL + '[masks]\ncharacter = "person"\n',
            'hfov, merge_min_shared no longer exist': MINIMAL + '[reconstruction]\nhfov = 70\nmerge_min_shared = 5\n',
            'check: unknown keys min_locate': MINIMAL + '[check]\nmin_locate = 0.5\n',
            'pair_seconds no longer exist': MINIMAL + '[reconstruction]\npair_seconds = 2.5\n',
            '1 <= point_frames <= pair_frames': MINIMAL + '[reconstruction]\npoint_frames = 9\n',
            'min_shift is a share': MINIMAL + '[keyframes]\nmin_shift = 3\n',
            'gameplay.exclude: stretches are [from, to]': MINIMAL + '[gameplay]\nexclude = [[14, 12]]\n',
        }
        for want, text in cases.items():
            with self.subTest(want), self.assertRaises(specmod.SpecError) as e:
                specmod.load(write(text.format(work='w')))
            self.assertIn(want, str(e.exception))


class PipelineTest(unittest.TestCase):
    def setUp(self):
        self.work = tempfile.mkdtemp()
        self.path = write(MINIMAL.format(work=self.work.replace('\\', '/')))

    def test_a_changed_section_makes_its_stage_and_the_later_ones_stale(self):
        s = specmod.load(self.path)
        dig = pipeline.digests(s)
        state = {n: dict(ok=True, digest=dig[n]) for n in pipeline.ORDER}
        self.assertEqual(set(pipeline.status(s, state, dig).values()), {'done'})
        s.data['reconstruction']['verify_px'] = 24.0
        st = pipeline.status(s, state, pipeline.digests(s))
        self.assertEqual([n for n in pipeline.ORDER if st[n] != 'done'],
                         ['tracks', 'dense', 'export', 'locdb', 'check', 'follow'])
        state = {n: dict(ok=True, digest=d) for n, d in pipeline.digests(s).items()}
        s.data['check']['min_located'] = 0.5
        st = pipeline.status(s, state, pipeline.digests(s))
        self.assertEqual([n for n in pipeline.ORDER if st[n] != 'done'], ['check', 'follow'])

    def test_a_stage_needs_the_ones_it_reads_from(self):
        with self.assertRaises(SystemExit) as e:
            pipeline.main([self.path, 'tracks'])
        self.assertIn('tracks needs vggt, features', str(e.exception))

    def test_mark_records_outputs_made_elsewhere(self):
        self.assertEqual(pipeline.main([self.path, '--mark', 'frames']), 0)
        s = specmod.load(self.path)
        st = pipeline.status(s, pipeline.load_state(s), pipeline.digests(s))
        self.assertEqual(st['frames'], 'done')
        self.assertEqual(st['vggt'], 'missing')

    def test_the_dense_cloud_runs_only_by_name(self):
        self.assertIn('dense', pipeline.OPTIONAL)
        self.assertNotIn('dense', pipeline.STAGES['export'][3] + pipeline.STAGES['locdb'][3] + pipeline.STAGES['check'][3])


class EventsTest(unittest.TestCase):
    def test_the_route_is_split_at_its_events(self):
        text = MINIMAL.format(work='w') + '''[follow]
prefix = "Cave"
[[events]]
kind = "combat"
at = 12
label = "鱼群"
[[events]]
kind = "interact"
at = 17
label = "拉杆"
node = "Cave.Lever"
'''
        nodes, events = follow_nodes(specmod.load(write(text)), [[0, 0, 0.1, 0.1]], 70.4)
        self.assertEqual([n['name'] for n in nodes], ['Cave.Leg1', 'Cave.Combat1', 'Cave.Leg2', 'Cave.Leg3'])
        targets = [n['action']['navigate']['target'] for n in nodes if n['action']['type'] == 'AliceNavigate']
        self.assertEqual(targets, [{'kind': 'map_route', 'from': 10, 'to': 12}, {'kind': 'map_route', 'from': 12, 'to': 17},
                                   {'kind': 'map_route', 'from': 17}])
        nexts = {n['name']: [r['node'] for r in n.get('next', [])] for n in nodes}
        self.assertEqual(nexts, {'Cave.Leg1': ['Cave.Combat1'], 'Cave.Combat1': ['Cave.Leg2'],
                                 'Cave.Leg2': ['Cave.Lever'], 'Cave.Leg3': []})
        swims = [n['action']['navigate']['follow']['swim'] for n in nodes if n['action']['type'] == 'AliceNavigate']
        self.assertEqual(swims, [[], [[15, 20]], [[15, 20]]])
        self.assertEqual([e['placeholder'] for e in events], [True, False])

    def test_a_flown_segment_takes_off_with_the_spec_key(self):
        text = MINIMAL.format(work='w').replace('move = "swim"', 'move = "fly"')
        with self.assertRaises(specmod.SpecError) as e:
            specmod.load(write(text))
        self.assertIn('follow.take_off', str(e.exception))
        nodes, _ = follow_nodes(specmod.load(write(text + '[follow]\ntake_off = "V"\n')), [[0, 0, 0.1, 0.1]], 70.4)
        self.assertEqual(nodes[0]['action']['navigate']['follow'], {'swim': [], 'fly': [[15, 20]], 'take_off': 'V'})

    def test_an_event_stands_on_the_route_frame_nearest_its_time(self):
        T = np.array([10.0, 10.5, 11.0])
        C = np.array([[0, 0, 0], [1, 0, 0], [2, 0, 0]], float)
        ev = export_map.events([dict(kind='combat', at=10.6, label='鱼群', note='小心')], T, C)
        self.assertEqual(ev, [dict(kind='combat', t=10.6, label='鱼群', at=[1.0, 0.0, 0.0], note='小心')])


class PairsTest(unittest.TestCase):
    def test_pairs_join_the_frames_nearest_in_order(self):
        self.assertEqual(lightmap.near_pairs(4, 2), [(0, 1), (0, 2), (1, 2), (1, 3), (2, 3)])
        self.assertEqual(lightmap.near_pairs(2, 6), [(0, 1)])

    def test_keypoints_inside_a_box_are_dropped(self):
        kp = np.array([[5, 5], [50, 50], [10, 99]], float)
        self.assertEqual(outside(kp, [[0, 0, 20, 20], [0, 90, 20, 20]]).tolist(), [False, True, False])


class KeyframesTest(unittest.TestCase):
    def test_a_keyframe_is_where_the_scene_moved(self):
        # frames 0-9 gameplay: the scene shifts 1% of the width a frame; 10-11 a menu; 12-15 standing still
        times = [i * 0.1 for i in range(16)]
        game = [True] * 10 + [False] * 2 + [True] * 4
        pos = [0.01 * i for i in range(10)] + [0, 0] + [0.5] * 4
        key = stage_frames.select(times, game, lambda a, b: abs(pos[b] - pos[a]), min_shift=0.03, max_gap=2.0)
        self.assertEqual([i for i, k in enumerate(key) if k], [0, 3, 6, 9, 12])       # every third, and the first after the menu
        # standing still: one keyframe every max_gap; a frame whose motion cannot be told is kept
        times = [i * 0.5 for i in range(9)]
        key = stage_frames.select(times, [True] * 9, lambda a, b: None if b == 2 else 0.0, min_shift=0.03, max_gap=2.0)
        self.assertEqual([i for i, k in enumerate(key) if k], [0, 2, 6])
        # min_shift 0 keeps every gameplay frame
        self.assertEqual(sum(stage_frames.select(times, [True] * 9, lambda a, b: 0.0, 0.0, 2.0)), 9)

    def test_motion_is_the_shift_of_the_scene_outside_the_boxes(self):
        import cv2
        rng = np.random.default_rng(0)
        base = cv2.GaussianBlur((rng.random((270, 600)) * 255).astype(np.uint8), (0, 0), 2)
        base = cv2.cvtColor(cv2.normalize(base, None, 0, 255, cv2.NORM_MINMAX), cv2.COLOR_GRAY2BGR)
        m = stage_frames.Motion([[0, 0, 100, 270]], (480, 270))
        a, b = m.gray(base[:, 0:480]), m.gray(base[:, 24:504])                 # the scene moved 24 of 480 pixels
        self.assertAlmostEqual(m.shift(a, m.corners(a), b), 0.05, delta=0.005)
        self.assertEqual(float((m.corners(a).reshape(-1, 2)[:, 0] < 100).sum()), 0)   # no corner inside the box
        self.assertIsNone(m.shift(a, m.corners(a), m.gray(np.zeros((270, 480, 3), np.uint8))))    # nothing to follow


# ---------- a synthetic scene: a wall 10 units in front of a camera that walks and turns ----------
HW, IMG = (96, 160), (320, 192)           # the model's image (h, w); the video frame (w, h)
FOCAL = 140.0
K = np.array([[FOCAL, 0, HW[1] / 2 - 0.5], [0, FOCAL, HW[0] / 2 - 0.5], [0, 0, 1]])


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


def window(path, frames, scale=1.0, R0=np.eye(3), t0=np.zeros(3)):
    """A window file whose world is the scene moved by x = scale R0 x_w + t0."""
    ext, depth = [], []
    for i in frames:
        R, C = camera(i)
        ext.append(np.concatenate([R @ R0, (R @ (t0 - C) / scale)[:, None]], 1))
        depth.append(wall_depth(R, C) / scale)
    np.savez(path, names=np.array([f'main/f{i:03d}.png' for i in frames]), t=np.array([i / 10 for i in frames]),
             extrinsic=np.array(ext), intrinsic=np.array([K] * len(frames)), depth=np.array(depth),
             depth_conf=np.ones((len(frames), *HW), np.float32), image_hw=np.array(HW))


def to_image(u, v):
    """Model pixels to video-frame pixels (centres at integers)."""
    return np.stack([(u + 0.5) * IMG[0] / HW[1] - 0.5, (v + 0.5) * IMG[1] / HW[0] - 0.5], -1)


def see(i, X):
    """Where frame i sees scene points X, in video-frame pixels."""
    R, C = camera(i)
    cam = (X - C) @ R.T
    return to_image(K[0, 0] * cam[:, 0] / cam[:, 2] + K[0, 2], K[1, 1] * cam[:, 1] / cam[:, 2] + K[1, 2])


class LightMapTest(unittest.TestCase):
    def setUp(self):
        self.dir = pathlib.Path(tempfile.mkdtemp())
        window(self.dir / 'win000.npz', range(0, 8))
        # the second window has another world: turned, shifted and at 2.5 times the scale
        self.sim = (2.5, rot_y(20), np.array([1.0, -2.0, 0.5]))
        window(self.dir / 'win001.npz', range(3, 12), *self.sim)
        self.wins = wins = lightmap.load_windows(self.dir)
        self.sims, self.links = lightmap.chain(wins)
        self.frames = lightmap.frames(wins, self.sims, conf_quantile=0.0)
        self.wall = np.array([[x, y, 10.0] for x in (-1.5, 0.5, 2.5) for y in (-1.0, 0.0, 1.0)])

    def test_the_windows_chain_into_the_first_ones_frame(self):
        s, R, t = self.sims[1]
        self.assertAlmostEqual(s, self.sim[0], places=3)
        self.assertLess(lightmap.rot_deg(R, self.sim[1]), 0.01)
        np.testing.assert_allclose(t, self.sim[2], atol=1e-3)
        self.assertEqual(self.links[0]['shared'], 5)
        self.assertEqual(self.wins[0].stride, 1)
        self.assertLess(self.links[0]['rotation_residual'], 0.01)
        self.assertEqual(len(self.frames), 12)
        for i in (0, 5, 11):          # frame 5 comes from the window where it sits more centrally
            f = self.frames[f'main/f{i:03d}.png']
            np.testing.assert_allclose(f.C, camera(i)[1], atol=2e-3)
            self.assertLess(lightmap.rot_deg(f.R, camera(i)[0]), 0.01)

    def test_a_keypoint_lifts_to_the_point_it_shows(self):
        grid = np.array([[x, y, 10.0] for x in np.linspace(-4, 12, 17) for y in (-1.0, 0.0, 1.0)])
        for i in (1, 6, 10):
            f = self.frames[f'main/f{i:03d}.png']
            kp = see(i, grid)
            inside = (kp[:, 0] > 0) & (kp[:, 0] < IMG[0] - 1) & (kp[:, 1] > 0) & (kp[:, 1] < IMG[1] - 1)
            self.assertGreater(inside.sum(), 6)
            X, ok, z = f.lift(kp, IMG)
            self.assertEqual(ok.tolist(), inside.tolist())      # a keypoint outside the picture has no depth
            np.testing.assert_allclose(X[ok], grid[ok], atol=0.02)
            uv, depth = f.project(grid, IMG)
            np.testing.assert_allclose(uv, kp, atol=1e-6)
            self.assertTrue((depth > 0).all())

    def test_what_moves_against_the_scene_does_not_verify(self):
        fa, fb = self.frames['main/f002.png'], self.frames['main/f006.png']
        kpa, kpb = see(2, self.wall), see(6, self.wall)
        kpb[0] += [0, 40]             # something that moved up while the camera walked sideways: a fish
        lifts = fa.lift(kpa, IMG)[:2], fb.lift(kpb, IMG)[:2]
        self.assertEqual(lightmap.verify(fa, fb, kpa, kpb, *lifts, IMG, max_px=3).tolist(), [False] + [True] * 8)
        # without depth the poses alone decide: the scene's points lie on each other's epipolar lines
        none = (np.zeros((9, 3)), np.zeros(9, bool))
        self.assertEqual(lightmap.verify(fa, fb, kpa, kpb, none, none, IMG, max_px=3).tolist(), [False] + [True] * 8)
        self.assertLess(lightmap.epipolar(fa, fb, kpa[1:], kpb[1:], IMG).max(), 0.01)

    def test_a_track_holds_one_keypoint_of_an_image(self):
        # keypoints 0-2 are frames 0, 1, 2 seeing one point; 3 and 4 are frames 1 and 2 seeing another
        tr = lightmap.Tracks([0, 1, 2, 1, 2])
        tr.join(np.array([0, 1, 3]), np.array([1, 2, 4]))
        tr.join(np.array([0]), np.array([4]))          # a wrong match: it would bring frames 1 and 2 in twice
        lab = tr.labels()
        self.assertEqual(tr.refused, 1)
        self.assertEqual(len(set(lab[:3])), 1)
        self.assertEqual(len(set(lab[3:])), 1)
        self.assertNotEqual(lab[0], lab[3])

    def scene(self, frames, pts):
        """Keypoints of pts in each of frames (those inside the picture): the
        arrays lightmap.points takes, with one track per point."""
        fl = [self.frames[f'main/f{i:03d}.png'] for i in frames]
        kp, image_of, labels, xyz, ok = [], [], [], [], []
        for j, (i, f) in enumerate(zip(frames, fl)):
            uv = see(i, pts)
            X, good, _ = f.lift(uv, IMG)
            for k in np.flatnonzero(good):
                kp.append(uv[k]); image_of.append(j); labels.append(k); xyz.append(X[k]); ok.append(True)
        return (np.array(labels), np.array(image_of), np.arange(len(frames)), np.array(kp), lightmap.cameras(fl, IMG),
                np.array(xyz), np.array(ok))

    def test_points_are_triangulated_where_the_camera_moved(self):
        pts = np.array([[x, y, z] for x in (0.0, 1.0, 2.0, 3.0) for y in (-1.0, 1.0) for z in (10.0,)])
        labels, image_of, rank, kp, cams, xyz, ok = self.scene(range(0, 8), pts)
        ok[:] = False                                   # no depth at all: the rays alone
        moved = int(np.flatnonzero((labels == 0) & (image_of == 3))[0])
        kp[moved] += [0, 25]                            # one keypoint of a track that is not the point
        pt = lightmap.points(labels, image_of, rank, kp, cams, xyz, ok, max_px=3, window=4)
        self.assertFalse(pt['keep'][moved])
        keep = pt['keep']
        self.assertEqual(int(keep.sum()), len(labels) - 1)
        self.assertTrue(pt['tri'][keep].all())
        np.testing.assert_allclose(pt['xyz'][keep], pts[labels[keep]], atol=0.05)
        # what the rest of the map says of a keypoint, without its own ray
        np.testing.assert_allclose(pt['loo'][keep], pts[labels[keep]], atol=0.08)
        self.assertEqual(sorted(set(pt['size'][keep].tolist()))[0] >= 2, True)

    def test_points_take_the_depth_where_the_camera_stood(self):
        pts = np.array([[0.5, 0.0, 10.0], [1.5, 0.5, 10.0]])
        labels, image_of, rank, kp, cams, xyz, ok = self.scene([4, 4, 4], pts)       # three frames from one place
        pt = lightmap.points(labels, image_of, rank, kp, cams, xyz, ok, max_px=3, window=4)
        self.assertTrue(pt['keep'].all())
        self.assertFalse(pt['tri'].any())
        np.testing.assert_allclose(pt['xyz'], pts[labels], atol=0.02)
        ok[:] = False                                   # neither rays that cross nor depth: nothing to place them by
        self.assertFalse(lightmap.points(labels, image_of, rank, kp, cams, xyz, ok, max_px=3, window=4)['keep'].any())

    def test_a_frame_localizes_from_the_others_lifts(self):
        pts = np.array([[x, y, 10.0] for x in np.linspace(-2, 8, 21) for y in np.linspace(-1.5, 1.5, 5)])
        f = self.frames['main/f004.png']
        lifted, ok, _ = self.frames['main/f009.png'].lift(see(9, pts), IMG)
        ok &= f.lift(see(4, pts), IMG)[1]                      # seen by both frames
        self.assertGreater(ok.sum(), 20)
        R, C, inl = stage_check.pnp(see(4, pts)[ok] + 0.5, lifted[ok], FOCAL * IMG[0] / HW[1], IMG, max_px=2)
        self.assertEqual(inl, int(ok.sum()))
        self.assertLess(np.linalg.norm(C - f.C), 0.05)
        self.assertLess(lightmap.rot_deg(R, f.R), 0.3)

    def test_depth_kept_at_every_second_pixel_lifts_the_same(self):
        z = dict(np.load(self.dir / 'win000.npz'))
        z['depth'], z['depth_conf'], z['depth_stride'] = z['depth'][:, ::2, ::2], z['depth_conf'][:, ::2, ::2], np.array(2)
        d = pathlib.Path(tempfile.mkdtemp())
        np.savez(d / 'win000.npz', **z)
        wins = lightmap.load_windows(d)
        self.assertEqual(wins[0].stride, 2)
        f = lightmap.frames(wins, lightmap.chain(wins)[0], conf_quantile=0.0)['main/f003.png']
        kp = see(3, self.wall)
        X, ok, _ = f.lift(kp, IMG)
        self.assertTrue(ok.any())
        np.testing.assert_allclose(X[ok], self.wall[ok], atol=0.03)

    def test_too_few_shared_frames_break_the_chain(self):
        window(self.dir / 'win002.npz', range(11, 16))
        with self.assertRaises(lightmap.ChainError):
            lightmap.chain(lightmap.load_windows(self.dir))


class CheckTest(unittest.TestCase):
    def test_runs_of_frames_that_do_not_localize_are_blind_stretches(self):
        t = 100 + np.arange(40) * 0.1
        located = np.ones(40, bool)
        located[[5]] = False                     # one frame alone: the follower coasts over it
        located[[10, 11, 13, 14]] = False        # a run, with one frame in it that did localize
        located[[30, 31, 32]] = False
        self.assertEqual(stage_check.blind_runs(t, located, 0.1), [[100.8, 101.6], [102.8, 103.4]])

    def test_a_leg_gets_the_blind_stretches_inside_it(self):
        text = MINIMAL.format(work='w') + '[[events]]\nkind = "wait"\nat = 14\nlabel = "门"\n'
        nodes, _ = follow_nodes(specmod.load(write(text)), [], 70.0, blind=[[11.0, 11.6], [16.2, 16.9]])
        legs = [n['action']['navigate']['follow'] for n in nodes if n['action']['type'] == 'AliceNavigate']
        self.assertEqual(legs, [{'swim': [], 'blind': [[11.0, 11.6]]}, {'swim': [[15, 20]], 'blind': [[16.2, 16.9]]}])


    def test_a_step_far_longer_than_usual_is_a_jump(self):
        # walking 1 unit a frame, standing still, a 10-unit jump, and a menu gap
        xs = [0, 1, 2, 2, 2, 3, 13, 14, 15, 40]
        ts = [0, .1, .2, .3, .4, .5, .6, .7, .8, 9.0]
        route = [[t, x, 0, 0] for t, x in zip(ts, xs)]
        self.assertEqual(step_jumps(route, 8, 0.15), [(.6, 10.0)])
        self.assertEqual(step_jumps(route, 12, 0.15), [])


class ExportTest(unittest.TestCase):
    def test_the_map_frame_is_a_rotation_and_the_locdb_follows_it(self):
        work = pathlib.Path(tempfile.mkdtemp())
        text = MINIMAL.replace('name = "m"', f'name = "m"\nmaps_root = "{work.as_posix()}/maps"')
        s = specmod.load(write(text.format(work=work.as_posix())))
        n = 20
        Rs = np.array([camera(i)[0] for i in range(n)])
        Cs = np.array([camera(i)[1] for i in range(n)])
        pts = np.array([[0, 0, 10.0], [1, 1, 10.0], [2, -1, 10.0]])
        lm = dict(names=np.array([f'main/f{i:03d}.png' for i in range(n)]), t=10 + np.arange(n) * 0.5, R=Rs, C=Cs,
                  K=np.array([K] * n), hw=np.array(HW), size=np.array(IMG), offsets=np.array([0, 2] + [3] * (n - 1)),
                  kp=np.zeros((3, 2), np.float32), desc=np.zeros((3, 128), np.float16), rgb=np.full((3, 3), 200, np.uint8),
                  xyz=pts.astype(np.float32), track=np.array([0, 1, 0], np.int32), track_size=np.array([2, 1, 2]))
        cloud, rgb, when = export_map.track_points(lm)
        np.testing.assert_allclose(cloud, [(pts[0] + pts[2]) / 2, pts[1]], atol=1e-6)      # a track's keypoints, averaged
        meta = export_map.export(s, lm, None, frames_total=25)
        rot, centre, scale = np.array(meta['frame']['rotation']), np.array(meta['frame']['centre']), meta['frame']['scale']
        self.assertAlmostEqual(float(np.linalg.det(rot)), 1.0, places=9)
        route = np.array(meta['route'])
        self.assertAlmostEqual(float(np.linalg.norm(route[:, 1:4].max(0) - route[:, 1:4].min(0))), 100, delta=0.1)
        self.assertLess(route[-1, 3], route[0, 3])                       # the route runs toward -Z
        self.assertEqual(meta['stats']['images'], n)
        self.assertEqual(meta['stats']['frames'], 25)
        self.assertEqual(meta['stats']['points'], 2)                     # one point per track
        self.assertEqual(route[:, 7].tolist(), [0] * 10 + [1] * 10)
        info = export_map.pack_locdb(s, lm, np.eye(n, 8), meta)
        z = np.load(s.map_dir / 'loc' / 'locdb.npz')
        np.testing.assert_allclose(np.einsum('nij,nj->ni', z['R'], z['C']) + z['tvec'], 0, atol=1e-9)
        np.testing.assert_allclose(z['C'], scale * (Cs - centre) @ rot.T, atol=1e-9)
        np.testing.assert_allclose(z['xyz'], scale * (pts - centre) @ rot.T, atol=1e-3)
        # a map point still projects to the same pixel through the moved camera
        cam_before = (pts[0] - Cs[3]) @ Rs[3].T
        cam_after = (z['xyz'][0] - z['C'][3]) @ z['R'][3].T
        np.testing.assert_allclose(cam_after / cam_after[2], cam_before / cam_before[2], atol=1e-4)
        self.assertEqual(info['pose'], dict(max_error_px=16.0, at_width=1920))
        self.assertAlmostEqual(info['camera']['focal'], FOCAL * IMG[0] / HW[1], places=6)
        self.assertEqual(json.loads((s.map_dir / 'map.json').read_text(encoding='utf-8'))['version'], export_map.FORMAT_VERSION)

    def test_the_character_stands_where_the_actor_box_looks(self):
        d = pathlib.Path(tempfile.mkdtemp())
        window(d / 'win000.npz', range(0, 8))
        wins = lightmap.load_windows(d)
        frames = lightmap.frames(wins, lightmap.chain(wins)[0], conf_quantile=0.0)
        text = MINIMAL.replace('name = "m"', f'name = "m"\nmaps_root = "{d.as_posix()}/maps"') + '[masks]\nactor = [[120, 56, 80, 80]]\n'
        s = specmod.load(write(text.format(work=d.as_posix())))
        names = sorted(frames)
        lm = dict(names=np.array(names), t=np.array([frames[n].t for n in names]), size=np.array(IMG))
        meta = dict(frame=dict(centre=[0, 0, 0], rotation=np.eye(3).tolist(), scale=2.0))
        arm = export_map.characters(s, lm, frames, meta)
        rows = json.loads((s.map_dir / 'loc' / 'characters.json').read_text(encoding='utf-8'))['character']
        self.assertEqual(len(rows), 8)
        # the box is the middle of the picture: the wall 10 units ahead of each camera, in map units (scale 2)
        for (t, x, y, z), n in zip(rows, names):
            self.assertAlmostEqual(z, 20.0, delta=0.2)
            self.assertAlmostEqual(np.linalg.norm(np.array([x, y, z]) / 2 - frames[n].C), 10.0, delta=0.6)
        self.assertAlmostEqual(arm, 20.0, delta=1.0)


if __name__ == '__main__':
    unittest.main()

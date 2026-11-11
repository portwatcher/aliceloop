"""Tests of the route map pipeline's logic that needs no GPU, video or model:
the build description, pairing, keyframes, the events, and the export (the
map's frame, its build and loc/). The light map's geometry, the check and
the pipeline's bookkeeping have their own test files.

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
import spec as specmod  # noqa: E402
from stage_check import follow_nodes, swim_spans  # noqa: E402
import stage_frames  # noqa: E402
from stage_features import outside  # noqa: E402

from synth import FOCAL, HW, IMG, K, MINIMAL, camera, rot, window, write  # noqa: E402

EXAMPLE = pathlib.Path(__file__).resolve().parent / 'examples' / 'clione-v2.toml'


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
            'the description: unknown keys titel': MINIMAL.replace('name = "m"', 'name = "m"\ntitel = "x"'),
            'video: unknown keys fsp': MINIMAL.replace('end = 20', 'end = 20\nfsp = 10'),
            'gameplay: unknown keys refrence': MINIMAL + '[gameplay]\nrefrence = 12\n',
            'segment a: unknown keys mvoe': MINIMAL.replace('to = 15', 'to = 15\nmvoe = "swim"'),
            'check.max_jump_deg is now check.max_turn_deg_s': MINIMAL + '[check]\nmax_jump_deg = 30\n',
            'max_link_outliers is a share': MINIMAL + '[check]\nmax_link_outliers = 1.5\n',
        }
        for want, text in cases.items():
            with self.subTest(want), self.assertRaises(specmod.SpecError) as e:
                specmod.load(write(text.format(work='w')))
            self.assertIn(want, str(e.exception))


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


def level_camera(yaw, pitch):
    """A camera that does not roll: heading yaw degrees right of -Z, looking pitch degrees down (camera from world)."""
    y, p = np.radians(yaw), np.radians(pitch)
    fwd = np.array([np.sin(y) * np.cos(p), -np.sin(p), -np.cos(y) * np.cos(p)])
    right = np.cross(fwd, [0, 1, 0])
    right /= np.linalg.norm(right)
    return np.stack([right, np.cross(fwd, right), fwd])


class MapFrameTest(unittest.TestCase):
    def test_up_is_level_with_every_camera_whatever_its_pitch(self):
        rng = np.random.default_rng(1)
        n = 200
        C = np.stack([np.zeros(n), np.zeros(n), -np.linspace(0, 100, n)], 1)          # level ground along -Z
        for spread in (20, 60, 180):
            R = np.array([level_camera(a, 20) for a in rng.uniform(-spread, spread, n)])
            with self.subTest(spread=spread):
                np.testing.assert_allclose(export_map.up_axis(R), [0, 1, 0], atol=1e-9)
                centre, rot_, scale = export_map.map_frame(np.arange(n) * 0.2, C, R, lambda t: 0, {0})
                Cw = (C - centre) @ rot_.T * scale
                self.assertLess(np.ptp(Cw[:, 1]), 1e-6)                     # a level route stays level
                # the mean camera up of before leaned with the pitch: about 17-20 degrees here
                U = -R[:, 1, :]
                old = U.mean(0) / np.linalg.norm(U.mean(0))
                if spread < 180:
                    self.assertGreater(np.degrees(np.arccos(old @ [0, 1, 0])), 15)
        # a camera that kept one heading fixes only a plane: up is the mean camera up within it
        R = np.array([level_camera(5, 10)] * 10)
        up = export_map.up_axis(R)
        self.assertAlmostEqual(float(up @ R[0, 0]), 0.0, places=9)
        self.assertGreater(float(up @ [0, 1, 0]), 0.9)
        # a world turned upside down: up is still on the cameras' side
        flip = rot([1, 0, 0], 180)
        np.testing.assert_allclose(export_map.up_axis(np.array([level_camera(a, 20) @ flip.T for a in (0, 50, 100)])),
                                   flip @ [0, 1, 0], atol=1e-9)

    def test_a_frame_outside_every_segment_takes_the_nearest(self):
        of = export_map.segment_of([('a', 10, 15), ('b', 17, 20)])
        self.assertEqual([of(t) for t in (9, 10, 14.9, 15.5, 16.5, 18, 20, 25)], [0, 0, 0, 0, 1, 1, 1, 1])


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
        on_disk = json.loads((s.map_dir / 'map.json').read_text(encoding='utf-8'))
        self.assertEqual(on_disk['version'], export_map.FORMAT_VERSION)
        # the build: in map.json and loc/, the same for the same inputs, another for another light map
        self.assertEqual((on_disk['build'], info['build'], info['version']), (meta['build'], meta['build'], 3))
        self.assertEqual(len(meta['build']), 12)
        self.assertEqual(export_map.build_id(s, dict(lm)), meta['build'])
        moved = dict(lm, xyz=lm['xyz'] + np.float32(0.01))
        self.assertNotEqual(export_map.build_id(s, moved), meta['build'])
        with self.assertRaises(ValueError):                 # a loc/ for another map.json is refused, the old one kept
            export_map.pack_locdb(s, moved, np.eye(n, 8), meta)
        self.assertEqual(json.loads((s.map_dir / 'loc' / 'locdb.json').read_text(encoding='utf-8'))['build'], meta['build'])
        self.assertEqual(sorted(p.name for p in s.map_dir.iterdir()), ['loc', 'map.json', 'points.bin'])   # nothing left beside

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
        rows = json.loads((s.work / 'characters.json').read_text(encoding='utf-8'))['character']    # locdb puts it in loc/
        self.assertEqual(len(rows), 8)
        # the box is the middle of the picture: the wall 10 units ahead of each camera, in map units (scale 2)
        for (t, x, y, z), n in zip(rows, names):
            self.assertAlmostEqual(z, 20.0, delta=0.2)
            self.assertAlmostEqual(np.linalg.norm(np.array([x, y, z]) / 2 - frames[n].C), 10.0, delta=0.6)
        self.assertAlmostEqual(arm, 20.0, delta=1.0)


if __name__ == '__main__':
    unittest.main()

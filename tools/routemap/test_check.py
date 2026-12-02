"""Tests of stage check: the self check's gating, blind stretches, turn and
step checks with thinned keyframes, the links, and the follow legs.

  python -m unittest discover -s tools/routemap -p "test_*.py"
"""
import json
import pathlib
import sys
import tempfile
import unittest

import numpy as np

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import spec as specmod  # noqa: E402
import stage_check  # noqa: E402
from stage_check import follow_nodes, step_jumps  # noqa: E402
from synth import HW, IMG, K, MINIMAL, camera, see, write  # noqa: E402

LIMITS = dict(specmod.DEFAULTS['check'])


def lightmap_of(n=20, pts_per_frame=300, seed=0, t0=10.0, dt=0.2):
    """A light map of n frames of the synthetic camera, with check matches:
    every frame sees points of the wall, at the positions the map gives them."""
    rng = np.random.default_rng(seed)
    pts = np.stack([rng.uniform(-6, 40, 8000), rng.uniform(-3, 3, 8000), np.full(8000, 10.0)], 1)
    R = np.array([camera(i)[0] for i in range(n)])
    C = np.array([camera(i)[1] for i in range(n)])
    fr, uv, xyz, kpi = [], [], [], []
    for q in range(n):
        p = see(q, pts)
        inside = np.flatnonzero((p[:, 0] > 1) & (p[:, 0] < IMG[0] - 2) & (p[:, 1] > 1) & (p[:, 1] < IMG[1] - 2))[:pts_per_frame]
        fr.append(np.full(len(inside), q)); uv.append(p[inside]); xyz.append(pts[inside]); kpi.append(q * 10000 + inside)
    offsets = np.arange(n + 1) * 60
    return dict(names=np.array([f'main/f{i:03d}.png' for i in range(n)]), t=t0 + np.arange(n) * dt, R=R, C=C,
                K=np.array([K] * n), hw=np.array(HW), size=np.array(IMG), offsets=offsets,
                track=np.arange(offsets[-1]) % 500, chk_frame=np.concatenate(fr), chk_uv=np.concatenate(uv),
                chk_xyz=np.concatenate(xyz), chk_kp=np.concatenate(kpi))


class SelfCheckTest(unittest.TestCase):
    def test_a_frame_is_located_where_the_map_has_it(self):
        lm = lightmap_of()
        sc = stage_check.self_check(lm, max_px=8)
        self.assertTrue((sc[:, 0] >= 100).all())
        self.assertLess(np.nanmax(sc[:, 1]), 1e-3)
        self.assertLess(np.nanmax(sc[:, 2]), 0.1)
        self.assertTrue(stage_check.located(sc, LIMITS).all())

    def test_inliers_are_the_frames_own_keypoints_each_once(self):
        lm = lightmap_of()
        sel = lm['chk_frame'] == 3
        n3 = int(sel.sum())
        for k in ('chk_frame', 'chk_uv', 'chk_xyz', 'chk_kp'):         # each keypoint matched in a second frame too
            lm[k] = np.concatenate([lm[k], lm[k][sel]])
        sc = stage_check.self_check(lm, max_px=8)
        self.assertEqual(int(sc[3, 0]), n3)

    def test_a_frame_the_rest_of_the_map_puts_elsewhere_is_not_located(self):
        lm = lightmap_of()
        sel = lm['chk_frame'] == 7
        lm['chk_xyz'][sel] += [0.8, 0, 0]          # its neighbours' points, shifted: every match an inlier, the pose off
        sc = stage_check.self_check(lm, max_px=8)
        self.assertGreaterEqual(sc[7, 0], 100)
        loc = stage_check.located(sc, LIMITS)
        self.assertFalse(loc[7])
        self.assertEqual(int(loc.sum()), 19)
        self.assertGreater(sc[7, 1], LIMITS['max_position_share'])

    def test_without_check_matches_the_light_map_must_be_rebuilt(self):
        lm = lightmap_of()
        del lm['chk_frame']
        with self.assertRaises(stage_check.CheckFailed):
            stage_check.self_check(lm, max_px=8)


class GapsTest(unittest.TestCase):
    def test_runs_of_frames_that_do_not_localize_are_blind_stretches(self):
        t = 100 + np.arange(40) * 0.1
        located = np.ones(40, bool)
        located[[5]] = False                     # one frame alone: the follower coasts over it
        located[[10, 11, 13, 14]] = False        # a run, with one frame in it that did localize
        located[[30, 31, 32]] = False
        self.assertEqual(stage_check.blind_runs(t, located, 0.15), [[100.8, 101.6], [102.8, 103.4]])

    def test_thinned_keyframes_still_form_blind_runs(self):
        t = np.array([0, .6, 1.2, 1.8, 2.4, 6.0, 6.6])          # keyframes 0.6 s apart, then a menu of 3.6 s
        located = np.array([False, False, False, False, True, False, False])
        spec = specmod.load(write(MINIMAL.format(work='w') + '[keyframes]\nmin_shift = 0.02\nmax_gap_s = 2.0\n'))
        gap = stage_check.max_gap(spec)
        self.assertAlmostEqual(gap, 2.3)
        self.assertEqual(stage_check.blind_runs(t, located, gap), [[-0.2, 2.0]])
        # every gameplay frame kept (min_shift 0): gaps of a frame period, a 0.6 s gap is a cut
        self.assertAlmostEqual(stage_check.max_gap(specmod.load(write(MINIMAL.format(work='w')))), 0.3)
        self.assertEqual(stage_check.blind_runs(t, located, 0.3), [])

    def test_turns_are_rates(self):
        # 5 frames a second turning 30 degrees a frame (150 degrees a second: an ordinary turn), then a flip
        R = [np.eye(3)]
        from synth import rot_y
        for i in range(1, 6):
            R.append(rot_y(30 * i))
        R.append(rot_y(150 + 180))
        lm = dict(t=np.arange(7) * 0.2, R=np.array(R))
        rate = stage_check.turn_rates(lm, 0.3)
        np.testing.assert_allclose(rate[1:6], 150, atol=1e-6)
        self.assertAlmostEqual(rate[6], 900, places=3)
        self.assertTrue(np.isnan(rate[0]))
        self.assertLess(np.nanmax(rate[:6]), LIMITS['max_turn_deg_s'])
        # thinned keyframes 0.6 s apart: the rate is still measured, and a flip there still shows
        lm = dict(t=np.array([0, .6, 1.2]), R=np.array([np.eye(3), rot_y(60), rot_y(60 + 180)]))
        rate = stage_check.turn_rates(lm, 2.3)
        self.assertAlmostEqual(rate[1], 100, places=3)
        self.assertGreater(rate[2], 250)
        # frames so far apart that a flip is under the limit are counted, not passed silently
        self.assertEqual(stage_check.unchecked_turns(dict(t=np.array([0, .2, 1.2, 1.4])), 2.3, 600), 1)

    def test_a_step_far_faster_than_usual_is_a_jump(self):
        # walking 10 units a second, standing still, a 10-unit jump in 0.1 s, and a menu gap
        xs = [0, 1, 2, 2, 2, 3, 13, 14, 15, 40]
        ts = [0, .1, .2, .3, .4, .5, .6, .7, .8, 9.0]
        route = [[t, x, 0, 0] for t, x in zip(ts, xs)]
        self.assertEqual(step_jumps(route, 8, 0.15), [(.6, 10.0)])
        self.assertEqual(step_jumps(route, 12, 0.15), [])
        # thinned keyframes: a 3-unit step over 0.3 s is the usual pace, not a jump
        route = [[0, 0, 0, 0], [.1, 1, 0, 0], [.4, 4, 0, 0], [.5, 5, 0, 0], [.6, 6, 0, 0]]
        self.assertEqual(step_jumps(route, 2, 2.3), [])


class LinksTest(unittest.TestCase):
    def test_a_link_is_judged_by_its_worst_frame_and_its_disagreeing_frames(self):
        good = dict(window=1, shared=10, rotation_residual=0.5, rotation_residual_max=1.2, scale_spread=0.02, outliers=[])
        self.assertEqual(stage_check.link_problems([good], LIMITS), [])
        worst = dict(good, rotation_residual_max=7.5)
        self.assertIn('rotation residual up to 7.5', stage_check.link_problems([worst], LIMITS)[0])
        split = dict(good, outliers=['a', 'b', 'c', 'd'])
        self.assertIn('4 of 10 shared frames disagree', stage_check.link_problems([split], LIMITS)[0])
        self.assertEqual(stage_check.link_problems([dict(good, outliers=['a', 'b'])], LIMITS), [])


class RunCheckTest(unittest.TestCase):
    def setUp(self):
        self.work = pathlib.Path(tempfile.mkdtemp())
        text = MINIMAL.replace('name = "m"', f'name = "m"\nmaps_root = "{self.work.as_posix()}/maps"')
        self.spec = specmod.load(write(text.format(work=self.work.as_posix())))

    def save(self, lm, links=()):
        np.savez(self.work / 'lightmap.npz', **lm)
        (self.work / 'chain.json').write_text(json.dumps(dict(links=list(links))), encoding='utf-8')

    def test_a_good_map_passes_and_its_report_is_written(self):
        self.save(lightmap_of(n=30, t0=10.0, dt=0.2))
        out = stage_check.run_check(self.spec, lambda m: None)
        self.assertEqual((out['passed'], out['located'], out['blind']), (True, 1.0, []))
        report = json.loads((self.spec.map_dir / 'check.json').read_text(encoding='utf-8'))
        self.assertEqual([s['segment'] for s in report['segments']], ['a', 'b'])
        self.assertIn('position_max', report['segments'][0])
        self.assertIn('turn_max_deg_s', report['segments'][0])

    def test_a_map_that_puts_frames_elsewhere_fails(self):
        lm = lightmap_of(n=30, t0=10.0, dt=0.2)
        sel = (lm['chk_frame'] >= 5) & (lm['chk_frame'] < 28)
        lm['chk_xyz'][sel] += [0.8, 0, 0]
        self.save(lm)
        with self.assertRaises(stage_check.CheckFailed) as e:
            stage_check.run_check(self.spec, lambda m: None)
        self.assertIn('localize from the rest of the map', str(e.exception))
        self.assertIn('no frame localizes from', str(e.exception))
        report = json.loads((self.spec.map_dir / 'check.json').read_text(encoding='utf-8'))
        self.assertFalse(report['passed'])
        self.assertEqual(len(report['blind']), 1)


class FollowTest(unittest.TestCase):
    def test_a_leg_gets_the_blind_stretches_inside_it_and_the_map_build(self):
        text = MINIMAL.format(work='w') + '[[events]]\nkind = "wait"\nat = 14\nlabel = "门"\n'
        nodes, _ = follow_nodes(specmod.load(write(text)), [], 70.0, blind=[[11.0, 11.6], [16.2, 16.9]], build='0123abcd4567')
        legs = [n['action']['navigate'] for n in nodes if n['action']['type'] == 'AliceNavigate']
        self.assertEqual([leg['follow'] for leg in legs],
                         [{'swim': [], 'blind': [[11.0, 11.6]]}, {'swim': [[15, 20]], 'blind': [[16.2, 16.9]]}])
        self.assertEqual({leg['localizer']['map3d']['map_build'] for leg in legs}, {'0123abcd4567'})
        nodes, _ = follow_nodes(specmod.load(write(text)), [], 70.0)            # a map from before builds: no map_build
        self.assertNotIn('map_build', nodes[0]['action']['navigate']['localizer']['map3d'])


if __name__ == '__main__':
    unittest.main()

"""Tests of the light map's geometry on a synthetic scene (synth.py): the
chain of windows, lifting and projecting, verification, tracks and points.

  python -m unittest discover -s tools/routemap -p "test_*.py"
"""
import pathlib
import sys
import tempfile
import unittest

import numpy as np

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import lightmap  # noqa: E402
import stage_check  # noqa: E402
from synth import FOCAL, HW, IMG, camera, rot, rot_y, see, window  # noqa: E402


def pose_errors(frames, n, camera_of=camera):
    """The largest centre and rotation errors of frames 0..n-1 against the truth."""
    errC = max(np.linalg.norm(frames[f'main/f{i:03d}.png'].C - camera_of(i)[1]) for i in range(n))
    errR = max(lightmap.rot_deg(frames[f'main/f{i:03d}.png'].R, camera_of(i)[0]) for i in range(n))
    return errC, errR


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
        self.assertEqual((self.links[0]['shared'], self.links[0]['method'], self.links[0]['outliers']), (5, 'depth', []))
        self.assertEqual(self.wins[0].stride, 1)
        self.assertLess(self.links[0]['rotation_residual_max'], 0.01)
        self.assertEqual(len(self.frames), 12)
        for i in (0, 5, 11):          # frame 5 is a blend of both windows' poses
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

    def test_where_the_camera_barely_moved_the_rotation_decides(self):
        # one place, the view turned 3 degrees, the centre off by pose jitter: epipolar lines are noise
        rng = np.random.default_rng(0)
        fa = self.frames['main/f004.png']
        R, C = camera(4)
        fb = lightmap.Frame('b', 0.5, 0, rot_y(3).T @ R, C + rng.normal(0, 1e-4, 3), fa.K, fa.depth, fa.valid, fa.hw)
        self.assertLess(lightmap.parallax_px(fa, fb, IMG), 0.1)
        pts = np.array([[x, y, 10.0] for x in np.linspace(-1, 3, 9) for y in (-1.0, 0.5)])
        kpa = see(4, pts)
        kpb = see(0, pts, camera_of=lambda _: (fb.R, fb.C))
        moved = kpb + 60 * np.stack([np.cos(np.arange(len(kpb))), np.sin(np.arange(len(kpb)))], 1)
        none = (np.zeros((len(kpa), 3)), np.zeros(len(kpa), bool))
        self.assertTrue(lightmap.verify(fa, fb, kpa, kpb, none, none, IMG, max_px=10).all())
        self.assertFalse(lightmap.verify(fa, fb, kpa, moved, none, none, IMG, max_px=10).any())
        # the epipolar test alone lets some of the moved ones through (the lines all but pass through them)
        self.assertGreater(int((lightmap.epipolar(fa, fb, kpa, moved, IMG) <= 10).sum()), 0)
        # a real step: the epipolar test again (the scene's points pass it)
        far = self.frames['main/f008.png']
        self.assertGreater(lightmap.parallax_px(fa, far, IMG), 10)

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

    def test_a_position_without_one_frame(self):
        pts = np.array([[x, y, 10.0] for x in (0.0, 1.0, 2.0) for y in (-1.0, 1.0)])
        labels, image_of, rank, kp, cams, xyz, ok = self.scene(range(0, 6), pts)
        ok[:] = False
        # keypoint p (point 0 in frame 2) without frame 3: frames 0, 1, 2, 4, 5 place it; without
        # frame 2 (its own) it is its leave-one-out position
        p = int(np.flatnonzero((labels == 0) & (image_of == 2))[0])
        pt = lightmap.points(labels, image_of, rank, kp, cams, xyz, ok, max_px=3, window=4,
                             exclude=(np.array([p, p]), np.array([3, 2])))
        np.testing.assert_allclose(pt['without'], [pts[0]] * 2, atol=0.05)
        np.testing.assert_allclose(pt['without'][1], pt['loo'][p], atol=1e-9)
        # a frame outside p's window does not place it: p's position stays what it is
        pt = lightmap.points(labels, image_of, rank, kp, cams, xyz, ok, max_px=3, window=2,
                             exclude=(np.array([p]), np.array([5])))
        np.testing.assert_allclose(pt['without'][0], pt['xyz'][p], atol=1e-9)
        # a track of two: without the other frame the point has only its own ray, and no depth
        labels, image_of, rank, kp, cams, xyz, ok = self.scene([2, 6], pts[:1])
        ok[:] = False
        pt = lightmap.points(labels, image_of, rank, kp, cams, xyz, ok, max_px=3, window=4,
                             exclude=(np.array([0]), np.array([1])))
        self.assertTrue(np.isnan(pt['without']).all())

    def test_points_take_the_depth_where_the_camera_stood(self):
        pts = np.array([[0.5, 0.0, 10.0], [1.5, 0.5, 10.0]])
        labels, image_of, rank, kp, cams, xyz, ok = self.scene([4, 4, 4], pts)       # three frames from one place
        pt = lightmap.points(labels, image_of, rank, kp, cams, xyz, ok, max_px=3, window=4)
        self.assertTrue(pt['keep'].all())
        self.assertFalse(pt['tri'].any())
        np.testing.assert_allclose(pt['xyz'], pts[labels], atol=0.02)
        ok[:] = False                                   # neither rays that cross nor depth: nothing to place them by
        self.assertFalse(lightmap.points(labels, image_of, rank, kp, cams, xyz, ok, max_px=3, window=4)['keep'].any())

    def test_points_without_any_track_of_two(self):
        cams = dict(R=np.eye(3)[None].repeat(2, 0), C=np.zeros((2, 3)), f=np.full((2, 2), 100.), c=np.full((2, 2), 50.))
        pt = lightmap.points(np.array([0, 1]), np.array([0, 1]), np.arange(2), np.zeros((2, 2)), cams, np.zeros((2, 3)),
                             np.zeros(2, bool), 3, 2, exclude=(np.array([0]), np.array([1])))
        self.assertFalse(pt['keep'].any())
        self.assertTrue(np.isnan(pt['without']).all())
        empty = lightmap.points(np.zeros(0, int), np.zeros(0, int), np.arange(2), np.zeros((0, 2)), cams, np.zeros((0, 3)),
                                np.zeros(0, bool), 3, 2)
        self.assertEqual(len(empty['keep']), 0)

    def test_a_frame_localizes_from_the_others_lifts(self):
        pts = np.array([[x, y, 10.0] for x in np.linspace(-2, 8, 21) for y in np.linspace(-1.5, 1.5, 5)])
        f = self.frames['main/f004.png']
        lifted, ok, _ = self.frames['main/f009.png'].lift(see(9, pts), IMG)
        ok &= f.lift(see(4, pts), IMG)[1]                      # seen by both frames
        self.assertGreater(ok.sum(), 20)
        R, C, inl = stage_check.pnp(see(4, pts)[ok] + 0.5, lifted[ok], FOCAL * IMG[0] / HW[1], IMG, max_px=2)
        self.assertEqual(len(inl), int(ok.sum()))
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

    def test_the_depth_gradient_limit_is_per_pixel_whatever_the_stride(self):
        z = dict(np.load(self.dir / 'win000.npz'))
        ramp = np.exp(0.04 * np.arange(HW[1]))[None].repeat(HW[0], 0).astype(np.float32)     # 0.04 of log depth a pixel
        d = pathlib.Path(tempfile.mkdtemp())
        for stride, slope in ((1, 1.0), (2, 1.0), (2, 2.0)):
            depth = ramp ** slope
            z['depth'], z['depth_conf'] = np.array([depth[::stride, ::stride]] * 8), np.ones((8,) + depth[::stride, ::stride].shape)
            z['depth_stride'] = np.array(stride)
            np.savez(d / 'win000.npz', **z)
            wins = lightmap.load_windows(d)
            f = lightmap.frames(wins, lightmap.chain(wins)[0], conf_quantile=0.0, max_grad=0.06)['main/f003.png']
            with self.subTest(stride=stride, slope=0.04 * slope):
                self.assertEqual(bool(f.valid.all()), slope == 1.0)

    def test_too_few_shared_frames_break_the_chain(self):
        window(self.dir / 'win002.npz', range(11, 16))
        with self.assertRaises(lightmap.ChainError):
            lightmap.chain(lightmap.load_windows(self.dir))


class ChainTest(unittest.TestCase):
    """Chains of several windows in general position, with a model's noise
    and a frame one window got wrong."""

    SIMS = [(1.0, np.eye(3), np.zeros(3)), (2.5, rot([1, 2, 3], 40), np.array([1.0, -2.0, 0.5])),
            (0.3, rot([-2, 1, 0.5], 110), np.array([-3.0, 4.0, 2.0])), (1.7, rot([0, 1, 1], -70), np.array([5.0, 0.0, -1.0]))]
    SPANS = [range(0, 8), range(3, 12), range(7, 16), range(11, 20)]

    def build(self, noise=None, bad=None):
        d = pathlib.Path(tempfile.mkdtemp())
        for k, (span, sim) in enumerate(zip(self.SPANS, self.SIMS)):
            window(d / f'win{k:03d}.npz', span, *sim, noise=noise and (*noise, k), bad=bad if bad and bad[2] == k else None)
        wins = lightmap.load_windows(d)
        sims, links = lightmap.chain(wins)
        return wins, sims, links, lightmap.frames(wins, sims, conf_quantile=0.0, links=links)

    def test_four_windows_chain_exactly_without_noise(self):
        _, _, links, fr = self.build()
        errC, errR = pose_errors(fr, 20)
        self.assertLess(errC, 1e-3)
        self.assertLess(errR, 0.01)
        self.assertEqual([l['method'] for l in links], ['depth'] * 3)

    def test_a_frame_one_window_got_wrong_does_not_turn_the_chain(self):
        # frame 5 is shared by windows 0 and 1; window 1 turned its camera 25 degrees
        wins, sims, links, fr = self.build(bad=(5, 25.0, 1))
        self.assertLess(lightmap.rot_deg(sims[1][1], self.SIMS[1][1]), 0.05)
        self.assertEqual(links[0]['outliers'], ['main/f005.png'])
        self.assertLess(links[0]['rotation_residual_max'], 0.05)       # of the frames that agree
        errC, errR = pose_errors(fr, 20)
        self.assertLess(errC, 2e-3)
        self.assertLess(errR, 0.05)                                     # frame 5 from the window that got it right
        # the old way, a mean of the shared frames' rotations: the whole chain turned with the bad frame
        old = lightmap.rot_mean(np.array([wins[0].R[x].T @ wins[1].R[y] for x, y in zip(range(3, 8), range(0, 5))]))
        self.assertGreater(lightmap.rot_deg(old, self.SIMS[1][1]), 4.0)

    def test_noise_stays_noise_along_the_chain(self):
        _, _, links, fr = self.build(noise=(0.2, 0.01, 0.01))
        errC, errR = pose_errors(fr, 20)
        self.assertLess(errC, 0.07)         # a frame's own noise is 0.01 a coordinate and 0.2 degrees
        self.assertLess(errR, 1.0)
        for l in links:
            self.assertEqual((l['method'], l['outliers']), ('depth', []))
            self.assertLess(l['rotation_residual_max'], 1.0)
            self.assertGreater(l['inlier_share'], 0.9)

    def test_the_seam_between_two_windows_is_blended(self):
        # window 1 turns a little more each frame than the scene did: its poses drift from window 0's
        drift = lambda i: (rot_y(0.4 * (i - 3)).T @ camera(i)[0], camera(i)[1])
        d = pathlib.Path(tempfile.mkdtemp())
        window(d / 'win000.npz', range(0, 8))
        window(d / 'win001.npz', range(3, 12), camera_of=drift)
        wins = lightmap.load_windows(d)
        sims, links = lightmap.chain(wins)
        fr = lightmap.frames(wins, sims, conf_quantile=0.0, links=links)
        steps = [lightmap.rot_deg(fr[f'main/f{i:03d}.png'].R, fr[f'main/f{i + 1:03d}.png'].R) for i in range(11)]
        # each step is the scene's 1.5 degrees plus at most window 1's 0.4 drift and a share of the seam
        self.assertLess(max(abs(np.array(steps) - 1.5)), 0.75)


if __name__ == '__main__':
    unittest.main()

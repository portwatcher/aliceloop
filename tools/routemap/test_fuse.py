"""Tests of the optional dense cloud (fuse_depth.py) on the synthetic scene,
and of export's use of it only when it was fused from the current light map.

  python -m unittest discover -s tools/routemap -p "test_*.py"
"""
import pathlib
import sys
import tempfile
import unittest

import numpy as np
from PIL import Image

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import fuse_depth  # noqa: E402
import lightmap  # noqa: E402
import spec as specmod  # noqa: E402
import stage_map  # noqa: E402
from synth import IMG, MINIMAL, window, write  # noqa: E402


class FuseTest(unittest.TestCase):
    def setUp(self):
        d = self.dir = pathlib.Path(tempfile.mkdtemp())
        window(d / 'win000.npz', range(0, 8))
        window(d / 'win001.npz', range(3, 12))
        wins = lightmap.load_windows(d)
        sims, links = lightmap.chain(wins)
        self.frames = list(lightmap.frames(wins, sims, conf_quantile=0.0, links=links).values())
        (d / 'main').mkdir()
        for f in self.frames:
            Image.new('RGB', IMG, (200, 100, 50)).save(d / f.name)

    def fuse(self, **options):
        tracks_of = [set() for _ in self.frames]
        return fuse_depth.fuse(self.frames, tracks_of, self.dir, IMG, [], lambda m: None, **options)

    def test_the_cloud_lies_on_the_surface_the_views_agree_on(self):
        out = self.fuse(scale_iters=0)
        self.assertGreater(len(out['xyz']), 300)
        np.testing.assert_allclose(out['xyz'][:, 2], 10.0, atol=0.05)
        self.assertTrue((out['views'] >= 2).all())
        self.assertEqual(out['rgb'][0].tolist(), [200, 100, 50])
        self.assertTrue(((out['t'] >= 0) & (out['t'] <= 1.1)).all())

    def test_a_floater_one_view_sees_is_dropped(self):
        f = self.frames[5]
        f.depth = f.depth.copy()
        f.depth[30:60, 60:100] *= 0.5            # something halfway to the wall, in one frame only: a fish
        out = self.fuse(scale_iters=0)
        self.assertEqual(int((out['xyz'][:, 2] < 9.5).sum()), 0)

    def test_a_frame_whose_depth_is_off_in_scale_is_pulled_back(self):
        f = self.frames[6]
        true = f.depth.copy()
        f.depth = f.depth * np.float32(1.04)     # 4% too deep: the chain's scale for it drifted
        logs = []
        views = [fuse_depth.View(x, IMG, []) for x in self.frames]
        fuse_depth.refine_scales(views, fuse_depth.neighbours(len(views), [set()] * len(views), 3, 0), 3, 0.1,
                                 np.random.default_rng(0), logs.append)
        ratio = float(np.median(views[6].depth[views[6].valid] / true[views[6].valid]))
        self.assertLess(abs(ratio - 1), 0.012)                          # 4% off before
        self.assertIn('scale refinement 3', logs[-1])

    def test_unknown_options_are_refused(self):
        with self.assertRaises(ValueError):
            self.fuse(tolerence=0.1)


class FreshDenseTest(unittest.TestCase):
    def test_export_uses_a_dense_cloud_only_of_the_current_light_map(self):
        work = pathlib.Path(tempfile.mkdtemp())
        s = specmod.load(write(MINIMAL.format(work=work.as_posix())))
        np.savez(work / 'lightmap.npz', x=np.arange(3))
        source = stage_map.file_digest(work / 'lightmap.npz')
        np.savez(work / 'dense.npz', lightmap=np.array(source), xyz=np.zeros((2, 3), np.float32))
        logs = []
        self.assertEqual(sorted(stage_map.fresh_dense(s, logs.append)), ['xyz'])
        np.savez(work / 'lightmap.npz', x=np.arange(4))          # tracks ran again
        self.assertIsNone(stage_map.fresh_dense(s, logs.append))
        self.assertIn('older light map', logs[-1])
        (work / 'dense.npz').unlink()
        self.assertIsNone(stage_map.fresh_dense(s, logs.append))


if __name__ == '__main__':
    unittest.main()

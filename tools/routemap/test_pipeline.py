"""Tests of the pipeline's bookkeeping (what is done, stale or interrupted,
what runs) and of stage vggt's windows (the plan, resuming, splitting a
window that does not fit), with stand-in stages and no GPU.

  python -m unittest discover -s tools/routemap -p "test_*.py"
"""
import json
import pathlib
import sys
import tempfile
import types
import unittest
from unittest import mock

import numpy as np

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import atomicio  # noqa: E402
import pipeline  # noqa: E402
import spec as specmod  # noqa: E402
import stage_vggt  # noqa: E402
from synth import MINIMAL, write  # noqa: E402


class FakeStages:
    """Every stage replaced by one that records that it ran (or fails, or is killed)."""

    def __init__(self):
        self.ran, self.fail, self.kill = [], set(), set()
        mod = types.ModuleType('fake_stages')
        for name in pipeline.ORDER:
            setattr(mod, name, self.stage(name))
        sys.modules['fake_stages'] = mod
        self.patch = mock.patch.dict(pipeline.STAGES, {n: ('fake_stages', n, sec, deps)
                                                       for n, (_, _, sec, deps) in pipeline.STAGES.items()})

    def stage(self, name):
        def run(spec, log):
            if name in self.kill:
                raise KeyboardInterrupt          # the process is gone: nothing after this runs
            if name in self.fail:
                raise RuntimeError('broken')
            self.ran.append(name)
            return dict(stage=name)
        return run


class PipelineTest(unittest.TestCase):
    def setUp(self):
        self.work = pathlib.Path(tempfile.mkdtemp())
        self.path = write(MINIMAL.format(work=self.work.as_posix()))
        self.fake = FakeStages()
        self.fake.patch.start()
        self.addCleanup(self.fake.patch.stop)

    def status(self):
        s = specmod.load(self.path)
        state = pipeline.load_state(s)
        return pipeline.status(s, state, pipeline.digests(s, state))

    def run_all(self, *args):
        self.fake.ran.clear()
        return pipeline.main([self.path, *args])

    def test_everything_runs_once_and_then_nothing(self):
        self.assertEqual(self.run_all(), 0)
        self.assertEqual(self.fake.ran, [n for n in pipeline.ORDER if n != 'dense'])
        self.assertEqual(self.status()['follow'], 'done')
        self.assertEqual(self.run_all(), 0)
        self.assertEqual(self.fake.ran, [])

    def test_a_stage_run_again_makes_the_later_ones_stale(self):
        self.run_all()
        self.run_all('features')                 # nothing in the description changed, but features' outputs did
        st = self.status()
        self.assertEqual([n for n in pipeline.ORDER if st[n] not in ('done', 'missing')],
                         ['tracks', 'export', 'locdb', 'check', 'follow'])
        self.assertEqual(st['dense'], 'missing')
        self.run_all()
        self.assertEqual(self.fake.ran, ['tracks', 'export', 'locdb', 'check', 'follow'])
        # marking a stage done is a new run too
        self.assertEqual(pipeline.main([self.path, '--mark', 'vggt']), 0)
        self.assertEqual(self.status()['tracks'], 'stale')

    def test_a_changed_section_or_code_makes_its_stage_stale(self):
        self.run_all()
        s = specmod.load(self.path)
        state = pipeline.load_state(s)
        s.data['check']['min_located'] = 0.5
        st = pipeline.status(s, state, pipeline.digests(s, state))
        self.assertEqual([n for n in pipeline.ORDER if st[n] == 'stale'], ['check', 'follow'])
        s = specmod.load(self.path)
        with mock.patch.object(pipeline, 'code_version', lambda m: 'other' if m == 'stage_vggt' else 'same'), \
                mock.patch.dict(pipeline.STAGES, {n: (('stage_vggt' if n == 'vggt' else 'x'),) + pipeline.STAGES[n][1:]
                                                  for n in pipeline.ORDER}):
            st = pipeline.status(s, state, pipeline.digests(s, state))
        self.assertEqual(st['vggt'], 'stale')

    def test_a_killed_stage_is_interrupted_not_done(self):
        self.run_all()
        self.fake.kill.add('tracks')
        with self.assertRaises(KeyboardInterrupt):
            self.run_all('tracks')
        st = self.status()
        self.assertEqual(st['tracks'], 'interrupted')
        self.assertEqual(st['export'], 'stale')
        self.fake.kill.clear()
        self.fake.fail.add('tracks')
        self.assertEqual(self.run_all(), 1)
        self.assertEqual(self.status()['tracks'], 'failed')
        self.assertEqual(self.fake.ran, [])

    def test_from_runs_the_rest_but_not_the_dense_cloud(self):
        self.run_all()
        self.run_all('--from', 'tracks')
        self.assertEqual(self.fake.ran, ['tracks', 'export', 'locdb', 'check', 'follow'])
        self.run_all('--from', 'dense')
        self.assertEqual(self.fake.ran, ['dense', 'export', 'locdb', 'check', 'follow'])
        self.run_all('dense')
        self.assertEqual(self.fake.ran, ['dense'])

    def test_a_stage_needs_the_ones_it_reads_from(self):
        with self.assertRaises(SystemExit) as e:
            pipeline.main([self.path, 'tracks'])
        self.assertIn('tracks needs vggt, features', str(e.exception))
        with self.assertRaises(SystemExit) as e:
            pipeline.main([self.path, '--mark', 'vggt'])
        self.assertIn('vggt reads frames', str(e.exception))

    def test_mark_records_outputs_made_elsewhere(self):
        self.assertEqual(pipeline.main([self.path, '--mark', 'frames']), 0)
        st = self.status()
        self.assertEqual((st['frames'], st['vggt']), ('done', 'missing'))

    def test_the_video_is_part_of_the_frames_stage(self):
        video = self.work / 'v.mkv'
        video.write_bytes(b'a' * 3_000_000)
        path = write(MINIMAL.format(work=self.work.as_posix()).replace('v.mkv', video.as_posix()))
        self.fake.ran.clear()
        pipeline.main([path])
        s = specmod.load(path)
        state = pipeline.load_state(s)
        self.assertEqual(pipeline.status(s, state, pipeline.digests(s, state))['frames'], 'done')
        video.write_bytes(b'a' * 1_500_000 + b'b' + b'a' * 1_499_999)        # same size, other content
        self.assertEqual(pipeline.status(s, state, pipeline.digests(s, state))['frames'], 'stale')
        video.unlink()                         # on a machine without the video: what frames recorded
        self.assertEqual(pipeline.video_identity(s, state), state['frames']['video'])

    def test_code_files_follow_local_imports(self):
        files = pipeline.code_files('stage_tracks')
        self.assertTrue({'stage_tracks', 'lightmap', 'winchain', 'stage_features', 'stage_frames', 'atomicio'} <= files)
        self.assertNotIn('numpy', files)


class AtomicTest(unittest.TestCase):
    def test_a_directory_is_swapped_in_whole(self):
        d = pathlib.Path(tempfile.mkdtemp())
        dest = d / 'loc'
        dest.mkdir()
        (dest / 'old.txt').write_text('old')
        tmp = atomicio.staging(dest)
        (tmp / 'new.txt').write_text('new')
        atomicio.swap_in(tmp, dest)
        self.assertEqual(sorted(p.name for p in d.iterdir()), ['loc'])
        self.assertEqual(sorted(p.name for p in dest.iterdir()), ['new.txt'])
        atomicio.save_npz(d / 'a.npz', x=np.arange(3))
        atomicio.write_json(d / 'b.json', dict(k='値'))
        self.assertEqual(np.load(d / 'a.npz')['x'].tolist(), [0, 1, 2])
        self.assertEqual(json.loads((d / 'b.json').read_text(encoding='utf-8')), dict(k='値'))
        self.assertEqual(sorted(p.name for p in d.iterdir()), ['a.npz', 'b.json', 'loc'])


class VggtTest(unittest.TestCase):
    def test_windows_cover_every_frame_and_overlap(self):
        for n, win, ovl in ((273, 40, 10), (72, 40, 10), (41, 40, 10), (30, 40, 10), (100, 20, 8), (61, 40, 10)):
            spans = stage_vggt.plan(n, win, ovl)
            with self.subTest(n=n, win=win, ovl=ovl):
                self.assertEqual((spans[0][0], spans[-1][1]), (0, n))
                self.assertTrue(all(hi - lo == min(win, n) for lo, hi in spans))           # no short tail
                self.assertTrue(all(a[1] - b[0] >= ovl for a, b in zip(spans, spans[1:])))
        self.assertEqual(stage_vggt.split(0, 40, 10), ((0, 25), (15, 40)))

    def setUp(self):
        self.work = pathlib.Path(tempfile.mkdtemp())
        self.spec = specmod.load(write(MINIMAL.format(work=self.work.as_posix()) + '[reconstruction]\nwindow = 20\nwindow_overlap = 8\n'))
        (self.work / 'frames' / 'main').mkdir(parents=True)
        rows = []
        for i in range(44):
            name = self.spec.frame_name(10 + i * 0.2)
            (self.work / 'frames' / name).write_bytes(b'x' * (100 + i))
            rows.append(f'{name},{10 + i * 0.2:.3f},a,1,1')
        (self.work / 'frames.csv').write_text('name,t,segment,gameplay,keyframe\n' + '\n'.join(rows) + '\n', encoding='utf-8')
        self.calls = []

    def predict(self, too_big=None):
        def run(paths):
            self.calls.append(len(paths))
            if too_big and len(paths) > too_big:
                raise MemoryError
            n = len(paths)
            return dict(extrinsic=np.zeros((n, 3, 4)), intrinsic=np.zeros((n, 3, 3)), depth=np.ones((n, 4, 4), np.float16),
                        depth_conf=np.ones((n, 4, 4), np.float16), image_hw=np.array([8, 8]))
        return run

    def test_a_stopped_run_resumes_and_a_window_too_big_is_split(self):
        log = lambda m: None
        out = stage_vggt.compute(self.spec, log, self.predict())
        self.assertEqual((out['windows'], out['computed']), (3, 3))
        self.assertEqual(self.calls, [20, 20, 20])
        # another run: every window is current
        self.calls.clear()
        self.assertEqual(stage_vggt.compute(self.spec, log, self.predict())['computed'], 0)
        # a torn window file and a changed frame: those two are made again, the rest kept
        (self.work / 'vggt' / 'win000.npz').write_bytes(b'torn')
        (self.work / 'frames' / self.spec.frame_name(10 + 43 * 0.2)).write_bytes(b'other frame')
        self.assertEqual(stage_vggt.compute(self.spec, log, self.predict())['computed'], 2)
        self.assertEqual(self.calls, [20, 20])
        # a GPU that holds 16 frames: each window is split in two that overlap by window_overlap
        for f in (self.work / 'vggt').glob('win*.npz'):
            f.unlink()
        self.calls.clear()
        out = stage_vggt.compute(self.spec, log, self.predict(too_big=16))
        names = sorted(p.name for p in (self.work / 'vggt').glob('win*.npz'))
        self.assertEqual(names, ['win000a.npz', 'win000b.npz', 'win001a.npz', 'win001b.npz', 'win002a.npz', 'win002b.npz'])
        with np.load(self.work / 'vggt' / 'win000a.npz') as a, np.load(self.work / 'vggt' / 'win000b.npz') as b:
            self.assertEqual(len(set(map(str, a['names'])) & set(map(str, b['names']))), 8)
        # the halves are resumed as the window they stand for
        self.calls.clear()
        self.assertEqual(stage_vggt.compute(self.spec, log, self.predict(too_big=16))['computed'], 0)
        self.assertEqual(self.calls, [])
        # a window that cannot be split further fails the stage
        for f in (self.work / 'vggt').glob('win*.npz'):
            f.unlink()
        with self.assertRaises(MemoryError):
            stage_vggt.compute(self.spec, log, self.predict(too_big=4))


if __name__ == '__main__':
    unittest.main()

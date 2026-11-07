"""Tests of the route map pipeline's logic that needs no GPU, video or model:
the build description, stage bookkeeping, pairing and the follow block.

  python -m unittest discover -s tools/routemap -p "test_*.py"

Requirements: Python 3.11+, numpy, opencv-python, h5py.
"""
import pathlib
import sys
import tempfile
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import pipeline  # noqa: E402
import spec as specmod  # noqa: E402
import export_map  # noqa: E402
from stage_check import follow_nodes, swim_spans  # noqa: E402
from stage_sfm import time_pairs  # noqa: E402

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
        self.assertEqual(s.frame_name(1883.1), 'main/main_1883100.png')
        self.assertEqual(s.segment(1930)['label'], '水下')
        self.assertEqual(swim_spans(s), [[1924, 1948]])
        self.assertEqual(s['reconstruction']['keypoints'], 4096)  # a default

    def test_bad_descriptions_say_what_is_wrong(self):
        cases = {
            'name: lowercase': MINIMAL.replace('name = "m"', 'name = "Bad Name"'),
            'video.file is required': MINIMAL.replace('file = "v.mkv"\n', ''),
            'offset <= start < end': MINIMAL.replace('end = 20', 'end = 5'),
            'in order and do not overlap': MINIMAL.replace('from = 15\nto = 20', 'from = 12\nto = 20'),
            'move ground or swim': MINIMAL.replace('move = "swim"', 'move = "fly"'),
            'a box is [x, y, width, height]': MINIMAL + '[masks]\nhud = [[0, 0, 10]]\n',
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
        s.data['reconstruction']['pair_seconds'] = 3.0
        st = pipeline.status(s, state, pipeline.digests(s))
        self.assertEqual([n for n in pipeline.ORDER if st[n] != 'done'],
                         ['sfm', 'merge', 'dense', 'export', 'locdb', 'check', 'follow'])
        s.data['check']['min_registered'] = 0.5
        st = pipeline.status(s, {n: dict(ok=True, digest=d) for n, d in pipeline.digests(s).items()}, pipeline.digests(s))
        self.assertEqual(set(st.values()), {'done'})

    def test_a_stage_needs_the_ones_it_reads_from(self):
        with self.assertRaises(SystemExit) as e:
            pipeline.main([self.path, 'sfm'])
        self.assertIn('sfm needs frames, masks, vggt', str(e.exception))

    def test_mark_records_outputs_made_elsewhere(self):
        self.assertEqual(pipeline.main([self.path, '--mark', 'frames']), 0)
        s = specmod.load(self.path)
        st = pipeline.status(s, pipeline.load_state(s), pipeline.digests(s))
        self.assertEqual(st['frames'], 'done')
        self.assertEqual(st['masks'], 'missing')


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

    def test_an_event_stands_on_the_route_frame_nearest_its_time(self):
        import numpy as np
        T = np.array([10.0, 10.5, 11.0])
        C = np.array([[0, 0, 0], [1, 0, 0], [2, 0, 0]], float)
        ev = export_map.events(['combat:10.6:鱼群:小心'], T, C)
        self.assertEqual(ev, [dict(kind='combat', t=10.6, label='鱼群', at=[1.0, 0.0, 0.0], note='小心')])


class PairsTest(unittest.TestCase):
    def test_pairs_reach_by_seconds_or_by_frames(self):
        rows = [dict(name=f'f{i}', t=t) for i, t in enumerate([0, 0.1, 0.2, 5, 5.1, 20])]
        pairs = set(time_pairs(rows, seconds=0.15, frames=2))
        self.assertIn(('f0', 'f1'), pairs)
        self.assertIn(('f0', 'f2'), pairs)  # two frames apart
        self.assertIn(('f2', 'f3'), pairs)  # across a menu gap, one frame apart
        self.assertNotIn(('f0', 'f3'), pairs)
        self.assertIn(('f4', 'f5'), pairs)


if __name__ == '__main__':
    unittest.main()

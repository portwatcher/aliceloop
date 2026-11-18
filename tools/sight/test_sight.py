"""Tests of the detector's build without a text reader or a model:

  python -m unittest discover -s tools/sight -p "test_*.py"     (stdlib only)
"""
import copy
import pathlib
import sys
import tempfile
import unittest

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import pipeline  # noqa: E402
import plates  # noqa: E402
import spec as specmod  # noqa: E402

BASE = {
    'name': 'game-plates', 'client': [1280, 720],
    'source': [{'path': 'a.mkv', 'zone': 'forest'}, {'path': 'b.mkv', 'zone': 'swamp'}],
    'hud': {'boxes': [[0, 600, 1280, 120]], 'messages': [[400, 100, 480, 60]]},
    'names': {'doubt': 'mob', 'kinds': {'player': {'hue': [[68.01, 110]]}, 'npc': {'hue': [[135, 195]], 'min_sat': 0.25},
                                         'mob': {'hue': [[0, 68], [345, 360]]}}},
    'classes': {'mob_plate': ['mob'], 'other_plate': ['npc', 'player']},
    'split': {'holdout': ['swamp']},
}
YELLOW, CYAN, GREEN, GREY, RED = [220, 200, 110], [90, 220, 200], [190, 220, 110], [200, 200, 200], [230, 60, 60]


def text(s, rgb, x=600, y=300, score=0.95):
    return dict(box=[x, y, 12 * len(s), 24], text=s, score=score, rgb=rgb)


class SpecTest(unittest.TestCase):
    def check(self, change, want):
        d = copy.deepcopy(BASE)
        change(d)
        with self.assertRaisesRegex(specmod.SpecError, want):
            specmod.validate(d)

    def test_defaults_fill_what_is_not_said(self):
        s = specmod.Spec(specmod.validate(copy.deepcopy(BASE)))
        self.assertEqual(s.train['model'], 'yolo26n')
        self.assertEqual(s.check['class'], 'mob_plate')
        self.assertEqual(s.names['kinds']['mob']['min_sat'], 0.2)
        self.assertEqual((s.class_of('mob'), s.class_of('player'), s.class_of('other')), (0, 1, None))
        self.assertEqual(s.work.name, 'game-plates')

    def test_what_cannot_work_is_refused(self):
        self.check(lambda d: d.update(extra=1), 'unknown key')
        self.check(lambda d: d['hud'].update(boxs=[]), 'unknown key')
        self.check(lambda d: d.update(source=[]), 'needs a recording')
        self.check(lambda d: d['source'][0].pop('zone'), 'its zone')
        self.check(lambda d: d['split'].update(holdout=['desert']), 'no recording is of zone')
        self.check(lambda d: d['split'].update(holdout=['forest', 'swamp']), 'none is left to train on')
        self.check(lambda d: d['hud'].update(boxes=[[0, 0, 10]]), 'a box is')
        self.check(lambda d: d['names']['kinds']['mob'].update(hue=[[300, 20]]), 'ranges of degrees')
        self.check(lambda d: d['names'].update(doubt='boss'), 'not a kind')
        self.check(lambda d: d['classes'].update(third=['mob']), 'belongs to one class')
        self.check(lambda d: d['classes'].update(mob_plate=['boss']), 'a list of kinds')
        self.check(lambda d: d.update(train={'imgsz': [720, 1280]}), 'multiples of 32')
        self.check(lambda d: d.update(check={'class': 'boss'}), 'not a class')
        self.check(lambda d: d.update(gameplay={'region': [0, 0, 10, 10]}), 'reference frame')

    def test_the_example_is_a_description(self):
        s = specmod.load(HERE / 'examples' / 'aion2-plates.toml')
        self.assertEqual(list(s.classes), ['mob_plate', 'other_plate'])
        self.assertEqual(list(s.names['kinds']), ['player', 'npc', 'mob'])


class PlatesTest(unittest.TestCase):
    def setUp(self):
        self.spec = specmod.Spec(specmod.validate(copy.deepcopy(BASE)))
        self.n, self.hud = self.spec.names, self.spec.hud

    def learn(self, frames):
        return plates.learn(frames, self.n, self.hud)

    def test_a_texts_colour_is_its_kind(self):
        kinds = self.n['kinds']
        self.assertEqual([plates.colour(c, kinds) for c in (YELLOW, CYAN, GREEN, GREY, RED)], ['mob', 'npc', 'player', '', 'mob'])

    def test_what_reads_as_a_name(self):
        for s in ('Forest Dratona', 'Library Guard Kerubian', 'ZhainGaming'):
            self.assertTrue(plates.namelike(s, self.n), s)
        for s in ('CRITICAL', 'FRONT DOUBLE', '322', 'Skill on cooldown.', 'Defeat Dratona in the forest (1/4)',
                  '<Riverside Boots>', '[Lv. 26] Thorough Prepa', 'Spirit (Bound) x1', 'abc', 'A' * 40):
            self.assertFalse(plates.namelike(s, self.n), s)

    def test_a_name_is_of_the_colour_it_was_mostly_read_in(self):
        # a far name is dim and takes the scene's tint: read once in a player's colour, six times in an enemy's
        frames = [[text('Damp Octaside', YELLOW)] for _ in range(6)] + [[text('Damp Octaside', GREEN)]]
        frames += [[text('Phernos', CYAN)] for _ in range(3)] + [[text('Seen Twice', YELLOW)] for _ in range(2)]
        known, _ = self.learn(frames)
        self.assertEqual(known, {'player': set(), 'npc': {'Phernos'}, 'mob': {'Damp Octaside'}})

    def test_a_string_mostly_in_the_message_band_is_a_message(self):
        frames = [[text('Skill on cooldown', RED, x=500, y=110)] for _ in range(4)] + [[text('Skill on cooldown', RED)]]
        known, messages = self.learn(frames)
        self.assertEqual((known['mob'], messages), (set(), {'Skill on cooldown'}))

    def test_a_low_score_and_the_hud_do_not_vote(self):
        frames = [[text('Forest Dratona', YELLOW, score=0.7)] for _ in range(5)]
        frames += [[text('Chat Line Here', YELLOW, y=650)] for _ in range(5)]
        self.assertEqual(self.learn(frames)[0]['mob'], set())

    def test_labels_take_known_names_whatever_their_colour(self):
        known = {'player': {'ZhainGaming'}, 'npc': {'Phernos'}, 'mob': {'Forest Dratona'}}
        frame = [text('Forest Dratona', GREY),              # dim: no colour, a known name
                 text('ForestDratena', YELLOW, y=200),      # misread a little
                 text('ZhainGaming', YELLOW, y=400),        # the owner's name read in an enemy's colour
                 text('Phernos', CYAN, y=500),
                 text('Forest Dratona', YELLOW, y=650),     # in the HUD (the target frame, the chat)
                 text('CRITICAL', YELLOW, y=250),
                 text('Unknown Words', GREY, y=350)]
        got, doubt = plates.label(frame, known, self.n, self.hud)
        self.assertFalse(doubt)
        self.assertEqual([(p['text'], p['kind']) for p in got],
                         [('Forest Dratona', 'mob'), ('ForestDratena', 'mob'), ('ZhainGaming', 'player'), ('Phernos', 'npc')])

    def test_an_unknown_text_of_the_doubted_colour_leaves_the_frame_in_doubt(self):
        known = {'player': set(), 'npc': set(), 'mob': {'Forest Dratona'}}
        got, doubt = plates.label([text('Forest Dratona', YELLOW), text('orest Dra', YELLOW, y=200)], known, self.n, self.hud)
        self.assertTrue(doubt)
        self.assertEqual(len(got), 1)
        # an unknown NPC by its colour alone is a plate; a message of an enemy's colour is nothing
        got, doubt = plates.label([text('New Merchant', CYAN), text('Cannot use skill', RED, x=500, y=110)], known, self.n, self.hud)
        self.assertEqual(([(p['text'], p['kind']) for p in got], doubt), ([('New Merchant', 'npc')], False))

    def test_yolo_lines(self):
        lines = plates.yolo_lines([dict(box=[600, 300, 80, 20], kind='mob'), dict(box=[0, 0, 128, 72], kind='player'),
                                   dict(box=[1, 1, 1, 1], kind='pet')], self.spec.class_of, 1280, 720)
        self.assertEqual(lines, ['0 0.50000 0.43056 0.06250 0.02778', '1 0.05000 0.05000 0.10000 0.10000'])

    def test_predictions_against_labels(self):
        labels = [(0, [100, 100, 200, 120]), (0, [400, 100, 500, 120]), (1, [700, 100, 800, 120])]
        preds = [(0, [102, 101, 198, 121], 0.9),   # the first plate
                 (0, [104, 100, 204, 120], 0.6),   # the first plate again: not a second mistake
                 (0, [700, 100, 800, 120], 0.8),   # on a plate of the other class
                 (0, [900, 300, 990, 320], 0.5),   # on nothing
                 (0, [400, 100, 500, 120], 0.2),   # under the threshold: the second plate is missed
                 (1, [10, 10, 60, 30], 0.9)]       # another class's prediction does not count here
        hits, extra, missed = plates.match(labels, preds, 0, 0.35, 0.3)
        self.assertEqual(hits, 1)
        self.assertEqual([(round(s, 1), on) for s, _, on in extra], [(0.8, 1), (0.5, None)])
        self.assertEqual(missed, [[400, 100, 500, 120]])
        self.assertEqual(plates.match([], [], 0, 0.35, 0.3), (0, [], []))


class PlanTest(unittest.TestCase):
    def test_what_runs(self):
        order = pipeline.ORDER
        self.assertEqual(pipeline.plan(set(), [], None), order)
        self.assertEqual(pipeline.plan({'frames', 'texts'}, [], None), order[2:])
        self.assertEqual(pipeline.plan(set(order), [], None), [])
        self.assertEqual(pipeline.plan(set(order), ['check', 'plates'], None), ['plates', 'check'])
        self.assertEqual(pipeline.plan(set(order), [], 'dataset'), ['dataset', 'train', 'check'])
        # refine is no part of a plain run and runs when named
        self.assertNotIn('refine', order)
        self.assertEqual(pipeline.plan(set(order), ['check', 'dataset', 'refine'], None), ['refine', 'dataset', 'check'])

    def test_a_bad_description_is_said_not_thrown(self):
        with tempfile.TemporaryDirectory() as d:
            p = pathlib.Path(d) / 'bad.toml'
            p.write_text('name = "x"\nclient = [1, 1]\n', encoding='utf-8')
            self.assertEqual(pipeline.main([str(p), '--status']), 2)


if __name__ == '__main__':
    unittest.main()

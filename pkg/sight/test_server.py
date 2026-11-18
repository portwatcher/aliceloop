"""Tests of the detection service without a model or onnxruntime:

  python -m unittest discover -s pkg/sight -p "test_*.py"     (needs numpy)
"""
import json
import pathlib
import sys
import threading
import unittest
import urllib.error
import urllib.request

import numpy as np

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import server  # noqa: E402


class Input:
    name, type = 'images', 'tensor(float)'

    def __init__(self, h, w):
        self.shape = [1, 3, h, w]


class Session:
    """A model that answers what it was built with, and remembers its input."""

    def __init__(self, out, h=4, w=6):
        self.out, self.inp, self.seen = out, Input(h, w), None

    def get_inputs(self):
        return [self.inp]

    def get_providers(self):
        return ['CPUExecutionProvider']

    def run(self, _, feed):
        self.seen = feed['images']
        return [self.out]


class Decode(unittest.TestCase):
    def test_end_to_end_rows_are_filtered_and_sorted(self):
        out = np.array([[[10, 20, 30, 40, 0.4, 1], [1, 2, 3, 4, 0.9, 0], [0, 0, 0, 0, 0.1, 0]]], np.float32)
        rows = server.decode(out, 0.25, 0.5)
        self.assertEqual([r[0] for r in rows], [0, 1])
        self.assertAlmostEqual(rows[0][1], 0.9, places=6)
        self.assertEqual(rows[1][2:], [10.0, 20.0, 30.0, 40.0])

    def test_raw_output_keeps_one_box_a_thing_and_class(self):
        # anchors as columns: cx cy w h, then a score per class (two classes)
        a = [50, 50, 20, 10, 0.9, 0.0]     # class 0
        b = [51, 50, 20, 10, 0.8, 0.0]     # the same thing again
        c = [51, 50, 20, 10, 0.0, 0.7]     # another class in the same place: kept
        d = [150, 50, 20, 10, 0.6, 0.0]    # class 0 elsewhere
        e = [10, 10, 4, 4, 0.1, 0.2]       # below the threshold
        out = np.array([a, b, c, d, e], np.float32).T[None]
        rows = server.decode(out, 0.25, 0.5)
        self.assertEqual([(r[0], round(r[1], 2)) for r in rows], [(0, 0.9), (1, 0.7), (0, 0.6)])
        self.assertEqual(rows[0][2:], [40.0, 45.0, 60.0, 55.0])

    def test_no_boxes(self):
        self.assertEqual(server.decode(np.zeros((1, 300, 6), np.float32), 0.25, 0.5), [])
        self.assertEqual(server.decode(np.zeros((1, 6, 0), np.float32).reshape(1, 0, 6), 0.25, 0.5), [])

    def test_nms_keeps_the_best_of_what_overlaps(self):
        boxes = np.array([[0, 0, 10, 10], [1, 1, 11, 11], [20, 20, 30, 30]], np.float32)
        self.assertEqual(server.nms(boxes, np.array([0.5, 0.9, 0.4], np.float32), 0.5), [1, 2])

    def test_class_names_of_an_ultralytics_export(self):
        self.assertEqual(server.class_names({'names': "{0: 'mob_plate', 1: 'other_plate'}"}), ['mob_plate', 'other_plate'])
        self.assertEqual(server.class_names({'names': "['a', 'b']"}), ['a', 'b'])
        self.assertEqual(server.class_names({}), [])
        self.assertEqual(server.class_names({'names': 'not python'}), [])


class Detect(unittest.TestCase):
    def test_a_frame_goes_to_the_model_as_a_planar_unit_float(self):
        s = Session(np.array([[[1, 2, 3, 4, 0.9, 0]]], np.float32))
        det = server.Detector(s, ['plate'], model='m.onnx')
        frame = np.zeros((4, 6, 3), np.uint8)
        frame[1, 2] = (255, 0, 51)
        got = det.detect(frame.tobytes(), 6, 4)
        self.assertEqual(s.seen.shape, (1, 3, 4, 6))
        self.assertEqual(s.seen.dtype, np.float32)
        self.assertAlmostEqual(float(s.seen[0, 0, 1, 2]), 1.0)
        self.assertAlmostEqual(float(s.seen[0, 2, 1, 2]), 0.2)
        self.assertEqual(got['boxes'][0][0], 0)
        self.assertAlmostEqual(got['boxes'][0][1], 0.9, places=6)
        self.assertEqual(det.health()['input'], [6, 4])
        self.assertEqual(det.health()['names'], ['plate'])

    def test_a_frame_of_another_size_is_refused(self):
        det = server.Detector(Session(np.zeros((1, 1, 6), np.float32)), [])
        with self.assertRaisesRegex(ValueError, '6x4 frames, not 8x4'):
            det.detect(bytes(8 * 4 * 3), 8, 4)
        with self.assertRaisesRegex(ValueError, 'bytes'):
            det.detect(bytes(5), 6, 4)

    def test_a_model_without_a_fixed_input_is_refused(self):
        s = Session(np.zeros((1, 1, 6), np.float32))
        s.inp.shape = [1, 3, 'height', 'width']
        with self.assertRaisesRegex(ValueError, 'fixed input size'):
            server.Detector(s, [])

    def test_a_request_can_set_the_threshold(self):
        det = server.Detector(Session(np.array([[[1, 2, 3, 4, 0.4, 0]]], np.float32)), [], conf=0.5)
        self.assertEqual(det.detect(bytes(72), 6, 4)['boxes'], [])
        self.assertEqual(len(det.detect(bytes(72), 6, 4, conf=0.3)['boxes']), 1)


class HTTP(unittest.TestCase):
    def setUp(self):
        det = server.Detector(Session(np.array([[[1, 2, 3, 4, 0.9, 0]]], np.float32)), ['plate'], model='m.onnx')
        self.srv = server.Server(('127.0.0.1', 0), server.handler(det))
        threading.Thread(target=self.srv.serve_forever, daemon=True).start()
        self.url = f'http://127.0.0.1:{self.srv.server_address[1]}'

    def tearDown(self):
        self.srv.shutdown()
        self.srv.server_close()

    def test_health_and_detect(self):
        h = json.load(urllib.request.urlopen(self.url + '/health'))
        self.assertEqual((h['service'], h['model'], h['input']), ('aliceloop-sight', 'm.onnx', [6, 4]))
        req = urllib.request.Request(self.url + '/detect?w=6&h=4&conf=0.3', data=bytes(72), method='POST')
        got = json.load(urllib.request.urlopen(req))
        self.assertEqual(len(got['boxes']), 1)
        self.assertIn('ms', got)

    def test_a_bad_request_says_why(self):
        req = urllib.request.Request(self.url + '/detect?w=6&h=5', data=bytes(90), method='POST')
        with self.assertRaises(urllib.error.HTTPError) as e:
            urllib.request.urlopen(req)
        self.assertEqual(e.exception.code, 400)
        self.assertIn('6x4 frames', json.load(e.exception)['error'])
        with self.assertRaises(urllib.error.HTTPError) as e:
            urllib.request.urlopen(urllib.request.Request(self.url + '/detect', data=b'', method='POST'))
        self.assertEqual(e.exception.code, 400)


if __name__ == '__main__':
    unittest.main()

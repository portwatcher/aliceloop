"""AliceLoop's local detection service: the boxes a detector finds on a frame.

Started by pkg/sight as its own process, so the core binary stays CGO-free
and the detector does not share MaaFramework's recognition with its OCR (two
recognitions at once crash it, docs/sight.md). It listens on loopback only:

  GET  /health                 the model, its classes, its input size, the provider
  POST /detect?w=W&h=H[&conf=C] one frame: raw RGB bytes, W x H the model's input
                               size exactly (pkg/sight scales and pads the frame);
                               answers {"boxes": [[class, score, x1, y1, x2, y2]], "ms": M}
                               in the input's pixels, best score first.

The model is an ONNX file exported from a YOLO-family detector, in either of
the two forms Ultralytics writes: end to end ([1, N, 6]: x1 y1 x2 y2 score
class, YOLO26's default) or raw ([1, 4 + classes, anchors], which is
filtered here, a class at a time). Its class names come from the file's
metadata. One frame goes through the model at a time.

Requirements: Python 3.10+, numpy, onnxruntime (onnxruntime-gpu for CUDA and
TensorRT, onnxruntime-directml for DirectML). Weights are never part of
AliceLoop. Tests: python -m unittest discover -s pkg/sight -p "test_*.py"
(no model).
"""
import argparse
import ast
import json
import pathlib
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

import numpy as np

VERSION = 1
PROVIDERS = {'tensorrt': 'TensorrtExecutionProvider', 'cuda': 'CUDAExecutionProvider', 'dml': 'DmlExecutionProvider',
             'coreml': 'CoreMLExecutionProvider', 'cpu': 'CPUExecutionProvider'}
# auto: the fastest the installed onnxruntime has. TensorRT is asked for by name only: it
# builds an engine for minutes on first use.
AUTO = ('cuda', 'dml', 'coreml', 'cpu')


def args_parser():
    p = argparse.ArgumentParser(description=__doc__.split('\n\n')[0])
    p.add_argument('--model', required=True, type=pathlib.Path, help='the detector, an ONNX file')
    p.add_argument('--host', default='127.0.0.1')
    p.add_argument('--port', type=int, default=0, help='0 picks a free port; the ready line reports it')
    p.add_argument('--provider', default='auto', choices=['auto', *PROVIDERS])
    p.add_argument('--conf', type=float, default=0.25, help='the least score of a box, when a request names none')
    p.add_argument('--iou', type=float, default=0.5, help='boxes of one class that overlap more are one (raw models)')
    return p


def nms(boxes, scores, iou):
    """Indices of the boxes kept, best first: a box that overlaps a kept one
    by more than iou is the same thing found twice."""
    order = np.argsort(-scores)
    keep = []
    area = (boxes[:, 2] - boxes[:, 0]) * (boxes[:, 3] - boxes[:, 1])
    while len(order):
        i = order[0]
        keep.append(int(i))
        rest = order[1:]
        w = np.clip(np.minimum(boxes[i, 2], boxes[rest, 2]) - np.maximum(boxes[i, 0], boxes[rest, 0]), 0, None)
        h = np.clip(np.minimum(boxes[i, 3], boxes[rest, 3]) - np.maximum(boxes[i, 1], boxes[rest, 1]), 0, None)
        inter = w * h
        order = rest[inter <= iou * (area[i] + area[rest] - inter)]
    return keep


def decode(out, conf, iou):
    """A model's output as rows [class, score, x1, y1, x2, y2], best first."""
    out = np.asarray(out, np.float32)
    if out.ndim == 3:
        out = out[0]
    if out.ndim != 2:
        raise ValueError(f'unexpected output shape {out.shape}')
    if out.shape[1] == 6:                      # end to end: x1 y1 x2 y2 score class
        rows = out[out[:, 4] >= conf]
        rows = rows[np.argsort(-rows[:, 4])]
        return [[int(r[5]), float(r[4]), float(r[0]), float(r[1]), float(r[2]), float(r[3])] for r in rows]
    out = out.T                                # raw: [4 + classes, anchors]
    if out.shape[1] < 5 or not len(out):
        return []
    cls = np.argmax(out[:, 4:], axis=1)
    score = out[np.arange(len(out)), 4 + cls]
    keep = score >= conf
    out, cls, score = out[keep], cls[keep], score[keep]
    xyxy = np.stack([out[:, 0] - out[:, 2] / 2, out[:, 1] - out[:, 3] / 2, out[:, 0] + out[:, 2] / 2, out[:, 1] + out[:, 3] / 2], axis=1)
    rows = []
    for c in np.unique(cls):
        idx = np.nonzero(cls == c)[0]
        for k in nms(xyxy[idx], score[idx], iou):
            j = idx[k]
            rows.append([int(c), float(score[j]), *(float(v) for v in xyxy[j])])
    rows.sort(key=lambda r: -r[1])
    return rows


def class_names(meta):
    """The classes of an Ultralytics export: its metadata's names, a dict's text."""
    try:
        names = ast.literal_eval(meta.get('names', '{}'))
    except (ValueError, SyntaxError):
        return []
    if isinstance(names, dict):
        return [str(names[k]) for k in sorted(names)]
    return [str(n) for n in names] if isinstance(names, (list, tuple)) else []


class Detector:
    def __init__(self, session, names, conf=0.25, iou=0.5, model=''):
        self.session, self.names, self.conf, self.iou, self.model = session, names, conf, iou, model
        inp = session.get_inputs()[0]
        self.input = inp.name
        _, _, self.h, self.w = inp.shape
        if not (isinstance(self.h, int) and isinstance(self.w, int)):
            raise ValueError(f'the model needs a fixed input size, not {inp.shape}')
        self.dtype = np.float16 if 'float16' in inp.type else np.float32
        self.lock = threading.Lock()

    def health(self):
        return dict(service='aliceloop-sight', version=VERSION, model=self.model, names=self.names, input=[self.w, self.h],
                    provider=self.session.get_providers()[0])

    def detect(self, body, w, h, conf=None):
        if (w, h) != (self.w, self.h):
            raise ValueError(f'the model takes {self.w}x{self.h} frames, not {w}x{h}')
        if len(body) != w * h * 3:
            raise ValueError(f'{w}x{h} RGB is {w * h * 3} bytes, not {len(body)}')
        x = np.frombuffer(body, np.uint8).reshape(h, w, 3).transpose(2, 0, 1)[None].astype(self.dtype) / 255
        start = time.perf_counter()
        with self.lock:
            out = self.session.run(None, {self.input: x})[0]
        ms = (time.perf_counter() - start) * 1000
        return dict(boxes=decode(out, self.conf if conf is None else conf, self.iou), ms=round(ms, 2))


def load(model, provider='auto', conf=0.25, iou=0.5):
    import onnxruntime as ort
    have = ort.get_available_providers()
    want = [PROVIDERS[provider]] if provider != 'auto' else [PROVIDERS[p] for p in AUTO]
    use = [p for p in want if p in have]
    if not use:
        raise SystemExit(f'onnxruntime has no {provider} provider here (it has {have})')
    if 'CPUExecutionProvider' not in use:
        use.append('CPUExecutionProvider')
    if use[0] in ('CUDAExecutionProvider', 'TensorrtExecutionProvider') and hasattr(ort, 'preload_dlls'):
        # onnxruntime-gpu[cuda,cudnn] installs CUDA and cuDNN as pip packages, outside
        # the DLL search path: without loading them first the session falls back to the
        # CPU with no more than a warning. A machine with CUDA on its PATH loses nothing.
        try:
            ort.preload_dlls()
        except Exception as e:  # noqa: BLE001 - the session reports what is still missing
            print(f'preloading the CUDA libraries: {e}', file=sys.stderr, flush=True)
    session = ort.InferenceSession(str(model), providers=use)
    d = Detector(session, class_names(session.get_modelmeta().custom_metadata_map), conf, iou, pathlib.Path(model).name)
    d.detect(bytes(d.w * d.h * 3), d.w, d.h)   # the first run allocates; not on a fight's first frame
    return d


def handler(det):
    class Handler(BaseHTTPRequestHandler):
        protocol_version = 'HTTP/1.1'

        def log_message(self, *a):
            pass

        def answer(self, code, obj):
            raw = json.dumps(obj).encode()
            self.send_response(code)
            self.send_header('Content-Type', 'application/json')
            self.send_header('Content-Length', str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)

        def do_GET(self):
            if urlparse(self.path).path == '/health':
                return self.answer(200, det.health())
            self.answer(404, dict(error='not found'))

        def do_POST(self):
            url = urlparse(self.path)
            body = self.rfile.read(int(self.headers.get('Content-Length') or 0))
            if url.path != '/detect':
                return self.answer(404, dict(error='not found'))
            try:
                q = parse_qs(url.query)
                conf = float(q['conf'][0]) if 'conf' in q else None
                self.answer(200, det.detect(body, int(q['w'][0]), int(q['h'][0]), conf))
            except (KeyError, ValueError) as e:
                self.answer(400, dict(error=str(e)))
            except Exception as e:  # the model's own failure: say it, stay up
                self.answer(500, dict(error=f'{type(e).__name__}: {e}'))
    return Handler


class Server(ThreadingHTTPServer):
    daemon_threads = True
    allow_reuse_address = True


def main(argv=None):
    a = args_parser().parse_args(argv)
    # stdout carries only the ready line: onnxruntime prints while it loads
    out, sys.stdout = sys.stdout, sys.stderr
    det = load(a.model, a.provider, a.conf, a.iou)
    srv = Server((a.host, a.port), handler(det))
    print(json.dumps(dict(det.health(), ready=True, port=srv.server_address[1])), file=out, flush=True)
    try:
        srv.serve_forever()
    except KeyboardInterrupt:
        pass


if __name__ == '__main__':
    main()

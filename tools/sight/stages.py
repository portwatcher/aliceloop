"""The stages of a name-plate detector's build (pipeline.py runs them).

  frames   cut the recordings into frames and keep the gameplay ones
  texts    read every frame's texts (a text reader on the CPU, resumable)
  plates   which texts are names, and of what kind (plates.py)
  dataset  a YOLO dataset, the zones held out as its validation part
  train    train the detector, export it to ONNX, predict the held-out frames
  check    the detector against the labels on the zones held out, and sheets of
           every disagreement to look at
  refine   (by name only) the names the detector found and the labels lack, each
           confirmed by reading it; dataset, train and check then run again

Requirements by stage: frames ffmpeg, numpy, opencv-python; texts rapidocr,
onnxruntime; train ultralytics (a GPU, or hours); check numpy, opencv-python.
"""
import csv
import json
import pathlib
import shutil
import subprocess

import plates as rules

IMAGES = {'.jpg', '.jpeg', '.png'}


def write_json(path, obj):
    tmp = pathlib.Path(str(path) + '.tmp')
    tmp.write_text(json.dumps(obj, ensure_ascii=False, indent=1), encoding='utf-8')
    tmp.replace(path)


def read_jsonl(path):
    with open(path, encoding='utf-8') as fh:
        return [json.loads(line) for line in fh if line.strip()]


def source_id(i, s):
    return f"{i:02d}-{s['zone']}"


def frames(spec, log=print):
    """frames/<source>/NNNNN.jpg and frames.csv (frame, source, zone, t, gameplay)."""
    import cv2
    import numpy as np

    def edges(img, b):
        x, y, w, h = [int(v * img.shape[1] / spec.client[0]) for v in b]
        g = cv2.GaussianBlur(cv2.cvtColor(img[y:y + h, x:x + w], cv2.COLOR_BGR2GRAY), (3, 3), 0)
        return cv2.GaussianBlur(cv2.Canny(g, 40, 120).astype(np.float32), (9, 9), 0)

    def ncc(a, b):
        if a.shape != b.shape:
            b = cv2.resize(b, (a.shape[1], a.shape[0]))
        a, b = a - a.mean(), b - b.mean()
        d = np.sqrt((a * a).sum() * (b * b).sum())
        return float((a * b).sum() / d) if d > 0 else 0.0

    gp = spec.gameplay
    ref = None
    if gp['region']:
        img = cv2.imread(str(spec.resolve(gp['reference'])))
        if img is None:
            raise SystemExit(f"[gameplay] reference: cannot read {gp['reference']}")
        ref = edges(img, gp['region'])
    rows = []
    for i, s in enumerate(spec.sources):
        sid = source_id(i, s)
        out = spec.work / 'frames' / sid
        src = spec.resolve(s['path'])
        if not out.exists():
            tmp = out.with_name(out.name + '.tmp')
            shutil.rmtree(tmp, ignore_errors=True)
            tmp.mkdir(parents=True)
            if src.is_dir():
                for n, f in enumerate(sorted(p for p in src.iterdir() if p.suffix.lower() in IMAGES)):
                    shutil.copy(f, tmp / f'{n + 1:05d}{f.suffix.lower()}')
            else:
                cmd = ['ffmpeg', '-v', 'error']
                if s.get('start'):
                    cmd += ['-ss', str(s['start'])]
                cmd += ['-i', str(src)]
                if s.get('end'):
                    cmd += ['-t', str(s['end'] - s.get('start', 0))]
                subprocess.run(cmd + ['-vf', f"fps={spec.frames['fps']}", '-q:v', '2', str(tmp / '%05d.jpg')], check=True)
            tmp.rename(out)
        kept = 0
        for n, f in enumerate(sorted(p for p in out.iterdir() if p.suffix.lower() in IMAGES)):
            score = 1.0
            if ref is not None:
                score = ncc(edges(cv2.imread(str(f)), gp['region']), ref)
            ok = score >= gp['min'] if ref is not None else True
            kept += ok
            t = s.get('start', 0) + n / spec.frames['fps'] if not src.is_dir() else float(n)
            rows.append(dict(frame=f'{sid}/{f.name}', source=sid, zone=s['zone'], t=round(t, 3), gameplay=int(ok), score=round(score, 3)))
        log(f'{sid}: {kept} gameplay frames of {n + 1}')
    with open(spec.work / 'frames.csv.tmp', 'w', newline='', encoding='utf-8') as fh:
        w = csv.DictWriter(fh, fieldnames=list(rows[0]))
        w.writeheader()
        w.writerows(rows)
    (spec.work / 'frames.csv.tmp').replace(spec.work / 'frames.csv')
    return dict(frames=len(rows), gameplay=sum(r['gameplay'] for r in rows))


def frame_rows(spec):
    with open(spec.work / 'frames.csv', newline='', encoding='utf-8') as fh:
        return [r for r in csv.DictReader(fh) if r['gameplay'] == '1']


def texts(spec, log=print):
    """texts.jsonl: per gameplay frame its texts, each with its box in client
    pixels, the reader's score and the colour of its glyphs (the brightest
    seventh of the box's pixels)."""
    import cv2
    import numpy as np
    from rapidocr import RapidOCR

    path = spec.work / 'texts.jsonl'
    done = {r['frame'] for r in read_jsonl(path)} if path.exists() else set()
    todo = [r for r in frame_rows(spec) if r['frame'] not in done]
    reader = RapidOCR() if todo else None
    with open(path, 'a', encoding='utf-8') as out:
        for i, r in enumerate(todo):
            img = cv2.imread(str(spec.work / 'frames' / r['frame']))
            k = spec.client[0] / img.shape[1]
            found = []
            res = reader(img)
            for b, text, score in zip(res.boxes if res.boxes is not None else [], res.txts or [], res.scores or []):
                x0, y0 = b.min(0)
                x1, y1 = b.max(0)
                crop = img[max(int(y0), 0):int(y1), max(int(x0), 0):int(x1)].reshape(-1, 3).astype(np.float32)
                if not len(crop):
                    continue
                lum = crop.sum(1)
                bb, g, rr = crop[lum >= np.percentile(lum, 85)].mean(0)
                found.append(dict(box=[round(float(v) * k) for v in (x0, y0, x1 - x0, y1 - y0)], text=text,
                                  score=round(float(score), 2), rgb=[int(rr), int(g), int(bb)]))
            out.write(json.dumps(dict(frame=r['frame'], zone=r['zone'], texts=found), ensure_ascii=False) + '\n')
            out.flush()
            if i % 50 == 0:
                log(f'{i + 1}/{len(todo)} {r["frame"]}: {len(found)} texts')
    return dict(frames=len(done) + len(todo), read=len(todo))


def plates(spec, log=print):
    """plates.jsonl (per frame its name plates and whether it is in doubt)
    and names.json (the names learnt of each kind, the messages)."""
    rows = read_jsonl(spec.work / 'texts.jsonl')
    known, messages = rules.learn([r['texts'] for r in rows], spec.names, spec.hud)
    write_json(spec.work / 'names.json', dict(names={k: sorted(v) for k, v in known.items()}, messages=sorted(messages)))
    count, doubted = {}, 0
    with open(spec.work / 'plates.jsonl.tmp', 'w', encoding='utf-8') as out:
        for r in rows:
            found, doubt = rules.label(r['texts'], known, spec.names, spec.hud)
            doubted += doubt
            for p in found:
                count[p['kind']] = count.get(p['kind'], 0) + 1
            out.write(json.dumps(dict(frame=r['frame'], zone=r['zone'], doubt=doubt, plates=found), ensure_ascii=False) + '\n')
    (spec.work / 'plates.jsonl.tmp').replace(spec.work / 'plates.jsonl')
    for k, v in known.items():
        log(f'{k}: {len(v)} names: {", ".join(sorted(v)[:12])}{" ..." if len(v) > 12 else ""}')
    return dict(frames=len(rows), in_doubt=doubted, plates=count, names={k: len(v) for k, v in known.items()})


def dataset(spec, log=print):
    """dataset/: images and labels, the zones held out as val, the rest
    train; frames in doubt are left out. Frames are written train.width wide."""
    import cv2

    out = spec.work / 'dataset'
    tmp = out.with_name('dataset.tmp')
    shutil.rmtree(tmp, ignore_errors=True)
    count = {}
    width = spec.train['width']
    added = {}
    if (spec.work / 'added.jsonl').exists():   # the refine stage's: names the labels lacked
        for r in read_jsonl(spec.work / 'added.jsonl'):
            added.setdefault(r['frame'], []).append(dict(box=r['box'], text=r['text'], kind=r['kind']))
        count['added'] = sum(len(v) for v in added.values())
    for r in read_jsonl(spec.work / 'plates.jsonl'):
        if r['doubt']:
            count['in doubt'] = count.get('in doubt', 0) + 1
            continue
        r['plates'] = r['plates'] + added.get(r['frame'], [])
        part = 'val' if r['zone'] in spec.split['holdout'] else 'train'
        img = cv2.imread(str(spec.work / 'frames' / r['frame']))
        height = round(img.shape[0] * width / img.shape[1])
        stem = r['frame'].replace('/', '_').rsplit('.', 1)[0]
        for d in ('images', 'labels'):
            (tmp / d / part).mkdir(parents=True, exist_ok=True)
        cv2.imwrite(str(tmp / 'images' / part / f'{stem}.jpg'), cv2.resize(img, (width, height), interpolation=cv2.INTER_AREA),
                    [cv2.IMWRITE_JPEG_QUALITY, 92])
        lines = rules.yolo_lines(r['plates'], spec.class_of, *spec.client)
        (tmp / 'labels' / part / f'{stem}.txt').write_text('\n'.join(lines), encoding='utf-8')
        count[f'{part} frames'] = count.get(f'{part} frames', 0) + 1
        for line in lines:
            key = f"{part} {list(spec.classes)[int(line.split()[0])]}"
            count[key] = count.get(key, 0) + 1
    names = '\n'.join(f'  {i}: {c}' for i, c in enumerate(spec.classes))
    (tmp / 'data.yaml').write_text(f'path: .\ntrain: images/train\nval: images/val\nnames:\n{names}\n', encoding='utf-8')
    shutil.rmtree(out, ignore_errors=True)
    tmp.rename(out)
    return count


def train(spec, log=print):
    """model/best.pt, model/<name>.onnx and preds.json (the detector on
    every frame of the dataset, in the dataset's pixels). No flips (a
    mirrored name is no name) and no hue shift (a name's colour is its
    kind); the export is end to end, at train.imgsz."""
    from ultralytics import YOLO

    t = spec.train
    data = spec.work / 'dataset'
    yaml = data / 'data.yaml'
    yaml.write_text(yaml.read_text(encoding='utf-8').replace('path: .', f'path: {data}'), encoding='utf-8')
    model = YOLO(t['model'] + '.pt')
    model.train(data=str(yaml), imgsz=t['width'], epochs=t['epochs'], batch=t['batch'], patience=t['patience'],
                project=str(spec.work / 'runs'), name='train', exist_ok=True, fliplr=0.0, hsv_h=0.0, hsv_s=0.3, hsv_v=0.3,
                degrees=0.0, scale=0.3, mosaic=0.5, close_mosaic=15, plots=False, verbose=False)
    best = spec.work / 'runs' / 'train' / 'weights' / 'best.pt'
    out = spec.work / 'model'
    out.mkdir(exist_ok=True)
    shutil.copy(best, out / 'best.pt')
    preds = {}
    for part in ('val', 'train'):   # the held-out frames to judge by, the others for refine
        for r in YOLO(str(best)).predict(str(data / 'images' / part), imgsz=t['width'], conf=0.1, verbose=False, stream=True):
            preds[pathlib.Path(r.path).name] = [[int(c), round(float(s), 3)] + [round(float(v), 1) for v in b]
                                               for c, s, b in zip(r.boxes.cls, r.boxes.conf, r.boxes.xyxy)]
    write_json(spec.work / 'preds.json', preds)
    onnx = YOLO(str(best)).export(format='onnx', imgsz=tuple(t['imgsz']), opset=17, simplify=True)
    shutil.move(onnx, out / f'{spec.name}.onnx')
    log(f"the detector: {out / (spec.name + '.onnx')} (copy it to ~/.aliceloop/sight/models/)")
    return dict(model=str(out / f'{spec.name}.onnx'), frames=len(preds))


def check(spec, log=print):
    """check.json, and check/extra-N.jpg and check/missed-N.jpg: every
    prediction no label matches and every label no prediction matches, cut
    out to look at. The labels are a text reader's and miss dim names, so
    the numbers against them are a floor for the precision: look at the
    sheets before trusting or doubting them."""
    import cv2
    import numpy as np

    ck = spec.check
    cls = list(spec.classes).index(ck['class'])
    data = spec.work / 'dataset'
    preds = json.loads((spec.work / 'preds.json').read_text(encoding='utf-8'))
    out = spec.work / 'check'
    shutil.rmtree(out, ignore_errors=True)
    out.mkdir()

    def tile(img, b, colour, text):
        x0, y0, x1, y1 = [int(v) for v in b]
        m = 110
        cx0, cy0, cx1, cy1 = max(0, x0 - m), max(0, y0 - m), min(img.shape[1], x1 + m), min(img.shape[0], y1 + m)
        c = img[cy0:cy1, cx0:cx1].copy()
        cv2.rectangle(c, (x0 - cx0, y0 - cy0), (x1 - cx0, y1 - cy0), colour, 1)
        k = 320 / max(c.shape[:2])
        c = cv2.resize(c, (max(1, int(c.shape[1] * k)), max(1, int(c.shape[0] * k))), interpolation=cv2.INTER_CUBIC)
        t = np.zeros((320, 320, 3), np.uint8)
        t[:c.shape[0], :c.shape[1]] = c
        cv2.putText(t, text, (4, 314), cv2.FONT_HERSHEY_SIMPLEX, 0.5, (255, 255, 255), 1)
        return t

    hits = 0
    extra, missed = [], []
    for f in sorted((data / 'images' / 'val').glob('*.jpg')):
        img = cv2.imread(str(f))
        h, w = img.shape[:2]
        labels = []
        lf = data / 'labels' / 'val' / (f.stem + '.txt')
        for line in lf.read_text(encoding='utf-8').splitlines() if lf.exists() else []:
            c, cx, cy, bw, bh = line.split()
            cx, cy, bw, bh = float(cx) * w, float(cy) * h, float(bw) * w, float(bh) * h
            labels.append((int(c), [cx - bw / 2, cy - bh / 2, cx + bw / 2, cy + bh / 2]))
        n, ex, mi = rules.match(labels, [(p[0], p[2:], p[1]) for p in preds.get(f.name, [])], cls, ck['conf'], ck['iou'])
        hits += n
        names = list(spec.classes)
        extra += [tile(img, b, (0, 0, 255), f"{s:.2f} {names[on] if on is not None else ''} {f.stem[-12:]}") for s, b, on in ex]
        missed += [tile(img, b, (0, 255, 0), f.stem[-12:]) for b in mi]
    for name, tiles in (('extra', extra), ('missed', missed)):
        for i in range(0, len(tiles), 48):
            part = tiles[i:i + 48] + [np.zeros((320, 320, 3), np.uint8)] * (48 - len(tiles[i:i + 48]))
            cv2.imwrite(str(out / f'{name}-{i // 48}.jpg'), np.vstack([np.hstack(part[j:j + 8]) for j in range(0, 48, 8)]),
                        [cv2.IMWRITE_JPEG_QUALITY, 82])
    precision = hits / max(hits + len(extra), 1)
    recall = hits / max(hits + len(missed), 1)
    res = {'class': ck['class'], 'conf': ck['conf'], 'matched': hits, 'extra': len(extra), 'missed': len(missed),
           'precision': round(precision, 3), 'recall': round(recall, 3),
           'passed': precision >= ck['min_precision'] and recall >= ck['min_recall'], 'sheets': str(out)}
    write_json(spec.work / 'check.json', res)
    log(f"{ck['class']} at {ck['conf']}: {hits} matched, {len(extra)} extra, {len(missed)} missed; "
        f"precision {precision:.3f} (wants {ck['min_precision']}), recall {recall:.3f} (wants {ck['min_recall']}) against the labels")
    log(f'look at {out}: an extra box on a real name is the labels\' miss, not the detector\'s')
    return res


def refine(spec, log=print):
    """added.jsonl: the name plates the detector found where the labels have
    none, each confirmed by reading it. The text reader misses dim and far
    names on a whole frame and reads them on a crop of the frame at its own
    size, enlarged; the detector says where to look. A box is a name when
    its crop reads as one (plates.namelike) outside the HUD; its kind is a
    known name's when it reads like one (an NPC the detector took for an
    enemy is put right), else the first kind of the detector's class. What
    reads as a message or as a label in brackets is left out. A box too dim
    to read at all is a far name when the detector is sure of it
    (refine.unread_score) and left out otherwise.
    Run dataset, train and check again after it."""
    import cv2
    from rapidocr import RapidOCR

    ck, names, hud = spec.check, spec.names, spec.hud
    known = json.loads((spec.work / 'names.json').read_text(encoding='utf-8'))
    preds = json.loads((spec.work / 'preds.json').read_text(encoding='utf-8'))
    classes = list(spec.classes)
    reader = RapidOCR()
    added, why = [], {}
    for r in read_jsonl(spec.work / 'plates.jsonl'):
        if r['doubt']:
            continue
        stem = r['frame'].replace('/', '_').rsplit('.', 1)[0]
        boxes = [[p['box'][0], p['box'][1], p['box'][0] + p['box'][2], p['box'][1] + p['box'][3]] for p in r['plates']]
        img = None
        for c, score, *b in preds.get(stem + '.jpg', []):
            k = spec.client[0] / spec.train['width']
            b = [v * k for v in b]
            if score < ck['conf'] or any(rules.iou(b, o) >= ck['iou'] for o in boxes):
                continue
            box = [round(b[0]), round(b[1]), round(b[2] - b[0]), round(b[3] - b[1])]

            def no(reason):
                why[reason] = why.get(reason, 0) + 1

            if any(rules.inside(box, h) for h in hud['boxes']):
                no('in the HUD')
                continue
            if img is None:
                img = cv2.imread(str(spec.work / 'frames' / r['frame']))
            f = img.shape[1] / spec.client[0]
            m = box[3] * 0.4
            x0, y0 = max(0, int((box[0] - m) * f)), max(0, int((box[1] - m) * f))
            x1, y1 = min(img.shape[1], int((box[0] + box[2] + m) * f)), min(img.shape[0], int((box[1] + box[3] + m) * f))
            z = spec.refine['zoom']
            crop = cv2.resize(img[y0:y1, x0:x1], None, fx=z, fy=z, interpolation=cv2.INTER_CUBIC)
            res = reader(crop)
            text = max(zip(res.scores or [], res.txts or []), default=(0, ''))[1].strip()
            if not text and not 0 < spec.refine['unread_score'] <= score:
                no('too dim to read')
                continue
            if text and not rules.namelike(text, names):
                no('reads as no name')
                continue
            kind = next((kd for kd in names['kinds'] if text and rules.like(text, known['names'][kd], names['similar'])), None)
            if kind is None:
                if text and rules.like(text, known['messages'], names['similar']) or any(rules.inside(box, h) for h in hud['messages']):
                    no('a message')
                    continue
                kind = spec.classes[classes[c]][0]
            boxes.append(b)
            added.append(dict(frame=r['frame'], box=box, text=text, kind=kind, score=score))
    with open(spec.work / 'added.jsonl.tmp', 'w', encoding='utf-8') as out:
        for a in added:
            out.write(json.dumps(a, ensure_ascii=False) + '\n')
    (spec.work / 'added.jsonl.tmp').replace(spec.work / 'added.jsonl')
    kinds = {}
    for a in added:
        kinds[a['kind']] = kinds.get(a['kind'], 0) + 1
    log(f'{len(added)} names added to the labels: {kinds}; left out: {why}')
    return dict(added=kinds, left_out=why)


STAGES = {'frames': frames, 'texts': texts, 'plates': plates, 'dataset': dataset, 'train': train, 'check': check, 'refine': refine}
# Run only when named: a second round of labels, after which dataset, train and check run again.
OPTIONAL = {'refine'}
OUTPUTS = {'frames': 'frames.csv', 'texts': 'texts.jsonl', 'plates': 'plates.jsonl', 'dataset': 'dataset/data.yaml',
           'train': 'preds.json', 'check': 'check.json', 'refine': 'added.jsonl'}

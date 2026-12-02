"""Name plates from a text reader's boxes: which texts of a frame are names,
and of what kind.

A frame's texts come with their boxes and the colour of their glyphs. A
name plate is a text in the world, outside the HUD, that reads as a name:
not a number, not capitals (a hit's floating words), not a sentence or a
bracketed label (messages, loot). What kind of name it is comes from the
colour a string was read in most often over the whole recording, a few
readings at least: one reading's colour decides nothing, because a far
name is dim and takes the scene's tint. A string read mostly where system
messages show is a message wherever else it shows. A text is then a name
of a kind when it reads like a known one (a text reader misreads a letter
or two); a text of the doubted kind's colour that is no known name leaves
its frame out of the training, where an unlabelled name would teach the
detector that names are background.

Pure Python: the stages feed it and the tests run it without a model.
"""
import collections
import colorsys
import difflib
import re

NOT_A_NAME = re.compile(r'[()\[\]<>]|[.,!?:]$|\. |x\d+$|\d{3}')


def inside(b, area):
    """Whether box b's centre is in area, both [x, y, w, h]."""
    cx, cy = b[0] + b[2] / 2, b[1] + b[3] / 2
    x, y, w, h = area
    return x <= cx < x + w and y <= cy < y + h


def colour(rgb, kinds):
    """The kind whose colour the glyphs have, or ''."""
    h, s, _ = colorsys.rgb_to_hsv(*[v / 255 for v in rgb])
    h *= 360
    for name, k in kinds.items():
        if s >= k['min_sat'] and any(lo <= h <= hi for lo, hi in k['hue']):
            return name
    return ''


def namelike(text, names):
    letters = [c for c in text if c.isalpha()]
    if not names['min_length'] <= len(text) <= names['max_length'] or len(letters) < names['min_length']:
        return False
    if sum(c.isupper() for c in letters) > names['max_capitals'] * len(letters):
        return False
    return not NOT_A_NAME.search(text)


def like(text, pool, similar):
    t = text.lower()
    return any(difflib.SequenceMatcher(None, t, n.lower()).ratio() >= similar for n in pool)


def learn(frames, names, hud):
    """The names of each kind, and the messages, of a recording's frames:
    each frame a list of texts {box, text, score, rgb}."""
    kinds = names['kinds']
    seen = {k: collections.Counter() for k in [*kinds, '']}
    banded = collections.Counter()
    for texts in frames:
        for t in texts:
            text = t['text'].strip()
            if t['score'] < names['vote_score'] or any(inside(t['box'], b) for b in hud['boxes']) or not namelike(text, names):
                continue
            seen[colour(t['rgb'], kinds)][text] += 1
            banded[text] += any(inside(t['box'], b) for b in hud['messages'])
    total = {n: sum(seen[k][n] for k in seen) for n in banded}
    messages = {n for n in banded if total[n] >= names['min_readings'] and banded[n] > 0.5 * total[n]}
    known = {}
    for k in kinds:
        known[k] = {n for n, c in seen[k].items()
                    if c >= names['min_readings'] and c == max(seen[j][n] for j in kinds) and n not in messages
                    and not any(seen[j][n] == c for j in list(kinds)[:list(kinds).index(k)])}
    return known, messages


def label(texts, known, names, hud):
    """A frame's name plates [{box, text, kind}], and whether the frame is
    in doubt: it shows a text of the doubted kind's colour that is no known
    name, so its labels may be short of a name."""
    kinds = names['kinds']
    plates, doubt = [], False
    for t in texts:
        text = t['text'].strip()
        if t['score'] < names['min_score'] or any(inside(t['box'], b) for b in hud['boxes']) or not namelike(text, names):
            continue
        kind = next((k for k in kinds if like(text, known[k], names['similar'])), None)
        if kind is None:
            if any(inside(t['box'], b) for b in hud['messages']):
                continue
            kind = colour(t['rgb'], kinds)
            if not kind:
                continue
            if kind == names['doubt']:
                doubt = True
                continue
        plates.append(dict(box=t['box'], text=text, kind=kind))
    return plates, doubt


def yolo_lines(plates, class_of, width, height):
    """A frame's labels in YOLO's form: class, centre and size as shares of the frame."""
    lines = []
    for p in plates:
        c = class_of(p['kind'])
        if c is None:
            continue
        x, y, w, h = p['box']
        lines.append(f'{c} {(x + w / 2) / width:.5f} {(y + h / 2) / height:.5f} {w / width:.5f} {h / height:.5f}')
    return lines


def iou(a, b):
    """Of two boxes [x1, y1, x2, y2]."""
    ix = max(0.0, min(a[2], b[2]) - max(a[0], b[0]))
    iy = max(0.0, min(a[3], b[3]) - max(a[1], b[1]))
    union = (a[2] - a[0]) * (a[3] - a[1]) + (b[2] - b[0]) * (b[3] - b[1]) - ix * iy
    return ix * iy / union if union > 0 else 0.0


def match(labels, preds, cls, conf, min_iou):
    """A frame's predictions against its labels for one class: labels and
    preds are [(class, [x1, y1, x2, y2]), ...], preds with a score third.
    Gives the matched count, the predictions no label of the class matches
    (score, box, the class of a label of another class it sits on or None),
    and the labels no prediction matches."""
    used, extra = set(), []
    hits = 0
    for c, b, s in sorted((p for p in preds if p[0] == cls and p[2] >= conf), key=lambda p: -p[2]):
        best = max(range(len(labels)), key=lambda j: iou(b, labels[j][1]), default=None)
        on = best is not None and iou(b, labels[best][1]) >= min_iou
        if on and labels[best][0] == cls:
            if best not in used:
                used.add(best)
                hits += 1
            continue  # a second box on one plate is not a second mistake
        extra.append((s, b, labels[best][0] if on else None))
    missed = [b for j, (c, b) in enumerate(labels) if c == cls and j not in used]
    return hits, extra, missed

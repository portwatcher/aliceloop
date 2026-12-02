"""A name-plate detector's build description: the TOML file the pipeline reads.

One file says which recordings a detector is trained from, how a frame's
texts are told apart (which are an enemy's name, which an NPC's, which no
name at all) and how the detector is trained and judged, so another game's
detector is described the same way (docs/sight.md).

Requirements: Python 3.11+ (tomllib).
"""
import copy
import pathlib
import tomllib

DEFAULTS = {
    # frames a second cut from a video; a directory of images is taken whole
    'frames': {'fps': 3.0},
    # A frame is gameplay when the region (a HUD part only gameplay shows, [x, y, w, h] in
    # client pixels) looks like the same region of the reference frame. No region: every frame.
    'gameplay': {'region': [], 'reference': '', 'min': 0.35},
    # boxes: the HUD, where no text is a name plate. messages: where system messages show; a
    # text there is a name only when it reads as a known one.
    'hud': {'boxes': [], 'messages': []},
    # kinds: for each kind of name its glyphs' colour, hue ranges in degrees and the least
    # saturation. min_readings: a string is a name of a kind once it was read in that colour
    # this often, and more often than in any other. similar: how alike a text and a known name
    # read (0-1). min_score, vote_score: the text reader's least score to count at all, and to
    # vote. doubt: a text of this kind's colour that is no known name leaves its frame out.
    'names': {'kinds': {}, 'min_readings': 3, 'similar': 0.8, 'min_score': 0.5, 'vote_score': 0.9,
              'min_length': 4, 'max_length': 32, 'max_capitals': 0.7, 'doubt': ''},
    # classes: the detector's classes in order, each the kinds of name it stands for
    'classes': {},
    # holdout: the zones the detector is judged on and never trained on
    'split': {'holdout': []},
    # width: frames are written this wide for training. imgsz: the exported model's input,
    # [height, width], multiples of 32.
    'train': {'model': 'yolo26n', 'width': 1280, 'imgsz': [736, 1280], 'epochs': 80, 'batch': 8, 'patience': 30},
    # refine: a box the detector found and the labels lack is read on a crop enlarged zoom times.
    # One too dim to read at all is still a name when the detector's score is unread_score at least
    # (a far name); 0 takes only what reads as a name.
    'refine': {'zoom': 3, 'unread_score': 0.6},
    # the gate on the zones held out, and the class it is for (default: the first)
    'check': {'conf': 0.35, 'iou': 0.3, 'class': '', 'min_precision': 0.95, 'min_recall': 0.9},
}
TOP_KEYS = {'name', 'work', 'client', 'source'} | set(DEFAULTS)
SOURCE_KEYS = {'path', 'zone', 'start', 'end'}
KIND_KEYS = {'hue', 'min_sat'}


class SpecError(ValueError):
    pass


class Spec:
    def __init__(self, data, path=None):
        self.path = pathlib.Path(path) if path else None
        self.data = data
        self.name = data['name']
        self.client = tuple(data['client'])
        self.sources = data['source']
        for k in DEFAULTS:
            setattr(self, k, data[k])
        work = data.get('work') or f'~/.aliceloop/sight/{self.name}'
        self.work = pathlib.Path(work).expanduser()

    def resolve(self, p):
        """A path of the description: absolute, under the home directory, or beside the file."""
        p = pathlib.Path(p).expanduser()
        if not p.is_absolute() and self.path:
            p = self.path.parent / p
        return p

    def class_of(self, kind):
        """The index of the class a kind of name belongs to, or None."""
        for i, kinds in enumerate(self.classes.values()):
            if kind in kinds:
                return i
        return None


def box(b, what):
    if not (isinstance(b, list) and len(b) == 4 and all(isinstance(v, (int, float)) for v in b) and b[2] > 0 and b[3] > 0):
        raise SpecError(f'{what}: a box is [x, y, width, height], not {b!r}')


def validate(data):
    for k in data:
        if k not in TOP_KEYS:
            raise SpecError(f'unknown key {k!r} (known: {sorted(TOP_KEYS)})')
    if not isinstance(data.get('name'), str) or not data['name'] or '/' in data['name']:
        raise SpecError('name: the detector needs a name without a slash')
    c = data.get('client')
    if not (isinstance(c, list) and len(c) == 2 and all(isinstance(v, int) and v > 0 for v in c)):
        raise SpecError('client: the game client\'s size, [width, height]')
    out = {'name': data['name'], 'client': c, 'work': data.get('work', '')}
    for section, defaults in DEFAULTS.items():
        got = data.get(section, {})
        if not isinstance(got, dict):
            raise SpecError(f'[{section}] is a table')
        if section != 'classes':
            for k in got:
                if k not in defaults:
                    raise SpecError(f'[{section}]: unknown key {k!r} (known: {sorted(defaults)})')
        out[section] = {**copy.deepcopy(defaults), **got}
    sources = data.get('source')
    if not isinstance(sources, list) or not sources:
        raise SpecError('[[source]]: the detector needs a recording')
    for s in sources:
        for k in s:
            if k not in SOURCE_KEYS:
                raise SpecError(f'[[source]]: unknown key {k!r} (known: {sorted(SOURCE_KEYS)})')
        if not s.get('path') or not s.get('zone'):
            raise SpecError('[[source]]: a recording needs its path and its zone')
    out['source'] = sources
    zones = {s['zone'] for s in sources}
    for z in out['split']['holdout']:
        if z not in zones:
            raise SpecError(f'[split] holdout: no recording is of zone {z!r} (zones: {sorted(zones)})')
    if out['split']['holdout'] and zones <= set(out['split']['holdout']):
        raise SpecError('[split] holdout: every zone is held out; none is left to train on')
    for b in out['hud']['boxes'] + out['hud']['messages']:
        box(b, '[hud]')
    if out['gameplay']['region']:
        box(out['gameplay']['region'], '[gameplay] region')
        if not out['gameplay']['reference']:
            raise SpecError('[gameplay]: a region needs the reference frame')
    kinds = out['names']['kinds']
    if not kinds:
        raise SpecError('[names.kinds]: say what colour each kind of name is')
    for name, k in kinds.items():
        for key in k:
            if key not in KIND_KEYS:
                raise SpecError(f'[names.kinds.{name}]: unknown key {key!r} (known: {sorted(KIND_KEYS)})')
        hue = k.get('hue')
        if not isinstance(hue, list) or not hue or any(
                not (isinstance(r, list) and len(r) == 2 and 0 <= r[0] <= r[1] <= 360) for r in hue):
            raise SpecError(f'[names.kinds.{name}] hue: ranges of degrees, [[from, to], ...] within 0-360')
        k.setdefault('min_sat', 0.2)
    if out['names']['doubt'] and out['names']['doubt'] not in kinds:
        raise SpecError(f"[names] doubt: {out['names']['doubt']!r} is not a kind")
    if not out['classes']:
        raise SpecError('[classes]: the detector needs its classes, each the kinds of name it stands for')
    used = []
    for cls, of in out['classes'].items():
        if not isinstance(of, list) or not of or any(k not in kinds for k in of):
            raise SpecError(f'[classes] {cls}: a list of kinds ({sorted(kinds)})')
        used += of
    if len(used) != len(set(used)):
        raise SpecError('[classes]: a kind belongs to one class')
    t = out['train']
    if not (isinstance(t['imgsz'], list) and len(t['imgsz']) == 2 and all(isinstance(v, int) and v > 0 and v % 32 == 0 for v in t['imgsz'])):
        raise SpecError('[train] imgsz: [height, width], multiples of 32')
    ck = out['check']
    if ck['class'] and ck['class'] not in out['classes']:
        raise SpecError(f"[check] class: {ck['class']!r} is not a class")
    ck['class'] = ck['class'] or next(iter(out['classes']))
    return out


def load(path):
    path = pathlib.Path(path)
    with open(path, 'rb') as fh:
        try:
            data = tomllib.load(fh)
        except tomllib.TOMLDecodeError as e:
            raise SpecError(f'{path}: {e}') from e
    return Spec(validate(data), path)

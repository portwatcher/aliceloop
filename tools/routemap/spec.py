"""A route map's build description: the TOML file the pipeline reads.

One file says where a map comes from and how it is built, so a map can be
rebuilt and another game's stretch described the same way (docs/routemap.md).
Every stage reads its section; the pipeline reruns a stage when its section,
or a stage it depends on, changes.

Requirements: Python 3.11+ (tomllib).
"""
import copy
import hashlib
import json
import pathlib
import re
import tomllib

# Frames are named <VIDEO>_<milliseconds>.png under frames/<VIDEO>/, the
# image names the reconstruction, the dense map and the map tools share.
VIDEO_ID = 'main'
TIME_PATTERN = r'_(\d+)\.\w+$'
TIME_SCALE = 0.001

DEFAULTS = {
    'video': {'fps': 10, 'offset': 0.0},
    'gameplay': {'regions': []},
    'masks': {'hud': [], 'character': 'person', 'carried': [], 'nameplate': False, 'swim_arc': False,
              'max_character_share': 0.08},
    'segments': [],
    'events': [],
    'follow': {'prefix': ''},
    'reconstruction': {'keypoints': 4096, 'resize_max': 1920, 'pair_seconds': 2.5, 'pair_frames': 10,
                       'hfov': 0.0, 'max_pair_rotation_deviation': 10.0, 'window': 80, 'window_overlap': 20,
                       'merge_min_shared': 5, 'merge_max_rotation_residual': 20.0},
    'dense': {},
    'export': {'notes': [], 'level': 'first,last'},
    'check': {'min_registered': 0.9, 'max_components': 1, 'max_jump_deg': 30.0, 'max_reprojection_px': 1.5,
              'min_locdb_keypoints': 50},
}
MOVES = ('ground', 'swim')
EVENT_KINDS = ('combat', 'interact', 'wait')
NODE_NAME = re.compile(r'[A-Za-z][A-Za-z0-9_.-]{0,63}')


class SpecError(ValueError):
    pass


def _merge(base, over):
    out = copy.deepcopy(base)
    for k, v in over.items():
        out[k] = _merge(out[k], v) if isinstance(v, dict) and isinstance(out.get(k), dict) else v
    return out


class Spec:
    """The parsed description with its derived paths."""

    def __init__(self, path, data):
        self.path = pathlib.Path(path).resolve()
        self.data = data
        self.name = data['name']
        home = pathlib.Path.home() / '.aliceloop'
        self.work = pathlib.Path(data.get('work') or home / 'routemap' / self.name).expanduser()
        self.maps_root = pathlib.Path(data.get('maps_root') or home / 'maps').expanduser()
        self.map_dir = self.maps_root / self.name
        v = data['video']
        self.video = pathlib.Path(v['file']).expanduser()
        if not self.video.is_absolute():
            self.video = (self.path.parent / self.video).resolve()

    def __getitem__(self, k):
        return self.data[k]

    # work layout
    @property
    def frames(self):
        return self.work / 'frames'

    @property
    def masks(self):
        return self.work / 'masks'

    def frame_name(self, t):
        """The image name (relative to frames/) of the frame at source second t."""
        return f'{VIDEO_ID}/{VIDEO_ID}_{int(round(t * 1000)):07d}.png'

    def segment(self, t):
        for s in self.data['segments']:
            if s['from'] <= t < s['to']:
                return s
        return None

    def digest(self, *keys):
        """A digest of what a stage reads: sections, or section.key."""
        part = {}
        for k in keys:
            sec, _, sub = k.partition('.')
            v = self.data.get(sec)
            part[k] = v.get(sub) if sub and isinstance(v, dict) else v
        return hashlib.sha256(json.dumps(part, sort_keys=True, ensure_ascii=False).encode()).hexdigest()[:16]


def load(path):
    path = pathlib.Path(path)
    with open(path, 'rb') as fh:
        raw = tomllib.load(fh)
    data = _merge(DEFAULTS, raw)
    validate(data)
    return Spec(path, data)


def _box(b, what):
    if not (isinstance(b, list) and len(b) == 4 and all(isinstance(x, (int, float)) for x in b) and b[2] > 0 and b[3] > 0):
        raise SpecError(f'{what}: a box is [x, y, width, height] in video pixels, got {b!r}')


def validate(d):
    if not re.fullmatch(r'[a-z0-9][a-z0-9_-]{0,63}', str(d.get('name', ''))):
        raise SpecError('name: lowercase letters, digits, - and _ (the map directory under ~/.aliceloop/maps)')
    v = d.get('video', {})
    for k in ('file', 'start', 'end'):
        if k not in v:
            raise SpecError(f'video.{k} is required')
    if not (v['end'] > v['start'] >= v['offset'] >= 0) or not (0 < v['fps'] <= 30):
        raise SpecError('video needs offset <= start < end (source seconds) and fps 1-30')
    for r in d['gameplay']['regions']:
        _box(r.get('box'), f'gameplay region {r.get("name")}')
        if not 0 < r.get('min', 0) < 1:
            raise SpecError(f'gameplay region {r.get("name")}: min is a similarity 0-1')
    if d['gameplay']['regions'] and 'reference' not in d['gameplay']:
        raise SpecError('gameplay.reference: the source second of a gameplay frame to compare with')
    for b in d['masks']['hud']:
        _box(b, 'masks.hud')
    prev = None
    for s in d['segments']:
        if not s.get('label') or not s['from'] < s['to'] or s.get('move', 'ground') not in MOVES:
            raise SpecError(f'segment {s}: needs a label, from < to and move ground or swim')
        if prev is not None and s['from'] < prev:
            raise SpecError(f'segment {s["label"]}: segments are in order and do not overlap')
        prev = s['to']
        s.setdefault('move', 'ground')
    if not d['segments']:
        raise SpecError('segments: name at least one stretch of the route')
    v = d['video']
    prev = v['start']
    for e in d['events']:
        if e.get('kind') not in EVENT_KINDS or not e.get('label') or not isinstance(e.get('at'), (int, float)):
            raise SpecError(f'event {e}: needs kind ({", ".join(EVENT_KINDS)}), at (source seconds) and a label')
        if not prev < e['at'] < v['end']:
            raise SpecError(f'event {e["label"]}: events are in order, after video.start and before video.end')
        if e.get('node') and not NODE_NAME.fullmatch(e['node']):
            raise SpecError(f'event {e["label"]}: node {e["node"]!r} is not a recipe node name')
        prev = e['at']
    if d['follow']['prefix'] and not NODE_NAME.fullmatch(d['follow']['prefix']):
        raise SpecError('follow.prefix: the recipe node names start with it (letters, digits, . _ -)')
    r = d['reconstruction']
    if r['hfov'] and not 20 <= r['hfov'] <= 150:
        raise SpecError('reconstruction.hfov: 0 (estimate) or 20-150 degrees')
    if not 8 <= r['window_overlap'] < r['window']:
        raise SpecError('reconstruction: 8 <= window_overlap < window')

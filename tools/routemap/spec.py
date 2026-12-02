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

# Frames are named <VIDEO>_<milliseconds>.jpg under frames/<VIDEO>/, the
# image names the reconstruction, the dense map and the map tools share.
VIDEO_ID = 'main'
TIME_PATTERN = r'_(\d+)\.\w+$'
TIME_SCALE = 0.001

DEFAULTS = {
    'video': {'fps': 5, 'offset': 0.0},
    'gameplay': {'regions': [], 'exclude': []},
    # With min_shift above 0, a gameplay frame is a keyframe only when the scene moved by that
    # share of the frame's width since the last one, or after max_gap_s seconds. 0 keeps every
    # gameplay frame: at 5 frames a second that measured as well as any thinning and is simpler.
    'keyframes': {'min_shift': 0.0, 'max_gap_s': 2.0},
    # hud: the fixed HUD; actor: where the player's own character is drawn. Keypoints
    # inside either are not used ([x, y, width, height] in video pixels).
    'masks': {'hud': [], 'actor': []},
    'segments': [],
    'events': [],
    'follow': {'prefix': '', 'take_off': ''},
    # verify_px and point_px are in pixels of a 1920-wide frame and scale with the frame's width.
    'reconstruction': {'keypoints': 4096, 'resize_max': 1920, 'pair_frames': 6,
                       'window': 40, 'window_overlap': 10, 'conf_quantile': 0.25, 'max_depth_gradient': 0.06,
                       'verify_px': 32.0, 'point_px': 24.0, 'point_frames': 5},
    'dense': {},
    'export': {'notes': [], 'level': 'first,last'},
    'locdb': {'pose_max_error_px': 16.0},
    # A frame is located by the self check with located_inliers of its own keypoints, within
    # max_position_share of the route's length and max_view_deg of its map pose. The link limits
    # apply to every shared frame that agrees with the link (the max), and at most max_link_outliers
    # of a link's shared frames may disagree.
    'check': {'min_located': 0.9, 'located_inliers': 100, 'max_position_share': 0.02, 'max_view_deg': 10.0,
              'max_blind_s': 4.0, 'max_turn_deg_s': 600.0, 'max_step_ratio': 8.0, 'max_link_rotation_deg': 6.0,
              'max_link_scale_spread': 0.3, 'max_link_outliers': 0.34, 'min_locdb_keypoints': 50},
}
# The keys a description may have at the top, and in sections DEFAULTS does not list in full.
TOP_KEYS = {'name', 'title', 'source', 'work', 'maps_root'} | set(DEFAULTS)
KEYS = {'video': {'file', 'start', 'end', 'fps', 'offset'}, 'gameplay': {'regions', 'exclude', 'reference'}}
ITEM_KEYS = {'gameplay region': {'name', 'box', 'min'}, 'segment': {'label', 'from', 'to', 'move'},
             'event': {'kind', 'at', 'label', 'note', 'node'}}
# Keys that were renamed: the old name says where to look.
RENAMED = {'check': {'max_jump_deg': 'max_turn_deg_s (degrees a second, not a step between two frames)'}}
# Keys of earlier descriptions that the light map has no use for.
RETIRED = {
    'masks': {'character', 'carried', 'nameplate', 'swim_arc', 'max_character_share'},
    'reconstruction': {'hfov', 'max_pair_rotation_deviation', 'merge_min_shared', 'merge_max_rotation_residual', 'pair_seconds'},
    'check': {'min_registered', 'max_components', 'max_reprojection_px'},
}
MOVES = ('ground', 'swim', 'fly')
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

    def boxes(self):
        """The boxes whose keypoints are not used: the HUD and the actor."""
        return [list(b) for b in self.data['masks']['hud'] + self.data['masks']['actor']]

    def frame_name(self, t):
        """The image name (relative to frames/) of the frame at source second t."""
        return f'{VIDEO_ID}/{VIDEO_ID}_{int(round(t * 1000)):07d}.jpg'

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


def _unknown(where, have, known):
    unknown = sorted(set(have) - set(known))
    if unknown:
        raise SpecError(f'{where}: unknown keys {", ".join(unknown)} (known: {", ".join(sorted(known))})')


def validate(d):
    if not re.fullmatch(r'[a-z0-9][a-z0-9_-]{0,63}', str(d.get('name', ''))):
        raise SpecError('name: lowercase letters, digits, - and _ (the map directory under ~/.aliceloop/maps)')
    _unknown('the description', d, TOP_KEYS)
    for sec, keys in RENAMED.items():
        for k, now in keys.items():
            if k in d.get(sec, {}):
                raise SpecError(f'{sec}.{k} is now {sec}.{now}')
    for sec, keys in KEYS.items():
        if not isinstance(d.get(sec), dict):
            raise SpecError(f'[{sec}] is a section')
        _unknown(sec, d[sec], keys)
    for what, sec in (('gameplay region', d['gameplay'].get('regions', [])), ('segment', d.get('segments', [])),
                      ('event', d.get('events', []))):
        for item in sec:
            if not isinstance(item, dict):
                raise SpecError(f'{what} {item!r}: a table')
            _unknown(f'{what} {item.get("name") or item.get("label") or ""}'.rstrip(), item, ITEM_KEYS[what])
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
    for x in d['gameplay']['exclude']:
        if not (isinstance(x, list) and len(x) == 2 and all(isinstance(y, (int, float)) for y in x) and x[0] < x[1]):
            raise SpecError(f'gameplay.exclude: stretches are [from, to] source seconds, got {x!r}')
    for sec, keys in RETIRED.items():
        stale = sorted(keys & set(d.get(sec, {})))
        if stale:
            raise SpecError(f'{sec}: {", ".join(stale)} no longer exist: the map is built from VGGT-Omega poses and '
                            f'depth, without segmentation or COLMAP (docs/routemap.md)')
    for sec in ('masks', 'keyframes', 'reconstruction', 'export', 'locdb', 'check', 'follow'):
        unknown = sorted(set(d[sec]) - set(DEFAULTS[sec]))
        if unknown:
            raise SpecError(f'{sec}: unknown keys {", ".join(unknown)}')
    for k in ('hud', 'actor'):
        for b in d['masks'][k]:
            _box(b, f'masks.{k}')
    prev = None
    for s in d['segments']:
        if not s.get('label') or not s['from'] < s['to'] or s.get('move', 'ground') not in MOVES:
            raise SpecError(f'segment {s}: needs a label, from < to and move ground, swim or fly')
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
    if any(s['move'] == 'fly' for s in d['segments']) and not d['follow']['take_off']:
        raise SpecError('follow.take_off: the key a flown segment takes off with (AION 2: "V")')
    r = d['reconstruction']
    if not 8 <= r['window_overlap'] < r['window']:
        raise SpecError('reconstruction: 8 <= window_overlap < window')
    if not 0 <= r['conf_quantile'] < 1 or min(r['max_depth_gradient'], r['verify_px'], r['point_px']) <= 0:
        raise SpecError('reconstruction: conf_quantile is a share below 1; max_depth_gradient, verify_px and point_px are positive')
    if not 1 <= r['point_frames'] <= r['pair_frames']:
        raise SpecError('reconstruction: 1 <= point_frames <= pair_frames (a keypoint is placed by frames it was matched with)')
    k = d['keyframes']
    if not 0 <= k['min_shift'] < 1 or k['max_gap_s'] <= 0:
        raise SpecError('keyframes: min_shift is a share of the frame\'s width (0: every gameplay frame), max_gap_s is positive')
    if d['locdb']['pose_max_error_px'] <= 0:
        raise SpecError('locdb.pose_max_error_px: pixels of a 1920-wide frame, positive')
    c = d['check']
    if (c['max_turn_deg_s'] <= 0 or c['max_position_share'] <= 0 or c['max_view_deg'] <= 0
            or not 0 <= c['max_link_outliers'] < 1):
        raise SpecError('check: max_turn_deg_s, max_position_share and max_view_deg are positive; '
                        'max_link_outliers is a share below 1')

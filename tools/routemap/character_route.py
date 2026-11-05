"""Write a route map's character trajectory: <map dir>/loc/characters.json.

A walkthrough video's map holds camera poses, but a third-person camera
swings around the character when it turns, and it does not stand where the
character walked (docs/video-route.md §4.4 item 3, §6.2). Navigation legs
therefore follow the character: with this file, a map_route leg's waypoints
are the video character's positions, and the live character is the camera
centre plus the recipe's camera_arm along the view (pkg/node).

The input is the stage-1 map checks (12_map_checks.py of the experiments):
{"character": [{"t": source seconds, "P": [x, y, z] in model coordinates},
...]}, the character's position per frame from its SAM 3 box and the
frame's depth. They are moved into the Map page's frame with map.json's
"frame" (export_map.py).

Requirements: Python 3.10+, numpy. Example:

  python tools/routemap/character_route.py --map ~/.aliceloop/maps/clione-v2 \\
    --checks front-l4/analysis_map_checks.json
"""
import argparse
import json
import pathlib
import sys

import numpy as np


def main(argv=None):
    p = argparse.ArgumentParser(description=__doc__.split('\n\n')[0])
    p.add_argument('--map', required=True, type=pathlib.Path, help='map directory with map.json (export_map.py)')
    p.add_argument('--checks', required=True, type=pathlib.Path, help='map checks with the character per frame (.json)')
    a = p.parse_args(argv)
    meta = json.loads((a.map / 'map.json').read_text(encoding='utf-8'))
    if 'frame' not in meta:
        sys.exit(f'{a.map}/map.json has no "frame": export it again with the current export_map.py')
    centre = np.array(meta['frame']['centre'])
    rot = np.array(meta['frame']['rotation'])
    scale = float(meta['frame']['scale'])
    checks = json.loads(a.checks.read_text(encoding='utf-8'))
    rows = sorted((c for c in checks['character'] if c.get('P') is not None), key=lambda c: c['t'])
    if not rows:
        sys.exit(f'{a.checks} has no character positions')
    P = np.array([c['P'] for c in rows], float)
    Pm = scale * (P - centre) @ rot.T
    out = dict(version=1, frame='map.json', source=a.checks.name,
               character=[[round(float(c['t']), 2), *[round(float(x), 3) for x in q]] for c, q in zip(rows, Pm)])
    (a.map / 'loc').mkdir(exist_ok=True)
    (a.map / 'loc' / 'characters.json').write_text(json.dumps(out, separators=(',', ':')), encoding='utf-8')
    cam = {round(r[0], 2): np.array(r[1:4]) for r in meta['route']}
    arm = [float(np.linalg.norm(q - cam[round(c['t'], 2)])) for c, q in zip(rows, Pm) if round(c['t'], 2) in cam]
    print(f'wrote {a.map}/loc/characters.json: {len(rows)} positions; camera to character median '
          f'{np.median(arm):.2f} map units (10-90%: {np.percentile(arm, 10):.2f}-{np.percentile(arm, 90):.2f})')


if __name__ == '__main__':
    main()

"""Writes examples/genshin_daily_bundle/aliceloop.json; then run
`aliceloop bundle generate examples/genshin_daily_bundle` for the pipeline.

    python examples/genshin_daily_bundle/gen/generate.py examples/genshin_daily_bundle/aliceloop.json
"""
import hashlib
import json
import os
import sys

import bench
import catalog
import claim
import combat
import commission
import craft
import domain
import expedition
import heal
import hud
from genshin import nodes, refs, screens

hud.build()
catalog.define()
commission.screens()
heal.build()
craft.build()
bench.build()
commission.build()
combat.build()
domain.build(refs(*combat.FIGHT))
claim.build()
expedition.build()
catalog.observe()

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def attachments():
    """Every template under image/, pinned by SHA-256."""
    out = []
    for name in sorted(os.listdir(os.path.join(ROOT, "image"))):
        with open(os.path.join(ROOT, "image", name), "rb") as f:
            digest = hashlib.sha256(f.read()).hexdigest()
        out.append({"id": "image." + name.rsplit(".", 1)[0], "kind": "image", "path": "image/" + name, "sha256": digest,
                    "source": "cropped from the account's native 1600x900 frames (.research/genshin-live)"})
    return out


bundle = {"version": "aliceloop.bundle/1", "name": "genshin_daily", "game": "Genshin Impact (CN PC client, 1600x900 client area)",
          "client_size": [1600, 900], "entry": "Observe", "nodes": nodes, "screens": screens,
          "attachments": attachments(), "avoid": ["原石", "脆弱树脂", "须臾树脂", "刹那树脂", "补充", "祈愿", "分解", "强化", "复苏"]}
with open(sys.argv[1], "w", encoding="utf-8", newline="\n") as f:
    json.dump(bundle, f, ensure_ascii=False, indent=2)

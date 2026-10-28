"""Writes examples/genshin_daily/recipe.json; then run
`aliceloop recipe generate examples/genshin_daily` for the pipeline.

    python examples/genshin_daily/gen/generate.py examples/genshin_daily/recipe.json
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


# The game block and one pass of the daily in order (docs/genshin_daily.md).
# The craft entries are optional: Craft stops when condensed resin is below
# five and the bench chain then crafts. Entries cannot branch yet: with five
# or more the chain would still teleport, walk and craft past the target, so
# a sequence given by hand leaves the chain out when Craft skips. Claim uses
# condensed resin and
# ClaimResin 40 original resin; whichever does not apply fails and is
# optional. One pass runs one challenge: repeating it until the resin is
# spent is not expressible as entries yet. The walk to Katheryne
# (expeditions, the commission bonus) is not built, so it has no entry.
game = {"id": "genshin_impact", "title": "Genshin Impact (CN PC client, 1600x900 client area)",
        "window_title": "原神", "process_name": "YuanShen.exe", "language": "zh-CN",
        "platform": "windows", "start_screen": "world", "elevated": True}
entries = [
    {"name": "Close", "description": "Close a receipt such as the login's welkin moon", "timeout": "1m", "optional": True},
    {"name": "Heal", "description": "Heal at a statue unless every bar is full", "timeout": "4m"},
    {"name": "Craft", "description": "Read condensed resin; five or more skips the bench", "timeout": "2m", "optional": True},
    {"name": "ToMondstadt", "description": "Teleport to Mondstadt", "timeout": "3m", "optional": True},
    {"name": "BenchWalk", "description": "Walk to Timaeus's bench along BetterGI's route", "timeout": "4m", "optional": True},
    {"name": "CraftOpen", "description": "Open the crafting panel on condensed resin", "timeout": "2m", "optional": True},
    {"name": "CraftMake", "description": "Craft as many condensed resin as the resin allows, verified", "timeout": "2m", "optional": True},
    {"name": "CraftClose", "description": "Close the receipt and the panel", "timeout": "1m", "optional": True},
    {"name": "Heal", "description": "Heal before the challenge: HP carries over", "timeout": "4m"},
    {"name": "Domain", "description": "Teleport to the recommended set's domain", "timeout": "3m"},
    {"name": "DomainDoor", "description": "Enter the level IV challenge and fight it", "timeout": "8m"},
    {"name": "FindReward", "description": "Walk to the petrified tree", "timeout": "3m"},
    {"name": "ClaimOpen", "description": "Open the reward dialog", "timeout": "1m"},
    {"name": "Claim", "description": "Claim with condensed resin, verified -1", "timeout": "1m", "optional": True},
    {"name": "ClaimResin", "description": "Claim with 40 original resin, verified -40", "timeout": "1m", "optional": True},
    {"name": "LeaveAny", "description": "Leave the domain", "timeout": "2m"},
    {"name": "Commission", "description": "Claim the daily commission reward once 4/4 and the resin are done", "timeout": "3m"},
]

recipe = {"version": "aliceloop.recipe/1", "name": "genshin_daily", "game": game,
          "client_size": [1600, 900], "entry": "Observe", "nodes": nodes, "screens": screens,
          "attachments": attachments(), "avoid": ["原石", "脆弱树脂", "须臾树脂", "刹那树脂", "补充", "祈愿", "分解", "强化", "复苏"],
          "entries": entries}
with open(sys.argv[1], "w", encoding="utf-8", newline="\n") as f:
    json.dump(recipe, f, ensure_ascii=False, indent=2)

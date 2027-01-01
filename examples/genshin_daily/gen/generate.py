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
import guild
import heal
import hud
from genshin import add, nodes, refs, screens

hud.build()
catalog.define()
commission.screens()
guild.screens()
heal.build()
craft.build()
bench.build()
guild.build()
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


# The game block and the whole daily in order (docs/genshin_daily.md).
# Conditions are recognition nodes run on a fresh frame between entries.
# Craft ends on the open map; the bench chain is skipped on it when five or
# more condensed are there or the resin cannot pay for a craft (Cr.NoCraft),
# and CloseMap closes the map either way. The challenge block, from the
# first LeaveAny to ClaimResin, repeats until the result page shows nothing
# left to claim with (Rs.Spent): leave a won domain (skipped on the world),
# heal (HP carries over), teleport, fight, claim with condensed resin (skipped
# when the dialog offers 须臾树脂 instead) or with 40 original resin (skipped
# once a condensed claim reached the result page). The guild chain after
# Commission (guild.py) walks to Katheryne for the commission bonus and the
# expeditions, skipped once the commission page reads 今日奖励已领取.
game = {"id": "genshin_impact", "title": "Genshin Impact (CN PC client, 1600x900 client area)",
        "window_title": "原神", "process_name": "GenshinImpact.exe", "language": "zh-CN",
        "platform": "windows", "start_screen": "world", "other_start_screens": ["title", "title_door", "receipt", "welkin", "map", "craft_panel", "handbook_commission", "domain_entrance"], "elevated": True}
NO_CRAFT = "Cr.NoCraft"
GUILD_NOTHING = "Gd.Nothing"
# Recoveries: what the run's model fallback may do on a blocker (design
# §8.6). It picks one by description from the screen, or none; each is a
# node of this recipe, run as a sub-task.
add({"name": "Rcv.Esc", "recognition": {"type": "DirectHit"}, "action": {"type": "ClickKey", "keys": [27]}, "post_delay_ms": 1500})
recoveries = [
    {"node": "Close", "description": "Log in from the title and close what is open (a receipt, the welkin page, the map, the crafting panel, the commission handbook or a domain entrance) and return to the open world"},
    {"node": "LeaveAny", "description": "Leave a domain from its result page or from inside it, back to the open world"},
    {"node": "Rcv.Esc", "description": "Press ESC once: closes a dialog, a panel or a menu; on the open world it opens the pause menu"},
]
entries = [
    {"name": "Close", "description": "Log in from the title and close a receipt such as the login's welkin moon", "timeout": "3m", "optional": True},
    {"name": "Craft", "description": "Read condensed and original resin on the map; the map stays open", "timeout": "2m"},
    {"name": "ToMondstadt", "description": "Teleport to Mondstadt", "timeout": "3m", "optional": True, "skip_when": NO_CRAFT},
    {"name": "BenchWalk", "description": "Walk to Timaeus's bench along BetterGI's route", "timeout": "4m", "optional": True, "skip_when": NO_CRAFT},
    {"name": "CraftOpen", "description": "Open the crafting panel on condensed resin", "timeout": "2m", "optional": True, "skip_when": NO_CRAFT},
    {"name": "CraftMake", "description": "Craft as many condensed resin as the resin allows, verified", "timeout": "2m", "optional": True, "skip_when": NO_CRAFT},
    {"name": "CraftClose", "description": "Close the receipt and the panel", "timeout": "1m", "optional": True, "skip_when": NO_CRAFT},
    {"name": "CloseMap", "description": "Close the map Craft left open", "timeout": "1m"},
    {"name": "LeaveAny", "description": "Leave the won domain before the next challenge", "timeout": "2m", "optional": True, "skip_when": "Sig.World"},
    {"name": "Heal", "description": "Heal before the challenge: HP carries over", "timeout": "4m"},
    {"name": "Domain", "description": "Teleport to the recommended set's domain", "timeout": "3m"},
    {"name": "DomainDoor", "description": "Enter the level IV challenge and fight it", "timeout": "8m"},
    # Nothing to spend (no condensed resin, under 40 resin: 2026-10-30 05:26
    # after the reset, 26 resin): DomainDoor ends on the entrance, which is
    # closed, and the stages inside the domain are skipped outside it (no
    # 自动退出 countdown on the HUD); the loop then ends on the world.
    {"name": "CloseEntrance", "description": "Leave a domain entrance that had nothing to spend", "timeout": "1m", "optional": True, "skip_when": "Sig.World"},
    # 3 min ended inside the second approach, before FR.Sweep3 could look
    # again (2026-11-13 05:47, the tree lost at the arena's edge).
    {"name": "FindReward", "description": "Walk to the petrified tree", "timeout": "5m", "skip_when": "Dm.Outside"},
    {"name": "ClaimOpen", "description": "Open the reward dialog", "timeout": "1m", "skip_when": "Dm.Outside"},
    {"name": "Claim", "description": "Claim with condensed resin, verified -1", "timeout": "1m", "optional": True, "skip_when": "CLM.Skip"},
    {"name": "ClaimResin", "description": "Claim with 40 original resin, verified -40", "timeout": "1m", "optional": True, "skip_when": "CLR.Skip",
     "repeat": {"until": "Rs.Spent", "max": 10, "from": "LeaveAny"}},
    {"name": "LeaveAny", "description": "Leave the domain", "timeout": "2m", "skip_when": "Sig.World"},
    {"name": "Commission", "description": "Claim the daily commission reward once 4/4 and the resin are done", "timeout": "3m"},
    # The guild (docs/genshin_daily.md, stage 10): skipped, all of it, while
    # the commission page Commission leaves open shows nothing to collect.
    {"name": "ToGuild", "description": "Teleport to the Mondstadt waypoint for Katheryne", "timeout": "3m", "skip_when": GUILD_NOTHING},
    {"name": "GuildWalk", "description": "Walk to Katheryne along BetterGI's route", "timeout": "4m", "optional": True, "skip_when": GUILD_NOTHING},
    {"name": "ToGuild", "description": "Teleport again after a walk that drifted", "timeout": "3m", "skip_when": "Gd.NoRetry"},
    {"name": "GuildWalk", "description": "Walk to Katheryne once more", "timeout": "4m", "skip_when": "Gd.NoRetry"},
    {"name": "GuildTalk", "description": "Talk to Katheryne", "timeout": "1m", "skip_when": GUILD_NOTHING},
    {"name": "GuildDaily", "description": "Claim the daily commission bonus while its option is orange", "timeout": "2m", "skip_when": GUILD_NOTHING},
    {"name": "GuildExpedition", "description": "Claim and re-dispatch the expeditions while their option is orange", "timeout": "2m", "skip_when": GUILD_NOTHING},
    {"name": "GuildLeave", "description": "Say goodbye to Katheryne", "timeout": "1m", "skip_when": GUILD_NOTHING},
    {"name": "GuildCheck", "description": "The commission page reads 今日奖励已领取", "timeout": "1m", "skip_when": GUILD_NOTHING},
]

recipe = {"version": "aliceloop.recipe/1", "name": "genshin_daily", "game": game,
          "client_size": [1600, 900], "entry": "Observe", "nodes": nodes, "screens": screens,
          "attachments": attachments(), "avoid": ["原石", "脆弱树脂", "须臾树脂", "刹那树脂", "补充", "祈愿", "分解", "强化", "复苏"],
          "entries": entries, "recoveries": recoveries}
with open(sys.argv[1], "w", encoding="utf-8", newline="\n") as f:
    json.dump(recipe, f, ensure_ascii=False, indent=2)

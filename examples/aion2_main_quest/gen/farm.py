"""Farm: the fight alone, on the monsters around the character, for testing
the combat block without the main quest (the owner's wish, 2026-11-17).

    aliceloop run - examples/aion2_main_quest --entry Farm:10m

Not one of the manifest's entries: a run of the main quest never farms.
The loop fights a selected enemy within the chase, answers a hit, and with
nothing selected starts a fight that selects the nearest enemy with Tab
(looking round 90 degrees at a time); when that finds none the farm ends. A selected object or a far enemy is let
go with Esc, a tutorial window or a menu closed with Esc; a death stops it.
"""

from aion2 import ESC, add, blocked, done, entry, fight, gated, idle, presence, refs
from decide import EFFECTS, ENEMY, FORBIDDEN, HIT, NEAR, PROGRESS, WORLD, all_, any_, cond, f, not_

FARM_MAX = 500  # fights one farm may start
FIGHTS = ("FM.Fight", "FM.Defend", "FM.Seek")


def define():
    # A farm's progress is its fights, not the quest's tracker, which stands
    # still: a fight that ended with its target gone or hurt keeps the stall
    # clock (docs/state-design.md §8) from stopping the farm after 3 minutes.
    for n in FIGHTS:
        EFFECTS.append({"node": n, "within_ms": 3000,
                        "expect": any_(f("target.kind", eq="none"), f("target.hurt", **{"is": True}))})
        PROGRESS.append({"node": n})

    loop = ["FM.Dead", "FM.Popup", "FM.Menu", "FM.Fight", "FM.Defend", "FM.Drop", "FM.Seek", "FM.Wait"]
    L = refs(*loop)
    retry = refs("FM.Retry")
    entry("Farm", L, refs("FM.Stuck"))
    idle("FM.Retry", {"type": "DirectHit"}, L, refs("FM.Stuck"), post=500, max_hit=300)

    add({"name": "FM.Dead", "recognition": cond(f("ui.screen", eq="dead")),
         "action": {"type": "AliceResolve", "resolve": {"kind": "death", "reason": "farm: the character died"}},
         "post_delay_ms": 0})

    def esc_on(name, screen_value, node):
        gated(name, cond(f("ui.screen", eq=screen_value)),
              {"readings": [presence("w", node)], "when": {"roi": "w", "not_empty": True}, "key": ESC},
              L, retry, post=800, max_hit=20)
    esc_on("FM.Popup", "popup", "Popup.Close")
    esc_on("FM.Menu", "menu", "Menu.Close")

    # an enemy selected within the chase, never a trap or a quest object
    fight("FM.Fight", cond(all_(WORLD, ENEMY, not_(FORBIDDEN), NEAR(25))), {"timeout_ms": 180000},
          L, retry, max_hit=FARM_MAX)
    fight("FM.Defend", cond(all_(WORLD, HIT)), {"mode": "defend", "wait_for_hit_ms": 1500, "timeout_ms": 120000},
          L, retry, max_hit=FARM_MAX)
    # an object, a trap or an enemy beyond the chase selected: let it go
    gated("FM.Drop", cond(all_(WORLD, f("target.present", **{"is": True}),
                               any_(FORBIDDEN, f("target.kind", eq="object"), f("target.distance", min=26)))),
          {"readings": [presence("hud", "Hud")], "when": {"roi": "hud", "not_empty": True}, "key": ESC},
          L, retry, post=500, max_hit=100)
    # nothing selected: the fight selects the nearest enemy with Tab; a
    # fight that finds none fails, and the farm ends there
    fight("FM.Seek", cond(all_(WORLD, f("target.kind", eq="none"))), {"timeout_ms": 120000},
          L, refs("FM.Done"), max_hit=FARM_MAX)
    # loading screens, cut-ins, a dialogue: wait without input
    idle("FM.Wait", cond(not_(WORLD)), L, retry, post=1000, max_hit=300)
    done("FM.Done", {"type": "DirectHit"})
    blocked("FM.Stuck", "unknown_screen", "farm: no state matched (see the last frame)", L)

"""Stage activity rewards (former YAML claim_daily_activity and the rewards
stage): on the handbook's daily page, claim the activity tier whose red
badge shows it is claimable, acknowledge 获得, and end only when all four
100/200/300/400 tiers show their claimed check."""

from handbook import chain
from zzz import add, blocked, color, done, entry, gated, presence, refs, scr, text, wait

# Tier node centres on the activity bar (1280x720 client, observed
# 2026-10-27); the red "!" badge sits up-left of a claimable node.
TIERS = {"100": 500, "200": 682, "300": 864, "400": 1046}


def build():
    for tier, x in TIERS.items():
        # Red badge (measured mean (171,2,2) on a claimable tier, absent otherwise).
        color(f"Act{tier}.Badge", [x - 20, 170, 14, 16], [180, 0, 0], [255, 70, 70], 80)
        # Claimed: a green check on the node (measured ~165 of 576 pixels
        # in range when claimed, at most 31 before; former YAML #3dc216).
        color(f"Act{tier}.Claimed", [x - 12, 185, 24, 24], [40, 160, 0], [90, 230, 50], 100)
        add({"name": f"Pt.Act{tier}", "recognition": {"type": "DirectHit", "roi": [x - 6, 194, 12, 12]}, "action": {"type": "DoNothing"}})

    # Done only with all four checks observed on the handbook. A claimable
    # node is green too and can pass the check (2026-11-11 03:03: Done hit
    # with the 400 badge showing), so every claim is tried before Done.
    done("RW.Done", {"type": "And", "all_of": ["Is.Handbook", *[f"Act{t}.Claimed" for t in TIERS]]})
    claims = [f"RW.Claim{t}" for t in TIERS]
    c_list = refs("RW.Obtained", *claims, "RW.Done", "RW.C.Wait")
    c_err = refs("RW.C.Blocked")
    a_list, a_err = chain("RW.A", [*claims, "RW.Done"], "rewards: the handbook's daily page was not reached")
    entry("Rewards", refs("RW.Obtained") + a_list, a_err)
    for tier in TIERS:
        gated(f"RW.Claim{tier}", {"type": "And", "all_of": ["Is.Handbook", f"Act{tier}.Badge"]},
              {"readings": [text("page", "Sig.Handbook"), presence("badge", f"Act{tier}.Badge"), presence("node", f"Pt.Act{tier}")],
               "when": {"all": [{"roi": "page", "contains": "今日最大活跃度"}, {"roi": "badge", "not_empty": True}, {"roi": "node", "not_empty": True}]},
               "click": "node"},
              c_list, c_err, post=1500, max_hit=2)
    gated("RW.Obtained", scr("obtained"),
          {"readings": [text("title", "Read.Obtained"), text("confirm", "Read.Confirm")],
           "when": {"all": [{"roi": "title", "contains": "获得"}, {"roi": "confirm", "equals": "确认"}]}, "click": "confirm"},
          c_list, c_err, post=1500, max_hit=4)
    wait("RW.C.Wait", c_list, c_err, 10)
    blocked("RW.C.Blocked", "unknown_screen", "rewards: no calibrated step matched (new screen observed; see the last frame)", c_list)

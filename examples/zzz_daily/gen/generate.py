"""Writes examples/zzz_daily/recipe.json; then run
`aliceloop recipe generate examples/zzz_daily` for the pipeline.

    python examples/zzz_daily/gen/generate.py examples/zzz_daily/recipe.json
"""
import json
import sys

import catalog
import coffee
import handbook
import lottery
import rewards
import combat
import video
from zzz import ESC, add, nodes, screens

catalog.define()
handbook.readings()
handbook.columns()
handbook.done_columns()
handbook.handbook_entry()
handbook.probe()
handbook.scan_probe()
coffee.build()
video.build()
lottery.build()
rewards.build()
combat.build()
catalog.observe()

# The game block and the daily's entries in order (docs/zzz_daily.md). Each
# card stage starts from the title, the city or an open store and returns to
# the handbook; a card already at 1/1 is skipped on observed evidence. The
# start screens are those the stages' shared handlers leave from: a freshly
# started client stops on the title, the login event or the monthly card.
game = {"id": "zenless_zone_zero", "title": "Zenless Zone Zero (CN PC client, 1280x720 client area)",
        "window_title": "ZenlessZoneZero", "process_name": "ZenlessZoneZero.exe", "language": "zh-CN",
        "platform": "windows", "start_screen": "city",
        # video_opened: a run stopped on the store's opening slogan resumes at VD.Opened (2026-11-07).
        "other_start_screens": ["title", "relogin", "login_event", "login_days", "login_cards", "monthly_card", "obtained", "handbook_daily", "coffee_shop", "video_store", "video_opened",
                                "lottery", "sim_editor", "sim_setup", "sim_result"],
        "elevated": True}
# Recoveries: what the run's model fallback may do on a blocker (design
# §8.6). It picks one by description from the screen, or none; each is a
# node of this recipe, run as a sub-task.
add({"name": "Rcv.Esc", "recognition": {"type": "DirectHit"}, "action": {"type": "ClickKey", "keys": [ESC]}, "post_delay_ms": 1500})
recoveries = [
    {"node": "Rcv.Esc", "description": "Press ESC once: closes a popup, a dialog or a menu page, or steps one page back"},
]
entries = [
    # Video is first, so its time includes the login (1.5 min on 2026-11-07,
    # when the store was opened and the 5 min ran out before the confirm).
    {"name": "Video", "description": "Open the video store with a promoter and a shelved catalog", "timeout": "8m"},
    {"name": "Lottery", "description": "Claim the free snack box", "timeout": "3m"},
    {"name": "Coffee", "description": "Order the barista's coffee, verified +80 battery", "timeout": "3m"},
    {"name": "Rewards", "description": "Claim the activity reward tiers", "timeout": "3m"},
    {"name": "Combat", "description": "Run the bounty simulation until the battery is below 20, each spend verified", "timeout": "50m"},  # 91 s a fight at the slowest (2026-11-02), for combat.MAX_FIGHTS
]

import state_block  # noqa: E402  (reads the catalog defined above)

recipe = {"version": "aliceloop.recipe/1", "name": "zzz_daily", "game": game,
          "client_size": [1280, 720], "entry": "Observe", "nodes": nodes, "screens": screens,
          "avoid": ["菲林", "以太电池", "储备电量", "调频", "分享", "自动战斗"], "entries": entries, "recoveries": recoveries,
          "state": state_block.state()}
with open(sys.argv[1], "w", encoding="utf-8", newline="\n") as f:
    json.dump(recipe, f, ensure_ascii=False, indent=2)

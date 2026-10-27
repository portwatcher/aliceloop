"""Writes examples/zzz_daily_bundle/aliceloop.json; then run
`aliceloop bundle generate examples/zzz_daily_bundle` for the pipeline.

    python examples/zzz_daily_bundle/gen/generate.py examples/zzz_daily_bundle/aliceloop.json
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
from zzz import nodes, screens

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

bundle = {"version": "aliceloop.bundle/1", "name": "zzz_daily", "game": "Zenless Zone Zero (CN PC client, 1280x720 client area)",
          "client_size": [1280, 720], "entry": "Observe", "nodes": nodes, "screens": screens,
          "avoid": ["菲林", "以太电池", "储备电量", "调频", "分享", "自动战斗"]}
with open(sys.argv[1], "w", encoding="utf-8", newline="\n") as f:
    json.dump(bundle, f, ensure_ascii=False, indent=2)

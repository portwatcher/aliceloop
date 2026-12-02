"""The daily's state block (docs/state-design.md §11): the second game the
state-centred design is tried on, as data only. The screen is the catalog's,
read as an enum whose cases are the catalog's signatures in its order; the
battery is the number the coffee and the bounty spend checks read. The
daily's decisions are unchanged: they are live-verified, and rewriting them
on the state waits for a shadow run on the game (docs/shadow.md)."""

from zzz import screens


def state():
    readings = [{"name": "battery", "node": "Read.Battery", "kind": "text", "every_ms": 1000}]
    cases = []
    for s in screens:
        name = "sig_" + s["name"]
        readings.append({"name": name, "node": s["signature"], "kind": "presence", "every_ms": 300})
        cases.append({"value": s["name"], "when": {"reading": name, "is": True}})
    return {
        "readings": readings,
        "fields": [
            {"name": "ui.screen", "type": "enum", "default": "unknown", "cases": cases},
            # the battery as the spend checks read it ("120/240" read as
            # 120): two equal readings before it changes
            {"name": "res.battery", "type": "number", "from": "battery", "estimate": {"confirm": 2, "hold_ms": 10000}},
        ],
        "progress": [{"field": "res.battery", "on": "decrease"}],
    }

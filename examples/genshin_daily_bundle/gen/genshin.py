"""Shared builder for the Genshin daily bundle: node constructors and the
conventions every stage uses. ROIs are raw client pixels of the 1600x900
client this account runs at (the legacy native frames of 2026-10-26)."""

W, H = 1600, 900
F1, F_KEY, ESC, KEY_M, KEY_C, KEY_B = 112, 70, 27, 77, 67, 66
LMB, RMB, MMB, SPACE, KEY_E, KEY_Q, KEY_W, KEY_S = 1, 2, 4, 32, 69, 81, 87, 83
KEY_1, KEY_2, KEY_3, KEY_4 = 49, 50, 51, 52

nodes, screens = [], []


def roi(x, y, w, h):
    """Legacy recipe fractions -> client pixels."""
    return [round(x * W), round(y * H), round(w * W), round(h * H)]


R_FULL = [0, 0, W, H]
R_PARTY = [1360, 195, 140, 290]  # the party names column of the world HUD


def add(node):
    nodes.append(node)
    return node


def ocr(name, expected, r, **kw):
    o = {"expected": expected if isinstance(expected, list) else [expected]}
    o.update(kw)
    add({"name": name, "recognition": {"type": "OCR", "roi": r, "ocr": o}, "action": {"type": "DoNothing"}})


def color(name, r, lower, upper, count, method=4, connected=False):
    """Pixels in the RGB range; with connected, each run of adjacent pixels
    of at least count is its own box (a health bar), else the ROI's total."""
    c = {"method": method, "lower": [lower], "upper": [upper], "count": count}
    if connected:
        c["connected"] = True
    add({"name": name, "recognition": {"type": "ColorMatch", "roi": r, "color": c}, "action": {"type": "DoNothing"}})


def combo(name, typ, refs_):
    key = "all_of" if typ == "And" else "any_of"
    add({"name": name, "recognition": {"type": typ, key: refs_}, "action": {"type": "DoNothing"}})


def screen(name, sig):
    screens.append({"name": name, "signature": sig})


def point(name, x, y, size=12):
    """A fixed tap target in client pixels as a reading box (a DirectHit's
    box is its ROI)."""
    add({"name": name, "recognition": {"type": "DirectHit", "roi": [x - size // 2, y - size // 2, size, size]},
         "action": {"type": "DoNothing"}})


def text(name, node):
    return {"name": name, "node": node, "kind": "text"}


def presence(name, node):
    return {"name": name, "node": node, "kind": "presence"}


def number(name, node):
    return {"name": name, "node": node, "kind": "number"}


def scr(*expect):
    return {"type": "AliceScreen", "screen": {"expect": list(expect)}}


def refs(*names):
    return [{"node": n} for n in names]


def gated(name, recognition, require, nxt, err, post=1500, max_hit=3, timeout=30000, pre=300, rate=800):
    """A step: Maa recognizes the state, AliceRequire re-authorizes and
    locates the one input on a fresh frame (a key may carry hold_ms, a
    move or a macro). Menus keep the default settle delays; a fight or a
    walk passes pre=0, rate=0 and a short post, since every step already
    costs a capture and its readings (about 1.5 s on 2026-10-27)."""
    add({"name": name, "recognition": recognition, "action": {"type": "AliceRequire", "require": require},
         "next": nxt, "on_error": err, "timeout_ms": timeout, "rate_limit_ms": rate, "pre_delay_ms": pre,
         "post_delay_ms": post, "max_hit": max_hit})


def wait(name, nxt, err, max_hit, expect="unknown"):
    """Loading and transition screens are unknown: wait without input."""
    add({"name": name, "recognition": scr(expect), "action": {"type": "DoNothing"},
         "next": nxt, "on_error": err, "timeout_ms": 30000, "rate_limit_ms": 1500, "post_delay_ms": 0, "max_hit": max_hit})


def blocked(name, kind, reason, nxt):
    add({"name": name, "recognition": {"type": "DirectHit"},
         "action": {"type": "AliceResolve", "resolve": {"kind": kind, "reason": reason}}, "next": nxt, "post_delay_ms": 0})


def entry(name, nxt, err, timeout=30000):
    add({"name": name, "recognition": {"type": "DirectHit"}, "action": {"type": "DoNothing"},
         "next": nxt, "on_error": err, "timeout_ms": timeout, "post_delay_ms": 0})


def done(name, recognition):
    """A stage's end state: recognized, no input, no next."""
    add({"name": name, "recognition": recognition, "action": {"type": "DoNothing"}, "post_delay_ms": 0})


def click_step(name, recognition, readings, when, click, nxt, err, **kw):
    gated(name, recognition, {"readings": readings, "when": when, "click": click}, nxt, err, **kw)


def key_step(name, recognition, readings, when, key, nxt, err, **kw):
    gated(name, recognition, {"readings": readings, "when": when, "key": key}, nxt, err, **kw)

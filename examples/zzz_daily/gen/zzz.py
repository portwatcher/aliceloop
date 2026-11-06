"""Shared builder for the ZZZ daily recipe: node constructors and the
conventions every stage uses. ROIs are raw client pixels of a 1280x720
client (the former YAML recipe's calibration size); fixed points are given in the
former YAML 1920x1080 reference and scaled."""

W, H = 1280, 720
F2, F_KEY, ESC = 113, 70, 27
LMB, RMB, SPACE, KEY_E, KEY_Q, KEY_W = 1, 2, 32, 69, 81, 87

nodes, screens = [], []


def roi(x, y, w, h):
    """Former YAML recipe fractions -> client pixels."""
    return [round(x * W), round(y * H), round(w * W), round(h * H)]


R_TITLE = [480, 560, 480, 70]
R_HUD = roi(0, 0.88, 0.2, 0.12)
R_MENU = roi(0.08, 0, 0.9, 1)
R_FULL = [0, 0, W, H]
# A dialogue option's round arrow icon often OCRs as a leading ">"
# (">查看经营状况" in 926 of 1046 OCR results of one run on 2026-11-06, 30 of
# 252 on 2026-11-02); strip it before matching.
OPTION = [["^>", ""]]


def add(node):
    nodes.append(node)
    return node


def ocr(name, expected, r, **kw):
    o = {"expected": expected if isinstance(expected, list) else [expected]}
    o.update(kw)
    add({"name": name, "recognition": {"type": "OCR", "roi": r, "ocr": o}, "action": {"type": "DoNothing"}})


def color(name, r, lower, upper, count, method=4):
    add({"name": name, "recognition": {"type": "ColorMatch", "roi": r,
         "color": {"method": method, "lower": [lower], "upper": [upper], "count": count}},
         "action": {"type": "DoNothing"}})


def classify(name, model, expected, r=None):
    """A classifier model's verdict (Maa's NeuralNetworkClassify): hits when
    the model's top class on the ROI (the whole frame without one) is one of
    the expected labels. `aliceloop runtime install` installs the model."""
    rec = {"type": "NeuralNetworkClassify", "classify": {"model": model, "expected": expected if isinstance(expected, list) else [expected]}}
    if r is not None:
        rec["roi"] = r
    add({"name": name, "recognition": rec, "action": {"type": "DoNothing"}})


def combo(name, typ, refs_):
    key = "all_of" if typ == "And" else "any_of"
    add({"name": name, "recognition": {"type": typ, key: refs_}, "action": {"type": "DoNothing"}})


def screen(name, sig):
    screens.append({"name": name, "signature": sig})


def px(x1080, y1080):
    return round(x1080 * W / 1920), round(y1080 * H / 1080)


def point(name, x1080, y1080, size=12):
    """A fixed tap target as a reading box (a DirectHit's box is its ROI)."""
    x, y = px(x1080, y1080)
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


def gated(name, recognition, require, nxt, err, post=1500, max_hit=3, timeout=30000, pre=300):
    """A step: Maa recognizes the state, AliceRequire re-authorizes and
    locates the one input on a fresh frame."""
    add({"name": name, "recognition": recognition, "action": {"type": "AliceRequire", "require": require},
         "next": nxt, "on_error": err, "timeout_ms": timeout, "rate_limit_ms": 800, "pre_delay_ms": pre,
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

"""Shared builder for the Aion 2 main-quest recipe: node constructors and the
conventions every stage uses. ROIs are raw client pixels of the 2560x1440
client (Steam JP client, English UI), measured on live frames on 2026-11-03."""

W, H = 2560, 1440
TAB, ALT, ESC, KEY_F, KEY_W, KEY_1, SPACE = 9, 18, 27, 70, 87, 49, 32
LMB, RMB = 1, 2

nodes, screens = [], []

# The main-quest tracker right of the screen: the "[Lv. N] Title... Dm" line
# with the objectives under it (2026-11-03: four lines at most, y 391-489).
R_TRACK = [2190, 380, 370, 160]
# The gold diamond left of the quest title (x 2210-2234; y 395 in the world,
# 431 in a dungeon, whose tracker sits lower).
R_TRACK_ICON = [2200, 385, 40, 120]
# The key hints' title at the bottom right: "Hide <Ground> Co..." or
# "Hide <Swim> Contr..." (x 2311-2494, y 1378-1398).
R_MODE = [2290, 1365, 250, 45]
# The tracker's distance at the end of the title line ("6m", "129m", "0m").
R_TRACK_DIST = [2460, 385, 100, 45]
# HP/MP numbers on the bottom bar ("657/657", "1,500/1,500"): the world HUD.
R_HUD = [900, 1255, 760, 60]
# The HP numbers alone ("470/788" at x 1156-1211, y 1277-1295).
R_HP = [1100, 1265, 180, 40]
# "You have died." over the resurrection choices.
R_DEATH = [1100, 500, 360, 70]
# The free choice under it: "Default Resurrection" (at x 1011-1181, y 718-736).
R_REVIVE = [990, 700, 300, 45]
# The F-and-arrow continue icon under a cinematic dialogue's text.
R_DLG_ICON = [1200, 1340, 140, 80]
# The speaker line and text of a cinematic dialogue.
R_DLG_TEXT = [700, 1130, 1200, 200]
# The world's interaction prompt ("F Talk", "F Interact") near the player.
R_PROMPT = [760, 520, 1040, 560]
# The cast bar's label under the player ("Searching...").
R_CAST = [1050, 1080, 460, 70]
# "Auto Move(55m)" under the player while auto-move walks.
R_AUTOMOVE = [1050, 1040, 460, 90]
# The selected target's bar at the top centre: name and distance.
R_TARGET = [1000, 30, 600, 50]
# The distance needs a tight crop: wider ones lost "7m" to the icon right of
# it or read "m" alone, and one starting at x 1435 read "14m" as "4m"
# (2026-11-03).
R_TARGET_DIST = [1420, 38, 90, 32]
# The same distance read from a crop a few pixels off: a far boss counts
# when both read it (one crop misread "1m" as "7m").
R_TARGET_DIST2 = [1425, 36, 85, 36]
# The place name over the minimap ("Clione Lake Cave").
R_PLACE = [2200, 100, 330, 36]
# A tutorial window's corner ("Esc Close"): the walkthrough's position,
# scaled and widened, not yet seen live.
R_POPUP = [1100, 700, 1100, 500]
# The world around the player, where the selected enemy's overhead health
# bar is (seen from y 634 at 17 m to y 1154 beside the player), in four
# parts around the player's own bar, the same red at the screen's centre
# (x 1220-1340, y 708-717), which an aim would otherwise always pick
# (2026-11-03: offset 0 while the enemy stood bottom left). The pink sky
# over the forward base stays above y 420.
R_FIELD_PARTS = [[200, 420, 1005, 830], [1355, 420, 1005, 830], [1205, 420, 150, 275], [1205, 730, 150, 520]]


def add(node):
    nodes.append(node)
    return node


def ocr(name, expected, r, **kw):
    o = {"expected": expected if isinstance(expected, list) else [expected]}
    o.update(kw)
    add({"name": name, "recognition": {"type": "OCR", "roi": r, "ocr": o}, "action": {"type": "DoNothing"}})


def template(name, image, r, threshold=0.85):
    add({"name": name, "recognition": {"type": "TemplateMatch", "roi": r,
         "image": {"templates": [image], "threshold": [threshold], "method": 5}},
         "action": {"type": "DoNothing"}})


def color(name, r, lower, upper, count, connected=False, method=4):
    c = {"method": method, "lower": [lower], "upper": [upper], "count": count}
    if connected:
        c["connected"] = True
    add({"name": name, "recognition": {"type": "ColorMatch", "roi": r, "color": c}, "action": {"type": "DoNothing"}})


def combo(name, typ, refs_):
    key = "all_of" if typ == "And" else "any_of"
    add({"name": name, "recognition": {"type": typ, key: refs_}, "action": {"type": "DoNothing"}})


def absent(name, of):
    add({"name": name, "recognition": {"type": "AliceAbsent", "absent": {"node": of}}, "action": {"type": "DoNothing"}})


def screen(name, sig):
    screens.append({"name": name, "signature": sig})


def text(name, node):
    return {"name": name, "node": node, "kind": "text"}


def number(name, node):
    return {"name": name, "node": node, "kind": "number"}


def presence(name, node):
    return {"name": name, "node": node, "kind": "presence"}


def refs(*names):
    return [{"node": n} for n in names]


def gated(name, recognition, require, nxt, err, post=500, max_hit=None, pre=0, rate=300, timeout=None):
    """A step: Maa recognizes the state, AliceRequire re-authorizes and sends
    the one input on a fresh frame."""
    n = {"name": name, "recognition": recognition, "action": {"type": "AliceRequire", "require": require},
         "next": nxt, "on_error": err, "rate_limit_ms": rate, "pre_delay_ms": pre, "post_delay_ms": post}
    if max_hit is not None:
        n["max_hit"] = max_hit
    if timeout is not None:
        n["timeout_ms"] = timeout
    add(n)


def fight(name, recognition, combat, nxt, err, post=300, max_hit=None):
    """A whole fight in one AliceCombat action (pkg/combat)."""
    n = {"name": name, "recognition": recognition, "action": {"type": "AliceCombat", "combat": combat},
         "next": nxt, "on_error": err, "rate_limit_ms": 300, "pre_delay_ms": 0, "post_delay_ms": post}
    if max_hit is not None:
        n["max_hit"] = max_hit
    add(n)


def idle(name, recognition, nxt, err, post, max_hit, timeout=None):
    n = {"name": name, "recognition": recognition, "action": {"type": "DoNothing"}, "next": nxt, "on_error": err,
         "rate_limit_ms": 300, "post_delay_ms": post, "max_hit": max_hit}
    if timeout is not None:
        n["timeout_ms"] = timeout
    add(n)


def blocked(name, kind, reason, nxt=None):
    """A blocker for the resolver chain; once a resolver clears it the run
    goes on at nxt (none ends the task)."""
    n = {"name": name, "recognition": {"type": "DirectHit"},
         "action": {"type": "AliceResolve", "resolve": {"kind": kind, "reason": reason}}, "post_delay_ms": 0}
    if nxt:
        n["next"] = nxt
    add(n)


def entry(name, nxt, err, timeout=30000):
    add({"name": name, "recognition": {"type": "DirectHit"}, "action": {"type": "DoNothing"},
         "next": nxt, "on_error": err, "timeout_ms": timeout, "post_delay_ms": 0})


def done(name, recognition):
    add({"name": name, "recognition": recognition, "action": {"type": "DoNothing"}, "post_delay_ms": 0})

"""The main quest's decisions, written on its estimated state
(docs/state-design.md §7): one dispatch loop whose candidates are tried in
four tiers, staying alive first, then what blocks the screen, then the
activity under way, then the quest's next step by the tracker's verb. Each
candidate's recognition is an AliceState condition; its input is still
authorized on a fresh frame by AliceRequire where it presses a key."""

from aion2 import ALT, ESC, KEY_1, KEY_F, TAB, add, blocked, done, entry, fight, gated, idle, presence, refs, text

# Alt+1 presses one run may make (a quest step takes one to three), Tab
# presses at combat objectives, and resurrections before a death stops it.
GO_MAX, TARGET_MAX, REVIVE_MAX = 60, 400, 3


def cond(c):
    """An AliceState recognition."""
    return {"type": "AliceState", "state": {"when": c}}


def f(field, **pred):
    return dict({"field": field}, **pred)


def all_(*cs):
    return {"all": list(cs)}


def any_(*cs):
    return {"any": list(cs)}


def not_(c):
    return {"not": c}


def state_node(name, c):
    """A recognition-only AliceState node, for a fight's far, target,
    unwanted, forbid and hit."""
    add({"name": name, "recognition": cond(c), "action": {"type": "DoNothing"}})


WORLD = f("ui.screen", eq="world")
IN_DUNGEON = f("place.kind", eq="dungeon")
# where the game's own auto-move works: the world and the Subspace, not a
# story dungeon
OUT_THERE = all_(WORLD, not_(IN_DUNGEON))
ENEMY = f("target.kind", eq="enemy")
# never fought: a trap, the quest object being searched (docs/aion2_facts.md §3)
FORBIDDEN = f("target.class", **{"in": ["trap", "object"]})
# hit lately: the health or the shield fell within 3 s (a hit takes the
# shield first; regeneration after a fight only rises)
HIT = any_(f("self.hp", falling_ms=3000), f("self.shield", falling_ms=3000))
NEAR = lambda m: f("target.distance", max=m)  # noqa: E731

# What a fight reads from the shared state (pkg/combat via its nodes): the
# target it fights is the dispatch's enemy, far is 5 m or more read (an
# unread distance is fought where it stands), unwanted is a target that is
# no quest enemy at 21-25 m or beyond the 25 m chase, forbidden one it
# never attacks, hit the state's hit.
state_node("Fs.Enemy", all_(ENEMY, not_(FORBIDDEN)))
state_node("Fs.Far", f("target.distance", min=5))
state_node("Fs.Unwanted", any_(f("target.distance", min=26), all_(f("target.distance", min=21), f("target.quest", **{"is": False}))))
state_node("Fs.Forbidden", FORBIDDEN)
state_node("Fs.Hit", HIT)

ENGAGED = any_(
    # a quest enemy within the chase
    all_(f("target.quest", **{"is": True}), NEAR(25)),
    # any enemy within 20 m unless the objective is a walk or a talk (an
    # NPC to talk to can show an enemy's yellow: Asahr in the Subspace,
    # video 2 206.6 s at 5 fps)
    all_(NEAR(20), not_(f("task.verb", **{"in": ["go", "talk"]}))),
    # a fight going on nearby: an enemy already hurt within 10 m
    all_(NEAR(10), f("target.hurt", **{"is": True})),
)


def define(combat):
    """The dispatch loop; combat is the fight's parameters (the spec, keys,
    gains) shared by every fight."""
    from dungeons import dungeon_candidates, define as define_dungeons

    loop = ["MQ.Revive", "MQ.Dead",
            "MQ.Popup", "MQ.Complete", "MQ.Rewards", "MQ.Dialogue", "MQ.Choice", "MQ.Menu",
            "MQ.DgBoss", "MQ.Cast", "MQ.Fight", "MQ.DgFight", "MQ.Defend", "MQ.Moving",
            "MQ.Interact", "MQ.DgInteract", "MQ.Cycle", "MQ.Target", "MQ.DgTarget"] + \
        dungeon_candidates() + ["MQ.Go", "MQ.End", "MQ.Wait"]
    L = refs(*loop)
    retry = refs("MQ.Retry")
    entry("MainQuest", L, refs("MQ.Stuck"))
    idle("MQ.Retry", {"type": "DirectHit"}, L, refs("MQ.Stuck"), post=500, max_hit=300)

    # 1. Staying alive. Resurrect at the Kibelisk (free) up to REVIVE_MAX
    # times; a death beyond that stops the run.
    gated("MQ.Revive", cond(f("ui.screen", eq="dead")),
          {"readings": [text("dead", "Dead"), text("revive", "Revive")],
           "when": {"all": [{"roi": "dead", "not_empty": True}, {"roi": "revive", "contains": "Resurrection"}]}, "click": "revive"},
          L, retry, post=5000, max_hit=REVIVE_MAX)
    add({"name": "MQ.Dead", "recognition": cond(f("ui.screen", eq="dead")),
         "action": {"type": "AliceResolve", "resolve": {"kind": "death", "reason": f"main quest: died again after {REVIVE_MAX} resurrections this run"}},
         "post_delay_ms": 0})

    # 2. What blocks the screen. Each key is authorized again on a fresh
    # frame by the recognition that reads the window.
    def key_on(name, screen_value, node, key, post=800, max_hit=20):
        gated(name, cond(f("ui.screen", eq=screen_value)),
              {"readings": [presence("w", node)], "when": {"roi": "w", "not_empty": True}, "key": key},
              L, retry, post=post, max_hit=max_hit)
    key_on("MQ.Popup", "popup", "Popup.Close", ESC)
    key_on("MQ.Complete", "complete", "Quest.Complete", KEY_F, post=1500)
    key_on("MQ.Rewards", "rewards", "Rewards.Confirm", KEY_F, post=1500)
    # rapid F taps fast-forward the lines, through the frames between them
    # where the icon blinks out, until the world HUD is back
    add({"name": "Dlg.Over", "recognition": {"type": "Or", "any_of": ["Hud"]}, "action": {"type": "DoNothing"}})
    gated("MQ.Dialogue", cond(f("ui.screen", eq="dialogue")),
          {"readings": [presence("icon", "Dlg.Icon")], "when": {"roi": "icon", "not_empty": True},
           "macro": [{"key": KEY_F}, {"wait_ms": 180}], "repeat": 50, "watch": [{"node": "Dlg.Over"}]},
          L, retry, post=300, max_hit=2000)
    # a quest topic in a conversation: F takes the one highlighted
    key_on("MQ.Choice", "choice", "Dlg.Choice", KEY_F, post=1500, max_hit=200)
    key_on("MQ.Menu", "menu", "Menu.Close", ESC)

    # 3. The activity under way, then the quest's step. A fight already
    # engaged goes on (below, with Clione's boss in dungeons.py); a cast is
    # not broken off; a hit with no fight engaged is answered by a defence
    # that starts at once on the state's evidence of the hit; an
    # auto-move walks on by itself.
    fight("MQ.Defend", cond(all_(WORLD, HIT)),
          dict(combat, target="Fs.Enemy", forbid="Fs.Forbidden", hit="Fs.Hit", wait_for_hit_ms=1500, timeout_ms=120000), L, retry, max_hit=300)
    idle("MQ.Cast", cond(all_(WORLD, f("self.cast", eq="casting"))), L, retry, post=800, max_hit=2000)
    idle("MQ.Moving", cond(all_(WORLD, f("self.automove", **{"is": True}))), L, retry, post=1000, max_hit=5000)

    # A fight: an enemy selected that is engaged (above) and not forbidden,
    # read the way the fight reads it.
    fight("MQ.Fight", cond(all_(OUT_THERE, ENEMY, not_(FORBIDDEN), ENGAGED, not_(f("ui.prompt_kind", eq="talk")))),
          dict(combat, target="Fs.Enemy", far="Fs.Far", unwanted="Fs.Unwanted", forbid="Fs.Forbidden", hit="Fs.Hit", timeout_ms=180000),
          L, retry, max_hit=500)
    # In a story dungeon every enemy stands in the way and most carry no
    # diamond: a selected enemy within the chase is fought.
    fight("MQ.DgFight", cond(all_(WORLD, IN_DUNGEON, ENEMY, not_(FORBIDDEN), NEAR(25))),
          dict(combat, target="Fs.Enemy", far="Fs.Far", unwanted="Fs.Unwanted", forbid="Fs.Forbidden", hit="Fs.Hit", timeout_ms=180000),
          L, retry, max_hit=500)
    # An F prompt to interact: at the tracked objective (5 m or less) in the
    # world, at once in a dungeon, where the tracker has no distance.
    # OCR reads the character's own name plate and the prompt as one line
    # ("YukiGuard F Talk", own recording 2026-11-12): the F need not lead
    interact = {"readings": [text("prompt", "St.Prompt")], "when": {"roi": "prompt", "matches": r"(^|\s)F ?[A-Z][a-z]+"}, "key": KEY_F}
    gated("MQ.Interact", cond(all_(OUT_THERE, f("ui.prompt_kind", eq="interact"), f("task.distance", max=5))), interact, L, retry, post=1500, max_hit=300)
    gated("MQ.DgInteract", cond(all_(WORLD, IN_DUNGEON, f("ui.prompt_kind", eq="interact"))), interact, L, retry, post=1500, max_hit=300)
    # Tab: on at a combat objective when the selected one is not to fight,
    # or when nothing is selected at the objective.
    tab = {"readings": [presence("hud", "Hud")], "when": {"roi": "hud", "not_empty": True}, "key": TAB}
    gated("MQ.Cycle", cond(all_(WORLD, f("task.verb", eq="defeat"), ENEMY,
                                any_(FORBIDDEN, f("target.distance", min=26), all_(f("target.distance", min=21), f("target.quest", **{"is": False}))))),
          tab, L, retry, post=500, max_hit=TARGET_MAX)
    # At a combat objective with nothing selected, a fight that finds its
    # own target: it levels the camera, selects, and looks around when the
    # selection finds nothing (a camera left facing the sky, live
    # 2026-11-14, pressed Tab 60 times on no enemy); not again after it
    # found nothing three times in a row.
    fight("MQ.Target", cond(all_(OUT_THERE, f("task.verb", eq="defeat"), f("task.distance", max=5), f("target.kind", eq="none"),
                                 not_(all_(f("agent.action", eq="MQ.Target"), f("agent.misses", min=3))))),
          dict(combat, target="Fs.Enemy", far="Fs.Far", unwanted="Fs.Unwanted", forbid="Fs.Forbidden", hit="Fs.Hit", timeout_ms=120000),
          L, retry, max_hit=TARGET_MAX)
    gated("MQ.DgTarget", cond(all_(WORLD, IN_DUNGEON, f("task.verb", eq="defeat"), f("target.kind", eq="none"))),
          tab, L, retry, post=500, max_hit=TARGET_MAX)

    define_dungeons(combat, L, retry, cond, f, all_, any_, not_)

    # Alt+1 (one chord) walks to the objective and opens an NPC's dialogue
    # on arrival. Not in a dungeon, where the game refuses it; not again
    # after it did nothing three times in a row (agent.misses): the loop
    # then falls through to the blocker, whose recovery tries another way.
    # MQ.End holds exactly when MQ.Go would but Maa skips it, its presses
    # spent: an empty tracker just after a cut-in (video 2 20.4 s) must not
    # end the run
    go_when = all_(OUT_THERE, f("task.verb", **{"in": ["go", "talk", "interact", "defeat"]}),
                   not_(all_(f("agent.action", eq="MQ.Go"), f("agent.misses", min=3))))
    gated("MQ.Go", cond(go_when),
          {"readings": [text("quest", "St.Track"), presence("hud", "Hud")],
           "when": {"all": [{"roi": "quest", "not_empty": True}, {"roi": "hud", "not_empty": True}]},
           "macro": [{"chord": [ALT, KEY_1], "hold_ms": 80}]},
          L, retry, post=1500, max_hit=GO_MAX)
    done("MQ.End", cond(go_when))
    # Loading screens, cut-ins: wait without input.
    idle("MQ.Wait", cond(f("ui.screen", eq="other")), L, retry, post=1000, max_hit=900)
    blocked("MQ.Stuck", "unknown_screen", "main quest: no state matched (see the last frame)", L)
    add({"name": "Rcv.Esc", "recognition": {"type": "DirectHit"}, "action": {"type": "ClickKey", "keys": [ESC]}, "post_delay_ms": 1500})


RECOVERIES = [{"node": "Rcv.Esc", "description": "Press ESC once: closes a popup, a menu, a shop or a reward window over the world"}]

# What each input should achieve, so the state counts the ones that did
# nothing (agent.misses) and the loop stops repeating them.
EFFECTS = [
    {"node": "MQ.Go", "within_ms": 4000, "expect": any_(f("self.automove", **{"is": True}), f("ui.screen", eq="dialogue"),
                                                       f("task.objective", changed_within_ms=4000), f("task.distance", changed_within_ms=4000))},
    {"node": "MQ.Interact", "within_ms": 3000, "expect": any_(f("self.cast", eq="casting"), f("ui.screen", eq="dialogue"),
                                                              f("ui.prompt_kind", eq="none"))},
    {"node": "MQ.DgInteract", "within_ms": 3000, "expect": any_(f("self.cast", eq="casting"), f("ui.screen", eq="dialogue"),
                                                                f("ui.prompt_kind", eq="none"))},
    {"node": "MQ.Popup", "within_ms": 2000, "expect": not_(f("ui.screen", eq="popup"))},
    {"node": "MQ.Menu", "within_ms": 2000, "expect": not_(f("ui.screen", eq="menu"))},
    {"node": "MQ.Choice", "within_ms": 3000, "expect": not_(f("ui.screen", eq="choice"))},
    {"node": "MQ.Complete", "within_ms": 3000, "expect": not_(f("ui.screen", eq="complete"))},
    # a kill moves the count or the step on
    {"node": "MQ.Target", "within_ms": 5000, "expect": any_(f("task.count", changed_within_ms=5000), f("task.objective", changed_within_ms=5000))},
    {"node": "MQ.DgTarget", "within_ms": 1500, "expect": not_(f("target.kind", eq="none"))},
    {"node": "MQ.Cycle", "within_ms": 1500, "expect": f("target.name", changed_within_ms=1500)},
] + [
    # a fight ends with its target gone or hurt
    {"node": n, "within_ms": 3000, "expect": any_(f("target.kind", eq="none"), f("target.hurt", **{"is": True}))}
    for n in ("MQ.Fight", "MQ.DgFight", "MQ.Defend", "MQ.DgBoss")
]
# What moves the quest on (docs/state-design.md §8): another objective (read
# OCR-tolerant by the engine), a shorter distance, a higher count, and the
# boss fight that ends with the boss gone or hurt, where the dungeon's
# tracker shows neither distance nor count.
PROGRESS = [{"field": "task.objective", "on": "change"}, {"field": "task.distance", "on": "decrease"},
            {"field": "task.count", "on": "increase"}, {"node": "MQ.DgBoss"}]

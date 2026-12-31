"""World HUD readings shared by every stage: the party column (names, slot
number boxes, the inactive slots' HP bars), the active character's HP text
and bar, the interaction prompt, and the challenge timer. Measured on the
account's 1600x900 native frames of 2026-10-26."""

from genshin import R_PARTY, add, color, combo, ocr

SLOTS = (1, 2, 3, 4)
SLOT_Y = {1: 219, 2: 295, 3: 371, 4: 447}   # slot number box top (box 24x22 at x 1548)
BAR_Y = {1: 240, 2: 316, 3: 392, 4: 468}    # inactive slot HP bar rows (x 1410-1466)
NAMES = {1: "桑多", 2: "奥黛塔", 3: "迪奥娜", 4: "八重神子"}  # 桑多涅 reads 桑多湿 at times
GREEN = ([80, 120, 0], [185, 240, 90])      # HP bar fill (150,215,34); the idle HUD fades it to (119,170,29) within a minute (2026-10-29 04:09)
R_PROMPT = [960, 415, 330, 55]               # the F interaction prompt's label
R_HP = [700, 826, 250, 32]                   # active HP "cur/max"; [700,828,250,28] read a full bar's 19178 / 19178 as "575" (2026-11-07 03:24), this crop reads all 40 saved heal frames
R_TIMER = [680, 18, 260, 62]                 # challenge countdown "04:58"
R_MINIMAP = [108, 72, 64, 64]                # the minimap's player arrow, centre (140,104)


def build():
    # Any character's name, not the owner's four: a changed party (钟离 and
    # 安娜丝塔夏 on 2027-01-01) left no world signature, so every stage read
    # an unknown screen. Sig.World still needs the bright Enter key cap.
    ocr("Read.Party", "^[一-龥·]{2,8}$", R_PARTY)
    for n in SLOTS:
        # The active slot's number box is translucent (0 white pixels of
        # 528), the others white (~400).
        # Lit boxes read 255 on the landing frames and 232-233 outside the
        # domain's door (2026-10-29 03:50: the start check saw unknown for
        # 20 s); under a receipt they read 50-77, so 225 keeps the dialog
        # distinction.
        color(f"Slot{n}.Inactive", [1548, SLOT_Y[n], 24, 22], [150, 150, 150], [255, 255, 255], 300)
        # Shown: the box is there at all, lit or faded (the world's signature
        # needs one; a dialog dims every box to 50-77, the active box reads
        # about 130 lit and fades in step).
        color(f"Slot{n}.Shown", [1548, SLOT_Y[n], 24, 22], [90, 90, 90], [255, 255, 255], 300)  # the idle HUD keeps fading the boxes: 220, 192, 177 (04:02, 04:09, 04:13); the active box fades from about 130 in step, a dialog reads 50-77
        # A full inactive bar is 56x4 green (150,215,34) outside a fight; in
        # a fight the column turns translucent and the colors are not usable.
        # Slot 4's bar matches the green on two rows only (469-470: 56 each,
        # rows 468 and 471 none, on 2026-10-28's healed frames), so full
        # there is 108 of 112; the others are four rows (216 of 224).
        rows = 2 if n == 4 else 4
        color(f"Bar{n}.Full", [1410, BAR_Y[n] + (1 if n == 4 else 0), 56, rows], *GREEN, 54 * rows)
        color(f"Bar{n}.Alive", [1410, BAR_Y[n], 56, 4], *GREEN, 4)
        ocr(f"Read.Name{n}", NAMES[n], [1360, SLOT_Y[n] - 14, 140, 44])
    for n in SLOTS:
        others = [f"Slot{m}.Inactive" for m in SLOTS if m != n]
        combo(f"Active{n}", "And", ["Read.Party", *others])
        # The same by the badges alone, for a switch verified inside a
        # rotation (BetterGI's Avatar.IsActive counts the badge's white
        # pixels too): colour only, so a frame costs no OCR. In a fight the
        # inactive badges stayed white (438/395/403 of 528 on 2026-10-27's
        # frame 0017; the active one 0).
        combo(f"Cur{n}", "And", others)
    # Enemy health bars: screen-space red bars above enemies (223,85,84
    # live), each a connected run of red pixels in the world view, the party
    # column and the own bar excluded; a bar at 15 % still counts. The aim
    # step of a rotation turns the camera toward the one nearest the centre.
    color("Enemy.Bar", [0, 120, 1360, 560], [200, 30, 40], [255, 110, 110], 150, connected=True)
    hp = r"^\s*(\d+)\s*/\s*(\d+)\s*$"
    # Both crops read the slash as 7 at times (2026-10-28 02:35:
    # "16902716902" for 16902/16902, "2970716902" for 12970/16902, and
    # the narrow crop "169027"); the account's maxima have five digits, so
    # a 7 before the last five digits, or a sixth digit 7, is taken for the
    # slash. A wrong split only makes the crops disagree, which fails closed.
    slash7 = r"^(\d{1,5})7(\d{5})$"
    cut7 = r"^(\d{5})7$"
    # The slash can also vanish into a space ("8099 16902") or read as a 1
    # before it ("80991 16902", 2026-10-30 03:37, which made Hp.Agree an
    # error instead of a disagreement): the first number is the reading.
    space = r"^(\d+)\s+(\d+)$"
    ocr("Read.HpCur", r"^\d+$", R_HP, replace=[[hp, "$1"], [slash7, "$1"], [cut7, "$1"], [space, "$1"]])
    ocr("Read.HpMax", r"^\d+$", R_HP, replace=[[hp, "$2"], [slash7, "$2"], [space, "$2"]])
    ocr("Read.HpCur2", r"^\d+$", [705, 826, 240, 30], replace=[[hp, "$1"], [slash7, "$1"], [cut7, "$1"], [space, "$1"]])  # [720,826,200,30] read the slash as 7 live; [730,828,170,28] missed a full bar's "19178 / 19178" over the bright bar (2026-10-29 03:44), so the crop is near R_HP's size
    add({"name": "Hp.Agree", "recognition": {"type": "AliceCompare", "compare": {
        "left": num("cur", "Read.HpCur"), "op": "eq", "right": num("cur2", "Read.HpCur2")}}, "action": {"type": "DoNothing"}})
    add({"name": "Hp.Full", "recognition": {"type": "AliceCompare", "compare": {
        "left": num("cur", "Read.HpCur"), "op": "eq", "right": num("max", "Read.HpMax")}}, "action": {"type": "DoNothing"}})
    # Low health: the active bar turns red (255,90,90; observed at 2571/16902).
    color("Hp.Red", [672, 836, 258, 8], [225, 60, 60], [255, 125, 125], 20)
    # The HP text over a full, bright bar is misread often (2026-10-29
    # 04:00: "", "787", "719178" for 19178 / 19178), so full is also the
    # active bar's right end being green (x 912-926 of the 672-928 bar at
    # y 840-844, (134,192,32) on the full frames): filled to the end.
    color("Bar.ActiveFull", [912, 840, 14, 5], *GREEN, 60)
    combo("Hp.TextFull", "And", ["Hp.Agree", "Hp.Full"])
    combo("Hp.FullAny", "Or", ["Hp.TextFull", "Bar.ActiveFull"])
    for n in SLOTS:
        bars = [f"Bar{m}.Full" for m in SLOTS if m != n]
        combo(f"Healthy{n}", "And", [f"Active{n}", "Hp.FullAny", *bars])
    combo("Party.Healthy", "Or", [f"Healthy{n}" for n in SLOTS])
    # The owner's rule is a statue when a character has fallen, not when a
    # bar is short (2026-10-27 19:38: bars at 70–96 % read as hurt and the
    # detour ended in a lake). Alive: every inactive bar shows some green
    # and the active HP reads above zero.
    add({"name": "Hp.Alive", "recognition": {"type": "AliceCompare", "compare": {
        "left": num("cur", "Read.HpCur"), "op": "gte", "value": "1"}}, "action": {"type": "DoNothing"}})
    for n in SLOTS:
        bars = [f"Bar{m}.Alive" for m in SLOTS if m != n]
        combo(f"Alive{n}", "And", [f"Active{n}", "Hp.Agree", "Hp.Alive", *bars])
    combo("Party.Alive", "Or", [f"Alive{n}" for n in SLOTS])
    ocr("Read.Prompt", ".+", R_PROMPT)
    ocr("Read.Timer", r"\d{2}:\d{2}", R_TIMER)  # the clock icon joins the line at times ("①o 04:53")
    # The minimap's player arrow (cyan, ~175 px at (138,104)): its apex gives
    # the facing in degrees clockwise from north (2026-10-27 frames: east
    # read 90 at the reward tree's stairs). The translucent minimap over the
    # domain's sky reads (86,184,223), inside the old bounds (R <= 110):
    # 2400 pixels and no heading on 2026-10-28 02:52; the arrow's core is
    # (3,212,253) to (36,202,232), 145-162 pixels in the domain and the city.
    add({"name": "Read.Heading", "recognition": {"type": "AliceHeading", "heading": {
        "roi": R_MINIMAP, "lower": [0, 195, 225], "upper": [45, 255, 255], "min_pixels": 100, "max_pixels": 200}},
        "action": {"type": "DoNothing"}})
    # In Mondstadt the core-only bounds read erratic headings (2026-10-28
    # 03:20: 139, 150, 142, 122, 94 while turning one way; the shape's skew
    # is weaker without the arrow's edge), and the city's minimap has no
    # sky behind it, so BenchWalk keeps the bounds that walked it on
    # 2026-10-27.
    add({"name": "Read.HeadingCity", "recognition": {"type": "AliceHeading", "heading": {
        "roi": R_MINIMAP, "lower": [0, 160, 200], "upper": [110, 255, 255], "min_pixels": 120, "max_pixels": 230}},
        "action": {"type": "DoNothing"}})
    # No readable heading in the city (an ambiguous arrow shape): the walks
    # turn a little instead of starting the next leg.
    add({"name": "Head.None", "recognition": {"type": "AliceAbsent", "absent": {"node": "Read.HeadingCity"}}, "action": {"type": "DoNothing"}})


def num(name, node):
    return {"name": name, "node": node, "kind": "number"}

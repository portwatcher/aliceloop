"""The recognition nodes the main quest's state reads (docs/aion2_facts.md
has every fact and its source). Text is read raw, OCR without `expected`
where the state interprets it, so a misread is recorded as what it was;
templates and colour matches keep the thresholds measured on the frames
named beside them."""

from aion2 import (R_DEATH, R_DLG_CHOICE, R_DLG_ICON, R_HP, R_HUD, R_MODE, R_PLACE, R_POPUP, R_PROMPT, R_REVIVE, R_TARGET, R_TARGET_DIST, R_TARGET_NAME, R_TRACK,
                   R_TRACK_ICON, add, color, ocr, screen, template)


def raw(name, roi, **kw):
    """OCR returning every text it reads in roi."""
    add({"name": name, "recognition": {"type": "OCR", "roi": roi, "ocr": dict(kw)}, "action": {"type": "DoNothing"}})


def define():
    # The HP and MP numbers on the bottom bar ("767/767 (+425)"): the world
    # HUD. Anchored: a mail window's "Time Sent 07/30/2026" in the same box
    # is no HUD (2026-11-12, video 2 30:50+66 s). OCR reads the thousands
    # comma as a period as often as not ("1.473/1.473"): with only commas
    # four world frames in five were no HUD (own recording, 2026-11-12).
    ocr("Hud", r"^[0-9][0-9,.]*/[0-9]", R_HUD)
    screen("world", "Hud")
    raw("St.Hp", R_HP)
    # The cinematic dialogue's F icon. 0.69: 0.94-0.97 over the dark forest,
    # 0.74-0.83 over the bright Subspace, at most 0.63 without it (video 2).
    template("Dlg.Icon", "dialogue_f.png", R_DLG_ICON, threshold=0.69)
    # A topic to choose: the F key and a quest's gold diamond before it.
    # The conversation waits there with no continue icon and no HUD, only
    # the X (live, new character, 2026-11-14).
    template("Dlg.Choice", "dialogue_choice.png", R_DLG_CHOICE, threshold=0.75)
    screen("dialogue", "Dlg.Icon")
    # A game menu's large X at the top right (0.998-1.000 with it, 0.70 and
    # 0.77 under the cursor, at most 0.47 without; video 2), and the window
    # title at the top left ("Skill", "Map: Poeta", "Settings").
    template("Menu.Close", "menu_close.png", [2440, 0, 120, 110], threshold=0.65)
    raw("St.WinTitle", [70, 20, 330, 75])
    ocr("Popup.Close", r"^Esc ?Close$", R_POPUP)
    # A quest's completion window ("F Complete", its text ends at x 2460 on
    # video 1) and a dungeon's ("Completion Rewards" with "F Confirm").
    ocr("Quest.Complete", r"Complete$", [2040, 1150, 480, 110])
    ocr("Rewards.Title", r"Completion ?Rewards", [900, 620, 760, 100])
    ocr("Rewards.Confirm", r"Confirm$", [1000, 980, 560, 110])
    # "You have died." (live OCR dropped the spaces) over the free "Default
    # Resurrection" (2026-11-03).
    ocr("Dead", r"You ?have ?died", R_DEATH)
    ocr("Revive", r"^Default ?Resurrection$", R_REVIVE)
    # The interaction prompt near the character ("F Talk", "F Interact").
    raw("St.Prompt", R_PROMPT)
    # A cast: its cyan bar as one connected block (42-2693 px on 52 cast
    # frames, 0 on subtitles, whose cyan speaker names are letters), or its
    # label on the speaker's line when a subtitle hides the bar.
    color("Cast.Bar", [1125, 1130, 315, 13], [0, 190, 190], [110, 255, 255], 40, connected=True)
    ocr("Cast.Label", r"[a-z]ing\b", [900, 1098, 760, 34])
    ocr("AutoMove", r"(?i)auto ?move", [1050, 1040, 460, 90])
    # The target bar: the white flag with a red star at its right end
    # (above 0.8 on all 78 probe frames with a bar, under 0.6 with the
    # character's own name plate there; video), the name's yellow (an
    # enemy's; widened for the videos' compression, not measured live), the
    # quest diamond by the level (0.79-1.00 on quest targets live, 0.50 on
    # the supply chest), the empty grey end of a hurt enemy's bar.
    template("Tgt.Bar", "target_flag.png", [1460, 45, 90, 75], threshold=0.7)
    color("Tgt.Yellow", R_TARGET, [165, 135, 0], [255, 235, 115], 300)
    # A monster's name is warm, yellow or the pale khaki of the Daminu
    # Forest Kerubar (about 192,192,150), an NPC's and an object's teal:
    # HSV hue 15-40 on the name's row. Live: 400-850 pixels with a Kerubar
    # selected, at most 237 with Nania (her quest star), 0 without a target
    # (own recording, 2026-11-12). The level badge's digit, the other
    # enemy sign, OCR drops on half the frames.
    color("Tgt.Warm", R_TARGET_NAME, [15, 45, 130], [40, 255, 255], 350, method=40)
    template("Tgt.Quest", "target_quest.png", R_TARGET, threshold=0.7)
    color("Tgt.Hurt", [1440, 77, 40, 9], [35, 33, 28], [62, 60, 58], 200)
    # The target bar's red, counted: 5150-5340 pixels at full health, about
    # half after a blow, 0-40 as it empties; the health just lost is pink
    # and not counted. The target of the target, right of it: the same red
    # bar, 1895-1970 pixels while the target attacks the character, none
    # otherwise (own recording, 2026-11-17, 10 fps; docs/combat.md §13).
    color("Tgt.Hp", [1060, 70, 440, 22], [170, 0, 0], [255, 70, 70], 1)
    color("Tgt.ToT", [1610, 72, 190, 18], [170, 0, 0], [255, 70, 70], 300)
    raw("St.TgtText", R_TARGET)
    raw("St.TgtDist", R_TARGET_DIST)
    # The tracker: the current objective in white (the steps done are
    # struck through in grey), the title line's distance where it sits and
    # 44 px lower under a progress bar, the gold quest diamond.
    color("Track.White", R_TRACK, [165, 165, 165], [255, 255, 255], 1)
    raw("St.Track", R_TRACK, color_filter="Track.White")
    raw("St.TrackDist", [2440, 368, 120, 108])
    color("Track.Icon", R_TRACK_ICON, [190, 165, 70], [235, 215, 120], 12)
    raw("St.Place", R_PLACE)
    raw("St.Mode", R_MODE)

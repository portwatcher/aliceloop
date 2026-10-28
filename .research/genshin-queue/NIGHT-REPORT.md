# Night report: Genshin daily, 2026-10-28 02:30–04:45 JST

## Result: done

The daily finished at 04:44. The game was closed with `kill_game` at 04:45
(rc 0, process gone).

- IV only, every claim. The night won IV five times out of seven attempts
  (plus one at 02:31 that began with 奥黛塔 and 迪奥娜 fallen and left at
  once), and claimed after all five wins: condensed 3 → 2 → 1 → 0, then one
  crafted condensed resin (0 → 1 → 0), then one 40-resin claim (41 → 1,
  verified −40). No claim was made at a lower level.
- Crafting first: Mondstadt bench, 浓缩树脂 ×1, resin 93 → 33. The slider
  allowed only 1.
- Commission: the handbook read 4/4, 原粹树脂消耗 120/120 and 今日奖励已领取
  for the game day that ends at 05:00 JST, so the reward was already claimed.
- Resin left: 1 original, 0 condensed.

## Passed live

Heal, Domain, DomainDoor/DomainEnter (IV), the fight, FindReward,
ClaimOpen, Claim, ClaimResin, LeaveAny, ToMondstadt (new route through the
map's region list), BenchWalk, CraftOpen/Make/Close, Commission (read only)
and CloseEntrance.

## Failed, with measured causes (all fixed with data)

- Fights lost twice, each time because the challenge began hurt. HP carries
  over between challenges:
  - 02:56: 桑多涅 began red at 2688/19178.
  - 03:42: she began at 70 %, and 奥黛塔 went red within 20 s.

  Both times the red-health exit left. Every challenge that began at full
  health was won, in 54–58 s. Heal now runs before each challenge, and
  LeaveAny was added for that.
- 03:43: the switch to 八重神子 was refused 11 times in a row (2 s each)
  against cryo enemies. Seen once.
- Readings:
  - the HP crop read the slash as 7;
  - `[Enter`;
  - the domain sky inside the minimap arrow's bounds;
  - a lone condensed "1" was never detected;
  - the craft panel read "?0";
  - slot 4's HP bar is two rows tall;
  - the tree dialog offers 须臾树脂 when condensed is 0.
- FindReward: steering by thirds fell short of the count thresholds in
  daylight. It now aims at the tree. The arrow's direction also flipped
  (346/136), so the east lock was replaced by a camera sweep.
- ToMondstadt: the map's 探索派遣奖励 entry was gone. The new route goes
  region list → 蒙德 → the gate pin → 传送锚点.
- BenchWalk: dead reckoning ended in the general store 3×. It now aims at
  Timaeus's name tag.
- Pipeline order: Maa takes the first node whose recognition hits. Claim
  and entrance cases are now told apart in the recognition.

## Frame cost (maa/maafw.log)

- Screencap: median 49–53 ms (p90 59).
- Screen signature: 63–67 ms each.
- In a fight: 652 frames in 55.8 s, which is 86 ms per frame. The two OCR
  watches cost 66–67 ms each, every 600 ms.
- FeatureMatch: about 1 s per crop of 3 templates.
- One rotation run (`CB.Gate`): about 11–12.4 s. No switch timeout except
  at 03:43.
- Whether the 4.2 s hold fires three beams is not observable, because
  frames inside a macro are not saved.

## Commits (claude/genshin-daily, unpushed)

- 0b9cbb9 HP slash-as-7
- 13c7b4e aim at the reward tree
- 7a0e68f Enter label, arrow over sky, heal, LeaveAny, verified heal switch
- 7028b16 lone "1" read recognition-only
- 1474a6e Mondstadt via region list
- e3e2c49 bench walk/Timaeus, city heading, craft read, last claim
- 7c48746 heal to full, slot 4 bar
- d73a78e claim cases by recognition, enter on original resin
- f2210f0 docs, CloseEntrance
- e53d621 camera sweep, resin claim without condensed, avoid 须臾树脂

No engine code changed and no rebuild was needed. Tests (`pkg/node`,
the pipeline package (now `pkg/recipe`), `pkg/maaext`, `cmd/...`) passed before each commit. The full
CI validation has not been run.

## For the owner to decide

1. Heal rule: a statue now runs whenever any bar is short, not only for a
   fallen member. The night's results support this; please confirm.
2. The red-health exit (third red leaves) still costs fights. Should it
   stay?
3. Should FindReward keep walking straight at the tree without the east
   lock?
4. Approve integrating the branch into main.

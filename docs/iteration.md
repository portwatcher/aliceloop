# 迭代：发现、归因、修复、验证

2026-11-12。[state-design.md](state-design.md) 第 10 节的固定做法。修复现在由 AI 会话做（owner 2026-11-12 的决定）：
工具做取证、回放、重算、回归对比和计数，会话只做归因的判断和决定怎么改。这份文档就是将来移植给 `cook` 的规格。

## 1. 一轮迭代

1. **取证**：攻略视频（`aliceloop rehearse`）、玩家的录像或实机旁的影子运行（`aliceloop shadow`，[shadow.md](shadow.md)）。
   每帧记下状态字段、读数的原始结果和决定。
2. **回归**：`aliceloop regress` 在标注集上跑配方，按字段和决定出分，每个错的帧归到第一个出错的层（第 2 节）。
3. **归因**：读 `regress.md` 的错误表。归因已经自动分到层；会话要做的是看那一帧和读数的原始文字，判断原因。
4. **修复**：按第 3 节的固定途径，先改数据。
5. **验证**：带 `--baseline` 再跑一次回归：没有退步（`broken` 为空）、门槛以上才接受。
6. **记录**：在配方目录的 `repairs.jsonl` 追加一行（第 4 节）。

## 2. 回归门槛：`aliceloop regress`

```
aliceloop regress RECIPE_DIR --set FILE --frames DIR [--min 0.97] [--baseline RUN] [--node NAME] [--out DIR]
```

- 标注集是 JSONL，一行一帧：`{"frame": "000013.jpg", "t": 24, "decisions": ["MQ.Interact"], "facts": {"ui.screen": ["world"], "task.verb": ["go"]}}`。
  `decisions` 是这一帧可以接受的决定（可以有几个），`facts` 是字段可以接受的值；没写的不计分。
- 输出 `regress.md`、`regress.json`、`decisions.jsonl`、`state.md`。决定或任何一个字段低于 `--min`，或者有基线里对、现在错的帧，
  命令以错误退出。
- **归因**：一帧的决定错了，看这帧应该进入的候选和实际进入的候选，它们的 `AliceState` 条件用到了哪些字段：
  - 其中有字段和标注不一致：层是 `state`，表里写出这个字段读成了什么、标注是什么、它的读数原文；
  - 都一致：层是 `decision`，规则或顺序错了；
  - 决定对但有字段错：层是 `fact`，一个还没造成错误的读错。
- 同一个目标（字段、节点或读数）在 `repairs.jsonl` 最后三行里都被改过，命令会提示：停下来改结构，不要再打补丁。

Aion 2 主线的两个标注集在 [examples/aion2_main_quest/regress](../examples/aion2_main_quest/regress)，帧不在仓库里：

| 集 | 帧 | 怎么得到帧 |
| --- | --- | --- |
| `clione-v2.jsonl` | 攻略视频 2（Hyperion，`AmupLryK21M`）片段 30:50 起每 2 秒一帧，127 帧 | `ffmpeg -i video2_AmupLryK21M_1080p60_3050-3505.mkv -vf fps=1/2 %06d.jpg`（帧号从 1 开始） |
| `clione-v1.jsonl` | 攻略视频 1（Zhain Gaming，`M4zOiTQry_A`）片段 31:00 起每 10 秒一帧，24 帧 | `ffmpeg -i video1_M4zOiTQry_A_1080p60_3100-3500.mp4 -vf fps=1/10,scale=1920:1080 %06d.jpg` |

两个片段的位置见项目记忆里的 Clione 教学视频；标注是 2026-11-12 会话里看帧做的，owner 还没抽查。

## 3. 每一层怎么修

| 层 | 先看什么 | 修什么 |
| --- | --- | --- |
| 来源画面读不出（别人的 UI 缩放、压缩、遮挡） | 帧本身 | 不改配方；这一帧从标注集里拿掉，或换来源 |
| 读数错（`state` 层，读数原文就错了） | `state.md` 里这个读数的命中率、像素数分位数、常见文字 | ROI、阈值、模板、OCR 的颜色过滤；阈值放在实机读数的正例和反例之间 |
| 估计错（`state` 层，读数对但字段错） | `decisions.jsonl` 的 `rejected` 和前后几帧 | 估计方式（中位数、保持、变化率、确认次数）、失效规则、生效前提 |
| 任务解析错 | `task.objective` 的原文 | 动词词表 |
| 决策错（`decision` 层） | 候选的条件和顺序 | 条件、四级里的位置 |
| 技能执行错（实机） | 证据里技能的每步记录 | 技能参数；动作内部的问题另记 |
| 配方表达不了 | — | 引擎缺口：停下报告，按 [AGENTS.md](../AGENTS.md) 的条件才改引擎 |

## 4. 修复记录

配方目录下的 `repairs.jsonl`，一行一次修复：

```json
{"date": "2026-11-12", "finding": "clione-v2 13: MQ.Go, wanted MQ.Interact", "layer": "state",
 "target": "task.distance", "change": "pattern admits O; ocr_digits", "result": "clione-v2 127/127, clione-v1 24/24, broken none"}
```

`target` 写改动的对象（字段、节点、读数）；三次连续改同一个对象时 `regress` 会提示。记录也是将来检验 `cook` 的材料：
同一个发现，`cook` 的归因和修复要和会话的对得上。

## 5. 移植给 cook（以后）

owner 2026-11-12 决定先由会话做，做法成熟后再移植。移植时 `cook` 需要的是：

- 一个回归工具，跑 `regress` 并返回 `regress.json`（分数、错误、归因）；
- 读一帧和它的读数原文的工具（`read_evidence` 已经能读帧）；
- 改配方数据后在同一个标注集上重跑，比较基线；
- 追加修复记录；
- 第 3 节的表写进它的系统提示。

`cook` 现在的完成标准是“每个入口在实机上从开始画面跑通”，移植后要加上“回归集不退步”。

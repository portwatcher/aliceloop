# 影子模式：`aliceloop shadow`

2026-11-12。[state-design.md](state-design.md) 阶段 2 的工具。配方在玩家旁边只看不动：游戏窗口的每一帧更新配方的状态，
再交给配方的调度节点，记下它会进入哪个状态、做什么，但不发任何输入。输出和排练（[rehearse.md](rehearse.md)）的一样，
同一套工具都能读。代码在 `cmd/aliceloop/shadow.go`。

它回答两个问题：

1. **在真实画面上，状态读得准不准。** 攻略视频有压缩，也是别人的 UI 设置；实机画面没有这些偏差。每个读数的原始结果
   （OCR 文字、像素数、耗时）都记下来，阈值看这些读数的分布来定，不再拿视频调。
2. **配方会怎么做，和人做的差在哪。** 同时开着 `aliceloop record`，就有玩家自己的按键，两边用同一个墙钟。

## 1. 用法

```
aliceloop shadow RECIPE_DIR --window TITLE [--every 0.2] [--seconds 600] [--save-every 1] [--node NAME] [--out DIR] [--stop-key F8]
```

- `--every` 是两帧之间的秒数，默认 0.2（5 fps）。一帧要的时间比它长时，就是一帧接一帧。
- `--save-every` 每隔几秒存一张帧（默认 1 秒），帧的路径写进那一帧的决定；0 不存。
- 按 `--stop-key`（默认 F8）或到 `--seconds` 结束，结束时写出报告。
- 不需要提权助手：只截图，不发输入。游戏以管理员身份运行时，截图本身不受影响。
- 要同时记下玩家的输入，在另一个管理员 PowerShell 里开 `aliceloop record --window AION2`（[record.md](record.md)）。
  两边的 `meta.json` 都有开始时间，用墙钟对齐。

## 2. 输出

默认在 `~/.aliceloop/runs/shadow/<时间>/`：

| 文件 | 内容 |
| --- | --- |
| `decisions.jsonl` | 每帧一行，和排练的一样：时间、帧、配方会进入的状态和动作、状态字段 `facts`、读数的原始结果 `readings`、被拒的观测 `rejected`、耗时 |
| `state.md`、`state.json` | 每个读数读了几次、命中几次、像素数的分位数、最常见的文字、耗时；每个字段已知的帧数、变化次数、取值分布 |
| `report.md`、`summary.json` | 各状态的帧数和时间线（不打分） |
| `frames/` | 每隔 `--save-every` 秒的帧 |
| `meta.json` | 配方、窗口、开始时间（墙钟） |

`decisions.jsonl` 可以直接交给排练打分：`aliceloop rehearse RECIPE_DIR --decisions DIR --judge`。

## 3. 第一次影子录制要回答的问题

见 [aion2_facts.md §8](aion2_facts.md#8-待实机确认的清单)。每一项在录制里怎么做：

| 问题 | 录制时做什么 | 看哪里 |
| --- | --- | --- |
| 敌人、宝箱、NPC、无目标、自己名牌的黄色像素数 | 依次 Tab 选中一个敌人、一个宝箱、一个 NPC；取消选中并把镜头朝下 | `state.md` 里 `tyellow` 的像素数；对照帧 |
| 取自视频的模板（目标栏小旗、菜单 X、对话图标）的分数 | 选中目标；打开技能窗口和背包；进一段对话 | `tbar`、`menux`、`dialogue` 的命中，和 `ui.screen` 的取值 |
| 非任务敌人的菱形分数 | 选中一个路边的非任务敌人 | `tquest` 是否命中 |
| E、R、T 是什么 | 打一场普通战斗，用到这三个键（同时开着 `record`） | 录像和输入记录 |
| 护盾、MP、等级怎么显示 | 打一场让护盾掉下来 | `hp` 的原始文字，`self.shield` |
| 小地图是否固定朝北、大地图有没有坐标 | 原地转一圈；打开大地图 | 存下的帧 |
| 危险区域的颜色 | 打一个有地面范围攻击的敌人 | 存下的帧 |
| 调度一轮要多久 | 整段录制 | `decisions.jsonl` 的 `ms`，`state.md` 开头读数的耗时 |

## 4. 限制

- 它是开环的：后面的画面来自玩家自己的操作，配方的决定不会改变画面。能发现读错和判断错，不能证明配方能通关。
- 帧率受识别速度限制：一帧的识别比 `--every` 慢时，帧之间的间隔就是识别的时间。
- 只在 Windows 上能截游戏窗口（`win32` 驱动）。
- **还没在实机上跑过**（2026-11-12）。

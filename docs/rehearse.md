# 用视频排练配方：`aliceloop rehearse`

2026-11-11。一个不开游戏也能改进配方的迭代器：把攻略视频的帧逐帧交给配方的分派节点，记下配方在每一帧会进入哪个
状态、做什么，再让模型批量看帧打分；低于阈值的帧就是要修的地方。修完再跑一遍，和上一轮比较。代码在
`pkg/rehearse`（计划、抽帧打分、报告）和 `cmd/aliceloop/rehearse.go`。

需求来自 owner：前期效果差一点可以，但要大致跑通；不要求人工逐帧标注；不必逐帧判断，可以跑完批量判断。之前讨论过的
更强做法（owner 抽查的黄金时间线、玩家自己带输入记录的录像、实机旁路的影子模式、规则检查、cook 自动修复）都作为这个
迭代器的后续优化（第 6 节），不是第一版。

## 1. 用法

```
aliceloop rehearse RECIPE_DIR (--video FILE [--from S --to S] | --frames DIR | --decisions RUN) [--every 2] [--node NAME]
                   [--judge --threshold 6 --judge-every 10 --max-judged 80 --notes FILE --budget-usd 2]
                   [--baseline RUN] [--out DIR]
```

- `--video` 用 ffmpeg 每 `--every` 秒取一帧；`--frames` 直接用已抽好的帧（JPEG/PNG，按文件名排序，时间按
  `--from` 加 `--every` 递增）。帧在 Go 里缩放到配方的 `client_size`，和运行时 Maa 截图的缩放一致。
- `--node` 是分派节点，默认是配方的入口；它的 `next` 列表就是候选状态，按顺序尝试。
- 不加 `--judge` 只做决策，不花钱，几分钟内就能看出一处修改让哪些帧换了状态。
- `--judge` 用配置的模型（`config.yaml` 或 `ALICELOOP_LLM_PROVIDER`，例如 `claude_code` 走本机的 Claude Code CLI）
  打分；`--notes` 给模型的背景（任务步骤、状态表，例如 [aion2_main_quest.md](aion2_main_quest.md)），最多 2 万字符。
- `--decisions RUN` 不做决策，直接读那一轮的 `decisions.jsonl` 打分、出报告：换打分模型或多打几帧时，不必把 2000 帧
  再决策一小时。配方要用做决策时的那一版（`git archive <提交> examples/...` 取出来，本机 `core.autocrlf=true` 时加
  `-c core.autocrlf=false`，否则管线文件的哈希对不上）。
- 打分模型和推理强度用环境变量指定，不必改配置：`ALICELOOP_LLM_PROVIDER=claude_code`、`ALICELOOP_AGENT_MODEL=claude-opus-5-5`、
  `ALICELOOP_REASONING_EFFORT=high`；CLI 不在 PATH 上时 `ALICELOOP_AGENT_PATH` 指向它（桌面版自带的 Claude Code CLI 要先单独
  `/login` 一次）。Codex 同理（`local_codex`，不指定模型时用 `~/.codex/config.toml` 的默认模型）。
- `--baseline` 指向上一轮的输出目录：决策没变的帧直接复用上一轮的分数，报告里对比均分和低分帧数。
- 有打分且有帧低于 `--threshold` 时退出码非零。

Aion 2 主线的例子（这台 Mac 没有 `~/.aliceloop/config.yaml`）：

```
ALICELOOP_LLM_PROVIDER=claude_code aliceloop rehearse examples/aion2_main_quest \
  --video ~/.aliceloop/experiments/clione-video-route/videos/video2_AmupLryK21M_1080p60_3050-3505.mkv \
  --every 2 --judge --notes docs/aion2_main_quest.md \
  --baseline ~/.aliceloop/runs/rehearse/20261111-clione-v2-baseline
```

## 2. 输出

默认在 `~/.aliceloop/runs/rehearse/<时间>/`：

| 文件 | 内容 |
| --- | --- |
| `frames/` | 抽出的帧 |
| `decisions.jsonl` | 每帧一行：视频秒、帧、进入的状态（没有命中为空）、它的动作摘要（按键写成键名）、之前没命中的状态 `missed`、之后也命中的状态 `also`、识别出错的节点、耗时 |
| `scores.jsonl` | 每个被打分的帧：状态、模型认为该做什么（`should`）、对应的状态（`expected_state`）、0–10 分、理由、是否复用 |
| `summary.json` | 汇总：帧数、打分数、复用数、均分、低分数、中位耗时、状态时间线、按「进入 → 应进入」分组的发现、与基线的对比 |
| `report.md` | 给人看的报告：结论、发现（最低分在前，附帧路径）、各状态统计、时间线 |
| `spend.json` | 打分花费（API 端点计价；编码代理不计价） |

## 3. 决策和打分怎么做

**决策**：配方在 Maa 里加载，控制器是只显示当前帧、拒绝一切输入的 `stillDriver`。每帧按分派节点的候选顺序跑识别
（`maabackend.Backend.TestDispatch`），第一个命中的就是运行时会进入的状态。两处保证排练和运行时一致：

- **只读运行时会读的**：运行时 Maa 在第一个命中处就停，之后的候选在这一帧根本不跑。排练为了报告 `also` 仍然测它们，
  但它们不往 `AliceCompare` 的 `previous` 窗口里记读数（`node.Trend.Peek`）。否则 `Hp.Falling` 会在弹窗变暗的帧上读到
  错的 HP，下一帧被当成掉血（第一轮 148 s 的 `MQ.Defend` 误报就是这样来的）。
- **按视频时间计时**：组件读到的时钟是当前帧的视频时间（`Backend.Clock`），5 秒的窗口就是 5 秒视频，而不是管线处理
  几帧所用的挂钟时间（一帧约 0.8 秒，原来 5 秒挂钟跨了 6 帧、12 秒视频）。

**抽帧**（`rehearse.Pick`）：每次状态变化的帧都打分，同一状态持续时每 `--judge-every` 秒再打一次；超过 `--max-judged`
时先保留状态变化，再均匀补其余的。

**打分**：每次请求 6 帧（按宽度缩小），系统提示里有游戏、任务、分派的状态表（按尝试顺序，附每个状态依赖的识别）和
`--notes`；模型通过 `submit_scores` 函数返回每帧该做什么、对应哪个状态、分数和理由。回答不合格式会重试一次。
`--baseline` 的复用按决策的键（视频秒、状态、动作）匹配。

**中途停下**：打分途中失败（模型额度、花费上限）时，已打的分、汇总和报告照常写出，报告注明在哪里停下；用这一轮做
`--baseline` 再跑，只会给剩下的帧打分。2026-11-11 第二轮时 Claude Code CLI 的 5 小时额度用完，剩下的 14 个新决策由
会话里的 Claude 直接看帧打分，写成同样格式的 `scores.jsonl`：打分这一步本来就是看帧判断，不必等额度恢复。

## 4. 迭代

1. 跑一轮带 `--judge` 的排练，存为基线。
2. 读 `report.md` 的发现，先改任务数据（模板、阈值、ROI、状态顺序、生成器），按 [AGENTS.md](../AGENTS.md) 的规则，
   同类问题改了数据还反复出现才改引擎。
3. 不加 `--judge` 重跑，看换了状态的帧是不是正好是发现里的那些、没有别的帧被带偏（几分钟，不花钱）。
4. 带 `--judge --baseline` 再跑一轮：只有新决策要打分，报告给出均分和低分帧数的变化。

## 5. 第一次结果（Aion 2 主线，Clione 攻略视频 2 的 30:50–35:05）

每 2 秒一帧，共 127 帧。

**基线**（`~/.aliceloop/runs/rehearse/20261111-clione-v2-baseline/`）：打分 38 帧，均分 7.6，12 帧低于 6。发现：

- Subspace 明亮背景上的对话没认出来（3 帧，4 分）：对话图标阈值 0.85，Subspace 上只有 0.74–0.83。
- Boss 战里进入了 `MQ.Cast`（2 分）：Boss 台词气泡里以 "ing" 结尾的词被读成施法条。
- 到达 Subspace 时追踪栏是 "Talk to Asahr"，配方却起飞（3 分）。
- `MQ.Defend` 误报（58 s、148 s）。
- 视频作者打开的技能窗口、背包、主菜单，配方只是等待（4 分）。

**修改**（数据 5 处，排练工具 2 处）：对话图标阈值 0.69（实测有图标 0.74–0.97，无图标最高 0.63）；`MQ.DgBoss` 放到
`MQ.Cast` 前；飞行状态要求目标不是 "Talk to"；新增 `MQ.Menu`（右上角的大 X，模板分 0.65 以上，并且有 HUD 或左上角的
窗口标题；对话画面也有同样的 X，但两者都没有，所以对话里不会按 Esc）；新增 `MQ.Complete`（任务完成窗口的
"F Complete" 按钮，按 F 交付，这是第二轮决策时看到的新问题）。工具上是第 3 节的「只读运行时会读的」和「按视频时间计时」。

**第二轮**（`~/.aliceloop/runs/rehearse/20261111-clione-v2-iter2/`）：打分 37 帧（23 帧复用基线），均分 9.4，没有帧低于 6；
37 帧的决策和基线不同，正是上面几类。

## 5.1 全程（2026-11-11 至 12，两部攻略视频）

从头排练主线：视频 2（Hyperion，第 1 集 0–4000 s，序章到 Lv.9，2000 帧）和视频 1（Zhain Gaming 第 1 部，从视频 2 结束处的
4000 s 到 7958 s，Lv.10–13，含 Chilly Hideout、Coastal Cave、Mysterious Mushroom Cave、Ugaros Thieves Campsite，1979 帧），
每 2 秒一帧，按状态变化加每 20 秒一帧、最多 400 帧打分。打分用 Claude Opus 5.5（high），第一轮先用 `--decisions` 给已有的决策
打分，之后每轮以前一轮为基线，只给变了的决策打分。本机（Windows，5070 Ti）一帧决策约 2 秒，两段并行约 2.8 秒。

| 轮 | 视频 2：均分 / 低于 6 | 视频 1：均分 / 低于 6 | 改了什么 |
| --- | --- | --- | --- |
| 1 | 7.7 / 80 | 6.8 / 113 | 基线（视频 1 已含三张副本地图和跟随腿） |
| 2 | 8.0 / 66 | 7.5 / 78 | 敌人名字的颜色、追踪栏只读白字（`color_filter`）、地图和设置窗口、副本战斗 `MQ.DgFight`、进副本和检查物品的施法条、副本完成奖励 |
| 3 | 8.0 / 61 | 7.5 / 82 | 0–4 m 的敌人算交战（不看菱形） |
| 4 | 8.2 / 51 | 7.4 / 83 | 20 m 内选中的敌人就打、不打陷阱（视频 1 另含赶路目标时不打路过敌人） |

发现和原因（细节见 [aion2_main_quest.md](aion2_main_quest.md) 和各次提交）：

- **最大的一类是战斗没接上**：攻略视频的压缩让敌人名字的黄色变暗（R 中位数约 185），配方按实机量的下限 R 200 认不出，
  `MQ.Fight` 从不成立，于是选中任务敌人时按 Alt+1 跑开（视频 2 有 27 帧 1–2 分）。范围放宽后这类帧进了战斗，但又带出
  `MQ.Cycle` 在贴身敌人上按 Tab：视频里任务菱形的模板分 0.42–0.67，没有菱形的画面也到 0.79，模板分不开。第三轮改为 0–4 m
  的敌人算交战；视频 2 仍有 13 帧在 5–16 m 的任务敌人（含副本 boss）上按 Tab，而 Tab 只在 20 m 以外或目标已完成时才对，
  所以第四轮改为 20 m 内选中的敌人就打，21–25 m 且无菱形、超出追击距离或陷阱（Self-Destruction Trap）才换目标；但视频 1 在「Go to the Sky Island」时打了身边一个 45 级的
  Karnon of the West，所以追踪栏只有赶路目标（Go to、Updraft、Enter the）时，没有菱形的敌人再近也不主动打。
- **同伴台词和施法条在同一处**：台词里的 -ing 词（"Calling all legionnaires!"）被当成施法，近战中站着不动。OCR 把台词拆成
  单词，靠措辞分不开；改为看施法条的青色进度条（两部视频 52 个施法帧 42–2693 像素，台词帧 0），进度条被台词头像盖住时
  只读说话人名字那一行（施法标签在那一行，台词正文在下一行）。
- **任务物体也被当成敌人**：视频 1 的沙地让 Odyle Collector、Supply Chest 的目标栏也凑够了黄色像素，20 m 规则下会去打正在
  搜查的物体（第四轮还叠加了「近战先于施法」，4 帧 1–2 分）。物体按名字（Chest、Collector、Supplies、Corpse…）排除；
  青绿色的物体名字和森林同色，不按颜色分。
- **追踪栏下面灰色划掉的旧目标**也被 OCR 读进去（“Defeat …”），步行目标上按了 Tab：配方的 OCR 加了 Maa 5.8 的 `color_filter`，
  先按白色二值化。4 帧误读修好 3 帧，序章 256 s 那帧在 Maa 里仍命中，原因没查到。
- **视频 1 的主播 UI 缩放小**，野外追踪栏的字太小，OCR 读不到 `[Lv. N]`，那些帧没有状态（每轮 20 帧左右）。实机的默认 UI
  不会这样，配方不为它改。完成窗口上鼠标光标压住按钮文字的一帧同理。
- 撞到 Claude 的 5 小时额度时，排练写出已有的分数和报告后停下；`~/.aliceloop/runs/rehearse/round.sh` 在额度恢复后用
  `--decisions` 接着打分，已打的分并进基线，与前一轮的对比不变。

## 6. 局限和后续

局限：

- **开环**：视频不会因配方的动作而变化，排练只检查「看到这一帧会做什么」，不检查做了以后会怎样（对话按 F 是否推进、
  飞行能否到达）。连续动作（`AliceNavigate`、`AliceCombat`）只看是否进入，不看过程。
- **别人的客户端**：第三方视频的分辨率、画质、UI 缩放、语言和玩家的客户端可能不同；视频作者会打开配方永远不会打开的
  菜单（这一点现在由 `MQ.Menu` 覆盖）。
- **守卫不评估**：`AliceRequire` 的守卫和重扫在动作里，排练只跑识别，守卫拒绝的情况看不到。
- **模型判断**：分数依赖模型对游戏的理解；需要游戏知识的判断（例如该不该起飞）可能错，发现应当核对帧再改。

后续优化（owner 认可作为第一版之后的方向）：

- owner 抽查的「黄金时间线」：把模型给出的应进入状态固化下来，之后的排练直接对照，不再每次打分。
- 用玩家自己的录像（`aliceloop record`，带输入记录）代替第三方视频，输入记录本身就是「该做什么」。
- 实机旁的影子模式：真实运行时同时记录决策，事后同样打分。
- 规则检查：不需要模型的硬规则（例如对话画面不能按 Esc、HUD 消失时不能起飞）。
- 让 `cook` 读排练报告自动修配方，再用排练验证。
- 带 Maa 运行时的端到端测试（没有运行时则跳过）。

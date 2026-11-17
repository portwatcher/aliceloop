# AliceLoop 当前待办事项

日期：2026-11-12。本文汇总当前未完成的工作，来源为仓库文档与 worktree 状态；
GitHub 仓库未开启 issue，也没有开放的 PR。完成一项后勾选或删除，并更新日期。
现有行为以 [README](../README.md)、[实现契约](contract.md) 和 [架构设计](design.md) 为准。

## 1. 需求基线的两次提交（2026-11-02）

两次提交都只修改文档，为新产品方向“语音陪玩、主动学习与授权代打”确立需求基线，
并规划 Harness² 后台学习的接入实验。两者现在位于 `dev`（`18b87cd`、`da968cf`；`dev` 之后又变基过，哈希以 `git log` 为准），均为需求而非已上线功能。

| 时间 | 提交 | 内容 | 改动文件 |
| --- | --- | --- | --- |
| 2026-11-02 15:34 | `da968cf` docs: plan Harness2 background learning integration | 新增 [§10.1](companion-requirements.md#harness2-integration)：直接使用固定版本（`6868817`）的 google-research/harness2，作为可选的后台学习组件，以独立 Python 进程运行，通过适配器调用 AliceLoop 试验；授权、停止、预算与验证仍由 AliceLoop 掌控（H2-01～H2-09，验收 AC-15～AC-18） | `docs/companion-requirements.md` (+94)、`README.md` (+3) |
| 2026-11-02 15:06 | `18b87cd` docs: define companion learning and delegated play requirements | 新建 [需求文档](companion-requirements.md)：陪玩观察、教学练习、委托代打三种状态及其权限；语音、同步观察、主动提问、共同记忆、教学视频、技能验证与委托、界面和架构衔接；分期 P0～P4，验收 AC-01～AC-14 | `docs/companion-requirements.md` (+303)、`README.md` (+6)、`docs/design.md` (+7) |

## 2. 当前待办事项

### 进行中的 worktree

无。2026-11-02 已处理：`codex/decision-model-research` 的 Jev-like 决策模型调研
（[decision-model-research.md](decision-model-research.md)）已提交到 `dev`；
`codex/companion-requirements` 的提交已以新哈希在 `dev` 上，worktree 和分支均已删除。

### 陪玩与学习（开发前待确定，见 [需求 §12](companion-requirements.md#12-开发前待确定事项)）

- [ ] 确定首个目标游戏、系统、输入设备以及用于验证的小任务
- [ ] 选定语音与视觉服务、采样策略、音视频传输方式和每小时预算
- [ ] P0 可行性验证：真实游戏中画面、操作、语音的时间线对齐，语音打断，观察与控制隔离
- [ ] 在原型中测量时间线对齐、停止延迟和游戏性能开销，然后确定门槛
- [ ] 确定原始素材保留期限、云端处理范围、存储方案和记忆删除规则
- [ ] 确定各类技能的验证次数、适用范围与重新验证条件
- [ ] 确定视频链接首批支持的平台和输入设备的支持顺序
- [ ] Harness² 首个接入实验（H2-08）：确定部署方式、适配协议、模拟器任务、对照预算与采用门槛

### 2026-11-11 的全面检查和修复（只在 Mac 上验证，待实机）

2026-11-11 对 `dev` 做了一次全面检查，按检查结果修了下面这些，全部只用单元测试、模拟和合成数据验证过。实机的检查
顺序写在 [game-machine-steps.md](game-machine-steps.md)：

- [ ] `follow`：轨迹改成角色的路，相机臂长从路线量，玩家与作者的臂长之比从定位里量（[follow.md §8](follow.md)）；
  定位请求带预期的路线秒
- [ ] 本机校准档案 `~/.aliceloop/calibration/<游戏>.json`（`calibrate --save`）替换配方里的增益、视场和臂长
- [ ] 腿与地图的构建号绑定（`map_build`）；设计规则 1 改写为"不开环回放录制的输入"
- [ ] 停止键在按住修饰键、短按、截图中都能停；提权助手崩溃时运行自己松开按键；Pause 的扫描码
  （[windows-input.md](windows-input.md)）
- [ ] 录制的时钟、停止、ffmpeg 退出、编码器选择、前台过滤（[record.md](record.md) §4–5）
- [ ] 建图：窗口串联改为抗差的相似变换、地图朝上取水平面、近静止的匹配校验、自检按位姿偏差、阶段状态和原子写入、
  构建号；定位服务：地图特征点按地图尺寸归一化、内点去重、逐关键帧焦距、按路段分组求位姿、多线程（[routemap.md](routemap.md)）
- [ ] seek：标记在角度空间跟踪、新标记要连续 3 帧、迟到的 tick 限幅、到达要连续 2 帧、卡住检测；战斗：不变暗的技能格
  只偶尔试、不打不想要的目标、血条按连通块选；AION 2 配方：去掉到不了的 `MQ.Attack`/`MQ.Approach`，`MQ.Defend` 只在掉血时
  （`AliceCompare` 的 `previous` 模式）
- [ ] 留待实机决定：自检的位置、视角偏差门限（0.02、10°）；`confirm`（丢失后第一次定位要第二帧确认）是否拖慢入水后的
  重新定位；战斗每帧读退出节点对帧率的影响

### 开局自动标定（2026-11-11，[selfcal.md](selfcal.md)）

- [ ] 实机验证：和带地图的 `calibrate` 对比偏航增益，删档案后两圈应一致，开局多花的时间（预计 8–15 秒）
  （[game-machine-steps.md §3](game-machine-steps.md)）
- [ ] 俯仰增益的备选测法（从上限压到下限扫一遍），在实机证明按比例跟随不够时再做

### 视频排练（2026-11-11，[rehearse.md](rehearse.md)）

- [x] `aliceloop rehearse`：视频帧 → 配方决策 → 模型批量打分 → 报告，`--baseline` 复用和对比；Aion 2 主线跑通一轮迭代
  （均分 7.6 → 9.4，低分帧 12 → 0）
- [ ] 实机验证这轮配方修改：`MQ.Menu`（右上角 X）、`MQ.Complete`（任务完成窗口按 F）、对话图标阈值 0.69、
  `MQ.DgBoss` 先于 `MQ.Cast`、到达 Subspace 时 "Talk to" 不起飞
- [x] 更长的主线视频：2026-11-11 至 12 在 Windows 机器上排练了两部攻略视频的全程（序章到 Lv.13，约 4000 帧），五轮
  （[rehearse.md §5.1](rehearse.md#51-全程2026-11-11-至-12两部攻略视频)）；这五轮的配方修改都没在实机跑过
- [ ] 五轮之后的改进方案（[rehearse.md §7](rehearse.md#7-五轮之后的评估和改进方案2026-11-12)，尚未实现）。执行顺序已由
  [state-design.md](state-design.md) 的阶段取代（见下一节），下面各项作为那份设计的输入保留：
  - [ ] 实机只读量放宽后的敌人名字黄色（`Tgt.Yellow`、战斗的 `name_color`）在敌人、宝箱、NPC 上的像素数
    （[game-machine-steps.md §9](game-machine-steps.md)）
  - [ ] `decisions.jsonl` 记录每个识别节点的原始读数；把五轮的 `expected_state` 固定成回归集，量打分模型的波动
  - [ ] 视频的色彩和 HUD 布局适配移到排练工具，配方里为视频放宽的值改回实机的值
  - [ ] 实机跑一次主线并保存调度的帧和读数（影子模式），量调度循环一轮的耗时
  - [ ] 排练按“进入后保持”回放、按事件算分；任务怪按目标名字和追踪栏文字是否对得上来判断（要加引擎识别），
    距离读成数字
  - [ ] 备选：游戏设置（字幕、名牌、UI 字号）、从视频读出主播的操作作标注、目标栏分类模型、调度分层

### 以状态为中心的通用方案（2026-11-12，[state-design.md](state-design.md)，离线部分已实现，实机未跑）

- [x] 阶段 0：老配方打标签 `aion2-main-quest-v1`；owner 让按设计直接实施；事实清单 [aion2_facts.md](aion2_facts.md)、任务书 [taskbook.md](../examples/aion2_main_quest/taskbook.md)
- [x] 阶段 1：状态核心（`pkg/state`、`AliceState`、配方的 `state` 块、排练逐帧记录状态），本机 Clione 片段上核心字段全部正确，
  延迟一帧以内（[state-design.md §14.1](state-design.md#141-阶段-1-的结果2026-11-12)）；实机调度耗时留到阶段 2 量。
  Maa 自带动作的效果检查：这一版只记 AliceLoop 自己的动作（`AliceRequire`、`AliceNavigate`、`AliceCombat`），Go 绑定的动作事件没有接
- [ ] 阶段 2：工具 `aliceloop shadow` 已完成（[shadow.md](shadow.md)）。2026-11-12 第一次实机录制（英伟达录屏 3 分钟，离线跑）：
  HUD 和量表的千位句点、敌人名字的颜色已修（[aion2_facts.md §8](aion2_facts.md#8-待实机确认的清单)）；还缺任务敌人、宝箱、死亡、
  E、R、T。原计划：在 Aion 2 上影子录制一次
  （[game-machine-steps.md §9a](game-machine-steps.md)），量每个读数的实机准确率，按实机分布重定为视频放宽的阈值，
  查清野外位置的来源（小地图是否固定朝北、大地图有没有坐标），确认 E、R、T 的作用
- [x] 阶段 3（离线）：Aion 2 主线在状态上重做，效果检查，战斗的 `forbid`、`hit`；两个标注集全对，五个边界片段的测试通过
  （[state-design.md §14.2](state-design.md#142-阶段-3-的结果2026-11-12)）
- [ ] 阶段 3（实机）：重做后的主线达到 2026-11-03 实机的水平；三个战斗问题在实机上不再出现
- [ ] 修重做后比老配方差的 3 处（[state-design.md §14.3](state-design.md#143-阶段-5-的结果和用它做的第一轮迭代2026-11-12)）：
  [x] 副本里地名读空时按了 Alt+1（引擎改了读空的处理，见下一节第一项）；[ ] 施法标签框比老配方窄而漏认施法；[ ] 交互晚一帧；
  [ ] 把这几帧加进回归集
- [x] 阶段 4（数据）：绝区零日常加了只有数据的状态块，引擎不改（[new-game.md](new-game.md)）；
  [ ] 在绝区零上影子录制一次，再把它的决策改写到状态上。按复查这一阶段只算部分完成：还没有在第二个游戏上走完一轮迭代
  （[state-review.md §8](state-review.md#8-通用性和文档)）
- [x] 阶段 5：`aliceloop regress`（回归门槛、按层归因、基线对比）、修复记录（[iteration.md](iteration.md)）
- [ ] 把修复移植给 cook（owner 2026-11-12：先由会话做，成熟后再移植；规格在 [iteration.md §5](iteration.md#5-移植给-cook以后)）
- [ ] owner 抽查两个标注集（`examples/aion2_main_quest/regress`，会话标注）

2026-11-12 复查后的改进建议（[state-review.md](state-review.md)，都还没有做），按建议的顺序：

- [x] 引擎把“读空”和“读到了但都不匹配”分开：读空不产生观测，默认值只用于后一种；要把“空”当成取值的字段明确声明
  （`empty`），发输入的条件不许只靠“空”成立（[§5](state-review.md#5-默认值把没读到当成了读到了是否定)，2026-11-12）
- [x] 无进展超时做成引擎默认的行为，直接进恢复阶梯；进展加上计数增加，战斗声明预期效果
  （[§6](state-review.md#6-无进展没有接上)，2026-11-12）
- [ ] 实机确认卡住期限（默认 3 分钟）：副本里长的路线跟随、长的首领战会不会误判卡住
- [ ] Maa 自带动作（例如 `Rcv.Esc`）不记入 `agent`；按键后的效果检查对追踪栏文字仍是逐字比较
- [ ] 有区分力的回归集：五轮排练里老配方已知的错和野外战斗片段，5 fps；`regress` 的覆盖报告和样本数下限；
  一段从不用来调参的留出集（[§2](state-review.md#2-回归集分不出新旧配方)）
- [ ] 估计参数改用时间表达；回放按配方的等待时间推进；影子录制时量两次调度的实际间隔
  （[§4](state-review.md#4-回放和实机的时间基准不同)）
- [ ] 回放按“进入后保持”运行；技能的感知部分在视频上只读运行；标注按时间段标、不写配方节点名
  （[§3](state-review.md#3-回放看不到技能内部)）
- [ ] 任务模型加 `task.object`、`task.count`，引擎加比较两个文本字段的谓词（[§7](state-review.md#7-任务模型只有动词)）
- [ ] 设计和实现的差距逐项处理：做，或者从设计里删掉（[§8](state-review.md#8-通用性和文档) 的表）

### 战斗重做（2026-11-16，[combat.md](combat.md)，设计已定，未实现）

- [ ] 阶段 1：读数层。像素读数进状态块；Aion 2 的目标框、目标的目标、名牌位置、拒绝提示、聊天日志；录像回放过回归门
- [ ] 阶段 2：阶段机、通道、打断、按键表、战斗锁存、结果；运动学仿真；控制台的战斗页；删除旧的 `Fighter`
  - [x] 引擎核心 `pkg/fight` 和仿真世界，21 个闭环测试（2026-11-16，还没接进配方）
  - [x] 接状态表的适配层、输入循环、配方的 `combat` 和 `fight` 块及校验、`AliceCombat` 带 `fight` 块时走新引擎
    （2026-11-16，只在 Mac 上测过，没有实机）
  - [x] Aion 2 主线配方迁到新引擎（2026-11-17）：顶层 `combat` 块、目标血量和"目标的目标"读数；主人录像的读数
    回放过引擎（`pkg/fight/recording_test.go`），没有实机
  - [ ] 帧序列回放接回归门；控制台的战斗页；删除旧的 `Fighter`
- [ ] 阶段 3：Aion 2 小怪实机，按 [combat.md §11](combat.md#11-实机评测规则) 的规则；用主线配方的刷怪入口
  `--entry Farm:10m` 单独跑（[game-machine-steps.md §8a](game-machine-steps.md)），镜头跟随（`camera.follow`）一起看
- [ ] 阶段 4：第二个游戏（绝区零日常的战斗），验证引擎出招和选怪键
- [ ] 阶段 5：Boss。机制表、闪避识别、冻结时间；Clione 的湖泊守护者
- [x] 实机确认 Aion 2 的六项事实（[combat.md §13](combat.md#13-aion-2)，2026-11-17 的录像和主人的补充）：名字颜色分不出选中、
  按距离自动锁定、游戏自己走过去和转身（镜头不动）、无目标提示"Select target."、战斗页签只有伤害没有击杀、按住宏可以喝药
- [ ] 自动锁定的范围（录像里 29 m 那只是主人自己取消的，没量出来）
- [x] 游戏里把宏绑到 F10，打开"出招时自动锁定"和"自动走向目标"（2026-11-17）；buff 等解锁后放 1–4

### 路线地图和 follow（2026-11-10 改动后待实机验证，见 [routemap.md](routemap.md)、[follow.md](follow.md)）

**游戏机上要做的事按顺序写在 [game-machine-steps.md](game-machine-steps.md)。**

2026-11-10 做了两件事，都只在录像和模拟上验证过：建图改为轻量流程（不做 COLMAP 和分割，
[video-route.md §13.13](video-route.md#1313-轻量地图不做-colmap-和分割)）；`follow` 的进度估计改为状态滤波，加了盲段、
信号和定位间隔（[follow.md](follow.md) §2）。

- [ ] 在 5070 Ti 上用轻量流程从头建 `clione-v2`，看耗时（Colab L4 上 248 秒）、`check` 的结果和盲段
- [ ] 用轻量地图在游戏里跑 Clione 前段，确认不比 2026-11-07 的两次差（57 秒到达，离路线中位 1.1 个单位）；
  旧地图（COLMAP 建的）配新的 `follow` 也跑一次，把地图和估计两处改动的影响分开
- [ ] `fix_interval_ms` 取 500 和 1000 各跑一次，再试游戏不限帧：定位变少后走线是否保持
- [ ] 玩家的实时画面在轻量地图里的定位率（13.10、13.11 是在旧地图上测的），以及玩家的视场（旧地图上是 74.8°）
- [ ] 飞行教学关卡：穿环光晕写成信号节点（`follow.signals`），光晕时段写成盲段，实机看是否解决丢定位
- [ ] 回放打分已做（`aliceloop follow MAP --replay 运行目录`，[follow.md §7](follow.md#7-不开游戏的测试)），但只在模拟出的
  记录上跑过：在游戏机器上对 2026-11-07 的两趟 Clione 运行和飞行关卡的运行各跑一次（旧记录要加 `--live`），看估计在真实
  定位上的误差、扣掉几秒定位后的误差
- [ ] `--simulate` 的游戏很粗糙（没有碰撞、水流、体力）：离路线的距离比实机大一倍，只适合比较几种情形
- [ ] 实时视场自动估计：轻量地图逐段视场不同（岸边 64°、水下 70°），运行时仍用一个固定的 `hfov_deg`
- [ ] 之后的阶段，等上面实机通过再做：可渲染地图（3DGS）和闭环模拟器、每条路线的小网络（只给反复跑的路线）；
  从视频逆推事件和按键（相机轨迹里的停顿和跳跃、配方识别节点跑视频、用 AliceLoop 自己的运行记录训练逆动力学模型）

### Aion 2 主线（见 [aion2_plan.md](aion2_plan.md)）

- [ ] 副本：以三维地图为核心按教学视频走（[video-route.md](video-route.md)）。Clione Lake Cave 前段（进副本到 Boss
  湖边，路线取自视频 2）的建图、定位和 `follow` 都已做，实机走通两次（[follow.md](follow.md) §5）；玩家自己的一趟录像
  能注册进地图（[§13.10](video-route.md#1310-玩家录像注册到视频-2-地图)）。还缺独立真值，以及战斗、事件、氧气和恢复阶梯的接入
- [ ] 实机前置检查的剩余项：鼠标位移和转角的比例、俯仰限位、游泳速度、副本全图、小地图朝向、氧气时长、换气点。
  已确认：没有坐标、镜头距离不能固定、游向跟随镜头、Ctrl+F/R 潜浮（[§13.2](video-route.md#132-实机前置检查)）
- [ ] 待决定：先做"只凭视频"还是"示范一次"的实验；是否修订规则 5 允许异步等待模型
- [x] 用自己的输入日志训练模型是否符合"不录制输入"规则的本意：2026-11-11 规则 1 改写为"不开环回放录制的输入"，
  录制可以作为建图和训练的材料，运行时的每个输入都由当前画面决定（[design.md §1](design.md#1-objective)）
- [ ] Clione 地图扩展到整条副本路线：目前只建到 Boss 湖边（[video-route.md §13.9](video-route.md#139-第-1-阶段实测视频-2-前段)），
  Boss 战和之后的路段还没碰
- [ ] 朝任务目标走（恢复阶梯第 3 级）、喝药、Boss 录像观察

### 配方已知问题（先修数据，同类问题复现再改引擎，见 [genshin_daily.md](genshin_daily.md)）

- [ ] 原神 `Claim`：浓缩树脂为 0 时等待 30 秒而没有跳过（跳过判断发生在对话框打开之前）
- [ ] 原神 `FindReward`：有一次走到秘境边缘后超时
- [ ] 原神 `Claim` / `ClaimResin`：在秘境外运行循环时仍会失败（可选节点），
  因为反向节点不能放进 Or
- [ ] 原神完整日常：目前需要两次运行加一次 `--entry` 补完，还没有一次完整跑通

## 3. 新增待办：OCR 模型升级到 PP-OCRv6

把默认 OCR 模型从 PaddleOCR v4 换成 PP-OCRv6，首选 small 档。前提是先用 bench
和实机截图测过准确率和延迟。v6 已在
[MaaCommonAssets/OCR](https://github.com/MaaXYZ/MaaCommonAssets/tree/main/OCR)
中提供 Maa 可直接加载的 `det.onnx` / `rec.onnx` / `keys.txt`，不需要改 Maa 的识别路径。

现状：`pkg/maaext/install_ocr.go` 中 `OCRVersion = "PaddleOCR v4 zh_cn"`，
默认下载 `OCR/ppocr_v4/zh_cn`。原神配方 610 个节点中有 113 个 OCR 识别，
绝区零 451 个中有 104 个，全部带 ROI，用于界面签名、按钮标签、`avoid` 检查、
数值读取（树脂、电池、血量）和坐标导航。

| 候选 | det + rec 体积 | 屏幕文字识别率 | 语言 | 定位 |
| --- | --- | --- | --- | --- |
| `ppocr_v6/small` | 9.9 MB + 21.1 MB | 79.7% | 简繁中文、英文、日文及 46 种拉丁语系语言 | 首选：体积与精度折中 |
| `ppocr_v6/tiny` | 1.8 MB + 4.5 MB | 71.2% | 同上但不含日文 | 速度优先的对照 |
| `ppocr_v6/medium` | 62.1 MB + 76.5 MB | 82.5% | 同 small | 精度上限的对照，CPU 上较慢 |
| `ppocr_v5/zh_cn` | 4.7 MB + 16.5 MB | — | 简繁中文、拼音、英文、日文 | 中间代对照 |

识别率来自 PaddlePaddle 自己的内部多场景基准（“屏幕”一列），不是独立评测。
v6 的语言覆盖不含韩文。

步骤：

1. 确认当前安装的 MaaFramework 版本能加载 v6 模型（paddle2onnx 的 `inference.json` 导出格式）。
2. 用 `aliceloop bench --baseline bench/baseline.json` 和原神、绝区零的证据截图，
   对比 v4、v5、v6 tiny、v6 small 的准确率和每次识别耗时。
3. 在 `ocr.json` 里记录模型版本，版本变化时重新安装。现在只记录文件大小，
   旧的 v4 安装不会自动升级。
4. 修改 `OCRVersion` 和默认下载地址；如果需要按游戏选择模型，保留一个可配置的档位选项。
5. 用新模型回放现有配方的 OCR 节点（`expected` 正则、数字读取、坐标解析），重新生成 bench 基线。
6. 更新 `README.md`（MaaFramework, OCR and classifier models）和 `docs/design.md`
   中关于 PaddleOCR v4 的描述。

验收标准：

- [ ] bench 通过率不低于 v4 基线，反向对照场景仍然失败
- [ ] 单次 ROI 识别耗时不明显高于 v4，原神日常每帧耗时不超过当前的约 86 ms
- [ ] 已有 v4 安装的机器在下次启动时自动升级，`doctor` 显示新版本
- [ ] 原神和绝区零的 OCR 节点在证据截图上全部通过

来源：[MaaCommonAssets/OCR](https://github.com/MaaXYZ/MaaCommonAssets/tree/main/OCR)
（`ppocr_v6/README.md`、各档文件大小）、[PP-OCRv6 论文](https://arxiv.org/html/2606.13108)。

## 4. 尚未验证的检查项

下列各项都需要真实的 Windows 设备、游戏客户端或付费接口，CI 无法覆盖。
文档中都标注为未验证。

### Windows Interception 输入（[windows-input.md](windows-input.md)）

- [ ] 在未安装驱动的情况下启动控制台：验证下载、校验、UAC 同意与拒绝、待重启门禁；
  重启前再次启动不应重复下载或弹出 UAC；`doctor` 在重启前显示 RESTART
- [ ] `InputText` 在真实游戏输入框中输入验证码文本：大小写混合、前导零、Caps Lock 和 IME 行为
- [ ] 原点为负坐标的副显示器上的坐标映射
- [ ] 经提权 helper：在权限弹窗期间 Stop，按键按住时关闭所属进程
- [ ] 已启用 Windows Driver Policy 强制的设备
- [ ] 原神在 Interception 路径上重新实机（之前的 SendInput 结果不能作为证据）；
  绝区零已于 2026-11-02 通过 v0.3.0 的 Interception 驱动实机跑完各阶段，`windows-input.md` 的清单尚未更新

### 配方实机（[genshin_daily.md](genshin_daily.md)、[zzz_daily.md](zzz_daily.md)）

- [ ] 原神：合成上限 `CraftMake`、加宽的浓缩树脂裁剪区、合成回执、结果页浓缩图标门、
  新模板的小地图行走
- [ ] 绝区零：`Rcv.Esc` 恢复；满电 320 在一次运行中打完（16 场），以及 `Combat` 新的 50 分钟超时
  （`drift` 路径已在 2026-11-02 实机验证：一次 −19 的扣减经战斗检查的 drift 1 通过）

### 引擎与平台（[design.md §8.9](design.md#89-verification-status)）

- [ ] `run GAME RECIPE` 端到端：启动游戏、提权启动、真实客户端上的起始画面检查、
  原神清单的 `Cr.NoCraft` / `Rs.Spent` 条件、整个日常一次运行
- [ ] 模型兜底：`AliceDecide` 排序、模型驱动的 resolver、升级到 LLM、computer use，
  对真实游戏和付费接口（Jev、Clef 没有测试账号）
- [ ] `AliceAbsent` 和重扫在实时画面上的行为；`--queue`；`--native` 经提权 helper
- [ ] Maa 自带的 Win32 与 ADB 控制器对真实窗口或设备
- [ ] macOS 与 Linux 上的运行时加载（目前只验证了构建）
- [ ] 负载下的 OCR 延迟，以及 Maa `rate_limit` 下的反射延迟（与 PP-OCRv6 升级的测量一起做）
- [ ] macOS arm64 上（原生 MaaFramework v5.15.0）`pkg/maaext` 的 `TestMenuChainClosesEveryDialogWithoutAModel` 失败，
  在 2026-11-05 的改动之前就失败；`TestNavigateLegRunsInsideOneMaaAction` 在整套测试满载时偶发失败，单独运行通过

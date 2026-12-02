# 游戏机上接下来要做的事（2026-11-11）

2026-11-10、11 的改动都只在 Mac 上用测试、录像和模拟验证过，没有在游戏里跑过：

- 2026-11-10：建图改为轻量流程（[routemap.md](routemap.md)）；`follow` 的进度估计改为状态滤波（[follow.md](follow.md) §2）；
  不开游戏的回放和模拟（[follow.md](follow.md) §7）。
- 2026-11-11：
  - `follow` 的轨迹改成角色的路，相机臂长从路线和定位里量（[follow.md](follow.md) §8），定位请求带上预期的路线秒；
  - 本机校准档案（`calibrate --save`，[follow.md](follow.md) §3），腿与地图构建号绑定（`map_build`）；
  - 停止键、提权助手、录制的安全修复（[windows-input.md](windows-input.md)、[record.md](record.md)）；
  - 建图流程和定位服务的修复（窗口串联、地图朝上、自检、构建号、按路段分组定位，[routemap.md](routemap.md)）；
  - seek、战斗和 AION 2 主线配方的修复（[combat.md](combat.md)、[aion2_main_quest.md](aion2_main_quest.md)）。

顺序按"先确认能安全停下，再测不开游戏的，再一层一层加"排：每一步只换一样东西，出问题时知道是哪一层。前两步不用开游戏。
做完的勾掉，结果记到对应文档里。

## 0. 更新代码

`dev` 在 2026-11-11 又变基到了上游的 `main` 上（规则见 `AGENTS.md`），哈希全变了，**不要直接 pull**：

```
git fetch origin
git status                      # 先确认没有未提交、未推送的改动
git reset --hard origin/dev
```

然后重新构建（`go build -o aliceloop.exe ./cmd/aliceloop`）。模型服务的 Python 环境不用动；建图另需
`pip install fast-pytorch-kmeans einops`（多半已经有了），不再需要 SAM 3、hloc 和 COLMAP。

- [ ] 代码更新并重新构建，`aliceloop doctor` 正常（新多一行 `Calibration`）

## 1. 回放 11-07 的两趟 Clione 运行（不开游戏、不占显卡）

新的估计方式和角色轨迹第一次面对真实的定位数据。旧记录没有 `run.json`，定位行里也没有位姿，所以要给出当时的参数，
并用 `--live` 指向那次运行在地图目录里写的实时定位日志：

```
aliceloop follow clione-v2 --replay %USERPROFILE%\.aliceloop\runs\follow\运行目录 ^
  --live %USERPROFILE%\.aliceloop\maps\clione-v2\live\locate-时间.jsonl ^
  --from 1883 --swim 1924:1948 --yaw-px 7.2 --pitch-px 13.6
```

- 实时定位日志是运行开始、模型服务启动之后才建的：取**文件名时间不早于运行目录名、且最接近**的那个 `locate-*.jsonl`。
  选错了会报「nothing to replay」或样本数很少。
- 再各跑一次带盲段的：加 `--blind 1925:1928.8 --blind 1944.2:1946.3`。

要看的数：

| 行 | 期望 | 不符合说明什么 |
| --- | --- | --- |
| 开头的 camera arm 一行 | 玩家的臂长、作者的臂长和两者之比；**把这一行记下来** | 比例远离 1 说明玩家的镜头比作者远或近；按 7 算改动前的纠偏会来回摆（[follow.md](follow.md) §8） |
| as recorded 的进度误差 P90 | 一两个地图单位以内（定位自己的噪声约 0.5） | 估计在正常情况下就跟不上定位 |
| as recorded 的视角误差 P90 | 几度以内 | 增益或鼠标推算有问题 |
| one in 7 wrong 的 believed | 0 | 错误定位被采信了 |
| without fixes for 1s、2s 的 worst，以及 at route | 几个单位以内 | 配速推算在那一段不准；看 at route 是不是入水、出水 |
| 最后一句（盲段内的偏差） | 几个单位以内 | 同上 |

- [ ] 两趟运行各回放一次（不带和带 `--blind`），**把完整输出保存下来**
- [ ] 在这两趟的 `timeline.jsonl` 里看 `lateral` 是否以十几秒为周期正负交替、`yaw_des` 是否跟着摆：有就是改动前的
  纠偏在摆（那两趟是按相机位置量偏移的）
- [ ] 飞行教学关卡的运行也回放一次（换成它的地图和参数）

## 2. 停止键和提权助手（开游戏，先不跑任何长任务）

后面每一步都靠停止键收场，所以先确认它。逐条照 [windows-input.md](windows-input.md)「Still to check」里 2026-11-11 那一条做：

- [ ] 配方按住 W 时在任务管理器里结束提权助手：W 抬起（运行自己经 Interception 补发松开）
- [ ] 截图进行中按 Pause、配方按住 Shift 时按 Pause、按 Ctrl+Pause、极短地点一下 Pause：都能停，按键全部抬起
- [ ] 刚同意权限提示、助手还没起来时按 Pause：运行一开始就停
- [ ] 不按任何键时，提权运行**不会**一启动就自己停（"stopped by the Pause hotkey"）。如果会，记下来：那是 Windows 的
  "上次以来按过"位读到了旧值
- [ ] 发出的 Pause 到游戏里是 Pause（Raw Input VKey 0x13 带 E1），不是左 Ctrl

## 3. 校准档案（开游戏，不移动）

站在 Clione 岸边路线起点、面朝路线，用 11-07 的计划再标定一次，这次存进本机档案（`aion2` 是主线配方的 `game.id`）：

```
aliceloop calibrate clione-v2 --window AION2 --plan 计划.json --hud hud.json --hfov 74.8 --save aion2
```

- 输出最后一行写存了什么：偏航、俯仰增益，视场，`camera arm … in clione-v2`。和第 1 步回放量出的玩家臂长比一下。
- 之后 `run` AION 2 的配方、`follow --game aion2`、`combat --game aion2` 都用这份档案，配方里写的 7.2 和 13.6 被替换
  （证据里有 `AliceNavigate.calibration` / `AliceCombat.calibration`）。

- [ ] 档案写好，`aliceloop doctor` 的 Calibration 一行显示这些值；记下相机臂长
- [ ] 开局自动标定（[selfcal.md](selfcal.md)）：站在 Clione 岸边、世界画面、不选目标，`run` AION 2 主线。终端的
  `self-calibration:` 一行应是 `confirmed`，偏航和上面地图测的值相差 10 % 以内；看证据里的首帧和闭合帧是否同一画面
- [ ] 先删掉档案再 `run` 一次：两圈（第二圈反方向、更快）应一致并 `updated`。如果 `rejected` 说两圈不一致，查游戏是否
  读原始输入（指针加速）；如果总是 `skipped`，看 `self_calibration.json` 的原因

## 4. 录制（开游戏，不发输入）

照 [record.md](record.md) §5 那张清单：

- [ ] Ctrl+C 停止不报错、`video.mkv` 完整；Pause 停止同样
- [ ] 这台机器选的编码器（有 N 卡 `h264_nvenc`）；2560×1440 下 `capture_fps` 接近 `--fps`、`frames_behind` 为 0、内存平稳
- [ ] 录制中 alt-tab 出全屏的 AION 2：游戏不被拉回来；切出去后打的字不在 `inputs.jsonl`
- [ ] 按着 W 开始录制：第一条是 `W` 按下（`synth:"start"`）

## 5. 用新流程重建地图（不开游戏，约 5 分钟）

建图流程 2026-11-10、11 两次改动（[routemap.md](routemap.md)）。**不要覆盖现有的 `clione-v2`**（第 7 步要拿它对照）：

```
copy tools\routemap\examples\clione-v2.toml clione-light.toml
```

把里面的 `name = "clione-v2"` 改成 `name = "clione-light"`，确认 `[video] file` 指向的视频在这台机器上存在，然后：

```
python tools/routemap/pipeline.py clione-light.toml
python tools/routemap/pipeline.py clione-light.toml --status
```

- Colab L4 上是 248 秒（11-10 的流程）。记下这台机器上各阶段的秒数。
- `chain.json`：各衔接的 `method`、`outliers`、`rotation_residual_max`。旋转门限现在卡最大值（6°），可能比以前严。
- `check.json`：自检定位的比例（11-10 是 94%）和盲段（11-10 是两处，32:06 和 32:24 附近，入水、出水）。新自检会卡位置
  和视角偏差（`max_position_share` 0.02、`max_view_deg` 10，都是没调过的初值），盲段可能变长：看 `problems`，先不要调。
- 控制台的地图页打开 `clione-light`：路线应当是平的（地图朝上的方向改了），点云合理。
- `map.json` 里有 `build`，`follow.json` 的每条腿里有 `map_build`。

- [ ] 建图完成，各阶段耗时、`chain.json` 和 `check.json` 记下来
- [ ] 中途 Ctrl+C 一次再重跑：`--status` 显示中断的阶段，`vggt` 只补没算完的窗口

## 6. 视场：只定位（开游戏，不发输入）

旧地图里你的视场是 74.8°。轻量地图的视场逐段不同（岸边 64°、水下 70°），所以 74.8° 在岸边大概偏大，按比例换算岸边
约 68.5°。站在岸边的路线起点，分别试：

```
aliceloop locate clione-light --window AION2 --hud hud.json --hfov 74.8
aliceloop locate clione-light --window AION2 --hud hud.json --hfov 68.5
```

比较两者的内点数（现在是去重后的实时特征点数，比以前的数小）和「已定位」的比例；能下水的话水下也各试一次。也试一次
不给 `--hfov`（服务用候选关键帧自己的焦距）。哪个好用哪个，好的那个用 `calibrate --save` 记进档案（只给 `--hfov`
重跑一次计划即可）。

- [ ] 岸边和水下各试三种，记下内点数和定位比例；模型服务启动多花的预热时间也记一下

## 7. 实机 follow：旧地图配新的 follow（开游戏，限 48 帧）

把地图和跟随器两处改动的影响分开，先只换跟随器：

```
aliceloop follow clione-v2 --window AION2 --game aion2 --from 1883 --swim 1924:1948 ^
  --hud hud.json --sprint Shift --seconds 240 --keep-frames
```

- 先加 `--hold` 跑一次：只对准视角、不移动，确认方向和增益没问题。
- 对照 11-07：57 秒到达，离路线中位 1.1、最大 3.7 个单位（那是相机离相机路线的距离；现在量的是角色离角色路线，
  数应当更小）。每秒打印的一行里 `±` 是进度的不确定度，`pace x` 是配速比例，`arm` 是把角色放在相机前方多远：
  开头几秒会变，之后应当稳定。**镜头应当不再左右摆。**
- 再跑一次带 `--blind 1925:1928.8 --blind 1944.2:1946.3`，看入水、出水是否更顺。
- 每趟跑完都 `--replay` 一下它的运行目录（新记录有 `run.json`，不用再给参数）。

- [ ] `--hold` 正常
- [ ] 完整前段跑通，用时和离路线的距离记下来；若明显比 11-07 差，**先停在这里**，把运行目录留着

## 8. 实机 follow：新地图

```
aliceloop follow clione-light --window AION2 --game aion2 --from 1883 --swim 1924:1948 ^
  --hud hud.json --sprint Shift --seconds 240 --keep-frames --blind … --blind …
```

`--blind` 取 `clione-light` 的 `check.json` 里的盲段。然后依次试：

- [ ] 默认定位频率，完整前段
- [ ] `--fix-ms 500`，再 `--fix-ms 1000`：定位变少后走线是否保持
- [ ] 上一条没问题的话，游戏不限帧再跑一次：这是状态滤波最大的潜在好处

## 8a. AION 2 单独测战斗（2026-11-17，开游戏）

新战斗引擎（[combat.md §13](combat.md#13-aion-2)）只在录像回放和仿真里跑过。先拉到最新的 `dev`，`go build ./cmd/aliceloop`。
游戏里确认：宏绑在 F10，"出招时自动锁定"和"自动走向目标"都开着，药水在 X。把角色带到一群小怪旁边（比如 Daminu Forest
的 Forest Dratona），在管理员 PowerShell 里只跑刷怪入口，不走主线：

```
.\aliceloop.exe run - examples/aion2_main_quest --entry Farm:10m
```

`-` 用上次记下的游戏路径；没记过就换成 AION2.exe 的完整路径。Pause 随时停下。附近一只都锁不到时它自己结束。

- [ ] 镜头跟着选中的怪转，平滑、不来回甩；怪在正前方时镜头不动
- [ ] 没目标时按 Tab 选最近的怪（不挥武器），选中后按住 F10，游戏走过去出招；附近的打完会去打 10 多米外的；
  Tab 选不到时镜头转 90° 再找
- [ ] 一只死后接着打下一只；附近没有怪时结束（证据里 `AliceCombat` 的 `result`：`killed` 的个数、`unverified` 的个数）
- [ ] 选中宝箱、陷阱或 25 m 外的怪时按 Esc 放掉；被打时反击
- [ ] 血量 40% 以下时按 X 喝药
- [ ] 带回运行目录 `%USERPROFILE%\.aliceloop\runs\aion2_main_quest\<运行 id>\`

## 8b. 看见敌人：检测器（2026-11-18）

战斗引擎加了一只"眼睛"（[sight.md](sight.md)）：一个检测器在每帧上找怪头顶的名牌，引擎先看向怪再选它；俯仰加了
带宽和限位。这些只在仿真和公开录像上验证过。按下面的顺序一层一层加，前三步不发任何输入。

**一、俯仰的带宽和限位（已经写进配方，不需要检测器）。** `examples/aion2_main_quest` 的战斗块加了
`pitch_band_deg: 6`、`pitch_limit_deg: 12`。照 8a 跑 `Farm:10m`：

- [ ] 镜头不再上下点头；一场战斗里俯仰最多偏开始时 12°，不会变成俯视
- [ ] 怪贴身时它的名牌升到画面上方也不追；觉得太松或太紧，记下来（6° 约合 2560×1440 画面上 176 像素）

**二、装检测服务。** 配置里 `model_python` 指向的 Python 环境要有 numpy 和 onnxruntime：

```
C:\路径\python.exe -m pip install numpy "onnxruntime-gpu[cuda,cudnn]"   # NVIDIA 显卡，CUDA 随 pip 装；装不上时换 onnxruntime-directml
```

已经给 `aliceloop locate` 配过 `model_python` 的，直接往那个环境里装。把模型放到
`%USERPROFILE%\.aliceloop\sight\models\aion2-plates.onnx`（权重不在仓库里，另外给）。

**三、只量不动（开游戏，不发输入）。** 站在有怪的地方，自己手动转转视角、走一走：

```
.\aliceloop.exe sight aion2-plates --window AION2 --seconds 60 --save %USERPROFILE%\.aliceloop\sight\frames\地图名
```

- [ ] 第一行报出推理后端（`CUDAExecutionProvider` 或 `DmlExecutionProvider`；是 `CPUExecutionProvider` 说明显卡没用上）
- [ ] 结尾的汇总：一帧的中位耗时（想要 15 毫秒以内）、每秒几帧、`mob_plate` 在多少帧上出现
- [ ] 开着它时游戏自己的帧率掉了多少
- [ ] 画面里有怪而它一个都没报的情况多不多；最远多远的怪名字还显示（游戏设置里有没有"始终显示怪物名字"或显示距离）
- [ ] 带回日志（`%USERPROFILE%\.aliceloop\sight\live\`）和 `--save` 存下的帧

现在这个模型是用公开攻略视频训练的，不是这台机器的画面：找得不全是预料之中的，这一步就是量差多少。

2026-11-20 第一次做了（Clione Lake，60 秒，结果见 [sight.md](sight.md) 第 6 节"还没做的"第 3 条）：后端 CUDA；
模型中位 17.7 毫秒、一帧往返 35.5 毫秒、每秒 12 帧；怪名牌每帧都有。还没记的：游戏帧率掉多少、最远多远的名字还显示。
帧存在 `%USERPROFILE%\.aliceloop\sight\frames\clione-lake`（58 张）。

**四、录训练素材。** 在**两张怪物种类不同的地图**各待 5 到 10 分钟，找怪、打怪、转视角，用第三步的命令加 `--save`
存帧（每张地图一个目录），或者用 `aliceloop record`。带回来后在 Mac 上用 `tools/sight` 重新训练。

**五、接进战斗（第三步的耗时过关之后）。** 在配方的 `combat` 块里加：

```json
"sight": {"model": "aion2-plates", "foes": ["mob_plate"], "conf": 0.35}
```

然后 `.\aliceloop.exe recipe generate examples/aion2_main_quest`，照 8a 跑。和不加的时候交替各打 3 场
（[combat.md](combat.md) 第 11 节的规则），比这几样：

- [ ] 没目标时：画面里有怪就先转向最近的那只再按 Tab；环视时怪一进画面就停，不转过头
- [ ] 聊天红字、"Select target." 不再被当成目标的血条
- [ ] 证据里 `AliceCombat.step` 的 `sighted`、`sight_ms`、`sight_err`、`foes`，以及每秒的帧数（`frames`）比不加时少了多少
- [ ] 从没目标到选中的用时、空按 Tab 的次数

游戏设置里顺便看：Combat > Controls 有没有 "Camera Lock-On to Target"，Target Scanning 有没有
"Preferred Search Direction: Front of Camera"。有的话记下来，镜头的水平跟随可以交给游戏。

## 9. AION 2 主线配方（开游戏）

配方 2026-11-11 改了不少（[aion2_main_quest.md](aion2_main_quest.md)、[combat.md](combat.md)），都没在游戏里跑过：

- [ ] 一场普通战斗：`AliceCombat.step` 证据里的 `unconfirmed`。E、R、T 里按了不变暗的格子会列在这里（按键或框不对），
  左右键应当有按到。R、T 的按键至今没确认
- [ ] 战斗结束后回血的十来秒里主线继续（Alt+1），不再停在 `MQ.Defend`；被打时 `MQ.Defend` 在下一轮（1.4–3.7 秒内）接手
- [ ] 非任务怪不再被打（`MQ.Fight` 只打任务怪，`unwanted` 的目标不走近、不出技能）；记下 `Tgt.Quest` 0.7 在非任务怪上的分数
- [ ] 飞升子空间三个房间：红菱形阈值 0.57、`aim_y` 0.38、20 秒不前进算卡住、连续 3 帧才认新标记，都是按视频定的
- [ ] 窗口不是 2560×1440 时，`hud_marker` 腿和战斗按比例缩放画面；比例不同（不是 16:9）时明确报错
- [ ] 2026-11-12 的五轮视频排练为适应视频的压缩放宽了敌人名字的黄色（`Tgt.Yellow` 和战斗的 `name_color`：
  `[165, 135, 0]`–`[255, 235, 115]`，至少 300 像素；原来实机量的是 `[200, 150, 0]`–`[255, 230, 110]`，敌人 860 和 854、
  宝箱 277）。先不跑配方，用 `aliceloop combat --window AION2 --spec spec.json`（只读，`spec.json` 取配方里
  `MQ.Fight` 的 `spec`）分别选中一个敌人、一个宝箱、一个 NPC、不选目标并让镜头朝下，记下每种情况的名字像素数：
  宝箱、NPC 和无目标都应明显低于 300（[rehearse.md §7](rehearse.md#7-五轮之后的评估和改进方案2026-11-12)）
- [ ] 主线运行时记下调度循环一轮的耗时（证据里相邻两次调度的时间差）：循环现在有 59 个识别节点，其中 48 个是 OCR

## 9a. 影子录制（2026-11-12，开游戏，不发输入）

[state-design.md](state-design.md) 阶段 2。先拉到最新的 `dev`，`go build ./cmd/aliceloop`。按 [shadow.md §3](shadow.md#3-第一次影子录制要回答的问题)
的表玩一段，约 15 分钟：

2026-11-12 第一次做了：owner 用英伟达录屏代替下面两个命令（没有按键记录），录像离线抽帧跑配方，
结果见 [aion2_facts.md §8](aion2_facts.md#8-待实机确认的清单)。还要补录的：选中任务敌人和宝箱、死亡一次，说明 E、R、T。

- [ ] 一个管理员 PowerShell：`aliceloop record --window AION2`
- [ ] 另一个 PowerShell：`aliceloop shadow examples/aion2_main_quest --window AION2 --seconds 1200`
- [ ] 按表做：选中敌人、宝箱、NPC、路边的非任务敌人；取消选中、镜头朝下；打开技能窗口、背包、大地图；进一段对话；
  打一场普通战斗（用到 E、R、T，让护盾掉下来）；原地转一圈
- [ ] F8 结束影子模式，Pause 结束录制；把 `~/.aliceloop/runs/shadow/<时间>/` 和 `~/.aliceloop/recordings/<时间>/` 带回来

## 10. 飞行教学关卡

- [ ] 用新流程建它的地图：照 `clione-v2.toml` 写描述文件（HUD 框、角色框、分段；飞行段写 `move = "fly"`，
  `[follow] take_off = "V"`，用俯仰控制高度）。看 `check.json` 里光晕的时段有没有被自动找成盲段
- [ ] 命令行先试：把光晕的时段写成 `--blind`
- [ ] 配方里把穿环光晕做成识别节点，写进 follow 腿的 `follow.signals`（[follow.md](follow.md) §4.1），实机看丢定位是否解决

## 带回来的东西

- 第 1 步两趟回放的完整输出（最重要，没开游戏就能拿到），其中 camera arm 一行决定 `arm_ratio` 要不要给。
- 第 2 步每一条停止键检查的结果（尤其是"不按也自己停"有没有发生）。
- 第 3 步的校准档案（`%USERPROFILE%\.aliceloop\calibration\aion2.json`）。
- 第 5 步各阶段耗时、`chain.json` 和 `check.json`。
- 第 6 步三种视场下的内点数和定位比例。
- 第 7、8 步每趟的用时、离路线的距离，以及运行目录（`%USERPROFILE%\.aliceloop\runs\follow\时间\`）。
- 第 8b 步：`aliceloop sight` 的日志和存下的帧（两张地图），以及加不加 `sight` 各 3 场的运行目录。
- 第 9 步一场战斗和一次子空间飞行的运行证据目录。

## 出问题时

- **回放报 `has no run.json`**：旧记录，按第 1 步给出参数。
- **回放报定位行没有位姿**：`--live` 没给或选错了文件。
- **腿报 "was written for build …"**：地图重建过，腿里的 `map_build` 是旧的：重新生成腿（`pipeline.py` 的 `follow`
  阶段），或核对盲段和事件后把 `map_build` 改成地图的构建号。
- **建图 `check` 不通过**：地图仍然写出了，看 `check.json` 的 `problems`；先不要调参数，把文件留着。
- **`follow` 走不通**：记录不要删。同一趟的运行目录可以反复 `--replay`，加减 `--blind`、换增益都不用再开游戏。
- **想退回 11-07 的行为**：检出 `dcf866c` 之后对应的提交重新构建即可（变基后哈希会变，按提交说明找
  "split the route at its fights and interactions"），地图和运行记录不受影响。

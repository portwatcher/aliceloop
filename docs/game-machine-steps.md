# 游戏机上接下来要做的事（2026-11-10，2026-11-11 补充）

2026-11-10 的三处改动都只在录像和模拟上验证过，没有在游戏里跑过：建图改为轻量流程（[routemap.md](routemap.md)）、
`follow` 的进度估计改为状态滤波（[follow.md](follow.md) §2）、不开游戏的回放和模拟（[follow.md](follow.md) §7）。
2026-11-11 又加了一处：`follow` 的轨迹改成角色的路，相机臂长从路线和定位里量（[follow.md](follow.md) §8），同样
只在模拟里验证过。下面按顺序做，前三步不用开游戏。做完的勾掉，结果记到对应文档里。

## 0. 更新代码

`dev` 在 2026-11-10 被改写过历史（提交作者统一成了 Harbon），哈希全变了。游戏机上 11-07、11-08 的提交已经在
2026-11-11 接到了新的 `dev` 上；如果这台机器的本地 `dev` 还是改写前的，**不要直接 pull**：

```
git fetch origin
git status                      # 先确认没有未提交、未推送的改动
git reset --hard origin/dev     # 最新提交应是 follow 的角色轨迹（"steer by where the actor is"）或更新的
```

然后重新构建（`go build -o aliceloop.exe ./cmd/aliceloop`）。模型服务的 Python 环境不用动；建图另需
`pip install fast-pytorch-kmeans einops`（多半已经有了），不再需要 SAM 3、hloc 和 COLMAP。

- [ ] 代码更新并重新构建

## 1. 回放 11-07 的两趟 Clione 运行（不开游戏、不占显卡）

这是新的估计方式第一次面对真实的定位数据。旧记录没有 `run.json`，定位行里也没有位姿，所以要给出当时的参数，并用
`--live` 指向那次运行在地图目录里写的实时定位日志：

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
| 开头的 camera arm 一行（2026-11-11） | 玩家的臂长、作者的臂长和两者之比；**把这一行记下来** | 比例远离 1 说明玩家的镜头比作者远或近，改动前的纠偏在这趟运行里会来回摆（[follow.md](follow.md) §8） |
| as recorded 的进度误差 P90 | 一两个地图单位以内（定位自己的噪声约 0.5） | 估计在正常情况下就跟不上定位 |
| as recorded 的视角误差 P90 | 几度以内 | 增益或鼠标推算有问题 |
| one in 7 wrong 的 believed | 0 | 错误定位被采信了 |
| without fixes for 1s、2s 的 worst，以及 at route | 几个单位以内 | 配速推算在那一段不准；看 at route 是不是入水、出水 |
| 最后一句（盲段内的偏差） | 几个单位以内 | 同上 |

- [ ] 两趟运行各回放一次（不带和带 `--blind`），**把完整输出保存下来**
- [ ] 在这两趟的 `timeline.jsonl` 里看 `lateral` 是否以十几秒为周期正负交替、`yaw_des` 是否跟着摆：有就是改动前的
  纠偏在摆（那两趟是按相机位置量偏移的）
- [ ] 飞行教学关卡的运行也回放一次（换成它的地图和参数）

## 2. 用轻量流程重建地图（不开游戏，约 5 分钟）

**不要覆盖现有的 `clione-v2`**（第 4 步要拿它对照）。把示例描述文件复制一份，改名字：

```
copy tools\routemap\examples\clione-v2.toml clione-light.toml
```

把里面的 `name = "clione-v2"` 改成 `name = "clione-light"`，确认 `[video] file` 指向的视频在这台机器上存在，然后：

```
python tools/routemap/pipeline.py clione-light.toml
python tools/routemap/pipeline.py clione-light.toml --status
```

- Colab L4 上是 248 秒（抽帧 20、VGGT 98、特征 32、轨迹 47、定位库 50）。记下这台机器上各阶段的秒数。
- `check` 应当通过：约 94% 的帧能自检定位，盲段两处，在 32:06 和 32:24 附近（入水、出水）。盲段写在
  `%USERPROFILE%\.aliceloop\maps\clione-light\check.json` 的 `blind` 里，第 5 步的 `--blind` 用它。
- 在控制台的地图页打开 `clione-light` 看一眼路线和点云是否合理。

- [ ] 建图完成，各阶段耗时和 `check.json` 记下来

## 3. 视场：先不开 follow，只定位（开游戏，不发输入）

旧地图里你的视场是 74.8°，那是相对旧地图统一的 70.4° 量出来的。轻量地图的视场逐段不同（岸边 64°、水下 70°），所以
74.8° 在岸边大概偏大，按比例换算岸边约 68.5°。站在岸边的路线起点，分别试：

```
aliceloop locate clione-light --window AION2 --hud hud.json --hfov 74.8
aliceloop locate clione-light --window AION2 --hud hud.json --hfov 68.5
```

比较两者的内点数和「已定位」的比例；能下水的话水下也各试一次。哪个高用哪个；如果岸边和水下要的值明显不同，记下来，
这就是「运行时自动估计视场」那条待办要解决的。

- [ ] 岸边和水下各试两个视场，记下内点数

## 4. 实机：旧地图配新的 follow（开游戏，限 48 帧）

把地图和估计两处改动的影响分开，先只换估计。命令和 11-07 一样，多一个 `--keep-frames`：

```
aliceloop follow clione-v2 --window AION2 --from 1883 --swim 1924:1948 --yaw-px 7.2 --pitch-px 13.6 ^
  --hud hud.json --hfov 74.8 --sprint Shift --seconds 240 --keep-frames
```

- 先加 `--hold` 跑一次：只对准视角、不移动，确认方向和增益没问题。
- 对照 11-07：57 秒到达，离路线中位 1.1、最大 3.7 个单位（那是相机离相机路线的距离；现在量的是角色离角色路线，
  数应当更小）。每秒打印的一行里 `±` 后面是进度的不确定度，`pace x` 是学到的配速比例，应当很快稳定在一个值附近；
  `arm` 是把角色放在相机前方多远，开头几秒会变，之后应当稳定。
- 第 1 步回放量出的比例如果离 1 很远（比如 1.8），再加 `--arm-ratio 那个值` 跑一次，对比镜头是否更稳。
- 再跑一次带 `--blind 1925:1928.8 --blind 1944.2:1946.3`，看入水、出水是否更顺。
- 每趟跑完都 `--replay` 一下它的运行目录（新记录有 `run.json`，不用再给参数）。

- [ ] `--hold` 正常
- [ ] 完整前段跑通，用时和离路线的距离记下来；若明显比 11-07 差，**先停在这里**，把运行目录留着

## 5. 实机：轻量地图

```
aliceloop follow clione-light --window AION2 --from 1883 --swim 1924:1948 --yaw-px 7.2 --pitch-px 13.6 ^
  --hud hud.json --hfov 第3步选的值 --sprint Shift --seconds 240 --keep-frames --blind … --blind …
```

`--blind` 取 `clione-light` 的 `check.json` 里的盲段。然后依次试：

- [ ] 默认定位频率，完整前段
- [ ] `--fix-ms 500`，再 `--fix-ms 1000`：定位变少后走线是否保持
- [ ] 上一条没问题的话，游戏不限帧再跑一次：这是状态滤波最大的潜在好处

## 6. 飞行教学关卡

- [ ] 用轻量流程建它的地图：照 `clione-v2.toml` 写描述文件（HUD 框、角色框、分段；飞行段写 `move = "fly"`，
  `[follow] take_off = "V"`，用俯仰控制高度）。看 `check.json` 里光晕的时段有没有被自动找成盲段
- [ ] 命令行先试：把光晕的时段写成 `--blind`
- [ ] 配方里把穿环光晕做成识别节点，写进 follow 腿的 `follow.signals`（[follow.md](follow.md) §4.1），实机看丢定位是否解决

## 带回来的东西

- 第 1 步两趟回放的完整输出（最重要，没开游戏就能拿到），其中 camera arm 一行决定 `arm_ratio` 要不要给。
- 第 2 步各阶段耗时和 `check.json`。
- 第 3 步两个视场下的内点数。
- 第 4、5 步每趟的用时、离路线的距离，以及运行目录（`%USERPROFILE%\.aliceloop\runs\follow\时间\`）。

## 出问题时

- **回放报 `has no run.json`**：旧记录，按第 1 步给出参数。
- **回放报定位行没有位姿**：`--live` 没给或选错了文件。
- **建图 `check` 不通过**：地图仍然写出了，看 `check.json` 的 `problems`；先不要调参数，把文件留着。
- **`follow` 走不通**：记录不要删。同一趟的运行目录可以反复 `--replay`，加减 `--blind`、换增益都不用再开游戏。
- **想退回 11-07 的行为**：检出 `dcf866c` 重新构建即可，地图和运行记录不受影响。

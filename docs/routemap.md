# 从攻略视频到路线地图：`tools/routemap/pipeline.py`

2026-11-10（轻量流程，同日提速到 5 分钟以内）。一份描述文件（TOML）写明地图从哪段视频来、怎么建，一个入口按阶段运行，每个阶段可以单独
重跑，最后输出合格检查和配方里 follow 腿（[follow.md](follow.md) §4.1）要填的参数。地图是视频生成的数据，只存本机
`~/.aliceloop/maps/`，不提交。

2026-11-07 的第一版流程是十个阶段：SAM 3 分割、VGGT-Ω、两遍 COLMAP 重建、子模型合并和整体平差、稠密融合。
2026-11-10 起改为**轻量流程**：相机位姿和深度直接用 VGGT-Ω 的输出，不再做分割、增量重建、平差和合并。原因和
实测对比见 [video-route.md §13.13](video-route.md#1313-轻量地图不做-colmap-和分割)：`follow` 实际只用沿路线的进度、
离路线的偏移和与作者视角的差，全局一致的三维重建既是流程里最重的部分，也是最常失败的部分（入水、出水）。
地图只算运行时用得到的东西：Clione 前段（87 秒视频）整条流程在 Colab L4 上 **248 秒**。

## 1. 从视频到配方的完整步骤

1. **选视频和路段**：一段没有走错、画质清楚的攻略视频；记下要走的这段在原视频里的起止秒数。视频是剪出来的片段时，
   记下片段开头对应原视频第几秒（`video.offset`），各处时间都用原视频的秒数。
2. **写描述文件**：照 `tools/routemap/examples/clione-v2.toml` 写（第 3 节）。人工要定的有：游戏画面判定区域、
   HUD 遮挡框、角色所在的固定框、路段划分和哪些段是游泳。用任意看图工具打开一帧 1920×1080 的截图量像素即可。
3. **运行**：`python tools/routemap/pipeline.py 描述文件.toml`。没完成的阶段依次运行；`--status` 看进度。
4. **看检查结果**：`check` 阶段打印各段的自检定位率、与地图位姿的偏差、视场和盲段，写 `check.json`；不合格时
   流程停下，地图仍然写出，可以在控制台地图页查看，再改描述文件重跑。
5. **配方**：`follow` 阶段写出 `follow.json`，是一串配方节点：路线在事件处切开，事件之间是 `AliceNavigate` 的
   follow 腿，腿之间是事件节点（第 3.1 节）；检查找到的盲段已经填进各条腿。把它们放进配方，占位的事件节点换成
   战斗、交互或等待，鼠标增益用 `aliceloop calibrate` 实测后填上（[follow.md](follow.md) §3）。实机先 `hold` 再完整跑。

## 2. 阶段

| 阶段 | 做什么 | 在哪运行 | 输出（工作目录下） |
| --- | --- | --- | --- |
| `frames` | 按 `video.fps`（默认 5）抽帧，存成最高质量的 JPEG；技能栏、小地图等区域和参考帧不像的帧判为非游戏画面（菜单、读图）；可选再按画面运动稀疏化（`[keyframes]`） | CPU，ffmpeg | `frames/main/`、`frames.csv` |
| `vggt` | VGGT-Ω 按重叠窗口（默认 40 帧，重叠 10 帧）估计每帧的位姿和深度，输入不加遮罩；深度每隔一个像素存 | GPU，约 12 GB | `vggt/win*.npz` |
| `features` | 每帧的 ALIKED 特征点，去掉 HUD 框和角色框里的 | GPU 或 CPU | `features/*.npz` |
| `tracks` | 把窗口串成一个坐标系；每帧与后面 `pair_frames`（6）帧做 LightGlue 匹配，按位姿验证；连成轨迹，求每个特征点的三维位置 | GPU 或 CPU | `lightmap.npz`、`chain.json` |
| `export` | 写地图（路线、分段、事件、坐标系、点云），并把描述文件复制为 `routemap.toml` | CPU | `~/.aliceloop/maps/<name>/` |
| `locdb` | 每帧 AnyLoc 描述子（去掉两种框下的图块），与关键帧的位姿、特征点和三维点一起打包给模型服务 | GPU | 地图的 `loc/` |
| `check` | 合格检查和盲段（第 4 节） | CPU | `check.json`（工作目录和地图目录各一份） |
| `follow` | 配方节点：在事件处切开的 follow 腿（两种框换成画面比例、地图的视场、各腿的游泳段和盲段）和腿之间的事件节点 | CPU | 地图的 `follow.json` |
| `dense`（可选） | `fuse_depth.py`：深度沿位姿融合成稠密点云，只为地图页好看；按名字运行，之后重跑 `export` | CPU | `dense.npz` |

`tracks` 的做法（`lightmap.py`）：

- **串联窗口**：VGGT-Ω 每个窗口有自己的坐标系和尺度。相邻窗口共有 `window_overlap` 帧，同一帧在两个窗口里各有
  位姿和深度：旋转取共有帧的平均，尺度取深度比的中位数，平移取相机中心的中位数。
- **验证匹配**：一对匹配要么互相落在对方的对极线附近（只用位姿，不用深度），要么各自按深度抬升后落在对方附近
  （相机没动的地方没有对极线可言），误差上限 `verify_px`。相对场景运动的东西（鱼、水面倒影）和多数错误匹配由此去掉。
  深度在边缘和细物体上不可靠，只靠深度验证会丢掉水下和洞穴里一半以上的点。
- **连成轨迹**：验证过的匹配按时间间隔从小到大合并；会让一条轨迹在同一帧里有两个特征点的合并被拒绝。少量沿对极线
  的错误匹配否则会把不同的点串成巨型轨迹。
- **三维位置**：每个特征点的位置由它所在轨迹中、前后 `point_frames`（5）帧以内的特征点的视线三角化得到；视线夹角不足
  （相机站着不动或只转不走）时改用这些点的深度抬升的平均。位姿没有经过平差，相隔几秒的两帧对同一个点的位置差几个像素，
  而运行时一帧画面是和相邻的几个关键帧一起匹配的，所以要的是「在自己附近一致」的位置。离其余点给出的位置的投影超过
  `point_px` 的特征点离开轨迹。

其他说明：

- **何时重跑**：`work/state.json` 记录每个阶段用的描述内容摘要；某阶段读的字段或它依赖的阶段变了就判为过期，
  只重跑受影响的阶段。例如改 `reconstruction.verify_px` 从 `tracks` 起重跑，不重跑 `vggt` 和 `features`；
  只改 `[check]` 只重跑检查和 `follow`。`--from 阶段` 强制从某阶段起重跑。
- **在别处跑 GPU 阶段**：`vggt` 显存要求最高，可以在云 GPU（Colab L4）上跑同一个入口，或把 `vggt/` 拷进工作目录后
  用 `--mark vggt` 记为完成。VGGT-Ω 的权重在 Hugging Face 上要先申请访问（`facebook/VGGT-Omega`）。
- **日志**：每个阶段的输出在 `work/logs/<阶段>.log`，结果数字在 `state.json`。
- **环境**：Python 3.11+；`frames` 要 ffmpeg、opencv-python；`vggt` 要 torch 和 VGGT-Omega；`features`、`tracks` 要
  torch 和 LightGlue；`locdb` 的 AnyLoc 首次经 `torch.hub` 下载约 4.5 GB，另需 `fast-pytorch-kmeans` 和 `einops`；
  `dense` 要 Pillow。不再需要 SAM 3、hloc、pycolmap（模型服务运行时仍用 pycolmap）。
- **耗时**（Clione 前段，87 秒视频，默认设置下 273 帧，Colab L4，2026-11-10）：共 248 秒。`frames` 20 秒，`vggt` 98 秒
  （其中加载模型 20 秒，9 个窗口各 8.3 秒），`features` 32 秒，`tracks` 47 秒（1,617 对匹配），`locdb` 50 秒，其余 2 秒。
  同一段视频按 10 fps 每帧都用、每帧配后面 25 帧时约 16 分钟，定位结果没有更好
  （[video-route.md §13.13](video-route.md#1313-轻量地图不做-colmap-和分割)）。5070 Ti 上没有测。
- **帧要在同一台机器上抽**：同一条 ffmpeg 命令在不同版本的 ffmpeg 上抽出的帧可能差不到一帧的时间，`vggt` 和 `features`
  必须用同一批帧文件；从别处拷 `vggt/` 时连 `frames/` 一起拷。

## 3. 描述文件

```toml
name = "clione-v2"             # 地图目录名
title = "Clione 前段"
source = "Hyperion 教学视频 31:23–32:50"
# work = "..."                 # 工作目录，默认 ~/.aliceloop/routemap/<name>

[video]
file = "片段.mkv"               # 相对描述文件的路径或绝对路径
offset = 1850.0                # 文件开头是原视频第几秒
start = 1883.0                 # 路段起止（原视频秒）
end = 1975.0
# fps = 5                      # 每秒取几帧，默认 5

[gameplay]                     # 只有游戏画面才有的 HUD 区域；与参考帧边缘相似度超过 min 才算游戏画面
reference = 1923.5
regions = [{ name = "skillbar", box = [530, 960, 790, 120], min = 0.4 }]

[masks]
hud = [[0, 0, 380, 50]]        # 遮挡框 [x, y, 宽, 高]，视频像素
actor = [[800, 255, 245, 560]] # 第三人称镜头下角色所在的固定框（连同名牌、武器）

[[segments]]                   # 按时间顺序、不重叠；move = "swim" 的段落 follow 时用俯仰控制深度
label = "岸边"
from = 1883
to = 1924
```

`[masks]` 只有这两种框。第一版的 `character`、`carried`、`nameplate`、`swim_arc`（SAM 3 逐帧分割）已取消，写了会报错。
角色框怎么定：Clione 的框取自第一版流程的逐帧分割结果，它包含了分割出的角色区域的 95%，占画面 6.6%；新游戏打开几帧
截图，框住角色常在的位置即可。框里的特征点建图和运行时都不用，AnyLoc 检索也不看框里的图块。

### 3.1 事件：打怪、机关、等待

路线上要停下来做别的事的地方写成事件。跟随不处理它们：路线在事件处切成几段，每段是一条 follow 腿，事件是两条腿之间
的配方节点，比如战斗模块、交互、等待机关打开。这样每段都是普通节点，出问题时能看出卡在哪一段。

```toml
[follow]
prefix = "Clione"              # 生成的节点名前缀，默认取地图名

[[events]]
kind = "combat"                # combat 战斗、interact 交互、wait 等待
at = 1935.0                    # 原视频秒：前一条腿走到这里结束，下一条腿从这里开始
label = "水下鱼群"
note = "交给战斗模块"           # 可选
# node = "Clione.FishFight"    # 可选：配方里已有的节点；不写则生成占位节点 Clione.Combat1
```

- 事件按时间排列，在路段起止之间。导出时放到最近的路线帧上，地图页"事件"一栏列出，3D 视图里是立在路线上的标记，
  点一下跳到那里。
- `follow.json` 的节点：`Clione.Leg1`（起点 → 第一个事件）→ 事件节点 → `Clione.Leg2` → …… → 最后一条腿到终点。
  占位事件节点是什么也不做、直接接下一条腿的 `DoNothing`；换成实际节点时，它的 `next` 要接回下一条腿。
- 事件结束时角色在哪里都可以：下一条腿开头离路线超过 `max_offset` 但在 `follow.approach_max_units`（默认 40）以内时，
  先走回路线再跟随（[follow.md](follow.md) §2）。
- 路上没预料到的怪不在事件里，用 follow 腿的 `reflexes` 接管（[follow.md](follow.md) §4.1）。

### 3.2 可选段落和默认值

- `[keyframes]`：`min_shift` 0（大于 0 时，只有画面相对上一个关键帧移动了画面宽度的这个比例才留作关键帧，作者站着
  不动的时间里只留少量帧；实测 0.02 与默认效果相当、只省十几秒，0.04 配 80 帧窗口时地图不成立）、`max_gap_s` 2
  （开启后最长隔多久也留一帧）。
- `[reconstruction]`：`keypoints` 4096、`resize_max` 1920、`pair_frames` 6（每帧与后面几帧匹配）、`point_frames` 5
  （三角化用前后几帧，不大于 `pair_frames`）、`window` 40、`window_overlap` 10（VGGT-Ω 的窗口；窗口越短每帧越便宜，
  跨越岸边和水下的长窗口估出的位姿彼此对不上）、`conf_quantile` 0.25（每帧深度置信度最低的这一份不用）、
  `max_depth_gradient` 0.06（对数深度每像素的变化超过它算深度不连续）、`verify_px` 32、`point_px` 24（两者按 1920 宽的
  画面计，随画面宽度缩放）。
- `[locdb]`：`pose_max_error_px` 16（按 1920 宽计）。按深度和未平差位姿得到的点重投影有几个像素的误差，定位求位姿时的
  容许误差是第一版（8）的两倍；它写进 `loc/locdb.json`，模型服务读它，旧地图没有这一项时仍按 8。
- `[dense]`：原样传给 `fuse_depth.fuse` 的选项。
- `[export]`：`notes`、`level`。
- `[check]`：第 4 节。

第一版的 `reconstruction.hfov`、`pair_seconds`、`max_pair_rotation_deviation`、`merge_*` 和 `check.min_registered`、
`max_components`、`max_reprojection_px` 已取消，写了会报错。

## 4. 合格检查和盲段（`[check]`）

没有 COLMAP 的注册率和重投影误差可看了。检查问的是运行时会问的问题：**地图里每一帧，只凭地图其余部分对它的特征点
的说法（每个点的位置都去掉这一帧自己的视线后重算），能不能定位回它在地图里的位置。**

| 检查 | 默认 | 为什么 |
| --- | --- | --- |
| 全部帧的自检定位率 `min_located`（内点不少于 `located_inliers` 100） | 90% | 地图自己都定位不回去的帧，实机画面也定位不上 |
| 最长盲段 `max_blind_s` | 4 秒 | 连续定位不上的路段靠推算通过，太长就推不准 |
| 单帧最大转角 `max_jump_deg` | 30° | 0.1 秒转过 30° 以上是翻转的错误位姿 |
| 相邻窗口的衔接 `max_link_rotation_deg`、`max_link_scale_spread` | 6°、0.3 | 共有帧上两个窗口的旋转或深度比对不上，坐标系接歪了 |
| 特征点少于 `min_locdb_keypoints`（50）的关键帧 | 不超过 5% | 这些帧运行时匹配不上 |

**盲段**：连续 3 帧以上自检定位不上的路段（中间夹一帧能定位的不算断开），前后各留 0.2 秒，写进 `check.json` 的
`blind`，`follow` 阶段把它们填进各条腿的 `follow.blind`。运行时在盲段里不采信定位结果，按作者的视角和配速推进
（[follow.md](follow.md) §2）。Clione 前段找到的盲段正是入水和出水，与 2026-11-05、07 实机丢定位的位置一致。

检查表每段一行：帧数、能定位的帧数和比例、内点中位数、定位出的位置与地图位姿的偏差（占路线长度）、视角偏差、最大转角、
视场。不合格时流程停下，报告和地图仍然写出。

## 5. 验证状态（2026-11-10）

- **单元测试**：描述文件、阶段过期判断、配对、事件切段；关键帧选择；轻量地图的几何在合成场景上的测试（窗口串联、
  抬升和投影、对极验证、轨迹不容两个同帧特征点、三角化与深度兜底、去掉不属于轨迹的点）；导出的坐标系和定位库；盲段检测。
  `python -m unittest discover -s tools/routemap -p "test_*.py"`（需要 numpy、opencv-python、Pillow）。
- **离线对比**（本机，[video-route.md §13.13](video-route.md#1313-轻量地图不做-colmap-和分割)）：同一批地图特征点和同一批
  匹配，只换三维点的来源，视频 1 的 626 帧在轻量地图里的定位率和轨迹抖动与 COLMAP 地图持平。
- **端到端**（Colab L4，同上一节）：全部阶段（含 `vggt`）用这个入口从视频 2 跑通，默认设置下 248 秒，合格检查通过
  （94% 的帧能自检定位，盲段两处：入水和出水）；视频 1 的帧经模型服务的代码定位，与 10 fps 的地图和第一版的 COLMAP
  地图持平。
- **还没做**：在 5070 Ti 上跑一遍并计时；用轻量地图在游戏里跑 `follow`；玩家录像在轻量地图里的定位
  （第一版地图上的结果见 13.10、13.11）；第二段视频或第二个副本；`dense` 阶段改写后没有在真实数据上跑过。
- **角色轨迹**（`loc/characters.json`，`AliceNavigate` 的 `camera3d` 航点腿用）：不再靠逐帧分割，`export` 阶段取角色框
  内侧一半区域的深度抬升的中位位置。只在本机的前 130 帧上试过数量级，没有和分割得到的轨迹逐帧比较；`follow` 不用它。

# 从攻略视频到路线地图：`tools/routemap/pipeline.py`

2026-11-07。把 [video-route.md](video-route.md) 第 4 节和 13.8–13.11 的实验做法整理成固定流程：一份描述文件
（TOML）写明地图从哪段视频来、怎么建，一个入口按阶段运行，每个阶段可以单独重跑，最后输出合格检查和配方里 follow 腿
（[follow.md](follow.md) §4.1）要填的参数。地图是视频生成的数据，只存本机 `~/.aliceloop/maps/`，不提交。

## 1. 从视频到配方的完整步骤

1. **选视频和路段**：一段没有走错、画质清楚的攻略视频；记下要走的这段在原视频里的起止秒数。视频是剪出来的片段时，
   记下片段开头对应原视频第几秒（`video.offset`），各处时间都用原视频的秒数。
2. **写描述文件**：照 `tools/routemap/examples/clione-v2.toml` 写（第 3 节）。人工要定的有：游戏画面判定区域、
   HUD 遮挡框、路段划分和哪些段是游泳。用任意看图工具打开一帧 1920×1080 的截图量像素即可。
3. **运行**：`python tools/routemap/pipeline.py 描述文件.toml`。没完成的阶段依次运行；`--status` 看进度。
4. **看检查结果**：最后的 `check` 阶段打印各段的入图比例、最大单帧转角、重投影误差，写 `check.json`；不合格时
   流程停下，地图仍然写出，可以在控制台地图页查看是哪一段的问题，再改描述文件重跑。
5. **配方**：`follow` 阶段写出 `follow.json`，是一串配方节点：路线在事件处切开，事件之间是 `AliceNavigate` 的
   follow 腿，腿之间是事件节点（第 3.1 节）。把它们放进配方，占位的事件节点换成战斗、交互或等待，鼠标增益用
   `aliceloop calibrate` 实测后填上（[follow.md](follow.md) §3）。实机先 `hold` 再完整跑。

## 2. 阶段

| 阶段 | 做什么 | 在哪运行 | 输出（工作目录下） |
| --- | --- | --- | --- |
| `frames` | 按 `video.fps` 抽帧；技能栏、小地图等区域和参考帧不像的帧判为非游戏画面（菜单、读图） | CPU，ffmpeg | `frames/main/`、`frames.csv` |
| `masks` | 每帧的保留遮罩：HUD 框、SAM 3 找到的角色和携带物，可选头顶名牌和游泳弧 | GPU，SAM 3 | `masks/main/`、`masks.json` |
| `vggt` | VGGT-Ω 按重叠窗口估计位姿和深度 | GPU，约 20 GB | `vggt/win*.npz` |
| `sfm` | ALIKED + LightGlue（遮罩外），第一遍重建定视场；去掉和 VGGT-Ω 相对旋转不一致的配对（水面倒影），固定视场第二遍 | GPU + CPU | `sfm/pass1`、`sfm/pass2` |
| `merge` | 用跨断点的 VGGT-Ω 窗口把第二遍的多个模型接成一个，旋转对不上的子模型（倒影造成的错误几何）排除；重新三角化并整体平差 | CPU | `sfm/model`、`analysis.json` |
| `dense` | `fuse_depth.py`：深度沿位姿融合成稠密点云 | CPU | `dense.npz` |
| `export` | `export_map.py`：写地图（路线、分段、坐标系、点云），并把描述文件复制为 `routemap.toml` | CPU | `~/.aliceloop/maps/<name>/` |
| `locdb` | 有三维点的特征点和每帧 AnyLoc 描述子（去掉遮罩下的图块），`build_locdb.py` 打包给模型服务 | GPU | 地图的 `loc/` |
| `check` | 合格检查（第 4 节） | CPU | `check.json`（工作目录和地图目录各一份） |
| `follow` | 配方节点：在事件处切开的 follow 腿（HUD 框换成画面比例、地图的视场、各腿的游泳段）和腿之间的事件节点 | CPU | 地图的 `follow.json` |

- **何时重跑**：`work/state.json` 记录每个阶段用的描述内容摘要；某阶段读的字段或它依赖的阶段变了就判为过期，
  只重跑受影响的阶段。例如改 `reconstruction.pair_seconds` 从 `sfm` 起重跑，不重跑昂贵的 `vggt`；
  只改 `[check]` 只重跑检查。`--from 阶段` 强制从某阶段起重跑。
- **在别处跑 GPU 阶段**：SAM 3 和 VGGT-Ω 显存要求高，可以在云 GPU（Colab L4）上跑同一个入口，或把 `masks/`、`vggt/`
  拷进工作目录后用 `--mark masks`、`--mark vggt` 记为完成。两个模型的权重在 Hugging Face 上要先申请访问
  （`facebook/sam3`、`facebook/VGGT-Omega`）。
- **日志**：每个阶段的输出在 `work/logs/<阶段>.log`，结果数字在 `state.json`。
- **环境**：Python 3.11+；`frames` 要 ffmpeg；GPU 阶段要 torch、hloc、LightGlue、pycolmap、h5py、opencv-python，
  `masks` 另要 SAM 3，`vggt` 另要 VGGT-Omega，`locdb` 的 AnyLoc 首次经 `torch.hub` 下载约 4.5 GB。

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
fps = 10

[gameplay]                     # 只有游戏画面才有的 HUD 区域；与参考帧边缘相似度超过 min 才算游戏画面
reference = 1923.5
regions = [{ name = "skillbar", box = [530, 960, 790, 120], min = 0.4 }]

[masks]
hud = [[0, 0, 380, 50]]        # 遮挡框 [x, y, 宽, 高]，视频像素
character = "person"           # SAM 3 找角色的文字提示
carried = ["bow"]              # 角色携带物
nameplate = true               # 头顶红色血条和名字
swim_arc = true                # 角色旁的紫色游泳/氧气弧

[[segments]]                   # 按时间顺序、不重叠；move = "swim" 的段落 follow 时用俯仰控制深度
label = "岸边"
from = 1883
to = 1924
```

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

可选段落和默认值：`[reconstruction]`（`keypoints` 4096、`resize_max` 1920、`pair_seconds` 2.5、`pair_frames` 10、
`hfov` 0 即第一遍估计、`max_pair_rotation_deviation` 10°、`window` 80、`window_overlap` 20、`merge_min_shared` 5、
`merge_max_rotation_residual` 20°）、`[dense]`（原样传给 `fuse_depth.py` 的参数）、`[export]`（`notes`、`level`）、
`[check]`（第 4 节）。

## 4. 合格标准（`[check]`）

| 检查 | 默认 | 为什么 |
| --- | --- | --- |
| 每段游戏画面帧入图比例 `min_registered` | 90% | 不在地图里的路段运行时定位不到 |
| 单帧最大转角 `max_jump_deg` | 30° | 0.1 秒转过 30° 以上是翻转的错误几何（13.9 出水段） |
| 没接上的子模型 `max_components` | 1（全部接上） | 断开的部分和主图不在一个坐标系 |
| 重投影误差 `max_reprojection_px` | 1.5 px | 13.9 合并后是 1.13 px |
| 特征点少于 `min_locdb_keypoints`（50）的关键帧 | 不超过 5% | 这些帧运行时匹配不上 |

地图页可以看这些问题出在哪里；玩家录像能否注册进地图（13.10）目前仍用实验脚本检查。

## 5. 验证状态（2026-11-07）

- `frames` 用 Clione 视频重跑：920 帧中 547 帧判为游戏画面（实验时 545 帧）。
- 描述文件、阶段过期判断、配对、游泳段的逻辑有单元测试：
  `python -m unittest discover -s tools/routemap -p "test_*.py"`。
- 其余阶段是 13.9 实验脚本（Colab 上跑通、产出现在用的 `clione-v2`）按描述文件参数化的版本，**还没有用这个入口
  从头重建一次**：需要显卡空闲，以及 SAM 3、VGGT-Ω 的访问权限。
- 事件的切段、事件在地图上的位置有单元测试；地图页的事件栏和标记在浏览器里看过（测试地图，点击跳转正确）。
- 还没纳入：其他视频注册进地图作对照（13.10 的玩家录像、13.9 的视频 1）、角色轨迹（`character_route.py`，航点式腿用）、
  深度比较定位。

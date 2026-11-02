# Jev-like 决策模型调查（2026-11-02）

本记录整理 AliceLoop 的游戏理解与快速决策模型候选，调查日期为
**2026-11-02（日本时间）**。它是选型调查，不是接入完成报告，也不是游戏实测结果。
价格、供应商、别名和排行榜都会变化；复测时应记录实际响应的模型版本。

## 1. 范围与结论

这里的模型是 **Jev-like / System One 决策模型**：输入当前状态、规则、
可选截图和固定候选项，返回选择及候选概率；也可以回答是非问题或等级评分。
普通低延迟聊天模型通过工具调用选一个动作，属于另一个对照组，不能因为名字中有
Flash、Mini 或 Haiku 就算进本调查的决策模型候选。

用户计划把游戏运行在另一台电脑上，RTX 5070 Ti 所在电脑专门推理。
因此本地部署按该卡的 **16GB 独立显存**评估，不扣除游戏显存，但仍需预留
操作系统、视觉编码、缓存和临时计算内存。两机截图传输与动作执行的完整链路尚未验证。

当前建议：

- **付费 API 首轮**：Liquid d1.1、d1-ultra、Jev 1.14；同时保留
  GPT-6 Luna Decisions 和 Perplexity Decider V1.2 作对照。
- **5070 Ti 本地首轮**：优先尝试 d3-flash 的 GGUF Q8，再比较
  Decider Flash v1.2 的 BF16 和 d3-mini 的 BF16；Q4 是显存不足时的备选。
  这是根据已发布文件、运行支持和显存预算作出的推荐，尚未在这张卡上实测。
- **视觉能力上限对照**：WeMM-JEV-27B、d3-turbo 等大模型值得测，但不能把
  大显存机器上的成绩与速度直接套到 16GB 量化部署上。
- **尚无游戏胜者**：目前不能根据通用文字或视觉榜断言哪个模型最懂目标游戏。
  概率也需要在游戏样本上验证；高置信度不保证某一次动作正确。

## 2. 榜单分别回答什么问题

| 榜单 | 用途 | 本次调查的限制 |
|---|---|---|
| [Jev Decision Index](https://huggingface.co/spaces/multimodalart/jev-decision-index) | 决策模型综合入口 | 分数需要注明赛道、版本和统计口径 |
| [Decision Index 文字榜](https://huggingface.co/datasets/multimodalart/decision-index-leaderboard) | 文字、规则、结构化状态决策 | 不是截图理解榜 |
| [Decision Index 视觉榜](https://huggingface.co/datasets/multimodalart/decision-index-vision-leaderboard) | 图片条件下的决策能力 | 当前快照未收录 Jev 1.14、GPT-6 Luna Decisions |
| [System One Bench](https://systemonebench.dev/#vision) | 包含付费 API 的文字与视觉评测、费用、延迟 | 社区评测；视觉任务范围有限，各轮运行日期不同 |
| [Artificial Analysis Decision Index](https://artificialanalysis.ai/evaluations/artificial-analysis-decision-index) | API 模型的分类、工具选择、知识、推理与成本速度 | 当前综合指数主要是文字任务，不是视觉榜 |
| [Decision Bench](https://decisionbench.ai/) | 有来源与答案的实际业务决策、准确率、速度、成本 | 需要检查具体任务覆盖，不能替代游戏评测 |
| [OpenRouter Decisions 排行榜](https://openrouter.ai/rankings/decisions) | 平台请求量和使用热度 | **不是能力排行榜** |

Decision Index 文字榜本次使用 **0.4.1、2026-10-29 生成的快照**，共 248 项。
Full Score 由 60% 私有同技能测试和 40% 私有新领域测试组成，公开套件单独列示；
该指数不是简单的正确率。榜单按其规则把分差很小的模型归为同一档，不能只凭显示顺序
认定邻近模型存在显著差距。视觉快照有 62 项，Full、Public 等字段也要分别比较。

开源或闭源是发布方式，不保证能力顺序。部分开放权重模型继承了大基础模型的能力，
也采用针对决策的训练、重复读取或选项顺序平均。榜单成绩应与这些运行设置一起理解。
例如 [KnowLine 披露](https://huggingface.co/PelaAI/KnowLine-31B-Gen1#disclosures)
约 33% 的训练数据围绕公开评测的任务格式构造；这不能据以断言其测试数据泄漏，
也不能直接推出它对游戏的泛化表现。

## 3. Decision Index 快照

### 3.1 文字决策：开放权重头部与 Jev

| 模型 | Full Score | 相比 Jev 1.14 的指数分差 |
|---|---:|---:|
| KnowLine 31B Gen1 | 71.86 | +11.62 |
| Fastino GLiDE 1.2 | 71.52 | +11.28 |
| Sieve 31B v3 | 71.10 | +10.86 |
| Turion Jev 31B | 70.47 | +10.23 |
| d3-ultra，27B | 70.18 | +9.94 |
| **Jev 1.14** | **60.24** | 基准 |

来源：[文字榜快照](https://huggingface.co/datasets/multimodalart/decision-index-leaderboard)。
这些分差是该评测的指数差，不是“游戏准确率提高了多少百分比”。
GLiDE 使用 [Fastino Community License](https://huggingface.co/fastino/GLiDE#license)，
因此本表用“开放权重”，不把所有条目统称为 Apache/MIT 类开源模型。

### 3.2 视觉决策：头部及本地候选

| 快照位置 | 模型 | Full Score |
|---:|---|---:|
| 1 | WeMM-JEV-27B | 73.81 |
| 2 | RBDash-Decision v0.2 | 73.30 |
| 3 | d3-turbo v1.1，27B | 72.46 |
| 4 | Amos 1 Large，27B | 72.40 |
| 5 | AutoTrust-JEV-27B v1.1 | 71.89 |
| 6 | Perplexity Decider V1.2，27B | 71.72 |
| 8 | Fastino GLiDE 1.2 | 71.46 |
| 12 | d3-ultra，27B | 70.59 |
| 20 | d3-flash，9B | 66.89 |
| 22 | Perplexity Decider Flash v1.2，4B | 66.02 |
| 29 | d3-mini，4B | 63.16 |

来源：[视觉榜快照](https://huggingface.co/datasets/multimodalart/decision-index-vision-leaderboard)。
Jev 1.14 与 GPT-6 Luna Decisions 在这个快照里**没有视觉分数和名次**。
Jev 的文字分数 60.24 不能与 d3-flash 的视觉分数 66.89 比较。
模型名里包含 JEV 的独立开放权重模型也不等于 TypeSafe 的 Jev。

## 4. 付费 API：视觉、价格和速度

下面的 Vision Index 来自另一个评测 **System One Bench**，不是上一节的指数。
其视觉指数是五组各 200 项测试的平均准确率，覆盖图片文字情感判断（英语和阿拉伯语）、
宠物识别、视觉是非问答和计数；另有 Box 测试，但不计入该视觉指数。
这些任务不包含完整游戏操作。

结果固定到仓库提交
[`54b313c83509de772ee0624f5c790c4a19b3a714`](https://github.com/alilibx/system-one-bench/tree/54b313c83509de772ee0624f5c790c4a19b3a714)。
数据来源是该提交的
[results_vision.json](https://github.com/alilibx/system-one-bench/blob/54b313c83509de772ee0624f5c790c4a19b3a714/results_vision.json)
和 [meta.json](https://github.com/alilibx/system-one-bench/blob/54b313c83509de772ee0624f5c790c4a19b3a714/site/meta.json)。

| 模型 | OpenRouter ID | Vision Index | 输入美元/百万 tokens | 视觉 P50 | 视觉 P95 | 模型元数据日期 |
|---|---|---:|---:|---:|---:|---|
| Liquid d1.1 | `liquid/d1.1` | 85.8 | 0.020 | 无可比数据 | — | 2026-10-30 |
| Liquid d1-ultra | `liquid/d1-ultra` | 85.6 | 0.042 | 183.1ms | 351.6ms | 2026-10-25 |
| Jev 1.14 | `typesafe/jev-1.14` | 85.1 | 0.042 | 182.6ms | 306.5ms | 2026-10-15 |
| Perplexity Decider V1.2 | `perplexity/pplx-decider-v1.2` | 83.8 | 0.020 | 225.9ms | 541.9ms | 2026-10-25 |
| GPT-6 Luna Decisions | `openai/gpt-6-luna-decisions` | 81.6 | 0.100 | 220.7ms | 582.6ms | 2026-10-07 |

日期列直接取自模型元数据的 `run` 字段，并不总是视觉测试日期。
例如 Luna 在 10 月 7 日加入，README 标注包含 Luna 的首批视觉测试在 10 月 15 日运行。

价格于本次调查时通过
[OpenRouter 决策模型目录 API](https://openrouter.ai/api/v1/models?output_modalities=decisions)
核对，表中五个模型的输出费用均为 0。价格不是每张截图的固定费用：各供应商的图片
token 计算方法不同，也可能有缓存、长上下文或其他计费条件；应记录实际 usage/cost。

速度表包含 API 和图片传输耗时，评测使用多请求并发。不同日期、线路、模型版本和
运行设置影响结果；这些数字既不是日本本地线路实测，也不是 AliceLoop 的完整动作耗时。
P50 是中位数，P95 是约 95% 请求完成的时间。
Jev 的视觉延迟汇总还包含额外 Box 请求；不能把各行理解成完全相同的测速工作负载。
Luna 的该轮视觉结果有两项持续网关错误，按评测规则计错。

### 4.1 d1.1 的可用性、发布时间与延迟空缺

- [OpenRouter 模型页](https://openrouter.ai/liquid/d1.1)标注发布日期为
  **2026-10-27**；平台端点创建时间为 `2026-10-27T20:02:05Z`，对应日本时间
  10 月 28 日 05:02:05。模型发布日期与平台记录创建时间不能混为同一事件。
- 本次核对的供应商是 Liquid，端点版本为 `liquid/d1.1-20261027`，支持文字和图片，
  上下文 65,536 tokens，走 `POST https://openrouter.ai/api/alpha/decisions`。
- [端点 API](https://openrouter.ai/api/v1/models/liquid/d1.1/endpoints)有服务记录，
  但查询时 `latency_last_30m` 为 `null`；System One Bench 的 `latency_ms` 也为 `null`。
  因此目前没有本记录可采用的可靠 d1.1 延迟数字；不能套用 d1 或 d1-ultra 的延迟。
- 本次只核对公开目录和端点，没有发送付费推理请求。

### 4.2 Jev 与 Luna 的接口和版本

- TypeSafe 官方文档确认 **Jev 1.14 从 2026-10-14 可用**，原厂完整 ID 为
  `jev-1.14.0`；OpenRouter 使用 `typesafe/jev-1.14`。
  [模型与别名说明](https://docs.typesafe.ai/models)
- OpenAI 原厂通过 `POST /v1/decisions`、模型 `gpt-6-luna` 返回结构化决策；
  OpenRouter 则使用 `openai/gpt-6-luna-decisions` 与自己的 alpha Decisions 接口。
  [OpenAI Decisions](https://developers.openai.com/api/docs/guides/decisions)、
  [OpenRouter 模型页](https://openrouter.ai/openai/gpt-6-luna-decisions)
- 应固定版本并记录实际响应，不把普通 Luna Chat/Responses 的成绩、输出价格或
  推理设置当成 Decisions 模式的数据。

### 4.3 为什么开放权重头部不一定在 OpenRouter

本次决策模型目录未找到 KnowLine、GLiDE、Sieve、Turion 或 d3 系列。
开放权重、排行榜成绩和供应商在线服务是三个独立事实：上架还需要托管、计费、
协议兼容和平台接入。OpenRouter 文档说明，Decisions 端点通过自动测试后仍需
工作人员手动开放。[供应商接入说明](https://openrouter.ai/docs/guides/providers/integration)

各模型没有上架的具体原因未公开，不能据此推断模型差、需求低或处于审核中。
GLiDE 另有原厂 API；不在 OpenRouter 不等于没有任何付费调用渠道。
是否可用、收费和接口版本仍需按原厂页面复核。
[GLiDE 原厂调用说明](https://huggingface.co/fastino/GLiDE)

## 5. RTX 5070 Ti 本地部署

### 5.1 16GB 首轮候选

| 模型 | 建议方式 | 文件/权重预算与判断 |
|---|---|---|
| d3-flash，9B | 优先 GGUF Q8，必要时 Q4 | Q8 8.87GiB，BF16 视觉模块约 0.86GiB，合计约 9.73GiB；Q4 加该视觉模块约 7.01GiB，尚需运行内存 |
| Decider Flash v1.2，4B | 作者原生运行时 BF16 | 作者要求约 9GiB BF16 权重加工作内存；单图、短上下文预计可行 |
| d3-mini，4B | 原生 AutoModel BF16，单请求 | 作者混合工作负载的 AutoModel 峰值 14.8GiB；Engine 模式可更高，应限制图片、上下文与并发 |

文件大小不等于峰值显存。上述判断未在用户的 5070 Ti 上验证，也没有本地延迟数据。

来源与运行注意事项：

- [ggml-org/d3-flash GGUF](https://huggingface.co/ggml-org/vllm-d3-flash-GGUF)
  提供模型与视觉模块；[llama.cpp 的 d3 支持已合并](https://github.com/ggml-org/llama.cpp/pull/30383)。
  应使用支持该模型的版本，通过 `/v1/systemone` 调用，验证图片确实进入决策。
  量化后的概率、准确率和置信度门槛不能直接沿用 BF16 榜单。
- [Decider Flash 原版](https://huggingface.co/perplexity-ai/pplx-decider-flash-v1.2)
  推荐先用作者的 `pplx_decider`，建立原精度基线。
  [作者 GGUF](https://huggingface.co/perplexity-ai/pplx-decider-flash-gguf-v1.2)
  另有约 5.16GB Q8 文件和 672MB 视觉模块，但模型卡明确要求 protocol v3；
  通用 `llama-server` 的旧协议不等价，不能仅因提供 GGUF 就视为接入完成。
- [d3-mini](https://huggingface.co/vllm-sr/d3-mini)支持文字、图片、视频和候选概率。
  作者的单图速度在大型 AMD GPU 上测得，不作为 5070 Ti 的承诺。

### 5.2 27B/31B 头部的边界

| 模型 | 已核对的发布情况 | 对 16GB 的结论 |
|---|---|---|
| KnowLine 31B Gen1 | 原版约 63GB；第三方 GGUF Q4 约 17.9–18.8GB，Q3_K_S 约 13.9GB | 原精度放不下；Q3 或 CPU 卸载可作实验，图片和决策语义需另验 |
| GLiDE 1.2 | BF16 52.2GB，作者未验证量化版本 | 没有本次已确认的 16GB 原生部署方案 |
| Sieve 31B v3 | BF16 权重 58.3GiB；有第三方约 13.9GB Q3 GGUF | 需保留双向注意力、选项读取和校准设置；主要发布接口为文字/JSON |
| Turion Jev 31B | 官方测试为 96GB GPU 上 FP8；第三方有约 13.9GB Q3 GGUF | FP8 仍放不下；低比特转换的决策和视觉支持尚未验证 |
| d3-ultra，27B | BF16 52.2GB；作者 NVFP4 17.2GB、INT4 17.6GB | 作者包不能完整加载后留出 16GB 运行余量 |
| d3-turbo，27B | BF16 52.2GB；FP8 31.9GB；NVFP4 17.2GB；INT4 16.6GB | INT4 权重已约 15.49GiB，余量很少；未找到已验证的 16GB 截图完整 GPU 方案 |

来源：
[KnowLine](https://huggingface.co/PelaAI/KnowLine-31B-Gen1)、
[KnowLine GGUF](https://huggingface.co/mradermacher/KnowLine-31B-Gen1-GGUF)、
[GLiDE](https://huggingface.co/fastino/GLiDE)、
[Sieve](https://huggingface.co/sthanika-ai/Sieve-31B-v3)、
[Sieve GGUF](https://huggingface.co/mradermacher/Sieve-31B-v3-GGUF)、
[Turion](https://huggingface.co/turion-ai/turion-jev-31b)、
[Turion GGUF](https://huggingface.co/mradermacher/turion-jev-31b-GGUF)、
[d3-ultra NVFP4](https://huggingface.co/vllm-sr/d3-ultra-NVFP4)、
[d3-ultra INT4](https://huggingface.co/vllm-sr/d3-ultra-INT4)、
[d3-turbo NVFP4](https://huggingface.co/vllm-sr/d3-turbo-NVFP4)、
[d3-turbo INT4](https://huggingface.co/vllm-sr/d3-turbo-INT4)。

第三方 [d3-ultra W4A16 GPTQ](https://huggingface.co/evanrodgers/d3-ultra-W4A16-GPTQ)
报告加载后 14.96GiB、225-token 请求峰值 15.41GiB。这是其他硬件上的短请求，
尚不证明 16GB 卡能稳定处理游戏截图。作者 d3-turbo NVFP4 的一次测量则加载后
约 19.9GiB，公开视觉套件峰值约 26.2GiB。低比特名称不保证实际包足够小。
需要使用配套量化加载器；普通 Transformers 加载可能还原为 BF16。

文字榜曾报告 GLiDE 约 93ms、Turion 144ms、d3-ultra 201ms、KnowLine 204ms、
Sieve 232ms 的请求中位延迟。这些是榜单运行配置的测量，不是 5070 Ti 截图延迟；
精度、重复读取和选项平均也不同。量化有时只省内存，不能据此承诺更快。

### 5.3 d3-turbo 与 d3-ultra 的版本陷阱

[d3-turbo](https://huggingface.co/vllm-sr/d3-turbo)适合测试截图决策、Box 和跟踪。
当前视觉快照里它的 72.46 高于 d3-ultra 的 70.59，但不是榜单第一，也不能直接推出
对目标游戏最好。模型卡里的旧版估计分、Public 分与当前 Full 分不能混用。

本次读取 [作者在线服务信息](https://decision.vllm-sr.ai/api/info)发现：在线服务实际
模型为 `vllm-sr/d3-ultra`，而 `vllm-sr/d3-turbo`、`vllm-sr/d3` 是它的别名。
因此用旧教程的名字调该服务不能视为测到了 d3-turbo。对照实验应固定权重 revision
或确认实际响应版本。这个在线服务也不作为已确认的付费生产服务推荐。

## 6. AliceLoop 的接入边界

当前实现见 [模型端点与决策接入](openai.md#deciders)，不因这份调查改变：

- `pkg/decider` 注册 `llm`、`openai_decisions`、`jev` 和 `clef`。
  尚无经本次验证的 OpenRouter Decisions 专用接入或本地 d3 部署。
- `llm` 通过 `choose` 返回一个候选 ID，代码给它全部概率质量。
  这不是模型提供的候选概率分布，不应把该 1.0 当成校准置信度。
- OpenAI 原厂 `/decisions` 的 `input/questions` 结构与 OpenRouter 的
  `state/questions` 结构不同；不能仅改 base URL 就认定可互换。
- OpenRouter 的图片通常应放入顶层 `state` 数组，使用 `image_url` 部件和
  base64 data URL；TypeSafe 的 assets 兼容方式有专门字段与引用规则。
  当前 `SystemOneDecider` 的原厂 Jev/Clef 图片方言需要另做兼容验证：
  不应把其顶层 `images` 或旧 assets 结构未经核对直接发送给 OpenRouter。
  [图片格式](https://openrouter.ai/docs/guides/community/multimodal-decisions)
- 原有调用次数、费用上限、候选白名单和升级机制必须继续适用。
  自定义决策端点是否能由账本正确计价仍需单独核对，不能只在文档列出单价就视为受控。

本次没有修改引擎、配置或模型接入代码，没有创建远程推理服务，也没有发送付费请求。

## 7. 下一步测试与验收记录

1. 固定一批真实游戏截图：菜单、任务文字、HUD 数值、遮挡、加载画面、复杂战斗和
   异常弹窗；人工标注状态、允许动作、正确动作与应当拒绝/升级的情况。
2. 所有候选使用相同截图、状态、规则和动作集；保留候选顺序置换测试。
   先验证能读到图，再讨论动作选择，避免只根据文字状态答对的假阳性。
3. API 先测 d1.1、d1-ultra、Jev 1.14；本地先测 d3-flash Q8。
   原版与量化版分别计分，不把权重文件能加载当成游戏理解通过。
4. 记录状态准确率、OCR/数值正确率、动作正确率、误触发率、升级率和概率校准；
   多步测试记录任务完成率、恢复次数及实际费用。
5. 记录模型真实版本、权重 revision、运行时、精度、GPU 峰值显存、图片尺寸、
   token 数、并发、冷启动与热请求的 P50/P95。两机测从截图采集到动作执行的总耗时，
   同时分离传输、推理和执行耗时。
6. 设置每模型的费用、次数和时间上限；无密钥的普通构建与离线测试仍能运行。
   完成数据集实测后，再决定默认模型和升级阈值。

**当前验收状态：** 仅完成公开资料、模型目录、文件大小、榜单数据及本地代码接口调查。
真实游戏、5070 Ti、两机链路、量化质量、付费 API 速度与费用均未实测。

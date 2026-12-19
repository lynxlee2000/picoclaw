# PicoClaw / PicoBot 生成式 UI 演进与重构设计文档（v2：三形态视觉体验 × 离线设计底座 × 开放生态适配）

> **状态**：设计提案（平滑演进，**完全向后兼容**现有 `genui` v1 会话日志与 AG-UI 帧格式）  
> **基线提交**：`19fa8b18`（双轨生成式 UI：Native Card 2.0 + Interactive Canvas）  
> **适用范围**：`pkg/`（Gateway、Agent、GenUI 内核、MCP、协议适配）+ `app/`（PicoBot MyGo 桌面/移动端）+ `web/frontend/`（Web 客户端）  
> **依赖基线**：`github.com/egoist/mygo v0.11.1`、`github.com/modelcontextprotocol/go-sdk v1.9.0`  
> **前序文档**：[双轨生成式 UI 架构设计文档](dual-track-generative-ui.zh.md)

---

## 1. 现状诊断与重构目标

### 1.1 基于当前代码（`19fa8b18`）的真实盘点

在 `19fa8b18` 中，PicoClaw 已经建成了非常扎实的双轨底座，**本次演进不需要推倒重写**，而是在现有底座上进行针对性跃迁：

| 层次 | 已有能力（直接复用） | 当前真实短板（本次解决） |
| :--- | :--- | :--- |
| **核心模型与持久化** | `pkg/genui` 已具备统一 `Item`、`Snapshot`/`Delta`/`Replay`、纯 Go 安全表达式 `pkg/genui/expr`、流式 JSON 补全预览、版本历史（`MaxCanvasHistory=5`） | `CanvasDoc` 缺少展示形态声明（`placement`/`chrome`）、离线库依赖声明（`libs`）及来源标识（模型生成 vs MCP App） |
| **Prompt 与生成质量** | `pkg/agent/prompt_turn.go` 通过 `ClientTool.ClientGuidance` 按连接能力动态注入提示词 | `genui_card.go:39` 与 `genui_canvas.go:9` 仅用 4 行简短说明，缺少视觉设计规范与示例；`catalog` 与 `Description()` 手工双写易漂移；无生成后静态质检与自修复闭环 |
| **Native Card 2.0** | `app/internal/ui/genui/` 已实现 30 个组件、本地 `DataEditor` 0ms 响应、语义 `surface`/`accent` | `icon` 仅靠字符串拼接（`design.go:66`）未接入 `app/internal/ui/icons` 矢量库；`Overlay` 遮罩使用 `t.Surface.Alpha(.96)` 导致图片发灰；缺少 `Hero`/`Comparison`/`Gauge`/`MediaList`/`Carousel` 等高质感中层组件 |
| **Inline Canvas & Stage** | `app/internal/ui/stage/controller.go` 已实现聊天内联流式 WebView（`RenderInline`、`stream.js`、`bridge.js` 自适应高度、4 个 LRU 槽位、离线 CSP） | 1) 纯静态 SVG 也强占 OS WebView；2) 超过 `maxInlineViews=4` 淘汰旧槽位时未冻结为静态快照，滚动易触发 WebView 反复销毁/重建抖动；3) 固定 44px 顶部工具栏破坏 Claude Custom Visuals 式沉浸感；4) `shell.go:101-129` 打开 Stage 时强制全屏，未利用桌面端已有的 `slots.Right` 分屏与移动端 `mobile.Sheet` |
| **Canvas 离线资产** | `app/internal/ui/stage/protocol.go` 仅嵌入 3.57 MB 未压缩的 `mermaid.min.js` 与 1 行 `base.css` | 缺少轻量设计基底样式表与常用可视化/图标/公式离线库（Lucide、Chart/ECharts、KaTeX、D3），模型被迫手写大量脆弱 CSS/Canvas 代码 |
| **Web 客户端** | `web/frontend/src/features/chat/agui-protocol.ts:501` 已声明 `genui: { card: true, canvas: ["html","svg","mermaid"] }` | 实际尚未实现对应的 Web 渲染器，存在“声明能力但未渲染”的不一致 |
| **开放生态** | `pkg/mcp/manager.go` 已集成官方 MCP Go SDK、`pkg/tools/integration/a2a.go` 已支持 A2A | 彻底移除了 A2UI 协议互操作能力；尚未支持 MCP Apps（`ui://` 交互式应用资源与双向 Bridge） |

### 1.2 重构目标与非目标

**核心体验目标**：**ChatGPT 的原生精致感 + Claude 的自由内联视觉与分屏 Artifact 协作 + 社区开放协议互操作**。

**四大优先级目标**：
1. **P1 — 视觉审美与生成质量跃迁**：建立单一真源 Catalog、分层 Generative UI Design System Prompt 与提交前静态审计/自修复机制（`pkg/genui/audit`），让同等模型产出质变。
2. **P2 — 三形态展示体验成型**：明确区分 **Native UI（原生卡片）**、**Inline Visual（聊天内嵌动态视觉）** 与 **Artifact（分屏/全屏独立应用）**；重构桌面端 `slots.Right` 分屏舞台与 Inline WebView 快照冻结机制；抛光 Native Card 2.0 视觉组件。
3. **P3 — 离线设计基底与可视化资产包**：为沙盒 Canvas 提供 `tokens.css` + `ui.css` 与版本固定、gzip 压缩、按需挂载的离线前端库（`/_pico/lib/*`），并补齐 Web 前端渲染能力。
4. **P4 — 开放生态适配层**：以 `pkg/genui` 为唯一内部规范 IR，通过无侵入适配器重新接通 **A2UI 1.0**（面向 A2A 与外部客户端）并原生支持 **MCP Apps**（复用现有 `pkg/mcp` 与安全沙盒）。

**明确非目标**：
- 不推翻 `pkg/genui` 与现有 `app/internal/ui/genui` / `stage` 架构，不做破坏性清库迁移。
- 不为 A2UI 或 MCP Apps 维护第二套原生渲染器。
- 不放松沙盒安全边界（所有模型生成 Canvas 与第三方 MCP App 默认保持 `Untrusted: true` 与零未授权外网访问）。

---

## 2. 总体架构设计

### 2.1 系统分层与核心数据流

```mermaid
flowchart TB
    subgraph Agent["Gateway / Agent 层 (pkg/, 零 MyGo 依赖)"]
        PROMPT["Design System Prompt & Auto-Spec<br/>(pkg/genui/prompt + spec.go)"]
        LLM["LLM 推理与流式工具调用"]
        TOOLS["render_card / render_canvas<br/>(pkg/tools/integration/)"]
        AUDIT["静态审美与安全审计门禁<br/>(pkg/genui/audit)"]
        IR["Canonical IR: pkg/genui<br/>CardDoc / CanvasDoc / Snapshot / Delta"]
    end

    subgraph Ecosystem["开放生态适配层 (pkg/genui/adapters/)"]
        A2UI["A2UI 1.0 双向适配器<br/>(A2A 入站 / 标准客户端出站)"]
        MCPAPP["MCP Apps 适配器<br/>(pkg/mcp ReadResource + ui:// 元数据)"]
    end

    subgraph Transport["AG-UI 传输协议层 (pkg/controlapi/protocol & pkg/channels/pico)"]
        CAPS["双向能力协商<br/>genui: { card, canvas, libs, inline, splitStage, protocols }"]
        FRAMES["genui-snapshot / genui-delta / genui-preview"]
        SUBMIT["interaction.submit<br/>(kind: genui | mcp_app)"]
    end

    subgraph Client["PicoBot 客户端 (app/, MyGo v0.11.1)"]
        STORE["app/internal/store/genui.go<br/>统一投影 / Stage 状态 / 缩略图快照"]
        M1["形态 1: Native UI<br/>app/internal/ui/genui (ChatGPT 质感)"]
        M2["形态 2: Inline Visual<br/>静态 SVG 零WebView + 轻量内联沙盒 + 快照冻结"]
        M3["形态 3: Artifact / MCP App<br/>桌面 slots.Right 分屏 / 全屏 / 移动 mobile.Sheet"]
        SANDBOX["离线沙盒运行时 (canvas:// & mcpapp://)<br/>tokens.css + ui.css + /_pico/lib/* + Bridge"]
    end

    PROMPT --> LLM --> TOOLS --> AUDIT --> IR
    A2UI <--> IR
    MCPAPP --> IR
    IR <--> Transport
    CAPS <--> Transport
    FRAMES --> STORE
    STORE --> M1 & M2 & M3
    M2 & M3 <--> SANDBOX
    M1 & SANDBOX --> SUBMIT --> LLM
    SUBMIT -. "MCP tools/call (经标准审批)" .-> MCPAPP
```

### 2.2 三形态路由策略（Model & Client 统一约定）

| 内容特征 | 目标形态 | 对应载体 | 典型场景 | 渲染与资源策略 |
| :--- | :--- | :--- | :--- | :--- |
| 文本回答、代码片段、常规分析 | 纯 Markdown | 普通消息行 | 解释概念、写代码、总结 | 零卡片开销，最佳阅读与复制体验 |
| 明确信息结构、表单/审批/筛选、轻量实时计算、数据摘要 | **形态 1：Native UI** | `render_card` (`KindCard`) | 天气 Hero、房贷计算器、商品比价、行程时间轴、配置确认表单 | 纯 MyGo 原生组件、0ms 本地响应、支持一键在 Stage 宽屏展开 |
| 概念图解、算法/物理/数学动态演示、流程图、单焦点交互图表 | **形态 2：Inline Visual** | `render_canvas` (`placement: "inline"`, `chrome: "frameless"`) | 日食原理 SVG、快排步进动画、函数图像滑块、Mermaid 架构图 | 静态 SVG 走原生零 WebView 渲染；交互 HTML/SVG 走无边框内联沙盒，滑出视口后自动冻结为快照 |
| 完整微型应用、复杂仪表盘、原型网页、小游戏、需多轮迭代的作品 | **形态 3：Artifact** | `render_canvas` (`placement: "stage"`, `chrome: "toolbar"`) | 财务分析大屏、3D 太阳系、交互式代码游乐场、简历/海报编辑器 | 聊天流展示精致预览入口卡，桌面端自动在右侧 `slots.Right` 分屏打开，支持边聊边 `edits` 迭代 |
| 第三方 MCP Server 提供的专属交互界面 | **形态 3 / 2：MCP App** | `OriginMCPApp` (`ui://...`) | 地图选点、股票行情终端、数据库浏览器、外部 SaaS 审批台 | `mcpapp://<instanceId>/` 沙盒 + MCP Apps JSON-RPC 2.0 Bridge，回调受 Gateway 审批管辖 |

---

## 3. 优先级 1：设计系统、单一真源 Prompt 与静态质量门禁

> 生成式 UI 丑陋的 60% 根源不在渲染器，而在模型缺乏清晰的设计语言约束与即时反馈纠错。

### 3.1 Catalog 单一真源与自动 Prompt 生成（借鉴 Vercel `json-render` / Thesys OpenUI）

当前 `pkg/genui/catalog.go:47-111` 定义组件属性与枚举，而 `pkg/tools/integration/genui_card.go:56` 手工拼写一段长字符串描述，极易不同步。

**重构方案**：新建 `pkg/genui/spec.go` 与 `pkg/genui/promptgen.go`：

```go
package genui

type PropSpec struct {
	Name     string
	Type     string   // "string" | "number" | "boolean" | "array" | "object" | "expr" | "path" | "url"
	Required bool
	Enum     []string
	Hint     string   // 面向 LLM 的极简语义提示（≤10 词）
}

type ComponentSpec struct {
	Name        string
	Category    string // "layout" | "visual" | "data" | "input"
	AllowsChild bool
	Props       []PropSpec
	WhenToUse   string
}
```

- **单一真源派生 3 份产物**：
  1. `CardDoc.Validate()` 运行时校验规则（替代手写 `catalog` / `enums` / `required` 三个分离 map）；
  2. `render_card` 工具的紧凑型 `Description()`；
  3. 注入系统上下文的精简组件速查表（带 token 预算控制，控制在 ~700 tokens 以内）。

### 3.2 分层 Generative UI Design System Prompt（兼容 Prompt Cache）

注意 `pkg/agent/prompt_turn.go:63-79` 的现有架构约束：
- `ClientGuidance` 目前标记为 `Cache: PromptCacheNone`，直接追加在每轮动态 overlay 中，避免污染共享 system prompt cache。
- 如果将整套设计规范都塞进 `PromptCacheNone`，每轮都会重复消耗高额未缓存输入 token。

**分层注入方案**：
1. **静态设计基线块（可缓存，按 `GenUIProfileHash` 分桶）**：放在 `PromptLayerInstruction`、`PromptSlotOutput` 或独立 `PromptCacheEphemeral` 段中（仅当连接支持 GenUI 时启用，同一会话内命中缓存）：
   - **视觉与排版铁律（Anti-Slop Rules）**：
     - **单一视觉焦点原则**：每张卡片或视觉作品必须有明确的主视觉锚点（`Hero` / `display` 大字号指标 / 核心图表），禁止把所有信息平铺成等权重文字列表。
     - **表面嵌套上限**：有边框/背景的容器最多嵌套 **2 层**（根卡片 → 分区块），内部子项一律使用 `surface: "plain"` + 间距/分割线建立层次，杜绝“后台管理系统套娃卡片”。
     - **数字与指标规范**：核心数字使用 `role: "display"` 或 `Metric`，开启 `tabular: true`；辅以单位、涨跌 `delta` 或 `sparkline`。
     - **零延迟本地交互优先**：凡属于筛选、排序、Tab 切换、参数滑块试算、数量增减的交互，**必须**在卡片内用表达式与 `set`/`toggle`/`inc` 闭环，绝不滥用 `submit` 往返大模型。
     - **Inline Visual 构图规范**：采用透明/融入式背景，使用注入的 `var(--text)`、`var(--surface)`、`var(--accent)` 适配明暗主题；保持 16px–24px 舒适留白；高度克制（推荐 220px–520px），避免在内联视口塞入多层嵌套滚动条。
     - **Artifact 构图规范**：充分利用 `tokens.css` 与 `ui.css` 语义类及离线库（`lucide`/`chart`/`katex`/`mermaid`/`d3`）；同时适配 460px 分屏窄栏与全屏宽视口（CSS Container Queries / Flexbox / Grid）。
   - **黄金布局配方（Recipes）**：内置 5 组极简结构范式（摘要 Hero 卡、实时计算器、对比决策矩阵、内联原理图解 SVG/HTML、分屏数据应用 Artifact）。
2. **动态能力提示块（`PromptCacheNone`，<120 tokens）**：仅声明当前连接实时协商的能力：支持的 `canvas` 格式、已预装的离线库清单 `libs`、是否支持分屏 Stage、交互安全规则。

### 3.3 提交前静态审计与自修复闭环（借鉴 Google Generative UI）

新建 `pkg/genui/audit/`，在 `RenderTool.Execute`（`pkg/tools/integration/genui_card.go:100`）执行 `op.Validate()` 之后、调用 `t.send(...)` 之前同步运行：

```go
package audit

type Severity string
const (
	SeverityError   Severity = "error"   // 阻断提交，返回精准修复指令让 LLM 原地重试
	SeverityWarning Severity = "warning" // 允许提交，在工具返回消息中附带改进建议并记入观测指标
)

type Finding struct {
	Code     string
	Severity Severity
	Message  string
	FixHint  string
}

func AuditCard(doc *genui.CardDoc) []Finding
func AuditCanvas(doc *genui.CanvasDoc, availableLibs []string) []Finding
```

**关键审计规则清单**：

| 规则编号 | 检查对象 | 级别 | 判定条件 | 给模型的精准 FixHint |
| :--- | :--- | :--- | :--- | :--- |
| `CANVAS_EXTERNAL_URL` | Canvas HTML/SVG | **Error** | `<script src="http...">`、`@import url(http...)`、`fonts.googleapis.com`、外链 CDN | 精确识别库名并返回本地替换路径，如：`External CDN is blocked offline. Add "chart" to libs and use <script src="/_pico/lib/chart.min.js"></script>.` |
| `CANVAS_UNDECLARED_LIB` | Canvas HTML | **Error** | 引用了 `/_pico/lib/xxx.js` 但未在参数 `libs` 中声明，或客户端不支持该库 | 提示补齐 `libs` 字段或改用客户端支持的替代方案 |
| `CANVAS_HARDCODED_LIGHT_BG` | Canvas HTML | **Error** | `body`/`html` 硬编码不透明浅色背景（如 `#fff`/`#ffffff`/`white`）且无 `@media`/theme 适配 | 提示改用 `background: transparent` 或 `var(--bg)` / `var(--surface)` |
| `CANVAS_BROKEN_SCRIPT` | Canvas HTML | **Warning/Error** | `<script>` 标签未闭合、明显模板占位符（`// TODO`）或非法 `document.write` | 指出未闭合位置或非法 API |
| `CARD_NESTED_SURFACES` | CardDoc | **Warning** | 连续嵌套超过 2 层带边框 `surface`（`default`/`tinted`/`outlined`/`hero`） | 提示内层容器改用 `surface: "plain"` |
| `CARD_BROKEN_POINTER` | CardDoc | **Error** | 表达式或绑定引用了 `data` 中不存在的根路径（且无 `each` 作用域与默认值） | 列出缺失的 JSON Pointer 路径，提示补充初始 `data` |
| `CARD_EMPTY_FALLBACK` | Card & Canvas | **Warning** | `fallback_text` 仅重复 `title` 而无关键结论摘要 | 提示在 `fallback_text` 中包含核心数据摘要以兼容纯文本渠道 |

> **限次保护**：在 `turnState` 中限制同一工具因 audit error 自动重试不超过 2 次，防止模型陷入死循环。

---

## 4. 优先级 2：三形态渲染与交互体验升级

### 4.1 协议与数据模型平滑扩展（完全向后兼容）

在 [pkg/genui/types.go](/Users/lee/GolandProjects/picoclaw/pkg/genui/types.go) 中仅新增带 `omitempty` 的可选字段，确保历史 JSONL `presentation` 记录零迁移直接可读：

```go
type CanvasPlacement string

const (
	PlacementAuto   CanvasPlacement = "auto"   // 默认：模型未指定时由客户端按 kind/尺寸智能路由
	PlacementInline CanvasPlacement = "inline" // 聊天流内嵌视觉（Claude Custom Visuals）
	PlacementStage  CanvasPlacement = "stage"  // 右侧分屏/全屏独立舞台（Claude Artifacts）
)

type CanvasChrome string

const (
	ChromeCompact   CanvasChrome = "compact"   // 轻量单行顶栏（默认）
	ChromeFrameless CanvasChrome = "frameless" // 无固定顶栏，悬停浮现操作胶囊（适合内联图解）
	ChromeToolbar   CanvasChrome = "toolbar"   // 完整工具栏（版本/源码/刷新/导出/全屏）
)

type CanvasOrigin string

const (
	OriginModel  CanvasOrigin = ""       // 默认：LLM 通过 render_canvas 生成
	OriginMCPApp CanvasOrigin = "mcpapp" // MCP Server 提供的交互式 UI 资源
)

type MCPAppMeta struct {
	ServerName     string         `json:"serverName"`
	ToolName       string         `json:"toolName"`
	ResourceURI    string         `json:"resourceUri"`
	ToolInput      map[string]any `json:"toolInput,omitempty"`
	ToolResult     map[string]any `json:"toolResult,omitempty"`
	AllowConnect   []string       `json:"allowConnect,omitempty"`   // 经用户策略批准的只读域白名单
	AllowResources []string       `json:"allowResources,omitempty"`
}

type CanvasDoc struct {
	Kind        CanvasKind      `json:"kind"`
	Source      string          `json:"source"`
	Summary     string          `json:"summary,omitempty"`
	Interactive bool            `json:"interactive,omitempty"`
	AspectHint  string          `json:"aspectHint,omitempty"`
	// === v2 增量字段（全部 omitempty，向后兼容） ===
	Placement   CanvasPlacement `json:"placement,omitempty"`
	Chrome      CanvasChrome    `json:"chrome,omitempty"`
	Libs        []string        `json:"libs,omitempty"`       // 声明引用的离线库，如 ["lucide","chart","katex"]
	MaxHeight   int             `json:"maxHeight,omitempty"`  // 内联高度提示（px，范围 160..680）
	Origin      CanvasOrigin    `json:"origin,omitempty"`
	MCPApp      *MCPAppMeta     `json:"mcpApp,omitempty"`
}
```

能力协商在 [pkg/bus/capabilities.go](/Users/lee/GolandProjects/picoclaw/pkg/bus/capabilities.go) 与 [pkg/controlapi/protocol/capabilities.go](/Users/lee/GolandProjects/picoclaw/pkg/controlapi/protocol/capabilities.go) 中平滑扩展：

```go
type GenUIClientCap struct {
	Card         bool     `json:"card,omitempty"`
	Canvas       []string `json:"canvas,omitempty"`
	// === v2 增量能力字段 ===
	Libs         []string `json:"libs,omitempty"`         // 客户端预装离线库：["ui","lucide","chart","katex","mermaid","d3"]
	InlineCanvas bool     `json:"inlineCanvas,omitempty"` // 支持 Inline Visual 形态
	SplitStage   bool     `json:"splitStage,omitempty"`   // 支持侧栏分屏 Artifact 舞台
	MCPApps      bool     `json:"mcpApps,omitempty"`      // 支持 MCP Apps Bridge
	Protocols    []string `json:"protocols,omitempty"`    // 如 ["genui/2", "a2ui/1.0", "mcp-apps/1.0"]
}
```

### 4.2 形态 2：Inline Visual 深度重构（`app/internal/ui/stage/controller.go`）

解决当前 `controller.go` 中 Inline Canvas 的 3 个核心工程与视觉问题：

#### 1) 静态 SVG 零 WebView 快路径
- 当 `item.Canvas.Kind == genui.CanvasSVG && !item.Canvas.Interactive && !streaming` 时：
  - 先通过现有白名单校验与 MyGo 原生 `ui.SVG`（或离屏光栅化缓存）直接作为原生矢量组件渲染在聊天流中，**不分配任何 OS WebView**；
  - 鼠标悬停时右上角浮现极简玻璃操作条（`放大到 Stage` / `源码` / `导出 PNG/SVG`）；点击“放大到 Stage”才挂载到 Stage 的单活 WebView（支持平移缩放和网格背景）。
  - 仅在原生 SVG 解析器遇到不支持的高级滤镜/动画（如 `<animate>`/`<foreignObject>`）时自动降级到内联 WebView。

#### 2) 快照冻结 + 按需激活（彻底修复 LRU 淘汰抖动）
当前 `controller.go:198-252` 在消息流里超过 4 个 Canvas 时会直接 `Destroy()` 旧 WebView，但下次重绘该消息行时 `ensureInlineSlot` 又立刻新建 WebView，导致滚动长对话时反复销毁/重建。

**状态机升级**：将每个 Inline Canvas 的状态拆分为 3 态：

```mermaid
stateDiagram-v2
    [*] --> Streaming: 收到 genui-preview
    Streaming --> LiveWebView: 提交成功 (复用同一 WebView)
    [*] --> FrozenSnapshot: 历史会话加载 / 超出活跃槽位上限
    LiveWebView --> FrozenSnapshot: 被 LRU 淘汰前先 CapturePage() 写入 ThumbnailCache
    FrozenSnapshot --> LiveWebView: 用户点击「激活交互」或进入最近活跃 N=3 槽位
    LiveWebView --> StageOpen: 点击「在侧栏打开」
```

- **淘汰前捕获快照**：在 `evictInlineIfNeeded()` 销毁 victim WebView 之前，若本地无当前 revision 快照，立即触发 `CapturePage()` 存入 `store.Thumbnails`（按 `instanceId@rev@dark/light` 区分亮暗主题键！防止切换主题后显示反色旧截图）。
- **冻结态渲染**：被淘汰的旧消息不再自动调用 `NewWebView`，而是以**同等记录高度（`slot.height`）**渲染静态缩略图 + 轻量化悬停提示按钮（`点击恢复交互` / `在舞台打开`），彻底消除滚动抖动与内存飙升。
- **活跃池上限收紧**：桌面端 `maxInlineViews = 3`，移动端 `maxInlineViews = 1`（移动设备 OS WebView 内存敏感，非活跃项一律冻结为快照）。

#### 3) Frameless 沉浸式外观（对齐 Claude Custom Visuals）
- 当 `item.Canvas.Chrome == ChromeFrameless`（或 `Placement == PlacementInline` 且未显式指定 `toolbar`）时：
  - 去掉 44px 固定顶部标题栏与硬分割线，主体直接无缝融入聊天正文流；
  - 仅在鼠标悬停（或移动端轻触）时，在右上角淡入半透明圆角胶囊操作组（版本切换 / 源码 / 展开到 Stage / 导出）；
  - 高度自适应范围扩展为 `120px .. 640px`（当前下限 160px 对单行数学可视化偏高）。

### 4.3 形态 3：Artifact 分屏舞台重构（`app/internal/ui/shell/` + `stage/`）

当前 [shell.go:101-129](/Users/lee/GolandProjects/picoclaw/app/internal/ui/shell/shell.go#L101-L129) 只要 `stage.ActiveID() != ""` 就强制 `s.full = true` 占满全窗，用户无法一边看 Artifact 一边和 AI 对话微调，浪费了 [desktop.go:42-48](/Users/lee/GolandProjects/picoclaw/app/internal/ui/shell/desktop.go#L42-L48) 现成的可拖拽分屏 `slots.Right`！

**重构方案**：
1. **桌面端默认分屏协作（Split Stage）**：
   - 将 Stage 的打开态拆分为 `stageMode`: `StageClosed` | `StageSplit` | `StageFullscreen`；
   - 点击 Artifact 入口卡或“在舞台展开”按钮时，桌面宽屏（`w >= theme.NarrowWidth`）默认进入 `StageSplit`：自动置 `s.RightOpen = true`，将 `Stage.View` 挂载到 `slots.Right`，默认分配约 **48% 可用宽度**（最小 380px，可自由拖拽分割线）；
   - 顶栏增加“全屏/还原分屏”切换按钮，点击后才进入 `StageFullscreen`；
   - 聊天左侧可继续输入“把柱状图改成折线图”，模型调用 `render_canvas(edits=...)` 后，右侧 Stage **原地热更新到 `v(N+1)`** 并可随时用 `undo`/`redo` 对比历史版本。
2. **移动端抽屉舞台**：
   - `narrow == true` 时，打开 Stage 自动展开 [mobile.go:46-54](/Users/lee/GolandProjects/picoclaw/app/internal/ui/shell/mobile.go#L46-L54) 的 `mobile.Sheet`（支持 `0.55` 半屏边看边聊与 `0.92` 近全屏交互）；下拉关闭抽屉同步调用 `stage.Close()`。
3. **Artifact 自动打开策略**：
   - 当模型新提交一个 `Placement == PlacementStage` 的 Artifact 时：
     - 聊天流中渲染一张精致的 **Artifact 预览卡**（类型徽章 + 标题 + 摘要 + 缩略图 + 版本号 + “打开舞台”按钮，不再在聊天气泡里强塞巨型 WebView）；
     - 若桌面端当前处于宽屏模式，自动平滑滑出右侧 `slots.Right` 舞台并流式渲染该 Artifact（用户手动关闭后不再强行弹出，直到新 Artifact 创建）。
4. **运行时错误自愈入口（One-Click Fix with AI）**：
   - 在 `bridge.js` 中捕获 `window.addEventListener('error', ...)` 与 `unhandledrejection`，通过 `/_pico/error` 上报给 `stage.Controller`；
   - Stage 底部浮现紧凑错误提示条（显示精简报错信息 + **「让 AI 修复」** 按钮），点击后自动发送结构化修复请求（含 `instanceId`、`revision`、错误堆栈）触发模型用 `edits` 一键修复。

### 4.4 形态 1：Native Card 2.0 视觉抛光（对齐 ChatGPT Apps SDK UI）

在保留现有 30 个组件兼容的前提下，重点打磨 5 个直接决定“好不好看”的细节：

1. **接入真实矢量图标系统（告别 Emoji 拼接）**：
   - 改造 [app/internal/ui/genui/design.go:66](/Users/lee/GolandProjects/picoclaw/app/internal/ui/genui/design.go#L66) 及 `display.go`、`inputs.go`：
   - 扩充 [app/internal/ui/icons/icons.go](/Users/lee/GolandProjects/picoclaw/app/internal/ui/icons/icons.go) 内置约 48 个高频语义矢量图标（`sun`/`cloud`/`rain`/`wind`/`trend-up`/`trend-down`/`check`/`alert`/`info`/`calendar`/`clock`/`map-pin`/`plane`/`hotel`/`shopping-bag`/`star`/`flame`/`bolt`/`shield`/`sparkle`/`chart`/`code`/`file`/`link`/`heart`/`bookmark` 等）；
   - 当 `props.icon` 命中内置图标名时调用 `icons.Draw(c, name, size, toneColor)` 精准对齐基线绘制；未命中时安全回退为文本/emoji。
2. **修复 `Overlay` 氛围遮罩与对比度**：
   - 当前 [layout.go:88](/Users/lee/GolandProjects/picoclaw/app/internal/ui/genui/layout.go#L88) 使用 `t.Surface.Alpha(.96)` 作为底部遮罩，在亮色模式下会把背景图蒙上一层死白雾气；
   - 改为 `scrim`: `"dark"`（`rgba(10,14,22,0) → rgba(10,14,22,0.82)`，前景文字自动切换为高对比度暖白）、`"accent"`（主色调深度氛围渐层）、`"surface"`（平滑融入卡片底色），让天气/地点/杂志封面真正有高级光影感。
3. **新增 5 个高表现力中间层组件**（同步注册到 `pkg/genui/spec.go`）：
   - **`Hero`**：开箱即用的顶部视觉焦点区（`eyebrow` + `title` + `subtitle` + `value` + `accent` 氛围背景 + 可选右侧 `Graphic`/`Image` 插槽 + 顶部角标），让模型无需手工拼 15 层 `Overlay+Stack` 就能稳定输出杂志级头图。
   - **`KeyValue`**：左右对齐的紧凑属性列表（`items: [{label, value, tone?, badge?, copyable?}]`，支持分割线与紧凑/宽松两档），用于订单、航班、配置、参数汇总。
   - **`Comparison`**：结构化对比矩阵（列头支持推荐高亮徽章 `recommended: true`、评分、价格与底部操作按钮），专门解决多方案对比时用普通 `Table` 太呆板的问题。
   - **`Gauge`**：基于 MyGo 自定义绘图的半圆/环形仪表盘（支持 `value`/`min`/`max`/`label`/`unit`/`thresholds` 变色 + 平滑弧度入场动画），用于评分、健康度、配额、湿度/空气质量。
   - **`MediaList`**：参考 ChatGPT Inline Card 列表的精致图文行（缩略图/矢量图标徽章 + 标题 + 副标题 + 右侧价格/元信息/操作按钮），支持直接绑定 `each` + 本地 `filter`。
4. **增强 `ScrollRow` → 卡片轮播体验**：
   - 增加可选 `arrows: true`（桌面端左右浮现圆形翻页按钮）与底部轻量化滚动进度/分页指示，贴近 ChatGPT Inline Carousel。
5. **色彩与阴影微调（`app/internal/ui/genui/design.go`）**：
   - 为卡片增加极微妙的内高光描边（暗色模式下 `rgba(255,255,255,0.06)` 顶部亮边，避免暗色卡片塌陷成黑块）；
   - 建立 `elevation` 阶梯（卡片根部柔和双层投影，内部 `tinted` 区块零阴影纯靠色相混色区分层级）。

### 4.5 Web 客户端能力对齐（`web/frontend/`）

修复当前 [web/frontend/src/features/chat/agui-protocol.ts:501](/Users/lee/GolandProjects/picoclaw/web/frontend/src/features/chat/agui-protocol.ts#L501) 的能力声明与实现脱节问题：
- **短期止血（阶段 1 同步完成）**：在 Web 渲染器上线前，将 Web 前端实际未实现的轨道从 `client.hello` 能力中关闭，避免 Gateway 对 Web 用户下发无法渲染的卡片（自动退回可读 Markdown `fallback`）。
- **中期补齐（阶段 3 完成）**：在 `web/frontend/src/features/genui/` 下实现：
  1. `CanvasFrame.tsx`：使用 `<iframe sandbox="allow-scripts" srcDoc={...}>` + `postMessage` Bridge（复用同一套 `/_pico/tokens.css`、离线库与右侧分屏抽屉）；
  2. `NativeCard.tsx`：基于 `pkg/genui` 同一套 JSON schema 与 TypeScript 轻量表达式求值器，渲染 35 个原语。

---

## 5. 优先级 3：离线 Canvas 运行时资产库与设计基底

### 5.1 为什么必须内置设计基底与离线库

在严格离线 CSP（`default-src 'none'; connect-src 'self'`）下，如果沙盒里只有裸浏览器 + `mermaid.min.js`：
- 模型为了画一个好看的仪表盘或数学图解，必须输出 200+ 行基础 CSS 与手写 `<canvas>` 绘图逻辑，既慢（高 Token 延迟）又极易翻车（坐标算错、配色难看、不支持暗色模式）。
- 提供版本固定、与 PicoBot 视觉语言统一的离线样式基底 + 精简可视化库，可把 Canvas 生成代码量压缩 **40%~60%**，同时将视觉下限直接拉升到专业设计稿水准。

### 5.2 目录结构与体积控制策略

> 注意：当前 [app/internal/ui/stage/mermaid.min.js](/Users/lee/GolandProjects/picoclaw/app/internal/ui/stage/mermaid.min.js) 未压缩高达 **3.57 MB**。新增资产必须严格执行 **Gzip 嵌入 + 按需解压缓存** 策略，避免移动端 `.ipa`/`.apk` 体积膨胀。

建议新建子包 `app/internal/ui/stage/assets/`：

```text
app/internal/ui/stage/assets/
├── embed.go             // go:embed *.gz + 首次请求按需 gunzip 内存缓存（sync.Once）
├── tokens.css           // 动态生成，映射 theme.Palette 到完整 CSS 变量体系
├── ui.css.gz            // (~12 KiB gz) 语义化轻量设计系统工具类与组件样式
├── lucide-mini.js.gz    // (~35 KiB gz) 精选 200+ 矢量图标 helper: window.picoIcons.render()
├── chart.min.js.gz      // (~70 KiB gz) Chart.js 4.x UMD（柱/折/面/饼/环/雷达/散点，自动读取 CSS 变量）
├── katex.min.js.gz      // (~95 KiB gz) KaTeX 核心 JS
├── katex.min.css.gz     // (~8 KiB gz)  KaTeX 样式 + 内联核心 woff2 字体子集 (~110 KiB gz)
├── d3-mini.min.js.gz    // (~55 KiB gz) 定制 rollup 包（scale/shape/force/hierarchy/interpolate/transition）
├── mermaid.min.js.gz    // (~750 KiB gz) 将现有 3.57MB mermaid.min.js 替换为 gzip 嵌入，立省 2.8MB！
└── LICENSE.thirdparty   // 汇总各 MIT/Apache 许可与固定版本号
```

**体积账单**：把现有 3.57 MB 未压缩 `mermaid.min.js` 改为 gzip 嵌入后，即便把 `ui.css` + `lucide` + `chart.js` + `katex` + `d3-mini` 全部打包进去，**总嵌入体积反而从 3.57 MB 降至约 1.15 MB（净减少 ~2.4 MB）**！

> **关于 Three.js / ECharts Full 等重型库**：不放入默认二进制，未来通过桌面端可选本地资产缓存目录（`~/.picoclaw/runtime-assets/`）按需启用，并由客户端在 `client.hello` 的 `genui.libs` 列表中动态宣告是否可用。

### 5.3 完整注入式设计基底（`/_pico/tokens.css` & `/_pico/ui.css`）

1. **`/_pico/tokens.css`**（由 `protocol.go` 根据当前 `theme.Palette` 动态生成，主题切换时通过 `canvas-theme` 事件实时热更新）：
   - 色彩：`--bg`, `--surface`, `--surface-2`, `--surface-elevated`, `--text`, `--text-muted`, `--text-subtle`, `--line`, `--line-strong`, `--accent`, `--accent-soft`, `--accent-fg`, `--success`, `--warning`, `--danger`；
   - 排印：`--font-sans`, `--font-mono`, `--text-xs`..`--text-3xl`；
   - 几何与动效：`--radius-sm`, `--radius`, `--radius-lg`, `--shadow-sm`, `--shadow-md`, `--ease-snappy`。
2. **`/_pico/ui.css`**（当 `"ui"` 在 `libs` 中，或 HTML Canvas 默认启用）：
   - 开箱即用的高审美原子/语义类：`.pico-shell`, `.pico-card`, `.pico-hero`, `.pico-grid`, `.pico-kpi`, `.pico-badge`, `.pico-btn`, `.pico-btn-primary`, `.pico-segmented`, `.pico-slider`, `.pico-table`, `.pico-callout`；
   - 自动响应宿主亮/暗模式与 `prefers-reduced-motion`；
   - 预置容器宽度响应规则（`@container` / `@media (max-width: 520px)`），保证同一个 Canvas 在 420px 侧栏分屏和 1200px 全屏下都排版优雅。

### 5.4 安全按需挂载与 Bridge 升级

- **最小暴露原则**：`protocol.go` 仅对当前 `document.item.Canvas.Libs` 中显式声明的库放行 `/_pico/lib/<name>` 路由（其余返回 404），并在 `<head>` 中按确定顺序自动注入对应 `<link>`/`<script>`，模型无需死记冗长 URL。
- **`window.picoclaw` Bridge v2 增量 API**：

```ts
interface PicoClawCanvasBridge {
  readonly theme: { dark: boolean; vars: Record<string, string> }
  readonly displayMode: 'inline' | 'stage' | 'fullscreen'
  onThemeChange(cb: (theme: { dark: boolean; vars: Record<string, string> }) => void): () => void
  sendAction(name: string, payload?: Record<string, unknown>, userMessage?: string): Promise<void>
  copyText(text: string): Promise<void>
  // === v2 新增 ===
  requestExpand(): Promise<void>                             // 内联视图请求在 Stage 展开
  reportError(message: string, stack?: string): void         // 运行时错误上报，驱动「让 AI 修复」
  saveState(state: Record<string, unknown>): void            // 当前 instanceId 沙盒内轻量状态持久化（刷新/换主题不丢滑块位置）
  loadState(): Record<string, unknown> | null
}
```

---

## 6. 优先级 4：开放生态适配层（A2UI 1.0 + MCP Apps）

> 核心原则：**`pkg/genui` 保持为单一内部规范 IR，所有外部协议都在 Gateway/Channel 边界通过无状态适配器转换，绝不复制渲染器。**

### 6.1 A2UI 1.0 双向适配层（`pkg/genui/adapters/a2ui/`）

#### 定位与场景
1. **入站（外部 A2A Agent → PicoBot 原生渲染）**：当 PicoClaw 通过 [pkg/tools/integration/a2a.go](/Users/lee/GolandProjects/picoclaw/pkg/tools/integration/a2a.go) 调用远端支持 A2UI 1.0 的第三方 Agent 时，对方返回的标准 A2UI 消息流经 `a2ui.DecodeToOps(...)` 编译为 `genui.Op`，直接进入现有会话快照与 PicoBot 原生卡片渲染器！
2. **出站（PicoClaw Gateway → 第三方 A2UI 客户端）**：若外部客户端在握手时声明 `protocols: ["a2ui/1.0"]` 而非原生 `genui`，Gateway 通道层将 `genui.CardDoc` 通过 `a2ui.EncodeFromCard(...)` 扁平化为标准 A2UI 1.0 JSON 流下发，并将对方回传的 A2UI `userAction` 翻译为 `genui.ClientEvent`。

#### 映射规格（精炼无冗余）

| A2UI 1.0 概念 / Basic Catalog | PicoClaw `pkg/genui` IR | 转换规则与边界 |
| :--- | :--- | :--- |
| `createSurface` + `updateComponents`（扁平 ID 图） | `OpUpsertCard` + 嵌套 `CardDoc.Root` | 拓扑校验（检测环与孤立节点，限制 `MaxCardNodes=384`）后递归组装嵌套树；保留原组件 `id` 以便局部更新 |
| `updateDataModel` | `OpPatchCard` (`Patches: [{Path, Value}]`) | 直接复用 JSON Pointer 路径补丁 |
| `deleteSurface` | `OpDelete` | 1:1 映射 |
| `Column` / `Row` / `Card` | `Stack` (`dir: col/row`, `surface`) | 保留 `distribution`/`alignment`/`weight` |
| `Text` / `Image` / `Icon` / `Divider` / `Tabs` / `Modal` | 同名组件（`Icon` 映射至 `Badge`/`Graphic` 或矢量图标） | `usageHint` (`h1`..`caption`) 映射至 `Text.role` |
| `Button` / `TextField` / `CheckBox` / `MultipleChoice` / `Slider` / `DateTimeInput` | 同名输入组件（`MultipleChoice` → `Choice`，`DateTimeInput` → `DateTime`） | `action.name` + `context` 映射至 `Action{Type:"submit", Event, Payload}` |
| `List` (`template`) | `Stack` + `Each` 迭代 | `dataBinding` 转为 `Node.Each` + `@item` 作用域 |
| A2UI `userAction` | `genui.ClientEvent` | 携带 `surfaceId`→`ID`、`actionName`→`Name`、`context`→`Payload`，复用 Gateway 防过期校验 |
| `CanvasDoc` 出站到纯 A2UI 客户端 | 降级为 `Card` + 摘要文本与导出链接 | 明确记录不支持的能力，不伪造损坏布局 |

#### 与旧 A2UI 的根本区别
- 不再把 A2UI 的扁平 ID 图暴露给模型手写（模型仍然只调用极简的 `render_card` / `render_canvas`）；
- 不再维护第二套 `app/internal/ui/a2ui` 渲染器；
- 纯协议翻译层代码量可控在 ~800 行纯 Go 内，并配官方 A2UI 1.0 Schema 合规测试集。

---

### 6.2 MCP Apps 协议适配层（`pkg/mcp` + `pkg/genui/adapters/mcpapp/` + `app/internal/ui/stage`）

PicoClaw 已基于 `github.com/modelcontextprotocol/go-sdk v1.9.0` 建成了完善的 [pkg/mcp/manager.go](/Users/lee/GolandProjects/picoclaw/pkg/mcp/manager.go) 与 [pkg/tools/integration/mcp_tool.go](/Users/lee/GolandProjects/picoclaw/pkg/tools/integration/mcp_tool.go)，接入 MCP Apps（`ext-apps` 规范）水到渠成。

#### 端到端交互时序

```mermaid
sequenceDiagram
    participant LLM as PicoClaw Agent
    participant MCPT as MCPTool + MCPManager
    participant Server as 外部 MCP Server
    participant GW as Gateway (genui-delta)
    participant Stage as PicoBot Stage (mcpapp://)

    Note over MCPT,Server: 1. 发现阶段：读取 tool._meta.ui.resourceUri (ui://...)
    LLM->>MCPT: 调用 MCP Tool (带 arguments)
    MCPT->>Server: tools/call
    Server-->>MCPT: CallToolResult (text/structuredContent + 可选 _meta.ui)
    MCPT->>Server: resources/read (ui://...)
    Server-->>MCPT: HTML 资源 (text/html;profile=mcp-app)
    MCPT->>GW: 发布 genui.OpUpsertCanvas (Origin=mcpapp, ToolInput, ToolResult)
    GW-->>Stage: genui-delta
    Stage->>Stage: 在 Untrusted WebView 加载 mcpapp://<instanceId>/v1/index.html
    Stage-->>Stage: 注入 mcpapp-bridge.js → 触发 ui/initialize + tool-input + tool-result
    Note over Stage: 用户在第三方 App 界面内点击按钮发起数据刷新
    Stage->>GW: POST /_pico/mcp-rpc (tools/call) → interaction.submit(kind="mcp_app")
    GW->>GW: 校验 instanceId/revision + 走 PicoClaw 标准工具审批与只读策略
    GW->>Server: tools/call (仅限同一 serverName 声明的工具)
    Server-->>GW: 新结果 → 回传给活跃 MCP App 页面
```

#### 分模块改造要点

1. **`pkg/mcp/manager.go` 扩展**：
   - 在 `ServerConnection` / `Manager` 新增 `ReadResource(ctx context.Context, serverName, uri string) (*mcp.ReadResourceResult, error)`，复用现有 `lazy.go` 懒启动、重连与 `inflight` 计数保护；
   - 对 `ui://` 资源施加严格大小上限（默认 `1 MiB`）与 MIME 校验（仅接受 `text/html` / `text/html;profile=mcp-app`）。
2. **`pkg/tools/integration/mcp_metadata.go` 与 `mcp_tool.go` 扩展**：
   - 在 `sanitizeMCPToolMetadata` 中提取并安全保存 `tool.Meta["ui"]`（`resourceUri`、`visibility`、`csp` 建议域）；
   - 在 `MCPTool.Execute` 成功后，若当前连接具备 `caps.GenUI.MCPApps == true` 且工具绑定了 `ui://` 资源：
     - 拉取 HTML 资源并包装为 `genui.Batch`（`OpUpsertCanvas`, `Origin: OriginMCPApp`, `MCPApp: &MCPAppMeta{...}`）；
     - 同时保留纯文本 `ToolResult` 给 LLM（保证模型理解工具结果，且不支持 MCP Apps 的渠道零影响）。
3. **Gateway 受控回调路由（`pkg/channels/pico/genui.go`）**：
   - 扩展 `interaction.submit` 支持 `kind: "mcp_app"`：
     - `tools/call`：**严格限定只能调用归属 `MCPAppMeta.ServerName` 且已被该会话授权的工具**；非 `ReadOnlyHint` 的写操作必须走 PicoClaw 标准交互审批流（`approvals`），绝不给不可信第三方页面开后门；
     - `ui/message`：作为普通用户输入文本启动新一轮对话；
     - `ui/update-model-context`：作为受限上下文摘要附加到下一轮提示词（上限 8 KiB，带明确非信任来源标注）。
4. **客户端沙盒与 Bridge（`app/internal/ui/stage/`）**：
   - 新增独立自定义 Scheme `mcpapp://<instanceId>/v<rev>/index.html`（与模型生成的 `canvas://` 完全隔离 Origin）；
   - 新增 `app/internal/ui/stage/mcpapp_bridge.js`：实现 MCP Apps JSON-RPC 2.0 协议垫片（拦截 `window.parent.postMessage` / 宿主通道，完成 `ui/initialize`、`ui/notifications/tool-input`、`ui/notifications/tool-result`、`ui/notifications/host-context-changed`、`ui/size-changed`、`ui/request-display-mode`、`tools/call`）；
   - **CSP 策略**：默认与 `canvas://` 相同的严格离线 CSP；仅当用户配置文件（`config.json` 中对应 MCP Server 的 `ui_allowed_domains`）显式允许时，才按精确域名追加 `connect-src` / `img-src` / `script-src`，禁用 `*` 通配符与 `unsafe-eval`。

---

## 7. 自动化质量保障与审美评测体系

借鉴 Google Generative UI 的评测方法论，建立三层自动化回归防线：

### 7.1 第 1 层：内核与协议单测（Gateway 根目录）
- `pkg/genui/audit/*_test.go`：覆盖全部静态审计规则（外链 CDN 拦截与替换建议、硬编码白底拦截、过度嵌套检测、悬空 JSON Pointer 拦截）。
- `pkg/genui/adapters/a2ui/*_test.go`：A2UI 1.0 标准样例双向编解码黄金测试、环检测、超限保护、动作回传映射测试。
- `pkg/genui/adapters/mcpapp/*_test.go` & `pkg/mcp/*_test.go`：`ui://` 资源读取限额、跨 Server 越权 `tools/call` 拦截测试、写操作触发审批测试。

### 7.2 第 2 层：MyGo Headless 布局与交互测试（`app/`）
使用 MyGo `ui.NewTester` 覆盖以下硬指标：
- **响应式不变量**：在桌面最小宽度（`900×640`）、桌面分屏 Stage（`1280×800` 下右侧 480px）、移动端宽度（`390×844`）三种视口及 **Light / Dark 双主题**下，验证 `app/examples/genui/` 全部样例零溢出、零文本截断、零对比度冲突。
- **0ms 本地交互**：拖动 `Slider`、点击 `Choice` / `Tabs` / `Stepper`、输入表格搜索词，验证 UI 数值实时更新且 `SendGenUIEvent` 调用次数为 `0`。
- **Inline Visual 生命周期压测**：模拟同一会话内连续渲染 12 个 Canvas 并来回滚动，断言活跃 `mygo.WebView` 数量恒 `<= maxInlineViews`、淘汰前已写入主题区分快照、无反复重建抖动。
- **安全沙盒回归**：验证 `canvas://` 与 `mcpapp://` 均无法访问 `window.mygo` 绑定方法、外链请求被 CSP 阻断、跨实例存储隔离、过期 `revision` 动作返回 403/409。

### 7.3 第 3 层：端到端审美与成功率基准（`testdata/genui-eval/`）
建立 15 个覆盖三形态的基准 Prompt 集（如：北京周末天气卡、30 年等额本息房贷对比、蓝牙音箱选购、日食形成动态图解、快速排序可视化、微服务架构 Mermaid 图、Q3 营收交互仪表盘、傅里叶级数合成器等），在模型升级或 Prompt 调整时自动统计 5 个指标：
1. **首次合规率**：未经重试一次通过 `Validate()` + `Audit()` 的比例（目标 ≥ 92%）；
2. **形态路由准确率**：正确选用 Markdown / Native Card / Inline Visual / Stage Artifact 的比例（目标 ≥ 90%）；
3. **平均 Token 消耗**：对比接入 `ui.css` 与离线库前后的 Canvas 输出 Token 降幅（目标下降 ≥ 35%）；
4. **渲染零报错率**：沙盒内 `window.onerror` + `unhandledrejection` 为 0 的比例（目标 ≥ 98%）；
5. **亮/暗主题视觉评审分**：通过无头截屏双主题对照人工/多模态评审打分（布局层次、留白、可读性、交互完成度）。

---

## 8. 分阶段实施路线图与文件变更清单

按 **价值密度 / 投入产出比** 分为 4 个独立可交付阶段，每阶段均可单独合并发布、零破坏性变更：

### 阶段 1：设计系统、单一真源 Prompt 与静态质量门禁（优先落地，立竿见影提升颜值）
- **新增**：
  - `pkg/genui/spec.go`（组件单一真源定义，新增 `Hero`/`KeyValue`/`Comparison`/`Gauge`/`MediaList` 规范）
  - `pkg/genui/promptgen.go`（自动生成精简组件参考与工具描述）
  - `pkg/genui/prompt/design_system.go`（分层 Generative UI Design System Prompt + 布局配方）
  - `pkg/genui/audit/audit.go` + `card.go` + `canvas.go` + `audit_test.go`（提交前静态审计与自修复提示）
- **改造**：
  - `pkg/genui/types.go`、`pkg/genui/catalog.go`、`pkg/bus/capabilities.go`、`pkg/controlapi/protocol/capabilities.go`（向后兼容增量字段）
  - `pkg/tools/integration/genui_card.go`、`genui_canvas.go`（接入自动 spec、设计系统 Prompt、`audit` 门禁与新参数 `placement`/`chrome`/`libs`）
  - `pkg/agent/prompt_turn.go`（支持 GenUI 静态设计基线块走可缓存槽位，降低每轮输入 Token 成本）
  - `web/frontend/src/features/chat/agui-protocol.ts`（先如实修正未实现能力声明，消除协议谎报）
- **验收**：`go test -race ./pkg/genui/... ./pkg/tools/integration/... ./pkg/agent/...` 全绿。

### 阶段 2：三形态体验落地（Split Stage + Inline Visual 快照冻结 + Native Card 抛光）
- **新增**：
  - `app/internal/ui/genui/hero.go`（`Hero` / `Comparison` / `KeyValue` / `Gauge` / `MediaList` 原生高质感实现）
  - `app/internal/ui/genui/eval_test.go`（多视口 × 双主题无头布局不变量测试）
- **改造**：
  - `app/internal/ui/icons/icons.go`（扩充 48 个语义矢量图标）
  - `app/internal/ui/genui/design.go`、`layout.go`、`display.go`（矢量图标替换、修复 `Overlay` 暗色/氛围 scrim、阴影与暗色高光描边、轮播指示）
  - `app/internal/ui/shell/shell.go`、`desktop.go`、`mobile.go`（Stage 拆分为 `Closed`/`Split`/`Fullscreen`，桌面端接入 `slots.Right` 分屏，移动端接入 `mobile.Sheet`）
  - `app/internal/ui/stage/controller.go`、`protocol.go`、`bridge.js`（静态 SVG 零 WebView 快路径、Inline LRU 淘汰前按主题快照冻结、Frameless 悬停操作胶囊、错误捕获与“一键让 AI 修复”）
  - `app/internal/store/thumbnails.go`、`genui.go`（缩略图按 `instanceId@rev@theme` 分键，支持 `StageMode`）
  - `app/examples/genui/`（补充 Inline Visual 物理图解、分屏 Dashboard Artifact、新版 Hero/Gauge/Comparison 示例）
- **验收**：
  - `cd app && go test -race -tags goolm ./...`
  - `cd app && GOFLAGS=-tags=goolm go tool mygo vet .`
  - `cd app && CGO_ENABLED=1 GOFLAGS=-tags=goolm go tool mygo dev` 实测分屏边聊边改、亮暗切换 0 闪烁、20 条含视觉消息丝滑滚动。

### 阶段 3：离线运行时资产包与 Web 客户端补齐
- **新增**：
  - `app/internal/ui/stage/assets/`（`ui.css.gz`、`lucide-mini.js.gz`、`chart.min.js.gz`、`katex.min.js.gz`、`katex.min.css.gz`、`d3-mini.min.js.gz`、压缩版 `mermaid.min.js.gz`、`embed.go`）
  - `web/frontend/src/features/genui/`（Web 端沙盒 `CanvasFrame`、分屏抽屉与 `NativeCard` 渲染器）
- **改造**：
  - `app/internal/ui/stage/protocol.go`（动态生成 `/_pico/tokens.css`，按 `CanvasDoc.Libs` 白名单挂载 `/_pico/lib/*`，删除原未压缩 `mermaid.min.js`）
  - `app/internal/store/` 客户端握手能力上报 `libs` 列表
  - `web/frontend/src/features/chat/`（接入真实 GenUI 渲染后重新开启对应能力声明）
- **验收**：核查 PicoBot 二进制增量（预期较当前基线**净减少约 2 MB**）；验证离线断网环境下 `chart`/`katex`/`lucide`/`d3`/`mermaid` 全部正常渲染。

### 阶段 4：开放生态适配层（A2UI 1.0 + MCP Apps）
- **新增**：
  - `pkg/genui/adapters/a2ui/`（`decode.go`, `encode.go`, `action.go`, `conformance_test.go`）
  - `pkg/genui/adapters/mcpapp/`（`adapter.go`, `rpc.go`, `policy.go`, `adapter_test.go`）
  - `app/internal/ui/stage/mcpapp_bridge.js`（MCP Apps JSON-RPC 2.0 客户端桥接脚本）
- **改造**：
  - `pkg/mcp/manager.go`（新增 `ReadResource` 与资源大小/MIME 校验）
  - `pkg/tools/integration/mcp_metadata.go`、`mcp_tool.go`（解析 `_meta.ui.resourceUri` 并在执行后发布 `OriginMCPApp` 呈现）
  - `pkg/tools/integration/a2a.go`（接入 A2UI 1.0 入站适配器，自动原生渲染远端 A2A Agent 返回的 A2UI 界面）
  - `pkg/channels/pico/genui.go`（支持 `a2ui/1.0` 出站协商与 `mcp_app` 审批受控 `tools/call` 转发）
  - `app/main.go`、`app/internal/ui/stage/protocol.go`（注册独立 `mcpapp://` 沙盒协议与白名单 CSP）
- **验收**：接入真实开源 MCP App 示例 Server（如官方 `ext-apps` demo）与 A2UI 1.0 标准测试夹具完成端到端交互与权限拦截测试。

---

## 9. 关键风险与缓解策略

| 风险点 | 潜在影响 | 缓解策略 |
| :--- | :--- | :--- |
| **Prompt 变长导致延迟与成本上升** | 每次对话输入 Token 增加 | 设计系统规范走独立可缓存 Prompt 块（`PromptCacheEphemeral`）；仅在连接具备 GenUI 能力时加载；单组件提示严格控制在 ≤10 词 |
| **审计门禁过严导致模型反复报错** | 用户等待时间拉长或退化为纯文本 | 仅对确定会导致渲染破损/安全违规的项设为 `Error`（外链 CDN、非法指针、明暗冲突白底），审美建议一律设为 `Warning`；单轮最多自动自修复 2 次 |
| **二进制体积膨胀** | 影响桌面安装包与移动端 App Store / Play 体积 | 全量采用 `.gz` 嵌入 + 按需解压；把现有 3.57 MB 未压缩 `mermaid.min.js` 压缩后可腾出 ~2.8 MB 空间；重型库（Three.js）不进主包 |
| **移动端多 WebView 内存压力（OOM）** | iOS WKWebView / Android WebView 被系统杀进程 | 移动端 `maxInlineViews = 1`；静态 SVG 走原生零 WebView；切换/滚动滑出时自动 `CapturePage()` 冻结快照并销毁 WebView |
| **MCP App 越权调用工具或数据外泄** | 第三方恶意 MCP Server 利用 UI 页面静默执行写工具或外发隐私 | 强制 `Untrusted: true` + 独立 `mcpapp://` Origin + 默认零外网 CSP；所有 `tools/call` 仅限归属 MCP Server 且必须经 Gateway 原有审批策略放行 |

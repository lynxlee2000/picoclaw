# PicoClaw / PicoBot 双轨生成式 UI 架构设计文档

> **状态**：设计定稿（Breaking Refactor，不保留旧 A2UI 兼容层与旧持久化数据）  
> **适用范围**：`pkg/`（Gateway、Agent、协议、存储）+ `app/`（PicoBot MyGo 桌面/移动端）+ `web/frontend/`（Web 客户端）  
> **依赖基线**：`github.com/egoist/mygo v0.11.1`

---

## 1. 背景与重构目标

### 1.1 旧 A2UI 的核心局限

现有 `pkg/a2ui` 与 `app/internal/ui/a2ui` 按照「安全声明式审批/表单卡片」范式构建，在重构前暴露出五个结构性天花板：

1. **视觉表达被锁死**：渲染器完全接管圆角、底色、边框与间距，缺乏语义化表面变体、氛围配色与层叠布局（Overlay），导致所有卡片呈现单一的“后台管理表单”观感。
2. **缺乏本地即时响应**：客户端表达式仅支持格式化与校验，不支持算术/比较/条件渲染和本地状态变更（`setData`/`toggle`），任何微交互都必须往返 LLM。
3. **双语法与硬编码 Scene 割裂**：模型不得不在 `layout`（内联树）与 `messages`（扁平 ID 引用图）以及双 Catalog（`BasicCatalogID` / `PicoClawCatalogID`）之间切换；4 个硬编码 Scene（`Weather`、`ProductComparison`、`TravelPlan`、`DataDashboard`）证明了基础原语表现力不足，却又无法覆盖长尾场景。
4. **图形与富媒体能力薄弱**：仅支持基础 5 种图表与单色 24px `svgPath`，`Video` / `AudioPlayer` 退化为外部链接条，缺少微动效与矢量/流程图表达能力。
5. **展示舞台局促**：所有内容挤在聊天气泡窄列里，桌面端 [desktop.go](/Users/lee/GolandProjects/picoclaw/app/internal/ui/shell/desktop.go) 与移动端 [mobile.go](/Users/lee/GolandProjects/picoclaw/app/internal/ui/shell/mobile.go) 现成的右侧面板 `slots.Right` / `mobile.Sheet` 仍处于占位状态。

### 1.2 重构目标与非目标

**目标**：
- **双轨并存、各司其职**：
  - **轨道 1 — Native Card（原生响应式卡片）**：替代旧 A2UI，追求 Apple / Linear 级别的原生一致质感、0ms 本地响应交互、低 Token 成本、跨端丝滑滚动。
  - **轨道 2 — Interactive Canvas（沙盒自由画布）**：引入隔离 WebView / iframe 沙盒，追求 Claude Artifacts / Canvas 级别的不设限视觉创意与可编程交互。
- **统一底座**：Gateway 侧统一抽象为 `pkg/genui`，共享同一套能力协商、流式预览、会话日志持久化、版本修订、受控事件回传与权限模型。
- **彻底瘦身**：**不兼容旧 A2UI 1.0  wire 格式、不兼容旧 JSONL `delivery` 历史数据**，重构完成后彻底删除旧代码与旧数据格式。

**非目标**：
- 不在沙盒 Canvas 中开放宿主文件系统/网络/设备权限（Canvas 始终运行在离线、不可信沙盒内）。
- 不为聊天记录里的历史 Canvas 常驻多个 OS WebView（采用「单活舞台 + 静态快照」模型）。

---

## 2. 总体架构总览

### 2.1 系统分层与数据流

```mermaid
flowchart TB
    subgraph Agent["Gateway / Agent 层 (pkg/, 无 MyGo 依赖)"]
        LLM["LLM 推理与工具调用"]
        T1["render_card 工具<br/>(轨道1: 原生卡片)"]
        T2["render_canvas 工具<br/>(轨道2: 自由画布)"]
        PV["GenUI 流式预览跟踪器<br/>(genui_preview.go)"]
        PKG["pkg/genui<br/>Schema / 校验 / 表达式 / 快照 / 限额"]
        STORE["pkg/memory & pkg/transcript<br/>统一 Presentation 日志与投影"]
    end

    subgraph Transport["传输协议层 (pkg/controlapi/protocol & pkg/channels/pico)"]
        CAPS["ClientCapabilities 协商<br/>genui: { card, canvas }"]
        FRAMES["StreamFrame<br/>genui-snapshot / genui-delta / genui-preview"]
        ACTION["interaction.submit<br/>受控事件回传 (Card & Canvas 共用)"]
    end

    subgraph Client["PicoBot 客户端 (app/, MyGo v0.11.1)"]
        APPSTORE["app/internal/store<br/>Card/Canvas 状态与活跃 Stage 管理"]
        CHAT["Chat 消息流<br/>Native Card 渲染 + Canvas 缩略图入口卡"]
        STAGE["Stage 舞台 (桌面 slots.Right / 移动 mobile.Sheet)<br/>单活沙盒 ui.WebView + Card 放大视图"]
        PROTO["mygo.Protocol (canvas://<instanceId>/)<br/>Untrusted 沙盒 + 严格 CSP + 主题注入 + 受控 Bridge"]
    end

    LLM --> T1 & T2
    LLM -. "ToolCallDelta 流式参数" .-> PV
    T1 & T2 --> PKG --> STORE
    STORE --> FRAMES
    PV -. "ephemeral preview" .-> FRAMES
    CAPS <--> Transport
    FRAMES --> APPSTORE
    APPSTORE --> CHAT & STAGE
    STAGE <--> PROTO
    CHAT & PROTO --> ACTION --> LLM
```

### 2.2 双轨路由原则（什么时候用什么）

| 场景特征 | 推荐轨道 | 理由 |
| :--- | :--- | :--- |
| 文本问答、代码解释、常规结论 | 纯 Markdown | 最快、最易复制阅读，不强行套壳 |
| 表单收集、方案多选、审批确认、实时状态/指标、轻量计算器/筛选器、简洁对比/行程/天气 | **Track 1: Native Card** | 嵌入聊天流、启动 0 开销、原生质感、支持 0ms 本地交互 |
| 交互式原理演示、物理/算法/金融模拟器、复杂信息图/海报、架构/流程图、自定义可视化看板、小游戏 | **Track 2: Interactive Canvas** | 完整 HTML/CSS/SVG/Canvas/JS 自由度，在宽阔的右侧 Stage 展示 |
| 宽表、多图表 Card 需要更大视口 | **Track 1 → Stage 展开** | 任意 Card 支持点击「在侧栏展开」借用 Stage 空间 |

---

## 3. 统一核心模型：`pkg/genui`

新建 `pkg/genui` 取代全部 `pkg/a2ui`，保持纯 Go 实现（零 MyGo 依赖）。

### 3.1 统一载体与身份模型

所有生成式 UI 产出统称为 **Artifact / Surface（统一用 `Item` 建模）**，每个实体具备：

```go
package genui

type Kind string

const (
	KindCard   Kind = "card"
	KindCanvas Kind = "canvas"
)

// Item 是会话内一个持久化的生成式 UI 实例（Card 或 Canvas）。
type Item struct {
	InstanceID string    `json:"instanceId"` // Gateway 分配的全局唯一实例 ID
	ID         string    `json:"id"`         // 模型指定的逻辑 ID（同会话内用于更新）
	Kind       Kind      `json:"kind"`       // "card" | "canvas"
	Title      string    `json:"title,omitempty"`
	Revision   uint64    `json:"revision"`   // 单调递增版本号，用于防过期点击与历史切换
	Fallback   string    `json:"fallback"`   // 纯文本/历史降级摘要
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`

	Card   *CardDoc   `json:"card,omitempty"`
	Canvas *CanvasDoc `json:"canvas,omitempty"`
}
```

### 3.2 会话状态机（Snapshot / Operation / Delta）

沿用现有经验证的「**JSONL 日志为唯一提交点 + 有界内存快照投影**」机制，但彻底简化为面向 `Item` 的统一操作集：

```go
type OpKind string

const (
	OpUpsertCard   OpKind = "upsert_card"   // 创建或整体替换一张 Card
	OpPatchCard    OpKind = "patch_card"    // 按 path 更新 Card 的 data，或按 nodeId 局部替换子树
	OpUpsertCanvas OpKind = "upsert_canvas" // 创建或发布 Canvas 新版本（全量源码）
	OpPatchCanvas  OpKind = "patch_canvas"  // 基于上一版本做精确文本替换，生成新 Revision
	OpDelete       OpKind = "delete"        // 删除指定 id 的 Card 或 Canvas
)
```

关键约束（`pkg/genui/limits.go`）：
- 单会话最大活跃实体数：`MaxItems = 64`（超限按最旧淘汰，原子提交）；
- 单张 Card 最大节点数：`MaxCardNodes = 384`，最大深度：`MaxCardDepth = 20`，`data` 上限 `256 KiB`；
- 单个 Canvas 源码上限：`MaxCanvasBytes = 512 KiB`，每个 Canvas 最多保留最近 `MaxCanvasHistory = 5` 个修订快照（支持用户在 Stage 切回 `v1`/`v2`）；
- 单次客户端回传事件 payload 上限：`64 KiB`。

---

## 4. 轨道 1 设计：Native Card（原生响应式卡片）

彻底放弃旧 A2UI 1.0 的「扁平 ID 图 + 双 Catalog + 硬编码 Scene」，改用 **单一嵌套组件树 + 本地响应式数据模型 + 语义化设计 Token**。

### 4.1 文档结构（`CardDoc`）

```go
type CardDoc struct {
	Surface string         `json:"surface,omitempty"` // "default" | "tinted" | "hero" | "outlined" | "plain"
	Accent  string         `json:"accent,omitempty"`  // "brand" | "blue" | "emerald" | "amber" | "rose" | "violet" | "slate"
	Compact bool           `json:"compact,omitempty"` // 紧凑密度
	Stage   bool           `json:"stage,omitempty"`   // 是否建议默认展示“展开到侧栏”提示（如宽表/大看板）
	Data    map[string]any `json:"data,omitempty"`    // 响应式本地数据模型（JSON Pointer 寻址）
	Root    Node           `json:"root"`              // 根组件节点
}
```

模型调用 `render_card` 时直接输出一棵自然可读的嵌套 JSON，不再需要手写几十个 `"id": "c1", "children": ["c2", "c3"]`。只有需要局部 patch 或事件溯源的节点才可选写 `id`。

### 4.2 本地响应式表达式与动作系统（核心突破）

这是让原生卡片从“死表单”变成“活微应用”的关键。

#### 1) 绑定与纯表达式语法
所有动态属性支持三种形态：
- **字面量**：`"Hello"`、`42`、`true`
- **字符串插值 / 表达式**：`"共 {{ count(/items) }} 项，月供 ¥{{ formatNumber(/monthly, 0) }}"`
- **求值对象**（用于非字符串属性如 `value`、`visible`、`disabled`、`tone`）：`{ "$": "(/price * /qty) * (1 - /discount)" }` 或直接路径绑定 `{ "@": "/user/name" }`

内置安全求值器（`pkg/genui/expr`，零外部脚本、步数与深度严格受限）：
- **算术**：`+`, `-`, `*`, `/`, `%`, `round(x, d)`, `floor(x)`, `ceil(x)`, `abs(x)`, `min(...)`, `max(...)`, `clamp(x, lo, hi)`, `pow(x, y)`
- **比较与逻辑**：`==`, `!=`, `<`, `<=`, `>`, `>=`, `&&`, `||`, `!`, 三元 `cond ? a : b`
- **集合聚合**：`count(arr)`, `sum(arr, field?)`, `avg(arr, field?)`, `filterCount(arr, field, eqVal)`
- **格式化**：`formatNumber(n, decimals)`, `formatCurrency(n, code)`, `formatPercent(n, decimals)`, `formatDate(iso, pattern)`
- **校验函数**：`required(v)`, `email(v)`, `numeric(v, min?, max?)`, `length(v, min?, max?)`, `regex(v, pat)`

#### 2) 节点级条件渲染与列表迭代
任意 `Node` 都支持统一控制属性：
- `visible`：布尔表达式，为 `false` 时不渲染也不参与表单校验；
- `each`：列表绑定路径（如 `"/items"`），子作用域内可用 `@item`、`@index`；支持可选 `filter` 表达式实现 **0ms 本地筛选**！

#### 3) 统一动作模型（`Action`）
动作不再只等于“发给大模型”，而是明确区分 **本地即时动作** 与 **服务端回传动作**：

```json
// 1. 本地状态修改（0ms 响应，不触发 LLM）
{ "type": "set", "path": "/tab", "value": "yearly" }
{ "type": "toggle", "path": "/items/0/done" }
{ "type": "inc", "path": "/guests", "by": 1, "min": 1, "max": 10 }
{ "type": "reset", "path": "/filters" }
{ "type": "batch", "actions": [ ... ] }

// 2. 服务端事件回传（触发 Agent 继续执行，沿用严格防过期与权限策略）
{
  "type": "submit",
  "event": "book_hotel",
  "validate": true,
  "payload": { "hotelId": { "@": "@item/id" }, "guests": { "@": "/guests" } },
  "userMessage": "选择 {{ @item/name }}，{{ /guests }} 位入住"
}

// 3. 本地导航与舞台动作
{ "type": "openUrl", "url": "https://..." }
{ "type": "openStage" }
```

### 4.3 精炼高表现力组件体系（25 个正交原语）

彻底废除 4 个硬编码 Scene，用以下高质感通用原语覆盖一切原生场景：

#### A. 布局与容器（8 个）
| 组件 | 核心能力 | 质感升级点 |
| :--- | :--- | :--- |
| `Stack` | 合并旧 Row/Column：`dir` (`col`/`row`), `gap` (`none`/`xs`/`sm`/`md`/`lg`), `wrap`, `align`, `justify`, `surface`, `accent`, `padding` | 支持嵌套表面层次（`tinted`/`outlined`/`hero`），替代死板的单层 Card |
| `Grid` | 响应式等宽网格：`cols` (1..6), `minWidth` (rem), `gap`, 支持 `span` | 自动防止孤儿行，适配桌面与移动端 |
| `Overlay` | **新增**：底层视觉（`background` 图片或氛围渐变 + 可选 `scrim` 暗化遮罩）+ 前景插槽（左上/右上角标 + 底部标题区） | 直接拼出杂志封面、天气 Hero 头图、地点海报卡 |
| `ScrollRow` | 横向滑动卡片条，带固定卡片宽度与滚动提示 | 替代 `List(direction=horizontal)`，更直观 |
| `Tabs` | 选项卡切换，可绑定本地 `path`（也可局部状态） | 带滑动指示器过渡动效 |
| `Collapsible` | 折叠面板，支持双向绑定 `open` | 平滑展开/收起 |
| `Modal` | 原生弹层 | 复杂详情/确认弹窗 |
| `Divider` | 分割线（支持可选居中标签文字） | 清晰分段 |

#### B. 展示与视觉（11 个）
| 组件 | 核心能力 | 质感升级点 |
| :--- | :--- | :--- |
| `Text` | 支持 Markdown；`role`: `display`/`title`/`heading`/`body`/`caption`/`mono`；`tone`: `default`/`muted`/`accent`/`success`/`warning`/`danger`；`tabular` 等宽数字 | `display` 轻松做出大号温度/价格/核心数字 |
| `Metric` | 标签 + 核心值 + 单位 + `delta` 涨跌胶囊 + 图标 + **可选内嵌 `sparkline` 数组** + `accent` | 一行配置出金融/监控级 KPI 磁贴，数值变化带滚动动画 |
| `Badge` | 胶囊标签：`text`, `tone`, `icon`, `style` (`soft`/`solid`/`outline`) | 信息标记更丰富 |
| `Callout` | **新增**：左侧语义色条 + 图标 + 标题 + 内容 | 替代纯文字 Note，突出结论、风险与建议 |
| `Timeline` | **新增**：有序步骤/行程/进度线（`time`/`badge`/`title`/`subtitle`/`detail`/`meta`/`image`/`status`） | 把旧 `TravelPlan` 泛化为通用组件，适用于物流、日程、流程 |
| `Image` | `url`, `ratio` (`16:9`/`4:3`/`1:1`/`21:9`), `fit`, `radius`, `caption` | 支持点击查看大图 |
| `Graphic` | **新增**：受控白名单多色矢量 SVG 画布（`viewBox`, `elements` 白名单标签：`<path>/<circle>/<rect>/<line>/<polygon>/<polyline>/<g>/<linearGradient>/<text>`，禁用脚本与外链） | 替代硬编码天气插画，模型可绘制彩色状态插图、结构徽章 |
| `Progress` / `Meter` | 进度条与阈值仪表，支持动画过渡与百分比展示 | 保留并增强动效 |
| `Chart` | `bar`/`line`/`area`/`pie`/`donut`/`sparkline`，支持多系列、堆叠、参考阈值线（`referenceLine`）、悬停数值提示 | 补齐参考线与入场动效 |
| `Table` | 排序、内置前端搜索筛选、单元格支持文本/Badge/Progress、行点击事件 | 支持一键在 Stage 中宽屏查看 |
| `Code` / `Diff` / `Media` | 代码高亮、Unified/Split Diff；**`Media` 接入 MyGo 原生 `ui/video` 与音频播放** | 彻底告别“只能点外链”的假播放器 |

#### C. 交互输入（6 个）
| 组件 | 核心能力 |
| :--- | :--- |
| `Button` | `text`, `icon`, `variant` (`primary`/`secondary`/`ghost`/`danger`), `action`, `disabled`, `loading` |
| `TextField` | 单行/多行/数字/密码，双向绑定 `path`，内置 `checks` 校验与实时错误提示 |
| `Choice` | 合并单选/多选：`style` (`chips`/`segmented`/`radio`/`dropdown`), `multiple`, 双向绑定 `path` |
| `Switch` / `CheckBox` | 布尔切换，双向绑定 `path` |
| `Slider` | 连续/步进滑块，带实时数值标签，拖动手柄时本地表达式 60fps 联动刷新 |
| `Stepper` / `DateTime` | **新增 `Stepper`**（`- 2 +` 数量步进器）与日期时间选择器 |

### 4.4 设计系统与暗/亮色自适应

- 模型**永远只传语义 Token**（`surface`、`accent`、`role`、`tone`、`gap`），客户端在 `app/internal/ui/genui/design.go` 中根据当前 `ui.Theme`（亮色/暗色 + 聊天宽度/Stage 宽度）统一计算色板混色、对比度、阴影与圆角，保证任何情况下都不会出现“暗色模式下黑字黑底”或“审美翻车”。
- 动效接入 [app/internal/ui/motion](/Users/lee/GolandProjects/picoclaw/app/internal/ui/motion) 与 MyGo `ui/motion.go`：卡片首帧淡入微移、数字过渡、图表生长、按压缩放。

---

## 5. 轨道 2 设计：Interactive Canvas（沙盒自由画布）

### 5.1 文档结构（`CanvasDoc`）

```go
type CanvasKind string

const (
	CanvasHTML    CanvasKind = "html"    // 自包含单文件 HTML + CSS + JS
	CanvasSVG     CanvasKind = "svg"     // 纯矢量信息图 / 架构插图
	CanvasMermaid CanvasKind = "mermaid" // 流程图 / 时序图 / 状态图 / ER 图 / 思维导图
)

type CanvasDoc struct {
	Kind        CanvasKind `json:"kind"`                  // "html" | "svg" | "mermaid"
	Source      string     `json:"source"`                // 完整源码
	Summary     string     `json:"summary,omitempty"`     // 一句话简介（展示在聊天入口卡）
	Interactive bool       `json:"interactive,omitempty"` // 是否包含可回传 Agent 的交互动作
	AspectHint  string     `json:"aspectHint,omitempty"`  // "auto" | "wide" | "tall" | "square"
}
```

### 5.2 工具增量修订：`patch_canvas`

当用户对已有 Canvas 提修改意见（例如“把图表改成柱状图、右上角加个重置按钮”）时，模型无需重新生成几百行完整 HTML，可调用 `render_canvas` 的 `edits` 参数做精确 `old_text -> new_text` 替换：
- Gateway 在当前最新 `Revision` 上原子应用所有 edits，校验通过后生成 `Revision + 1`；
- 若某段 `old_text` 未命中，直接返回清晰错误让模型修正，避免静默破坏页面；
- 客户端支持在 Stage 顶部工具栏切换历史版本（`v1` / `v2` / `v3`）。

### 5.3 MyGo v0.11.1 沙盒运行时架构（核心安全设计）

完全遵循 MyGo v0.11.1 的官方不可信页面隔离模型（`Untrusted` + 独立自定义 Scheme）：

```mermaid
sequenceDiagram
    participant Stage as PicoBot Stage UI (Go)
    participant Proto as mygo.Protocol (canvas://)
    participant WV as ui.WebView (Untrusted: true)
    participant Store as AppStore / Gateway

    Stage->>Proto: 注册当前活跃 Canvas (instanceId, revision, HTML, theme)
    Stage->>WV: LoadURL("canvas://<instanceId>/v<rev>/index.html")
    WV->>Proto: GET /v<rev>/index.html
    Proto-->>WV: HTML + 严格 CSP Header + 注入宿主 Theme CSS & picoclaw Bridge
    WV->>Proto: GET /_pico/lib/mermaid.min.js (仅按需、离线只读)
    Proto-->>WV: 嵌入的静态运行时
    Note over WV: 页面渲染完成，Stage 延迟 150ms 调用 CapturePage() 生成缩略图缓存
    Note over Stage,WV: 宿主切换深/浅色主题时，调用 ThemeEvent.EmitPage(wv.Page(), vars) 实时同步
    WV->>Proto: POST /_pico/action (JSON <= 64KiB)
    Proto->>Proto: 校验 CallerPage == 活跃 Canvas Page && Host == instanceId
    Proto->>Store: 走统一 interaction.submit 回传 Gateway (用户输入，非授权)
```

#### 安全边界清单（缺一不可）
1. **强制 `PageOptions.Untrusted: true`**：
   - 彻底禁止访问任何 MyGo 绑定 Go 方法与 `window.mygo.window`；
   - 屏蔽 `Broadcast` 与窗口级 `Emit`，仅允许定向 `EmitPage` 推送主题变量或回执；
   - 默认拒绝相机/麦克风/定位/通知权限、拒绝静默下载、拒绝跨源导航。
2. **一画布一 Origin**：URL 形态为 `canvas://<instanceId>/v<rev>/index.html`，不同 Canvas 天然同源隔离，无法互读 `localStorage` / `sessionStorage`。
3. **严格离线 CSP Header**（由 `mygo.Protocol` 服务端强制下发，模型无法覆写）：
   ```http
   Content-Security-Policy:
     default-src 'none';
     script-src 'self' 'unsafe-inline';
     style-src 'self' 'unsafe-inline';
     img-src 'self' data: blob:;
     font-src 'self' data:;
     connect-src 'self';
     media-src data: blob:;
     frame-src 'none';
     object-src 'none';
     base-uri 'none';
   ```
   - `connect-src 'self'` 仅允许访问同源 `/_pico/action` 和 `/_pico/lib/*`，**零外网请求，彻底杜绝数据外泄与第三方追踪**。
4. **外链与弹窗拦截**：
   - `Page.OnWillNavigate`：阻止除当前 `canvas://<instanceId>/` 以外的一切导航；
   - `Page.SetWindowOpenHandler`：拦截 `window.open` / `target="_blank"`，若为合法 `http(s)://` 外链，在原生端弹出 Toast/确认提示后再由宿主 `OpenURL` 打开。
5. **受控前端 Bridge（自动注入 `window.picoclaw`）**：
   ```ts
   interface PicoClawCanvasBridge {
     // 读取当前宿主主题与语义色板
     readonly theme: { dark: boolean; vars: Record<string, string> }
     // 监听宿主主题切换
     onThemeChange(cb: (theme: { dark: boolean; vars: Record<string, string> }) => void): () => void
     // 向 Agent 提交受控交互事件（后端校验 instanceId + revision，等价于用户输入）
     sendAction(name: string, payload?: Record<string, unknown>, userMessage?: string): Promise<void>
     // 请求复制文本到剪贴板（由原生端执行并 Toast 提示）
     copyText(text: string): Promise<void>
   }
   ```
   底层实现通过同源 `POST /_pico/action` + `http.MaxBytesReader(w, r.Body, 64<<10)` 与 `mygo.CallerPage(r.Context())` 严格校验来源页。

### 5.4 视觉融合与内置离线运行时

解决“WebView 看起来像突兀嵌入的网页”的核心手段：
1. **自动注入设计基底 CSS（`/_pico/base.css`）**：
   - 自动映射 PicoBot 的 [theme.Palette](/Users/lee/GolandProjects/picoclaw/app/internal/ui/theme) 到标准 CSS Variables：`--bg`, `--surface`, `--surface-2`, `--text`, `--text-muted`, `--line`, `--accent`, `--accent-soft`, `--success`, `--warning`, `--danger`, `--radius`, `--font-sans`, `--font-mono`；
   - 提供现代排版 reset、平滑滚动条与 `body { background: transparent; color: var(--text); }`，配合 `WebViewOptions{Transparent: true}`，使 Canvas 与右侧 `slots.Right` 视觉无缝融合。
2. **极简离线运行时资产（通过 `embed.FS` 打包在 `app/` 内）**：
   - `mermaid.min.js`（支撑 `kind: "mermaid"` 离线开箱即用，外加缩放/平移/主题自适应包装页）；
   - `svg-viewer.html`（支撑 `kind: "svg"` 的缩放、平移、背景网格切换、高清导出）；
   - 可选轻量 `katex` / `chart` helper（严格控制包体积，不引入臃肿 CDN 依赖）。

### 5.5 生命周期与性能架构：「单活 Stage + 静态快照」

- **桌面端**（[desktop.go](/Users/lee/GolandProjects/picoclaw/app/internal/ui/shell/desktop.go)）：
  - 整个主窗口**仅维护 1 个常驻复用的 `*mygo.WebView`** 托管在右侧 `slots.Right` Stage 控制器中；
  - 顶部工具栏提供：标题 + 版本选择器（`v1/v2`）+ 视图切换（`预览` / `源码`）+ `重新加载` + `导出`（PNG 通过 `CapturePage()`、PDF 通过 `Page.PrintToPDF()`、HTML/SVG 源码通过系统保存对话框）+ `全屏/收起`。
- **移动端**（[mobile.go](/Users/lee/GolandProjects/picoclaw/app/internal/ui/shell/mobile.go)）：
  - 复用现有 `mobile.Sheet`（支持 55% / 90% 抽屉与全屏模式）挂载同一套 Stage 视图；Sheet 关闭时停止渲染重负载动画，不占用聊天列表滚动帧率。
- **聊天消息流入口卡**：
  - 消息流里**永远是纯原生 MyGo 卡片**：显示 Canvas 类型图标、标题、简介、版本号徽章、以及一张异步缓存的缩略图（由 Stage 首次加载完成时 `CapturePage()` 截取并写入本地临时/缓存目录，按 `instanceId@rev` 索引）；
  - 点击卡片立即打开并聚焦右侧 Stage / 移动端 Sheet。
- **Web 客户端（`web/frontend/`）**：
  - 使用完全相同的 `genui` 协议，在右侧抽屉通过 `<iframe sandbox="allow-scripts" srcdoc="..." csp="...">` + `postMessage` 渲染，零额外后端适配成本。

---

## 6. 传输协议、流式预览与持久化重构

### 6.1 能力协商（`ClientCapabilities`）

清理旧的 `A2UI *A2UIClientCap`（不再区分版本号与多 Catalog），在 `pkg/bus/capabilities.go` 与 `pkg/controlapi/protocol/capabilities.go` 中替换为简洁的 `GenUI` 能力声明：

```go
type GenUIClientCap struct {
	Card   bool     `json:"card,omitempty"`   // 支持轨道 1 原生响应式卡片
	Canvas []string `json:"canvas,omitempty"` // 支持的轨道 2 类型，如 ["html","svg","mermaid"]
}
```

- PicoBot 桌面/移动端：`GenUI: &GenUIClientCap{Card: true, Canvas: []string{"html", "svg", "mermaid"}}`
- Web 前端：`GenUI: &GenUIClientCap{Card: true, Canvas: []string{"html", "svg", "mermaid"}}`（可先开 `Canvas`，`Card` 渐进或同步实现）
- 飞书 / Telegram / 企业微信等纯文本渠道：`GenUI: nil`，自动只收到高质量 `fallback` 文本摘要。

### 6.2 StreamFrame 活动帧

替换 `ActivityA2UISurface` / `ActivityA2UIPreview`，统一为：

| Activity Type | Event | 负载 | 说明 |
| :--- | :--- | :--- | :--- |
| `genui-snapshot` | `activity.snapshot` | `{ epoch, sequence, pendingActions, items }` | 连接/刷新会话时一次性同步所有活跃 Card 与 Canvas 元数据及当前版本 |
| `genui-delta` | `activity.delta` | `{ epoch, sequence, ops, previewId }` | 原子提交 `OpUpsertCard` / `OpPatchCard` / `OpUpsertCanvas` / `OpPatchCanvas` / `OpDelete` |
| `genui-preview` | `activity.delta` | `{ previewId, kind, state, title, revision, card?, canvasChunk? }` | 工具调用参数流式生成期间的临时预览（Card 增量解析渲染；Canvas 显示实时构建进度/源码流并在右侧 Stage 预热） |

交互回传帧 `interaction.submit` 统一为：

```go
type InteractionSubmitPayload struct {
	ClientMsgID string          `json:"client_msg_id"`
	Kind        string          `json:"kind"` // "genui"
	Event       json.RawMessage `json:"event"` // genui.ClientEvent{ InstanceID, ID, Kind, Revision, Name, Payload, UserMessage }
	Stream      bool            `json:"stream,omitempty"`
}
```

### 6.3 流式预览升级（`pkg/agent/genui_preview.go`）

- 观察 `render_card` 的 `ToolCallDelta`：通过增量 JSON 补全解析器实时输出可渲染的 `CardDoc` 预览（与旧 `a2ui_preview.go` 相同的 80ms 节流 + 内容哈希去重），提交后无缝原地替换。
- 观察 `render_canvas` 的 `ToolCallDelta`：一旦解析出 `title` 和 `kind`，立刻在聊天流展示“正在构建 Canvas…”动态原生卡，同时可选在右侧 Stage 实时流式展示源码生成进度；工具提交瞬间自动切入沙盒渲染态，彻底消除“等待 10 秒黑屏后突然弹窗”的焦虑感。

### 6.4 持久化与旧数据清理策略（Breaking Change）

用户明确要求**不兼容旧逻辑，旧代码与旧数据全部清理**：

1. **JSONL 日志格式升级**：
   - 在 [pkg/transcript/record.go](/Users/lee/GolandProjects/picoclaw/pkg/transcript/record.go) 中，用 `Presentation *genui.Delta`（字段名 `presentation`）取代旧的 `Delivery *a2ui.Changes[T]`（字段名 `delivery`）。
   - `SessionMeta` 中移除旧 `CardSequence`，替换为 `PresentationVersion`（schema version = 2）与 `GenUISequence`。
2. **旧数据清理机制**：
   - **扫描隔离与跳过**：`scanRecords` 不再保留任何 `a2ui.Delta` 解码分支；遇到历史 JSONL 中残留的旧 `delivery` 行，直接视为废弃记录跳过（不影响旧会话里的纯文本对话消息），或在首次打开旧会话/执行清理命令时重写压实 JSONL，物理清除旧 `delivery` 行；
   - **客户端缓存清理**：PicoBot 启动时若检测到旧版 `a2ui` 状态缓存或快照文件，自动删除并重建为 `genui` 缓存目录（含 Canvas 缩略图缓存，带容量上限如 50 MiB LRU 清理）。
   - **CLI / 维护工具**：提供一次性清理逻辑（或在启动迁移中静默执行），将旧的纯 A2UI 卡片元数据从本地会话存储中彻底抹除，不留任何兼容分支。

---

## 7. Agent 工具接口与高审美 Prompt 设计

### 7.1 两个独立工具，职责零歧义

在 `pkg/tools/integration/` 下建立两个清晰的工具（替代旧 `a2ui.go`）：

1. **`render_card`**（当 `caps.GenUI.Card == true` 时注册）：
   - 参数：`id`（可选，复用则更新）、`mode`（`replace` | `patch`）、`card`（`CardDoc`）、`patches`（局部 data/node 补丁）、`fallback_text`。
   - 场景引导：表单、筛选、对比、看板、日程、状态监控、实时计算器——强调善用 `Overlay`/`Timeline`/`Callout`/`Metric(sparkline)`/`surface` 层次与本地 `set`/`toggle`/表达式。
2. **`render_canvas`**（当 `len(caps.GenUI.Canvas) > 0` 时注册）：
   - 参数：`id`（稳定逻辑 ID）、`title`、`kind`（`html` | `svg` | `mermaid`）、`summary`、`source`（新建或全量更新）或 `edits`（`[{old_text, new_text}]` 增量修改）、`interactive`、`fallback_text`。
   - 场景引导：信息图、架构/流程图、物理/算法/数据交互模拟、复杂可视化原型、小应用。

### 7.2 审美基线 Prompt（决定产出惊艳度的 50%）

系统提示词不再只堆砌字段清单，而是注入明确的**设计准则**：
- **Card 设计准则**：建立清晰的信息层级（Display/Title → 核心指标/视觉焦点 → 结构化细节 → 动作区）；凡能本地计算的交互（滑块、筛选、切换、清单计数）一律用本地表达式与 `set`/`toggle`，避免无意义的 LLM 往返；合理运用 `Overlay`、`Callout`、`Timeline` 与语义 `surface`/`accent` 制造节奏感。
- **Canvas 设计准则**：
  - 必须基于注入的 CSS 变量（`var(--bg)`, `var(--surface)`, `var(--text)`, `var(--accent)`）自适应亮/暗主题，禁止写死刺眼纯白背景；
  - 禁止引用任何外部 CDN / Google Fonts / 外链图片，所有图形与交互完全自包含离线运行；
  - 注重排版留白、响应式宽度（同时适配 420px 右侧分栏与全屏舞台）、微交互反馈与清晰的数据可读性；
  - 若是可操作工具，通过 `window.picoclaw.sendAction(...)` 提供有意义的回传闭环。

---

## 8. 代码重构与旧代码/旧数据清理清单

重构完成后，以下旧模块与文件**全量删除，不保留兼容壳**：

### 8.1 需彻底删除的旧目录与文件

| 模块 | 待删除路径 | 替代目标 |
| :--- | :--- | :--- |
| 旧协议与内核 | `pkg/a2ui/`（整个目录，含 `scenes.go`、`layout.go`、`catalog.go`、`replay.go`、`snapshot.go` 及全部测试） | `pkg/genui/` |
| 旧 Agent 工具与预览 | `pkg/tools/integration/a2ui*.go`<br>`pkg/agent/a2ui_preview*.go`<br>`pkg/agent/prompt_a2ui_test.go` | `pkg/tools/integration/genui_card.go`<br>`pkg/tools/integration/genui_canvas.go`<br>`pkg/agent/genui_preview*.go` |
| 旧通道分发 | `pkg/channels/pico/a2ui*.go`<br>`pkg/channels/a2ui_test.go` | `pkg/channels/pico/genui*.go` |
| 旧原生渲染器与示例 | `app/internal/ui/a2ui/`（整个目录，含旧 `weather.go`、`scenes.go` 等）<br>`app/examples/a2ui/`<br>`app/internal/ui/chat/a2ui_*_test.go`<br>`app/internal/store/a2ui_test.go` | `app/internal/ui/genui/`（Native Card 渲染器）<br>`app/internal/ui/stage/`（Canvas 沙盒舞台 + Card 展开视图）<br>`app/examples/genui/` |

### 8.2 需同步改造的核心文件

- **能力与协议**：`pkg/bus/capabilities.go`、`pkg/bus/types.go`、`pkg/controlapi/protocol/capabilities.go`、`pkg/controlapi/protocol/agui_events.go`、`web/frontend/src/features/chat/agui-protocol.ts`
- **持久化与日志**：`pkg/transcript/record.go`、`pkg/memory/records.go`、`pkg/memory/session_view.go`、`pkg/memory/session_query.go`、`pkg/memory/jsonl.go`（彻底移除 `a2ui.Delta` / `a2ui.Replay` / `a2ui.Snapshot` 引用，增加旧 `delivery` 行静默忽略与压缩清理）
- **PicoBot Store & UI**：
  - `app/internal/store/cards.go` → 重构为 `app/internal/store/genui.go`（同时管理 Card、Canvas、修订历史与当前 Stage 选中项）
  - `app/internal/store/timeline.go`、`stream_frames.go`、`conversation.go`、`state.go`
  - `app/internal/ui/shell/shell.go`：将 `slots.Right` 占位替换成真实 `Stage` 接口（支持标题栏、版本切换、关闭、全屏）
  - `app/internal/ui/chat/rows.go`：渲染 `genui` 消息（Card 原位渲染 / Canvas 缩略图入口卡）
  - `app/main.go`：注册只读 `canvas://` 自定义 `mygo.Protocol`，并把 `*mygo.Window` 注入 Stage 控制器以创建复用沙盒 WebView。

---

## 9. 分阶段实施路线与验收标准

### 阶段 1：核心底座 `pkg/genui` + 协议与存储替换（Gateway 侧）
- 实现 `pkg/genui`（`Item`、`CardDoc`、`CanvasDoc`、安全表达式求值器 `expr`、校验与限额、`Snapshot`/`Replay`、`PatchCanvas`、`CompileCardPreview`）。
- 更新 `pkg/bus`、`pkg/controlapi/protocol`、`pkg/transcript`、`pkg/memory`、`pkg/channels/pico`。
- 实现 `render_card` 与 `render_canvas` 工具、`pkg/agent/genui_preview.go` 与新版审美 Prompt。
- **验收**：根目录 `go test -race ./...` 全绿，覆盖表达式安全（防死循环/超深/除零）、Canvas Patch 原子性、旧 JSONL `delivery` 行清理与忽略、防过期事件校验。

### 阶段 2：Stage 舞台 + Interactive Canvas 沙盒（客户端轨道 2）
- 改造 `app/internal/ui/shell/shell.go` 接入真实 `Stage`（桌面 `slots.Right` + 移动 `mobile.Sheet`）。
- 实现 `app/internal/ui/stage/`：单活 `*mygo.WebView`、`canvas://<instanceId>/` 自定义协议、`Untrusted: true` + 严格 CSP + 外链拦截 + 主题变量实时同步（`EmitPage`）+ `window.picoclaw` Bridge + `CapturePage()` 缩略图缓存 + PNG/PDF/源码导出 + 历史版本切换。
- 在聊天流实现 Canvas 原生入口卡与流式构建态。
- **验收**：
  - 安全验证：沙盒内调用 `window.mygo` 失败、发起外网 `fetch` 被 CSP 阻断、跨 Canvas 无法读写彼此存储、`window.open` 被拦截；
  - 视觉验证：切换亮/暗主题 0 闪烁同步；长对话滚动 20 张历史 Canvas 仅 1 个活 WebView，内存稳定。

### 阶段 3：Native Card 2.0 渲染器（客户端轨道 1）
- 实现 `app/internal/ui/genui/`：响应式数据绑定 + 本地 `set`/`toggle`/`inc`/`batch` + `visible`/`each` + 25 个正交原语（重点打磨 `Overlay`、`Timeline`、`Callout`、`Metric+Sparkline`、`Graphic`、`Chart`、`Table`、真实 `Media` 播放）+ 语义化 `surface`/`accent` 设计系统 + MyGo 过渡动效 + 一键展开到 Stage。
- 编写 `app/examples/genui/` 展示集（覆盖：天气 Hero 封面、房贷实时计算器、可筛选比价卡、行程时间轴、带 Sparkline 的数据看板、互动信息图 Canvas、Mermaid 架构图 Canvas）。
- **验收**：
  - `cd app && go test -race -tags goolm ./...` 与 `GOFLAGS=-tags=goolm go tool mygo vet .` 全绿；
  - 使用 MyGo `ui.NewTester` 覆盖桌面最小窗口、移动端触摸/键盘弹起、本地滑块联动计算（零服务端请求）、条件显隐、表单校验与服务端回传。

### 阶段 4：全量清理与收尾
- 按第 8 节清单删除所有旧 `a2ui` 代码、测试、示例与本地化废弃文案，清理 Web 前端旧 `a2ui` 类型定义。
- 端到端真机/桌面回归测试（`CGO_ENABLED=1 GOFLAGS=-tags=goolm go tool mygo dev`），确认旧会话自动清理旧卡片残留且纯文本记录完整无损。

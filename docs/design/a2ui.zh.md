# PicoClaw 动态界面

## 调用链

```mermaid
flowchart TD
    Tool[Agent render_a2ui] --> Validate[官方 Schema 与目录校验]
    Resource[MCP Server ui://] --> Policy[来源和权限校验]
    Policy --> Validate
    Validate --> State[按会话保存标准 Surface]
    State --> Journal[JSONL 与历史分叉]
    State --> Activity[AG-UI a2ui-surface]
    Journal --> Activity
    Activity --> Web[CopilotKit v2 Activity]
    Activity --> Native[MyGo 原生组件]
    Web --> React[A2UI React 和目录]
    React --> Sandbox[McpApp 双层 iframe]
    Native --> View[受限 WebView 和 AppBridge]
    React --> Action[A2UI action]
    Native --> Action
    Action --> Guard[会话、版本、来源与权限检查]
    Guard --> Tool
    Guard --> Approval[工具审批和 MCP 调用]
```

## 工具配置

`tools.render_a2ui.enabled` 控制界面发布，`tools.read_a2ui_catalog.enabled` 控制目录查询。
两项默认开启。配置加载时严格校验字段，动态界面只接受 A2UI 1.0。

## 消息和存储

[协议说明](../reference/gateway-api.md#interactive-surfaces)给出了握手和事件格式。
[目录](../../pkg/a2ui/schema)是组件契约来源。模型以标准消息创建、更新和删除界面。
Gateway 对同一个会话串行提交，失败不发布。每次只推送受影响的 Surface，使用一个包含当前组件和数据的
createSurface 作为完整 Activity 内容。重连无需从第一条事件开始播放。一次性输入保存在客户端，
模型只接收事件声明的上下文。未提交的本地编辑不保证跨刷新保留。

历史记录保存变更涉及的标准消息及必要的业务信息。分叉重新分配版本标识。
MCP 来源与工具授权由 Gateway 保存，前端不能指定服务器。用户提交经过来源、会话、版本、
时间戳和请求 ID 检查。工具请求仍需经过注册表和权限策略。生成的 HTML 仅在受限沙箱执行，
没有应用工具授权。MCP 应用使用受信资源，预留 /input、/result、/context，业务联动使用 /shared。

## 组件迁移表

| 原能力 | 当前组件或处理方式 |
|---|---|
| Stack | Basic Row、Column |
| Text、Image、Divider、Tabs、Modal、Button、TextField、CheckBox、Slider | 同名 Basic 组件 |
| Choice、DateTime、Media | ChoicePicker、DateTimeInput、AudioPlayer 或 Video |
| Grid、Overlay、ScrollRow、Collapsible、Split、Accordion、Popover | 同名 Custom 布局组件，使用子组件 ID |
| Chart、Gauge、Meter、Progress、Sparkline | 同名 Custom 可视化组件，Web 使用 ECharts 和原生进度控件，MyGo 使用原生控件 |
| Table、Comparison | Custom 表格，Web 使用 TanStack Table |
| Metric、Badge、Callout、Hero、Timeline、KeyValue、MediaList、Tree、Breadcrumbs | 同名 Custom 展示组件 |
| Graphic、Code、Diff | 同名 Custom 组件 |
| RangeSlider、Combobox、TokenField、Calendar、NumberInput、Rating、ColorPicker、ToggleGroup、Switch、Stepper | 同名 Custom 输入组件，标准数据路径绑定 |
| HTML、SVG、Mermaid 画布 | Custom Html、SVG、Mermaid |
| 服务器应用 | MCP Catalog McpApp，资源由 MCP Server 提供 |
| 数据引用、条件、校验 | @path、@call、@checks，复杂计算由工具或受限应用完成 |
| 增量编辑、删除、历史恢复 | updateComponents、updateDataModel、deleteSurface 和完整 Activity |
| 未完成的工具参数 | 只展示工具执行状态，完整消息通过校验后才能交互 |

此表描述能力归属。不同平台的显示细节和可编辑项需要分别验证。
原有表达式、任意脚本桥、未完成的 JSON 预览不再作为可执行输入。

## 平台实现边界

Web 使用 CopilotKit v2 的受控消息视图、内置推理与工具展示、Activity 注册、附件列表和附件渲染。
输入区复用文本框和发送按钮，宿主负责拖放、命令、录音限制、排队、插队以及各分屏的草稿。
完整的 CopilotChatView、运行时线程管理和云端 Agent 不参与执行。
[Web 依赖和补丁](../../web/frontend/README.md)记录了 SDK 的 Zod 版本约束与沙箱引用来源设置。

MyGo 直接消费标准消息，复用原生布局、表单、图表和编辑控件。平台适配层处理 Basic 函数和绑定。
日期、货币、复数和嵌套字符串格式化可能和浏览器有差异。MyGo 拒绝 tel 链接。
跨端只依赖 Basic 函数。MCP 目录用于 McpApp 组件，禁止模型从函数表达式直接发起 MCP 调用。
主机为授权工具预留 360 秒。Gateway 在收到应用工具请求时启动 350 秒预算，覆盖排队、审批及工具调用。第三方应用仍需检查自身 SDK 请求超时。

历史版本从标准日志重建，每个 Surface 最多保留 4 个只读检查点，合计上限 256 KiB。
不保留可执行的 MCP 历史程序。客户端切回当前版本后才能提交交互。
会话最多保留 32 个活跃 Surface，超出数量时归档最早的未触及界面并保留文本。
停止执行时回滚本轮已成功投递的界面，其他轮次独立保留。

## 验证入口

- [Go Schema 用例](../../pkg/a2ui/schema_test.go)逐条应用六个未修改的官方示例并核对重新打开后的组件和数据。
- [跨端样例](../../testdata/protocol-fixtures/catalog.json)同时覆盖图形、代码、差异、对比和媒体列表的交互。
- 在 web/frontend 运行 `pnpm test:ag-ui`，使用临时 Gateway、真实会话存储及脚本模型。
  同一份动态界面经过 AG-UI SDK、生产消息处理和官方 React Renderer 验证。
- 在 app 运行 `go test -race -tags goolm ./...` 和 `GOFLAGS=-tags=goolm go tool mygo vet .`。
- 在根目录运行 `go test ./pkg/a2ui -bench BenchmarkSurfaceStream -benchtime=20000x -benchmem`。
  该测试只测量单一 Surface 的 Gateway 状态更新，不含模型、磁盘、网络和客户端渲染。

## 依赖与本地部署

| 用途 | 验证版本 | 许可证或约束 |
|---|---|---|
| Web 聊天和 Activity | CopilotKit React Core 1.93.1 的 v2 入口 | MIT。使用受控视图，不启用 selfManagedAgents、Copilot Cloud 或商业服务 |
| AG-UI | client、core 1.0.6 | MIT |
| A2UI | React 0.17.2、web_core 0.19.0、catalog-mcp 0.3.1、sandbox 0.1.1、markdown-it 0.2.7 | Apache-2.0 |
| MCP Apps | ext-apps 1.7.5 | 包清单标注 MIT，随附许可说明 MIT 与 Apache-2.0 的过渡，保留两者声明 |
| 服务端 | MCP Go SDK 1.9.0、jsonschema/v6 6.0.3 | 使用现有 MCP SDK，新增 JSON Schema 校验器 Apache-2.0 |
| 原生界面 | MyGo 0.11.1 | MIT。桌面和移动端共享状态与视图 |
| 扩展视图 | ECharts 6.1.0、TanStack Table 8.21.3、Mermaid 13.0.0、diff 9.0.0 | Web 分别为 Apache-2.0、MIT、MIT、BSD-3-Clause。原生使用随包分发的 Mermaid 11.17.2 |

Web 使用 [CopilotKit 公开组件](https://docs.copilotkit.ai/reference/v2)。
其 [a2ui 属性](https://docs.copilotkit.ai/generative-ui/a2ui) 所示的旧版本接入与这里的 1.0 线格式不同。
本项目把 Activity 内容交给 [官方 React Renderer](https://a2ui.org/reference/renderers/)。
MCP 组件遵循 [官方嵌入约定](https://a2ui.org/guides/mcp-apps-in-a2ui/)。
不运行额外的 Node 服务。前端依赖的编译产物由现有 Go 启动器提供。

## 迁移验证记录

本次测量以 Git 提交 `ed80c9d6` 为起点。该提交早于工作区已存在的 CopilotKit 改造，
因此差值包含两次改造。生产代码按 pkg、app、web 目录下 Go、TS、TSX、JS、MJS 和 CSS 的
物理行统计，排除测试、依赖和构建输出。Schema 和示例 JSON 单独存放，不计入代码行。

| 指标 | Git 基线 | 迁移后 |
|---|---:|---:|
| pkg 生产代码行 | 185464 | 182596 |
| app 生产代码行 | 23347 | 22119 |
| web 生产代码行 | 61017 | 58970 |
| Web 直接生产依赖 | 33 | 46 |
| Web 直接开发依赖 | 28 | 25 |
| Web 构建总字节 | 3092739 | 24325140 |

两次构建都用各自的 pnpm 锁文件和生产构建命令。统计所有文件的字节和，包含按需加载的
资源，不代表首屏流量。根模块增加一个 Go 校验库，app 模块同步增加该间接依赖。
原生 AppBridge 构建目录另有三个生产依赖和一个构建依赖。

在 Apple M4、darwin/arm64 上运行单 Surface 更新基准 65.33 秒，
执行 4,297,159 次，平均 15.195 微秒，每次累计分配 16,708 字节，进程峰值驻留约 20.28 MiB。
这是更新简单计数器的测试，不代表高并发、复杂图表或长期运行的内存上限。

Web 的浏览器联调使用生产构建、临时 Go Gateway、真实 Agent 工具、WebSocket 和会话日志。
模型输出使用固定脚本，登录状态、模型列表和进程状态由本地测试宿主提供。
表单提交后确认更新、刷新恢复、历史版本只读和源码预览。另在开发样例中确认图表、排序、
双层 iframe 内的计数器、外层绑定和 ui/update-model-context。
原生端测了桌面开发构建和无头输入、触摸、缩放、重连及会话恢复。
没有在 iOS 和 Android 真机上验证完整的 WebView 与远端 MCP 服务调用。

两轮独立审查后补充了按会话和 Surface 版本归属的待处理操作、重连清单、提交失败后的保留与重试、
MCP 超时与授权、跨锁调用隔离、资源和路径校验、跨端共享样例及停止回滚测试。

## 升级与兼容

官方 A2UI 协议保持 1.0。PicoClaw 的 v1、v2 仅表示扩展目录版本。两个客户端都可以回放
v1 目录的 A2UI 消息。新界面使用 v2，范围控件通过 `value` 绑定数据，双栏布局显式使用
`Row` 或 `Grid`。`Column` 按声明顺序垂直排列。

本次迁移替换了旧版 GenUI 的卡片和画布协议。旧版 GenUI 记录中的交互界面及其内嵌
fallback 不会转换为 A2UI 历史行。升级前请保留原始会话文件以便查阅。

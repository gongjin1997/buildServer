# SWR v4 产品、架构与界面设计规范

> **版本**：`4.0.0-dev.1` · **Schema**：`26` · **适用工程**：`swr-image-builder-v4`  
> 本文件定义 SWR v4 的系统架构、安全与双库基线、视觉令牌与交互规范、镜像构建与服务发布契约、华为云 Stack CCE 25.3.0-HCS 集成规范、XAC 对齐的环境配置体系、Schema 演进与交付验收闸门。  
> **维护约定**：根目录 `/data/swr/DESIGN.md` 与 `/data/swr/swr-image-builder-v4/DESIGN.md` 必须逐字一致；本文与源码冲突时以源码为准并同步修订本文，未完成联调或存在已知边界的项须如实标注。

**关联专题文档**（均位于 `swr-image-builder-v4/docs/`）：
- 总体与验收：`docs/验收报告.md` · `docs/功能映射.md` · `docs/业务流程差异与优化.md` · `docs/全站交互专项/验收说明.md` · `docs/全站交互专项/逐页交互验收.xlsx`
- 构建与仓库：`docs/构建业务与builder-v2对照.md` · `docs/镜像仓库与v2行为对照.md` · `docs/镜像仓库后台诊断.md` · `docs/ERP构建与部署配置.md`
- 环境、XAC 与 CCE：`docs/环境部署配置开发与验收.md` · `docs/XAC环境配置对照.md` · `docs/应用配置制品与华为Stack交付.md` · `docs/环境目录铺底清理对照.md`
- 离线与迁移：`docs/ARM64离线部署.md` · `docs/ARM64现场制作差量包.md` · `docs/旧库演练数据库.md`

---

## 目录

1. [系统定位、总体架构与安全基线](#1-系统定位总体架构与安全基线)
2. [设计原则、视觉令牌与前端交互规范](#2-设计原则视觉令牌与前端交互规范)
3. [镜像构建引擎规范（SWR-v2 对照与 v4 演进）](#3-镜像构建引擎规范swr-v2-对照与-v4-演进)
4. [服务发布、回滚、接管与运行时观测规范](#4-服务发布回滚接管与运行时观测规范)
5. [华为云 Stack CCE 25.3.0-HCS 与 Kubernetes 集成规范](#5-华为云-stack-cce-2530-hcs-与-kubernetes-集成规范)
6. [环境配置工作区与 XAC 深度对齐规范](#6-环境配置工作区与-xac-深度对齐规范)
7. [数据架构演进（Schema 1–26）与对象回收](#7-数据架构演进schema-126与对象回收)
8. [全站路由矩阵、已知实现边界与四层质量闸门](#8-全站路由矩阵已知实现边界与四层质量闸门)

---

## 1. 系统定位、总体架构与安全基线

### 1.1 技术栈、运行边界与交付产物
- **后端**：独立 Go（`go 1.27.4`）服务，不依赖外部消息队列或 Redis，单进程内置 HTTP API、4 个后台调度 Worker、OpenAPI 3.0.3 JSON 契约导出（`GET /api/openapi.json` 及 `swr-builder -openapi api/openapi.json`，不内置 Swagger UI）与前端静态资源托管。
  - **交付二进制（2 个）**：`bin/swr-builder`（`serve`、`-openapi`、`--version`、`db check|upgrade|status|apply-sql|backup|restore|import-v2`）与 `bin/swrctl`（`pack|stage|verify|probe|version-compare|doctor|install|upgrade|rollback|status|version`）。
  - **静态资源托管**：`serveStaticFile()` 对 `>= 1024 B` 的 `.js/.mjs/.css/.html/.svg/.json/.map` 文件执行**实时 Gzip 压缩**（`gzip.BestSpeed`，附加 `Vary: Accept-Encoding`、跳过 `HEAD`/`Range`；不生成 `.gz` 预压缩产物，无 `ETag`）；缓存采用 `/assets/*` 强缓存（`Cache-Control: public, max-age=31536000, immutable`）、`/index.html` 与 SPA 回退 `Cache-Control: no-cache`，配合 `http.ServeContent` 的 `Last-Modified`/`If-Modified-Since`。
- **前端**：Vue 3（`3.5.44`）+ TypeScript（`5.6.3`）+ Pinia（`2.3.1`）+ Vue Router（`4.6.4`）+ 原生 Element Plus（`2.14.7`），Vite（`6.4.5`）构建至 `web/dist`，Vitest（`5.0.5`）单测。禁止引入 Vben、Ant Design Vue、VXE。纯中文界面，沿用 HCS 浅色白色侧栏与蓝色主色，路由、鉴权与登录均由 SWR 独立实现，无外部租户选择或 HCS IAM 登录令牌依赖。
- **双数据库兼容**：同一套 SQL 与嵌入式迁移清单（`internal/store/migrations.json`）必须同时兼容 **PostgreSQL 16**（`pgx/v5/stdlib`）与 **openGauss 5.0.3**（`openGauss-connector-go-pq` + `internal/store/compat.go` 运行时 DDL 适配）。
- **部署形态**：默认监听 `127.0.0.1:12821`（ARM64 离线交付默认端口 `18180`），独立数据库、独立数据目录与凭据文件（权限 `0600`），禁止写入 v3 数据库。

### 1.2 系统分层与并发架构

```mermaid
flowchart LR
  UI["Vue 3 SPA (web/dist)"] -->|"同源 /api/* + swr_v4_session + CSRF"| HTTP["HTTP 层 (internal/server)"]
  CLI["API / CLI 调用方"] -->|"Authorization: Bearer swrb_*"| HTTP

  subgraph Core["swr-builder 进程"]
    HTTP --> Auth["鉴权 / 作用域 RBAC / 幂等 / 审计"]
    Auth --> Biz["业务编排 (构建 / 发布 / 环境 / XAC / 回收站)"]
    Biz --> Store["双栈数据层 (internal/store)"]
    Biz --> Sec["加密与令牌 (internal/security)"]
    Store --> W1["buildWorker (1s, 租约+Fencing)"]
    Store --> W2["deploymentWorker (1s, 租约+Fencing)"]
    Store --> W3["preparationWorker (1s, 行锁)"]
    Store --> W4["configReleaseWorker (2s, 行锁+幂等)"]
  end

  Store --> DB[("PostgreSQL 16 / openGauss 5.0.3")]
  W1 --> Build["internal/build (Docker CLI + OCI Registry v2)"]
  W2 --> Del["internal/delivery (K8s REST/SSA/SMP + CCE 25.3.0-HCS)"]
  W3 --> Del
  W4 --> Biz
```

**13 个 `internal/` 包职责划分**：`access`（RBAC 权限目录）、`build`（Docker 构建/上下文/ERP 配方/OCI v2 客户端与代理追踪）、`config`（YAML/环境变量加载与 SWR AK/SK 派生）、`configartifact`（ERP properties 制品解包与安全投影）、`configxlsx`（Excel 8 类视图模板与 XAC 解析）、`contracts`（共享契约结构与 OpenAPI/TS 代码生成）、`delivery`（K8s/CCE 客户端、清单渲染、模板、目录、策略与端点探测）、`migration`（v2 导入、备份恢复、SQL 补丁）、`offline`（离线全量/差量包、校验与宿主机巡检）、`security`（PBKDF2/Fernet/HMAC 预览令牌）、`server`（路由、中间件、4 Worker、静态托管与请求日志）、`store`（双库访问与 Schema 1–26 迁移）、`version`（版本元信息）。

### 1.3 安全与多副本一致性基线
- **认证与会话**：浏览器会话采用同源 `HttpOnly`、`SameSite=Lax` Cookie `swr_v4_session`（HTTPS 反代下配置 `secure_cookie: true` / `BUILDER_SECURE_COOKIE=true`）；API 令牌使用 `Authorization: Bearer swrb_*`。`401` 会话过期与 `PASSWORD_CHANGE_REQUIRED` 首次改密门禁在前端 `fetch` 与 `XHR upload` 两条链路统一派发 `swr-v4:expired` / `swr-v4:password-required` 事件跳转。
- **CSRF 防护**：所有浏览器 Cookie 写接口强制校验 `X-Requested-With: XMLHttpRequest`（含 XHR 文件上传）；携带 `Authorization: Bearer ` 的 API 令牌请求豁免该头。
- **静态加密与口令策略**：密码采用 `PBKDF2-SHA256`（`200,000` 次迭代），普通密码最短 10 位（`bootstrap_password_compat` 仅限空库首次引导并强制改密）。仓库/集群/敏感配置/证书凭据使用 **Fernet (`enc:v2:`，AES-128-CBC + HMAC-SHA256)** 加密落库（保留 `enc:v1:` 兼容解密），主密钥取自 `BUILDER_SECRET_KEY`（SHA-256 派生）或 `<data_dir>/secret.key`（32 字节 URL-safe Base64，`0600`）。
- **分层作用域 RBAC**：`internal/access/catalog.json` 定义 **3 种作用域**（`global` / `project` / `namespace`）、**36 项权限**与 **11 个内置角色**，后端对每次读写独立执行作用域鉴权。
- **写操作幂等（`Idempotency-Key`，8–128 字符）**：
  - **强制必传**：服务发布/回滚/重启/接管（`deployments` / `rollback` / `restart` / `adopt`）、环境准备（`preparations`）、应用绑定登记（`app-bindings`）、回收站移入与恢复（`recycle/apply` / `recycle/restore`）；
  - **可选支持**：配置发布批次（`config-releases`）、新建环境、新建 ERP 应用、ERP 构建提交（`builds`）。
- **多副本后台 Worker 协同对比**：

| Worker | 调度周期 | 并发度 | 协调与防脑裂机制 |
| --- | --- | --- | --- |
| `buildWorker` | `1s` | `build.max_concurrent`（默认 `2`），同目标仓库串行 | `LOCK TABLE jobs IN EXCLUSIVE MODE` + `lease_owner`/`lease_until`（`90s`，每 `5s` 续期，`4s` 超时）+ `fencing_token` |
| `deploymentWorker` | `1s` | `maxConcurrentDeployments = 6`，同服务/目标串行；兼每 10m 清理过期会话及 24h 超期审批 | `LOCK TABLE deployments IN EXCLUSIVE MODE` + `lease_owner`/`lease_until`（`90s`，每 `20s` 续期）+ `fencing_token` |
| `preparationWorker` | `1s` | 逐项串行（受 `deploy_enabled` 门控） | 短事务 `SELECT ... FOR UPDATE`，集群 I/O 置于事务外 |
| `configReleaseWorker` | `2s` | 按批次 `seq` 逐服务串行 | `FOR UPDATE` 行锁 + 确定性幂等键 `config-release-{batch}-{service}` |

---

## 2. 设计原则、视觉令牌与前端交互规范

### 2.1 核心设计原则
1. **围绕工作流组织页面**：主线为「项目 → 应用 → 构建 → 环境与命名空间 → 服务 → 发布 → 运行」，每个页面直接回答当前状态、变更内容与下一步操作。
2. **先结论，后明细**：状态、汇总指标与告警置顶，详情、日志、YAML 与历史放入标签页、行内编辑区或弹窗。
3. **信息密度适中**：列表页使用标准行高，详情内次要表格紧凑呈现；禁止装饰性插画或用静态假数据占位。
4. **概念处处一致**：同一对象在全站保持一致的中文名称、状态色调、时间（`Asia/Shanghai`）、字节（`<1024` 为 `字节`，`>=1024` 为 `KB/MB/GB/TB`）与等宽格式。
5. **默认安全**：删除/回收等危险操作二次确认并收纳至「更多」菜单或 danger 确认按钮；敏感明文默认掩码不回填；前端按权限显隐按钮，最终授权以后端为准。

### 2.2 视觉令牌（以 `web/src/styles/tokens.scss`、`index.scss`、`overlays.scss`、`environment.scss` 为准）

| 令牌类别 | CSS 变量 / 规范 | 精确取值 | 用途 |
| --- | --- | --- | --- |
| 品牌主色 | `--el-color-primary` | `#1d63f0`（`dark-2: #174fc0`，`light-9: #e8effe`） | 主操作、链接、当前导航与激活标签 |
| 状态语义色 | `--el-color-success` / `warning` / `danger` / `info` | `#2e7d32` / `#f57c00` / `#d93026` / `#8c8c8c` | 状态标签、告警与健康提示（辅以 `--hi-p1..p4`/`--hi-ok`/`--hi-unknown` 浅底变量） |
| 页面与表面 | `--hi-bg-page` / `--hi-bg-card` / `--hi-bg-soft` / `--hi-bg-hover` | `#f4f6fa` / `#ffffff` / `#f7f8fa` / `#f2f6ff` | 页面底色 / 卡片与顶栏 / 表头与代码区柔和底 / 表格行悬停与编辑高亮（环境表底色 `#f7fbff`） |
| 文字层级 | `--hi-text-1` / `--hi-text-2` / `--hi-text-3` / `--el-text-color-placeholder` | `#1d2129` / `#4e5969` / `#657386` / `#717d8d` | 主标题正文 / 次文字与表头标签 / 辅助说明 / 占位与面包屑分隔符 |
| 边框与阴影 | `--hi-border` / `--hi-border-light` / `--hi-shadow` / `--hi-shadow-hover` | `#e5e8ef` / `#eef0f4` / `0 1px 2px rgba(16,24,40,.04)` / `0 6px 18px rgba(16,24,40,.08)` | 常规卡片与顶栏边框 / 表格与弹窗内分隔 / 卡片微阴影 |
| 壳层几何 | `--hi-sider-width` / `--hi-sider-collapsed` / `--hi-header-height` | `220px` / `64px` / `56px` | 白底侧栏（选中 `#eef4ff` + 左侧 `3px` 主色竖线，底部展示 `/api/auth/config` 下发的 `version`）；白底顶栏 |
| 字体族 | `--el-font-family` / `--hi-font-num` / `--hi-font-mono` | 系统 UI/苹方/微软雅黑/Noto Sans SC；数字 `DIN Alternate/Pro`（`tabular-nums`）；等宽 `JetBrains Mono/Consolas/Menlo` | 正文与表单 / 指标数字 / 镜像地址、摘要、YAML、日志与配置键（`.mono`） |
| 字号阶梯 | `--hi-type-title` / `body` / `label` / `caption`；对象 `h1` | `16px` / `14px` / `13px` / `12px`；对象标题 `22px`（手机 `19px`，环境头 `20px`） | 区块标题 / 正文 / 表单与表格 / 辅助说明 |
| 间距与圆角 | `--hi-gap` / `--hi-panel-y` / `--hi-panel-x`；`--hi-radius` / `--hi-radius-sm` | `16px` / `18px` / `20px`（手机 `16px / 14px`）；卡片 `10px`、控件 `6px`、弹窗 `12px`、导航项 `8px` | `4px` 基准栅格，一致的卡片与覆盖层呼吸感 |
| `z-index` 层级 | 粘性操作列 `1` · 构建吸顶提交栏 `2` · 页内编辑器/向导底栏 `3` · 顶栏 `10` · 搜索下拉 `20` · 无障碍跳转 `3000` | — | 杜绝表头、吸顶底栏与浮层遮挡冲突 |

### 2.3 `StatusTag` 五态语义矩阵（`StatusTag.vue` + `format.ts`）

所有状态标签统一通过 `<StatusTag :status="..." />`（`size="small" effect="light" disable-transitions`）结合 `format.ts` 词典渲染，禁止裸露英文枚举：

| 语义色调 (`type`) | 令牌主色 | 覆盖状态枚举 | 中文展示文案 |
| --- | --- | --- | --- |
| `success` | `#2e7d32` | `success`, `connected`, `approved`, `ready`, `completed` | 成功、已连接、已批准、已就绪、已完成 |
| `primary` | `#1d63f0` | `active`, `running`, `uploading`, `applying`, `verifying`, `queued`, `waiting`, `deploying` | 进行中、执行中、上传中、下发中、检查就绪、排队中、待下发、已创建发布单 |
| `warning` | `#f57c00` | `pending_approval`, `unknown` | 待审批、结果待核对 |
| `danger` | `#d93026` | `failed`, `rejected`, `disconnected` | 失败、已拒绝、未连接 |
| `info`（回退） | `#8c8c8c` | `cancelled`, `skipped`, `unverified`, `draft`（及其他未列枚举） | 已取消、已跳过、未验证、草稿（空值显示 `—`） |

### 2.4 信息架构、侧栏导航与全局搜索
- **四大业务分组**（处于强制改密状态时自动清空侧栏并锁定 `/account/password`）：
  1. **工作空间**：`工作台` (`/workbench`)、`待办中心` (`/inbox`，顶栏铃铛显示待处理徽标)
  2. **构建与发布**：`镜像构建`（默认进入 `构建镜像 /build`，页内直接跳转 `构建记录 /jobs`；无构建权限仅具查看权限时直达 `/jobs`）、`发布中心` (`/releases`)
  3. **应用与环境**：`应用管理` (`/products`，项目→应用两级产品树)、`环境配置` (`/environments`)、`服务管理` (`/services`)
  4. **平台管理**：`基础设施` (`/connections`，`SectionNav`：`镜像仓库` / `集群连接`)、`配置模板` (`/templates`，`SectionNav`：`环境预置` / `工作负载模板` / `应用配置制品模板`)、`系统设置`（一级 `family-links`：`参数设置 /settings`、`访问控制 /users`、`操作审计 /audit`、`回收站 /recycle`；访问控制二级 `family-links`：`账号 /users`、`角色 /roles`、`授权 /bindings`）
- **标题与全局搜索**：
  - 列表页通过顶栏面包屑展示主标题，详情页展示对象主标题；浏览器标签动态格式化为 `${title || "SWR"} · ${siteName}`。
  - 全局搜索（`WorkspaceSearch.vue`）直连后端 `GET /api/workspace/search`（`220ms` 防抖），按 `/` 聚焦、上下键选择、回车定位、Esc 收起（输入控件聚焦、IME 组合、修饰键或模态弹窗打开时抑制 `/`）。当账号无任何项目/应用/命名空间/环境配置查看权限、处于强制改密或打开全页编辑器（`editorActive`）时隐藏。

### 2.5 布局高度、响应式、表格、表单与覆盖层规范
- **页面高度与执行输出**：外壳固定 `100dvh`，主内容区滚动，主业务面板填满剩余高度，分页与底部操作靠底对齐。构建工作区、构建详情与发布详情共用 `ExecutionOutput`（浅灰底 `#f7f8fa`、深色等宽文字、独立滚动与复制/跟随切换）。
- **响应式断点与容器查询**：
  - `>= 1440px`：标准桌面全宽工具栏与 `220px` 侧栏；
  - `768–1280px`：笔记本紧凑工具栏（`env-table` 间距收紧避免 5 列表单与按钮挤压）；`<= 1100px` 构建页切换上下流式布局并吸顶提交栏；`768–1050px` 顶栏隐藏次级面包屑与用户名，收缩搜索框至 `140–225px`；
  - `768–1023px`：平板默认收起侧栏至 `64px`（状态独立持久化于 `localStorage['swr-v4:tablet-collapsed']`）；
  - `<= 767px`：移动端网格壳层、顶部抽屉式 2 列导航、`44×44` 搜索触发按钮、表格转卡片记录（`.mobile-records`，行内编辑表除外）、表单单列与安全区底部留白；
  - 容器查询：`search`（`780/470/455/280px`）、`environment`（`870/650px`，`<=650px` 折叠步骤文字与配置工具标签）、`.table-results`（`100cqi` 锁定粘性行编辑器宽度）。
- **列表、静默轮询与缓存失效**：
  - 列表共用 `DataTable` + `SearchForm` / `ListSearch` + `ListPager`，URL 查询参数（`project_id / environment_id / app_id / namespace_id / service_id / q / status`）作为筛选事实源，筛选变化自动回第 1 页；多行内容/标签列关闭 `overflowTooltip`。
  - 后台定时轮询页面（`Inbox` 15s、`Delivery`、`EnvironmentPreparations`、`EnvironmentReleases`）调用 `reload(true)` 静默刷新：`useTable` 在请求期间不闪烁加载遮罩并保留已有行，网络瞬断时 `DataTable` 在表格上方显示非破坏性告警条（带「重试」按钮）而不卸载现有记录。
  - 对象创建、编辑、回收或恢复成功后（含环境详情内编辑环境基本资料）调用 `invalidateWorkspace()`（Pinia 安全封装 `useWorkspaceStore().invalidate()`），刷新 `30s` TTL 的 `/api/workspace/context` 跨页级联下拉缓存。
- **表单与脏状态保护 (`useDraft`)**：
  - 业务表单使用顶置标签，`Settings` / `Account` 使用 `148px` 左标签定宽（`640px`）布局；下拉使用 `change` 校验并提示「请选择…」，文本校验 `whitespace: true`，日期/数字/下拉在 `.form-grid` 中满宽。
  - `useDraft` 在路由切换、详情页 `tab` 切换、弹窗关闭（`:before-close="allowed"`）及配置行切换前执行 `allowed()`，用户确认放弃后立即 `clean()` 避免重复询问；`EntityList` 行内 `#row-editor` 与 `EnvironmentCatalog` 行内编辑的显式「取消」按钮直接关闭并丢弃草稿（不额外弹二次确认）。
- **弹窗宽度阶梯与错误展示**：

| 层级 | 组件 / 属性 | 精确宽度 | 关闭策略与典型场景 |
| --- | --- | --- | --- |
| 确认弹窗 | `confirmAction()` (`.swr-confirm`) | `440px` | 禁点击遮罩与 hash 关闭；放弃草稿、停用发布等危险确认 |
| 简表单 | `<EditorDialog size="small">` | `560px` | 禁点击遮罩关闭（`busy` 时禁 ESC）；新建用户、CCE 测试、新建模板 |
| 常规表单（默认） | `<EditorDialog size="medium">` | `640px` | `RecycleDialog`（主确认 `confirm-type="danger"`）、授权、发布、审批、证书、审计详情、Excel 上传 |
| 双栏 / 长表单 | `<EditorDialog size="large">` | `760px` | 新建项目/角色、资源登记、环境基本资料、回滚、构建预览、批量建号预览 |
| 宽表 / 清单预览 | `<EditorDialog size="wide">` | `960px` | Excel 导入逐行预览、回退态工作负载模板编辑 |
| 正文页内编辑区 | `<EditorDialog presentation="page">` | 满内容区（正文 `max-width: 1160px`） | Teleport 至 `.edit-frame` 并以 `#edit` 守护后退；仅在 `/environments*`、`/connections`、`/templates` 生效（新建连接、编辑工作负载模板） |

- 后端全量响应带 `X-Request-ID`，前端 `ApiError` 自动提取 `code` 与 `requestId`；通用提示用 `errorMessage()` 剥离 `Error: ` 前缀，构建与服务详情关键诊断使用 `requestErrorText()` 附带 `请求编号`。

---

## 3. 镜像构建引擎规范（SWR-v2 对照与 v4 演进）

> 历史差异与仓库诊断详见 `docs/构建业务与builder-v2对照.md`、`docs/镜像仓库与v2行为对照.md` 与 `docs/镜像仓库后台诊断.md`。

### 3.1 构建工作区与交互契约
- **三段式双栏布局**：桌面 `minmax(0, 6fr) minmax(0, 5fr)` 双栏（左侧「构建目标 → 构建配置 → 上传制品」，右侧实时任务日志 `BuildJobPanel`），`<= 1100px` 转为上下流式布局并吸顶提交栏；表单禁止回车误触发提交（`@submit.prevent`）。
- **同屏任务追踪**：上传成功后保留构建页并通过 `?job=` 展示真实任务号；右侧按 `2s` 轮询状态与增量日志（详情页依阶段 `1s/3s/20s`），分离展示「正在取消（info）」「任务错误（error）」「轮询/操作告警（warning）」，终态自动停止轮询；构建成功且具备发布权限与 `digest` 时提供「发布此镜像」快捷跳转。取消上传与取消已创建任务保持独立语义。

### 3.2 ERP 标准 Java 配方 vs 存量传统配方对照

> **v4 应用创建策略**：`POST /api/apps` 强制创建为 `build_profile = "erp"`；存量传统应用（`legacy`）仅源于旧库/迁移数据，可继续编辑或通过 `/api/apps/{id}/build-migration` 预览并单向迁移至 ERP。

| 维度 | ERP 标准 Java 配方（`build_profile = "erp"`） | 存量传统配方（`build_profile = "legacy"`） |
| --- | --- | --- |
| **构建环境** | 必选 `environment_id`（单环境 `/build-targets` 预取目标） | 不绑定环境，按项目授权的仓库组织构建 |
| **上传制品** | 仅允许**单个非空 `.jar`**（重选/拖拽自动替换）；后端校验合法 ZIP 且含常规文件 `META-INF/MANIFEST.MF` 并核对 SHA-256 | 支持多文件与 `.zip`（同名后者覆盖）；单非 ZIP 文件可指定 `target_name`；`extract_zip` 开启时自动解压（支持 GBK 非 UTF-8 文件名、保留空目录但须含至少 1 个普通文件）；后端支持表单 `extract_zip` 透传 |
| **镜像内路径** | 固定 **`/app/cnnc-erp-app.jar`** | `app.target_dir`（默认 `/app`）+ `target_name` / 解压结构 |
| **Dockerfile 配方** | 固定不可自定义（无 `ENTRYPOINT`）：`FROM <base@sha256:...>` / `MAINTAINER FAN` / `WORKDIR /app` / `COPY --chown=nonroot:nonroot ["<jar>","cnnc-erp-app.jar"]` / `EXPOSE 8080` / `CMD ["-jar","/app/cnnc-erp-app.jar"]` | 支持自定义 `full_template` / `incremental_template` 与 `chown`，变量白名单 `BASE_IMAGE / COPY_FILES / TARGET_DIR / NEW_TAG / TAG / PREV_TAG / IMAGE / APP_NAME` |
| **基础镜像来源** | 环境 `environments.erp_base_image`，强制锁定 `@sha256` 摘要；基础仓与目标同资源同域名时复用目标连接，否则按环境选择的最新可用拉取连接生效（已入队构建任务仍保留历史凭据快照） | 编辑时允许 `base_image` 留空（仅当 `full_template` 非空且不含 `{{BASE_IMAGE}}`）；查架构时未带 tag 且无 `@` 的镜像自动补 `:latest` |
| **目标架构 (`platform`)** | 必填：`linux/arm64`（默认）或 `linux/amd64`；校验根镜像、基线与产物架构 | 可选；若基线为单架构则自动推导并校验产物架构 |
| **增量基线与层数** | 仅复用同应用、同环境、同目标仓库、同架构、同 `root_base_digest` 且当前摘要一致的成功任务；根基线变化或 `layers >= max_layers`（默认 `100`，`0–127`）自动切 `full` | 叠加仓库既有标签；`layers >= max_layers` 自动切 `full`；读取基线 `r.Info` 失败时附带告警并跳过层数检查继续累加 |
| **预览令牌与幂等** | 预览传 `artifact` 时渲染 `dockerfile` 并签发 `preview_token`（锁定连接/摘要/基线/文件大小）；提交必传 `preview_token`，支持 `Idempotency-Key` | 预览渲染返回 `dockerfile`，前端缓存未变更参数免重复请求 `/preview`；不要求 `preview_token` |
| **推送 `:latest`** | 强制禁用（避免可变别名） | 按 `app.push_latest` 开关控制（且 `new_tag != "latest"`） |

**制品文件名安全边界**：
- `persistBuildUploads`（落盘）：禁空、禁 `> 255 B`、禁 `.` / `..` / 路径分隔符 / 重名及字符集 `\ : \x00 \r \n \t \x1b "`；每个文件落盘前检查 `ctx.Err()` 中止。
- `safeArtifactPath`（ZIP 内路径）：禁空、禁绝对路径、禁 `.`/`..`/空段及 `\ : \x00 \r \n`。
- `ValidERPArtifactName`（ERP JAR）：`<= 255 B`、无首尾空白、`.jar` 后缀（不区分大小写）、满足 `safeArtifactPath` 且不含 `/"$*?[]`。

### 3.3 构建任务状态机、日志分块与异常核对

```mermaid
stateDiagram-v2
  [*] --> uploading: POST /api/builds 事务入库 (step=upload, fencing=1)
  uploading --> queued: 制品落盘完成 (step=queued)
  uploading --> failed: 落盘失败 / 租约过期
  uploading --> cancelled: 用户取消 (200 OK)

  queued --> running: buildWorker 领取 (step=build, fencing+1, 90s租约)
  queued --> cancelled: 用户取消 (200 OK)

  running --> success: 主标签验证 (+可选push_latest) 成功 (step=done)
  running --> unknown: step=push 期间任意失败/超时/取消/租约过期
  running --> cancelled: 非push阶段且 cancel_requested=TRUE
  running --> failed: 非push阶段失败 (含push_latest失败, 保留主digest)

  unknown --> success: POST /api/jobs/{id}/reconcile 查得有效sha256
  unknown --> failed: reconcile 确认仓库 404 不存在或摘要无效
```

- **持久化 `jobs.step`（7 阶段）**：`upload` → `queued` → `build` → `login` → `build` → `push` →（可选 `push_latest`，进入时即落库主标签 `digest`）→ `done`。
- **取消接口状态码语义（`POST /api/jobs/{id}/cancel`）**：`uploading`/`queued` 立即置 `cancelled` 返回 `200`；`running` 置 `cancel_requested=TRUE` 并触发内存取消与进程组 `SIGKILL` 返回 `200`；已 `cancelled` 幂等返回 `200`；`success`/`failed`/`unknown` 返回 **`409 Conflict`（`REVISION_CONFLICT`）**。
- **增量日志分页**：`GET /api/jobs/{id}/log` 与 `GET /api/deployments/{id}/log` 共用 `readLog`，返回 `{text, offset, size, has_more}`，单块上限 `256 KiB`，满块时最多回退 1–3 字节防止多字节 UTF-8 截断；Docker 日志单任务落盘上限 `32 MiB`、单行 `1 MiB`，前端保留尾部 `512 KiB`。

### 3.4 版本规划、并发防冲突与核心配置限额
- **并发版本规划**：`reservedBuildTags` 汇总活跃任务（`uploading`/`queued`/`running`，不含 `unknown`）占用的标签；传统模式调用 `PlanWithReserved`，ERP 模式调用 `ReadVersionSnapshot`，底层共用 `planRankedTags`。入队事务内再次加 `LOCK TABLE jobs IN EXCLUSIVE MODE` 查重，若并发竞态冲突则明确返回 `409 BUILD_PLAN_CHANGED`（ERP 显式撞重返 `409 REVISION_CONFLICT`）。
- **版本策略字典**：`latest_strategy` 支持 `version`（数字序 `VersionLess`）与 `time`（配置 `created` 倒序，并发 6 读取，目录页延迟至预览计算）；`version_increment` 支持 `carry`（逢十进位）与 `last`（末段递增）；`tag_template` 支持 `{date}`（`YYYYMMDD`）与恰好一个 `{seq}`；标签正则 `^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`。
- **本地镜像清理（`build.cleanup_local_images`）**：`internal/config/config.go` 与 `config.example.yaml` 均默认开启（`true`），失败/取消或全量成功时 `docker image rm <job.image>`；**增量成功时清理旧基线 `job.base_image` 而刻意保留新构建 `job.image` 作为下次累加缓存**（开启 `push_latest` 时一并移除 `:latest`）。
- **核心默认限额**：`max_concurrent=2`（热更新 `1–20`）、`max_upload_mb=1024 MiB`（热更新 `1–102400`，Multipart 上限 `+1 MiB`，XHR 上传超时 `30m`）、`max_extract_mb=4096 MiB`（ZIP 最多 `10,000` 条目）、`timeout_seconds=3600s`、`registry.timeout=30s`（标签分页 `n=1000` 失败回退默认分页，最多 `1000` 页，Manifest 上限 `8 MiB`，Blob 256 项 LRU）。

---

## 4. 服务发布、回滚、接管与运行时观测规范

### 4.1 领域主线、服务模式与接管工作流
- **对象关系**：`项目` 拥有 `应用` 与获分配的 `命名空间`；`命名空间` 归属 `集群` 与 `环境`；`服务（部署单元）` 将 `应用` 绑定至具体 `命名空间`。构建归属项目/应用，同一成功构建（固定镜像摘要）可跨环境复用发布。
- **两种持久化服务模式（`spec.mode`）**：
  - **托管服务 (`managed`)**：基于工作负载模板 + 环境配置 + 资源/证书绑定 + 服务规格完整渲染 7 类 K8s 对象（`ConfigMap`、`Secret`、`Service`、`Deployment`、`DaemonSet`、`Ingress`、`HorizontalPodAutoscaler`）。
  - **镜像纳管 (`image_only`)**：登记已有工作负载与目标容器，分析与纳管阶段自动解析容器镜像的仓库域名、镜像组织、仓库路径与标签，匹配平台已配置 SWR 仓库与项目应用，并在纳管落库时自动回填应用默认 `organization` 及分环境级别 `tier_organizations[tier]`、补齐 `project_registry_orgs` 授权及环境未绑定的默认集群/仓库选择；服务详情提供「线上配置」视图（`GET /api/services/{id}/live-config`）自动获取容器规格、环境变量、挂载 ConfigMap（脱敏）、Secret 键名清单、Service、Ingress（含 ELB 注解）与 HPA；发布时采用 **Strategic Merge Patch**（`Content-Type: application/strategic-merge-patch+json`）仅更新目标容器镜像（重启时同步更新 `swr-builder/deployment-id` 注解），遇 `409 Conflict` 自动重读 `resourceVersion` 并重试一次。
  - **跨环境级别镜像组织映射与项目授权治理**：应用支持维护默认 `organization` 与按环境级别区分的 `tier_organizations`（`dev` / `test` / `prod`），发布镜像解析优先级为「环境 `swr` 槽位 `target_organization` > 应用 `tier_organizations[tier]` > 纳管服务识别的 `target.organization` > 构建产物原组织」；项目详情支持通过 `PUT /api/projects/{id}/registry-orgs` 行内配置项目允许的仓库与组织，发布遇到 `403 REGISTRY_ORGANIZATION_DENIED` 时弹窗提供一键跳转至项目授权、应用分环境组织或环境目标组织配置。
- **整套配置接管工作流（`takeover → adopt`）**：`POST .../takeover/preview`（分析线上对象、外部依赖与差异）→ `POST .../takeover`（生成带 `plan_hash` 的待接管修订并将服务转为 `managed` + `spec.native_origin: true`）→ `POST .../adopt`（通过 `HTTP PUT ?fieldManager=swr-builder-takeover` 接管对象所有权标签）。

### 4.2 清单渲染、下发序与 Kubernetes 写入契约
- **对象下发序（`orderReleaseObjects`）**：Rank 0 `ConfigMap`/`Secret` → Rank 1 `Service` → Rank 2 `Deployment`/`DaemonSet` → Rank 3 `Ingress`/`HPA`。当新工作负载显式设置 `spec.replicas` 且需移除旧 HPA 时，先预删旧 HPA 再下发工作负载；其余废弃受管对象待工作负载就绪后按 `UID` + `resourceVersion` 前置条件删除。
- **共享文件对象防碰撞**：作用域高于服务的配置文件 `ConfigMap`/`Secret`（非服务独享 `properties`）省略 `swr-builder/service` 并写入 `swr-builder/shared: "true"`，`ValidateApplyTarget` 校验其非他服务独占且无外部 `ownerReferences` 后放行更新。
- **工作负载与网络渲染规则**：
  - `LoadBalancer` Service 无论 `ingress.enabled` 开关与否，均在 `Server.render()` 装填环境/服务绑定的 `profile["ingress_entry"]`，由 `delivery.Render()` 自动附加 `kubernetes.io/elb.class` 与 `kubernetes.io/elb.id` 注解（规格未手写时）；
  - `DaemonSet` 在 `NormalizeSpec` 阶段拒绝显式 `replicas` 或 `hpa.enabled`（返回校验错误），在 `Render()` 中剔除 `podAntiAffinity`、`topologySpreadConstraints` 与继承默认副本数，并改为 `updateStrategy: RollingUpdate`；
  - `node_pool_label` 默认 `cce.cloud.com/cce-nodepool`，`node_pool` 与键名均非空时才写入 `nodeSelector`；
  - Ingress 域名模板支持 `{base}` 与 `{namespace}` 展开并在规格校验前执行 `host_suffixes` 白名单校验，空白 `host` 与空值注解省略。
- **Server-Side Apply 与 HPA 副本权移交**：
  - 托管对象 SSA 使用 `PATCH ?fieldManager=swr-builder&force=true`（`application/apply-patch+yaml`），兼容 CCE `cfe-apiserver` / ELB 等控制器注入字段；
  - 启用 HPA（期望 Deployment 省略 `spec.replicas`）且线上 `managedFields` 显示 `swr-builder` 持有 `f:spec.f:replicas` 时，先发送 `PATCH ?fieldManager=swr-builder-handover&force=true` 保持当前线上副本数移交所有权，重读 `resourceVersion` 后再执行主 SSA，杜绝意外缩容。
- **服务端 Dry-run 真实反馈**：`POST /api/services/{id}/render`（`dry_run: true`）返回 `validated: false` 时，前端以错误告警渲染 `message` 与逐项 `diagnostics`；发布弹窗经 `GET /api/services/{id}/release-target?validate=true` 获取预检诊断与固定 `preview_token`。

### 4.3 发布状态机、审批治理与调度对账

```mermaid
stateDiagram-v2
  [*] --> pending_approval: 需审批 / 强制移除对象审批 (phase=planned)
  [*] --> queued: 免审批 (phase=planned)

  pending_approval --> queued: POST /approve 达有效审批人数
  pending_approval --> rejected: POST /reject (必填原因)
  pending_approval --> cancelled: 用户撤销 或 24h 超期自动取消

  queued --> applying: deploymentWorker 领取 (max=6, 90s租约)
  queued --> cancelled: 撤销 或 关闭全局发布开关 (无需核对)
  queued --> unknown: 关闭全局发布开关 (已处recovering)

  applying --> verifying: 全部对象写入或观察no_change (phase=rollout)
  applying --> pending_approval: 执行前复核审批失效退回
  applying --> cancelled: 首次写入前撤销或停用发布开关
  applying --> failed: 首次写入前策略/摘要/校验失败
  applying --> unknown: 已有写入后任意失败 / 租约过期

  verifying --> success: RolloutReady + 清理旧对象 + 事务提交 (phase=complete)
  verifying --> failed: no_change 二次核对失败
  verifying --> unknown: 就绪超时 / RolloutFailure / UID或deployment-id漂移 / 租约过期

  unknown --> queued: POST /api/deployments/{id}/resume (phase=recovering)
```

- **发布类型（`kind`）**：`deploy`（常规发布）、`rollback`（读取历史成功快照与 `rollback-preview` 令牌）、`restart`（基于当前生效清单注入新 `deployment-id` 重启）、`adopt`（整套接管）、`config`（环境配置发布批次内部派发）。
- **审批规则矩阵（`delivery.RequiredApprovals`）**：
  - `dev` / `test`：默认策略 `require_approval=true` 需 `1` 人审批；关闭 `require_approval` 且无 `require_admin_approval` 时可为 `0`；
  - `staging`（历史）/ `prod`：强制至少 `max(1, min_approvals)` 人审批；`prod` 提交时自动置 `require_admin_approval=true`；
  - 托管服务涉及移除废弃受管对象（非 HPA 对象，或模板版本 `> 1` 时的 HPA）强制进入 `pending_approval`；
  - 实际所需人数取「当前命名空间策略/级别」与「发布单策略快照」的最大值；发起人不得自批、同一人不可重复审批、拒绝必填原因（不要求平台管理员）；
  - `validApprovalsWith` 在审批提交及 Worker 执行前/写前两次校验审批人实时资格（`enabled=TRUE`、`must_change_password=FALSE`、`deleted_at IS NULL`、具 `deploy.approve` 及必要时的 `platform.admin`）；`pending_approval` 超过 **24 小时**自动取消。
- **精准无变更（Skip Write）与恢复对账的分工**：
  - **Skip Write (`no_change`)**：由 `observeImageRelease` / `projectReleaseObject` 执行服务端 Dry-run，将 `live` 与 `admitted` 剥离易变字段（`status`/`resourceVersion`/`generation`/`managedFields`/`creationTimestamp`）后比对归一化 SHA-256，全对象一致才跳过写入并记录只读核对回执。
  - **恢复对账（`unknown` → `resume`）**：由 `releaseStepJournal.reconcileApply` 调用 `includesReleaseFields`（支持 K8s 资源量语义等值如 `1000m == 1`、`1024Mi == 1Gi` 及按 `name`/`mountPath`/`containerPort`/`port` 主键乱序比对），避免重放已落地步骤。
- **发布窗口、`leaseGuard()` 与不可逆保护**：
  - 冻结期与发布窗口（`freeze` / `deploy_windows`）在 Dry-run、HPA 预删、每次对象 `Apply` 及旧对象清理前检查；`allowed_registry_orgs` 与固定镜像摘要在写入前复核（`restart` 跳过组织复核）；
  - 进入 **3 秒**就绪轮询（`verifying`）后改用 `leaseGuard()`（仅校验租约、Fencing 与活跃状态），避免跨发布窗口误中断已下发的 rollout；
  - 轮询中发现工作负载 `UID` 变更、`swr-builder/deployment-id` 被新发布覆盖、就绪失败或超时时，凡已记录集群写入（`journal.progress()` 或 `recovering`）一律收敛为 **`unknown`（结果待核对）** 而非 `failed`，由授权人员核对后通过 `POST /api/deployments/{id}/resume` 续跑；在途撤销由 `Server.cancelDeploy` 立即取消上下文并追加日志。

### 4.4 运行时观测
- `GET /api/services/{id}/runtime`（完整视图）返回 `deployment`、`namespace`、`pods`、`events`（工作负载事件与匹配 Pod 事件合并于同一数组，无独立 `pod_events` 字段）、`services`、`ingresses`、`access_points`（以及可选的 `*_error` 分项错误）。前端 `ServiceRuntime.vue` 展示工作负载健康指标、访问入口与路由（Service/Ingress）、Pod 列表（含 `runtime.ts` 提取的容器退出/等待原因）及合并事件流；Deployment 省略 `spec.replicas` 时与后端 `RolloutReady` 一致按默认副本 `1` 解释。
- 服务发布历史标注 `active_deployment_id` 为「当前生效」并禁用自回滚按钮。

---

## 5. 华为云 Stack CCE 25.3.0-HCS 与 Kubernetes 集成规范

> 严格依据《云容器引擎 (CCE) 25.3.0-HCS API 参考》核验所有云管面与数据面协议。

### 5.1 三类集群档案与 APIGW 签名规范

| 接入形态 | `provider` | `access_mode` | `auth_type` | 目标地址 (`server`) |
| --- | --- | --- | --- | --- |
| 通用 Kubeconfig | `generic` | `kubeconfig` | `sa_token` / `client_cert` | Kubeconfig `cluster.server` |
| CCE API 网关 | `cce` | `gateway` | `cce_ak_sk` | `https://{lowercase(cluster_id)}.{cce_endpoint}` |
| CCE 私网证书直连 | `cce` | `direct` | `cce_cert` | `/openapi` 或 `status.endpoints[Internal]` 私网地址 |

- **APIGW 双算法签名与 Region 派生（`signCCERequest` / `signCCERequestV11`）**：
  - 集群连接支持 `cce_region`（可由 `https://cce.<region>.<domain>` 自动推断，亦可手工填写）、可选 `cce_domain_id`（`X-Domain-Id`）与 `cce_auth_algorithm`（`auto` / `sdk` / `v11`）；
  - 云管面 `CCEClient.call()` 与数据面 `Gateway()` 均强制注入 `X-Project-Id: {project_id}`（及非空 `X-Domain-Id`）并纳入字典序 `SignedHeaders`，查询参数采用保留 `+` 号的 `parseRawQueryPreservingPlus` 规范化；
  - `sdk` 使用标准 `SDK-HMAC-SHA256`；`v11` 使用华为云 SDK v3 / HCS 派生签名 `V11-HMAC-SHA256`（HKDF-SHA256 派生 32 字节区域密钥，作用域 `<YYYYMMDD>/<region>/cce`）；`auto` 默认优先 `SDK-HMAC-SHA256`，收到 `401`/`403` 且存在有效 Region 时自动回退 `V11-HMAC-SHA256` 并记住协商结果。
- **CCE 网关数据面（`Gateway()`）**：将 `clusterID` 规范为小写拼接子域名并强制注入 `X-Project-Id: {project_id}`（与可选 `X-Domain-Id`）参与签名，满足 HCS 多项目 API Gateway 路由要求。
- **基础设施连接默认最新生效**：镜像仓库（`swr`）与集群连接（`cluster`）保存后默认全局生效最新配置，不再向环境或构建页面展示版本号与固定版本漂移提示；已入队的构建任务、发布任务（`deployment_cluster_snapshots`）与环境准备任务仍保持历史凭据快照不可变。

### 5.2 CCE 25.3.0-HCS API 映射总表

| 能力 | 平面 | 方法与路径 | 关键解析与拦截规则 |
| --- | --- | --- | --- |
| 集群发现 | 云管面 | `GET /api/v3/projects/{project_id}/clusters` | 解析 `uid`/`name`/`alias`/`version`/`phase`/`reason`/`status.endpoints[]`（区分 `Internal` / `External` / `ExternalOTC`）；保存集群阻断 `Deleting`/`Error`/`Unavailable`，连接测试另阻断 `Hibernation` |
| 单集群详情 | 云管面 | `GET /api/v3/projects/{project_id}/clusters/{cluster_id}` | `PrivateServer` 回退读取 `status.endpoints[Internal].url` |
| 私网接入地址 | 云管面 | `GET /api/v3/projects/{project_id}/clusters/{cluster_id}/openapi` | 优先读取 `status.privateEndpoint`，为空或返回 `404`/`405` 时自动回退单集群详情 |
| 签发客户端证书 | 云管面 | `POST /api/v3/projects/{project_id}/clusters/{cluster_id}/clustercert` | 请求 `{"duration": days}`（`1–1827` 或 `-1` 表最长 5 年，默认 `30`）；按 `internal` 上下文解析，校验 `client_cert`/CA/私网地址匹配及 `NotBefore` ±5 分钟时钟偏移 |
| K8s 数据面操作 | 数据面 | `/version`、`/api/v1`、`/apis/...` | 经网关（AK/SK + `X-Project-Id`）或直连（mTLS）执行标准 K8s REST/SSA/SMP/Delete；CCE 预检使用 `fieldValidation=Warn`（通用集群为 `Strict`）；CCE 网关测试与环境集群槽位检测支持 `/version` 404/405/501 回退 `/api/v1` |
| 命名空间权限预检 | 数据面 | `GET /api/v1/namespaces/{ns}` + 12× `POST .../selfsubjectaccessreviews` | 覆盖 `Deployment`/`Service`/`ConfigMap`/`Secret` × `get`/`create`/`patch` 共 **12 项 SSAR**，并发度 **4** 并行探测 |
| 集群与命名空间现状采集 | 云管面+数据面 | `POST /api/clusters/{id}/snapshot`、`GET /api/namespaces/{id}/snapshot` | 采集 CCE 元数据与业务命名空间内 `Deployment`/`DaemonSet`/`StatefulSet`/`Service`/`Ingress`/`HPA`/`PVC`/`ConfigMap`/`Secret`，与平台纳管台账对账（`managed`/`image_only`/`unmanaged`），输出脱敏快照 JSON（`swr-cce-snapshot-v1`，严禁读取 Secret 值，ConfigMap 敏感键自动脱敏）并自动提炼镜像组织、ELB/TLS 证书、共享配置文件、根密钥 Secret 键与中间件端点洞察 |

### 5.3 证书生命周期、轮换与连接池管理
- **内存证书缓存（`cceCertificateCache`，上限 256 项）**：剩余有效期 `<= 1h` 时通过 `singleflight`（15s 超时）自动续签；若续签失败且旧证书尚未过期，进入 **60 秒 `failUntil` 冷却**防止压垮 CCE API。
- **双 CA 零停机轮换（`SameTrustAs`）**：校验服务器地址一致，且 CA 池相等或 PEM X.509 证书 SHA-256 指纹存在交集（放行新旧双 CA 并存包，拒绝无关 CA 替换）。
- **临期预警**：连接列表通过 `publicCluster` 透出经内存自动续签更新后的 `credential_expires_at`，前端在剩余 **`<= 7 天`** 时高亮「凭据即将到期」，过期标红「凭据已过期」。
- **连接池与草稿阻断**：共享 `kubeClientCache`（24 项 LRU）仅在淘汰时调用 `CloseIdleConnections()`，临时 `CCEClient` 退出时执行 `defer cloud.CloseIdleConnections()`；环境槽位、准备、命名空间发现与发布选集群严格限定 `enabled=TRUE AND status<>'draft'`（手动「测试连接」阻断 `draft` 并允许测试停用集群以便运维复核）。

### 5.4 Kubeconfig 加固与安全错误脱敏表
- **Kubeconfig 解析**：通过 `hasNonEmptyKubeValue` 忽略空字符串/空对象形式的禁用字段占位（如空 `exec`/`auth-provider`），透传 `tls-server-name` 至 `tls.Config.ServerName`，Base64 解码前自动剥离空白与换行。
- **CCE Ingress 扩展字段处理**：针对 CCE `HTTPIngressPath.property` 扩展字段（`ingress.beta.kubernetes.io/url-match-mode`）触发的 OpenAPI `Warning`（`unknown/duplicate field "...property"`），降级为 `API_WARNING (warning)`，再由 `cceIngressDiagnostics` 核对服务端回显是否保留该扩展（未回显则报 `FIELD_REJECTED (error)`）。
- **分层安全错误脱敏**（绝不将上游原始响应正文或敏感凭据回传前端）：

| 作用域与解析器 | 白名单代码 | 映射中文提示 | 服务端日志 |
| --- | --- | --- | --- |
| **CCE 云管面** (`CCEClient.call` → `cceErrorHint`，解析 `errorCode`/`error_code`) | `APIGW.0301` | AK/SK 签名校验失败，请核对 AK/SK、服务器时钟偏差与 Endpoint | `slog.Warn` 记录状态码与 `error_code`（剥离 `errorMessage`） |
| 同上 | `APIGW.0302` / `APIGW.0303` / `APIGW.0305` | IAM 认证或权限不足，请检查项目 ID 与访问密钥权限 | 同上 |
| 同上 | `APIGW.0308` | 触发 API 网关流控，请稍后重试 | 同上 |
| 同上 | `CCE.01400001` | 请求参数格式无效，请检查项目 ID、集群 ID 与证书有效期 | 同上 |
| 同上 | `CCE.01400003` / `CCE.01403001` | 鉴权或权限校验失败，请核对 Region、签名算法（`V11-HMAC-SHA256`/`SDK-HMAC-SHA256`）、`X-Project-Id` 及账号 CCE 权限 | `slog.Warn` 记录状态码、`error_code` 与截断摘要（不回传前端） |
| 同上 | `CCE.01401001` | CCE 身份认证失败，请核对 AK/SK、服务器时间、Region 与签名算法 | 同上 |
| 同上 | `CCE.01400005` / `CCE.01404001` | 目标 CCE 集群或项目不存在，请检查项目 ID 与集群 ID | 同上 |
| **K8s 数据面** (`KubeClient.do` → `knownKubeReasons`，覆盖通用/CCE 网关/CCE 直连) | `Unauthorized` / `Forbidden` / `NotFound` / `AlreadyExists` / `Conflict` / `Invalid` / `UnprocessableEntity` / `Timeout` / `TooManyRequests` / `ServiceUnavailable`（10 项） | 对应中文原因（其余统一提示检查权限、对象状态或字段冲突）；Dry-run 另按 7 项 `knownCause` 输出结构化诊断 | 客户端仅收脱敏原因与诊断码 |

---

## 6. 环境配置工作区与 XAC 深度对齐规范

> 对齐 XAC《配置手册 1.6.4》与真实工程工作簿，对照细节见 `docs/XAC环境配置对照.md`、`docs/环境部署配置开发与验收.md` 与 `docs/环境目录铺底清理对照.md`。

### 6.1 三级环境模型、四步工作区与目录 v4 铺底
- **三级环境模型**：统一使用 **开发 (`dev`) / 测试 (`test`) / 生产 (`prod`)**（后端字典经 OpenAPI 生成前端选项）；保留历史 `staging` 审批约束并支持管理员转级；命名空间关联环境时继承级别，基础设施连接的 `tiers` 须覆盖目标环境级别。
- **环境四步工作区（`EnvironmentDetail.vue`）**：
  1. **资源申请**：`申请参数`（含跨环境复制）→ `资源管理` → `预制资源`（槽位清晰展示 `swr` 目标镜像组织、支持一键采集集群现状与连通检测）→ `命名空间分配`（集群候选发现、项目分配与命名空间现状快照导出）。
  2. **资源绑定**（面板：`应用与部署单元`）：项目 → 应用 → 部署单元三级导航树；托管单元维护 5 项元数据与带「基础设施 / 应用资源」分类标识的资源绑定，镜像纳管单元内嵌实时线上配置概览与整套接管入口。
  3. **系统配置**：对标 XAC 五类视图提供 `全局配置` / `控制配置（锁定）` / `部署单元配置` / `敏感配置` / `证书配置`，支持跨环境复制配置（`POST /api/environments/{id}/config-copy/{preview,}`，敏感项服务端安全重加密迁移）与一键「配置生效」直达影响预览；顶部「配置工具」提供 `配置集与文件`、`完整配置目录`、`预置升级与迁移`。
  4. **应用资源**：`环境准备`（Namespace 与拉取 Secret）→ `对象预览`（真实 YAML、来源追踪、升版对比、集群预检与脱敏下载）→ `应用模板`（环境工作负载模板、应用部署模板、环境模板库）→ `发布影响`（按配置变更预览受影响服务、批量提交配置发布并实时轮询）。
- **环境目录 v4 铺底构成（全环境共 60 项）**：
  - `environment-catalog.json`（38 项）：`request` 申请参数 **3 项**（`ENVIRONMENT`、`ENVIRONMENT_UPPER`、`REGION`，可自由增补自定义参数）+ `architecture` 应用架构 **13 项** + `structure` K8s 规格 **22 项**；
  - `seedWorkspaceSpecs`（22 项）：从 `parameters.json` 筛选 22 项 SWR 部署规格（`category='deployment'`，于系统配置中归类为部署结构展示）。

### 6.2 双配置优先级、16 类资源台账与依赖图谱
- **配置生效优先级（两套体系严格区分）**：
  - **环境目录配置（`environment_catalog` + `unit_config_values`）**：`环境锁定 (locked, rank +200)` > `部署单元覆盖 / 应用级预置 (unit / app, rank +100)` > `环境基础值 (environment default, rank +0)`；
  - **版本化配置集（`config_sets`）**：`全局强制 (global, rank +200)` > `服务级 (service, rank +100)` > `默认 (default, rank +0)`。
  - 部署单元属性注入有效配置时附带 `source_label: "部署单元属性"`（不误显为「配置集 #0」）；结构参数继承为独立机制，恢复继承不等价于写空字符串。
- **16 类注册资源台账（`internal/delivery/resource-types.json`）**：

| 分类 | 资源类型 (`type`) | 父级 / 依赖关系 | TCP 探测字段 / 默认端口 |
| --- | --- | --- | --- |
| 数据库（GaussDB） | `gauss_cluster`（`user`/`password` 可选）、`gauss_db`、`gauss_schema`、`gauss_user` | `gauss_db → gauss_cluster`；`gauss_schema`（父/依 `gauss_db`，依 `gauss_user`）；`gauss_user`（父 `gauss_schema`，依 `gauss_db`） | `gauss_cluster: servers/5432`；`gauss_db: host/5432`；下级沿链穿透 |
| 缓存与消息 | `redis`、`kafka`、`kafka_app`、`mqs` | `kafka_app` 父级 `kafka` | `redis: host/6379`、`kafka: brokers/9092`、`mqs: nameserver/9876` |
| 入口与网关 | `elb`、`elb_certificate`、`iam_endpoint`、`endpoint` | 无 | `iam_endpoint: endpoint/443`、`endpoint: url/443`（ELB 无直连探测） |
| 存储、配置与平台 | `obs`、`config_center`、`swr`、`etcd` | 无 | `obs: endpoint/443`、`config_center: url/443`、`swr: server/443`、`etcd: endpoints/2379` |

- **依赖图谱与探测规则**：
  - 目录别名支持 `cce_cluster → cluster`、`ingress_elb → elb`、`redis_cluster → redis`、`iam → iam_endpoint`；
  - `resourceLayers` 与 `bindingIndex` 通过带环检测的 BFS 联合遍历 `parent_id` 与 `resource_dependencies`；命名空间级资源可引用所属环境或平台共享资源作为父级/依赖；
  - 占位符 `${...}` 绑定校验忽略 **17 个**非绑定运行时前缀（`SPRING / JAVA / JVM / APP / ENV / SERVER / POD / K8S / KUBERNETES / META / HOST / SYSTEM / LOGGING / MANAGEMENT / NACOS / CONFIG / SERVICE`）；
  - TCP 探测（`CheckEndpoint`）按 `,`、`;`、空格、换行拆分多端点（上限 **8 个**，单端点 `3s` 超时），强制阻断回环（除非设置 `SWR_ALLOW_LOOPBACK_CHECK=true`）、链路本地、组播与未指定 IP。单资源探测（`POST /api/resources/{id}/check`）与单元绑定检测（`checkUnitBinding`）均支持沿 `parent_id` 与 `resource_dependencies` 多跳 BFS 穿透定位宿主端点。

### 6.3 敏感治理、环境准备、结构参数与配置制品
- **环境准备拉取凭据**：`reference` 模式（引用已有 Secret）兼容 `kubernetes.io/dockerconfigjson` 与旧版 `kubernetes.io/dockercfg`；`manage` 模式（平台创建/更新）仅管理标准 `kubernetes.io/dockerconfigjson`。
- **敏感配置闭环**：锁定敏感项在部署单元侧禁止通过空值或幽灵禁用绕过；授权人员（`secret.view`）经 `POST /api/environments/{id}/system-config/{field}/reveal`（同时兼容 URL 查询参数与 JSON 请求体 `unit_id`）按需审计查明文（记录 `environment.system_config.reveal`），切换环境/单元/视图自动清空前端内存明文。
- **结构参数与配置制品**：`PUT /api/parameters` 严格校验 `constraints.choices` 与 `max_length`，前端按 `choices` 自动渲染下拉选择。ERP 配置制品（`config_global` / `config_secret`）支持在线编辑、单文件 properties 上传与 ZIP 导入，投影引擎 `configartifact.Project` 与 `ResolvePrivate` 支持引用嵌套展开（最大深度 48，Secret 总展开上限 `1 MiB`）。

### 6.4 XAC 兼容 Excel 批量交接（`internal/configxlsx`）

| 视图 (`view`) | 工作表名称 | 行数上限 | 支持的 XAC 兼容格式 |
| --- | --- | ---: | --- |
| `request` | `资源申请` | `5000` | XAC 申请表（`配置项` / `配置项值`） |
| `global` | `全局配置` | `5000` | `RenterConfigExcelVO`、`CommonConfigExcelVO`、非敏感 `AppConfigExcelVO` |
| `unit` | `部署单元配置` | `5000` | `RenterConfigExcelVO`、`DuConfigExcelVO`、非敏感 `AppConfigExcelVO` |
| `sensitive` | `敏感配置` / `单元敏感配置` | `5000` | `RenterConfigExcelVO`、`AppConfigExcelVO`（须含 `类型` 列） |
| `resources` | `资源台账` | `5000` | SWR 标准模板 |
| `bindings` | `资源绑定` | `5000` | XAC `DeployArch`（`productName`、`duName`、`infrastructure::*`/`application::*`，自动合并同单元多 Schema 行） |
| `certificates` | `证书挂载` | `5000` | SWR 标准模板 |
| `accounts` | `账号导入` | `200` | SWR 4 列模板（`用户名`/`显示名称`/`邮箱`/`启用`，接口 `/api/users/import/{template,preview,apply}`） |

- **安全与容量硬上限**：单文件 `<= 10 MiB`、ZIP 解压总计 `<= 64 MiB`、单 XML `<= 8 MiB`、最多 `512` ZIP 条目与 `64` 列；解析 XML 时阻断任意 `<f>` 公式单元格；超长文本按 `30,000` UTF-16 码元自动分拆为 `配置值` + `值续一` + `值续二`（单格 `<= 32,767`）；多 Sheet 工作簿自动按当前视图路由匹配表头，兼容中英文 `ConfigType`（`default.common` / `du.common` / `global.common` / `*.secret`）。
- **只读预检与提交**：预检在 `RepeatableRead` 快照中生成 `enc:v2:` 确认令牌（绑定操作人、环境、单元、视图、文件 SHA-256 与版本哈希），前端支持按 `全部 / 新增 / 更新 / 无变化 / 跳过 / 错误` 筛选，含任意错误行阻断确认提交。

---

## 7. 数据架构演进（Schema 1–26）与对象回收

### 7.1 Schema 1–26 演进基线（`internal/store/migrations.json`）

| Schema | 迁移标识 | 核心 DDL 演进 |
| --- | --- | --- |
| 1 | `v2-postgresql-baseline` | 身份、会话、API 令牌、角色授权、审计、项目/应用/构建任务、集群/命名空间/服务/发布与审批基表 |
| 2–4 | `v2-environment-profiles...` / `manifests` / `patch-script` | 环境档案、Ingress 档案、证书与版本、配置集与版本、发布清单与补丁记录表 |
| 5–6 | `v2-resource-management...` / `parents` | 资源与版本、服务资源绑定（`alias`）、环境预置与父子资源 `parent_id` |
| 7 | `v2-soft-delete` | 12 张核心业务表引入 `deleted_at` 与部分唯一索引 |
| 8–10 | `v2-environments...` / `parameter` / `v3-xac-config-levels` | 独立 `environments`、配置发布批次、结构参数集/版本、配置集 `level`、预置版本与迁移评审表 |
| 11–13 | `v4-environment-delivery...` / `catalog` / `version-pins` | 申请/选择/检测/准备、`resource_dependencies`、`environment_catalog`、工作负载归属、接管与资源版本固定 |
| 14–15 | `environment-deployment-unit...` / `app-templates` | 锁定项 `locked`、部署单元配置与证书挂载、`environment_app_templates` |
| 16 | `versioned-workload-templates-and-environment-resource-slots` | `workload_templates` / `workload_template_versions`（内置 v1）、`environment_resource_slots`、`deployment_object_receipts` |
| 17 | `delivery-connections-and-immutable-targets` | `registry_connections`、`registry_push_versions`、`deployment_cluster_snapshots`、集群多环境标签与测试记录 |
| 18 | `application-config-artifacts-and-cce` | `app_config_artifacts`、CCE 集群字段（`provider`/`access_mode`/`cce_*`）与 `cce_cert`/`cce_ak_sk` 认证类型 |
| 19 | `erp-workload-template` | 内置模板 #1 升级为 `ERP标准工作负载` v2 |
| 20 | `environment-erp-image-builds` | 环境 `erp_base_image` 与拉取快照、应用 `build_profile`、任务 ERP 字段/`request_key`/`cancel_requested` |
| 21 | `account-import-receipts` | `user_imports` 批量建号幂等回执表 |
| 22 | `business-object-recycle-and-build-leases` | `jobs` 租约与 `fencing_token`、`custom_roles` 代理主键、`recycle_batches` / `recycle_items` / `recycle_restorations` 回收站表 |
| 23 | `pinned_release_plans_and_execution_receipts` | `deployments` 目标键/基线/`release_phase`、`services.active_deployment_id`、`deployment_active_targets`、`deployment_execution_steps` |
| 24 | `erp-workload-exec-pre-stop` | 内置 `ERP标准工作负载` v3 增加 `pre_stop_action: "exec"` 与 `java_opts_refs: true` |
| 25 | `application-config-artifact-template-and-drafts` | `config_artifact_template` 平台模板与 `app_config_artifact_drafts` 应用独立草稿表 |
| 26 | `performance-and-worker-indexes` | 21 项覆盖构建/发布/准备/配置批次队列租约、外键、审计、会话与制品查询的 B-tree 及部分索引 |

### 7.2 16 类业务对象统一回收与批量恢复
- **覆盖全部 16 类对象**：`project`（项目）、`app`（应用）、`environment`（环境）、`namespace`（命名空间）、`service`（服务）、`cluster`（集群连接）、`registry`（仓库连接）、`resource`（资源）、`certificate`（证书）、`config_set`（配置集）、`parameters`（结构参数）、`config_field`（配置项）、`preset`（环境预置）、`workload_template`（工作负载模板）、`user`（账号）、`role`（角色）。
- **一致流程**：影响预览 → 勾选关联子对象 → 幂等移入回收站（外部引用或在途任务阻塞时给出具体原因）；移出后原名称可重新登记并获得独立 ID；服务移出时集群负载继续运行。
- **按批次恢复**：回收站按 `batch_id` 支持批量预览与恢复（跨批次自动互斥禁用），恢复前复核父对象、名称冲突、权限及线上工作负载 UID 与所有者；账号移入时自动停用并撤销会话/令牌/角色绑定，恢复后保持停用状态，须重新启用并授权。

---

## 8. 全站路由矩阵、已知实现边界与四层质量闸门

### 8.1 全站路由与核心流程验收矩阵

| 业务域 | 全部前端路由（含详情与子编辑路由） | 关键验收标准 |
| --- | --- | --- |
| 认证与个人 | `/login`、`/account`、`/account/password`、`/unavailable`、`/:pathMatch(.*)*` | 品牌图标与动态站点名；首次改密锁定与安全 `next`；密码/令牌表单校验与一键复制；撤销当前会话自动登出 |
| 工作空间 | `/`（跳首可见入口）、`/workbench`、`/inbox` | 后端全量统计数字、交付状态与最近交付；待办 4 标签 + 15s 静默轮询；审批资格分离、拒绝必填原因 |
| 镜像构建 | `/build`、`/jobs`、`/jobs/:id` | 6:5 双栏（页内直达构建记录）；ERP/传统预览与并发 tag 预留；`has_more` 增量日志；`unknown` 核对仓库；成功后一键发布 |
| 发布与服务 | `/releases`、`/releases/:id`、`/services`、`/services/:id`、`/services/:method(new\|import)`、`/services/:id(\d+)/takeover`、`/environments/:environmentId(\d+)/services/:id(\d+)` | 服务列表同时提供「详情」与「单元配置」；Dry-run 诊断真实展示；运行态含事件与退出原因；接管二步确认；当前生效禁自回滚 |
| 应用管理 | `/products`、`/projects`、`/projects/:id`、`/apps`、`/apps/:id`、`/apps/new`、`/apps/:id(\d+)/edit` | 树搜索防抖；刷新联动右侧全部表格；中文名不误填仓库路径；校验错误精准定位分区；应用配置制品版本登记 |
| 环境配置 | `/environments`、`/environments/new`、`/environments/:id`、`/namespaces`、`/namespaces/:id`、`/environments/:environmentId(\d+)/namespaces/:id(\d+)` | 四步流程 + 配置工具；60 项目录 v4 初始化；全局/单元/敏感/证书全视图筛选、批量暂存与 Excel 双向传输；准备与配置批次自动轮询 |
| 资源与配置工具 | `/resources`、`/certificates`、`/configs`、`/configs/:setId(new\|\d+)`、`/environments/:environmentId(\d+)/config-sets/:setId(new\|\d+)`、`/parameters` | 资源跨级绑定、JSON 校验与连通探测；证书到期预警、字节格式化、版本历史与重置保留单元；结构参数 `choices` 下拉与撤销 |
| 平台管理与治理 | `/connections`（`/clusters` 重定向）、`/templates`（`/presets` 重定向）、`/presets/:id`、`/settings`、`/users`、`/roles`、`/bindings`、`/audit`、`/recycle` | CCE 集群状态/版本与 7 天凭据到期预警；发布开关关闭二次确认；审计时间范围校验与完整失败明细；回收站按批次恢复与缓存失效 |

### 8.2 已知实现边界与约束说明（按源码实测记录）
1. **外部系统联调边界**：本地代码级测试使用隔离模拟 OCI 仓库、K8s 与 CCE 桩服务；真实生产环境中的 Docker 构建、远端 SWR 仓库推送与实机 CCE 25.3.0-HCS / K8s 发布联调须按专题验收报告单独留证，不得以单元测试替代外部联调。
2. **后台常驻与回滚范围**：detached 方式仅用于本地开发验证，长期运行须使用 `deploy/swr-builder-v4.service` 或离线安装脚本；`swrctl rollback` 恢复程序文件，数据库迁移/回滚须事先执行 `db backup` 并评估模式兼容性。
3. **ERP 配置制品投影边界**：数据库密文在只读 `Project()` 阶段不解密展开，敏感属性中的嵌套 `${...}` 仅在有明文解密上下文的 `ResolvePrivate()` 阶段展开；`runtime_sources` 仅允许绑定公开 `config_global` 引用键，敏感引用键须通过环境/单元敏感配置或绑定资源提供。
4. **环境导出兼容标识**：环境 JSON 导出保留 `swr-environment-v3` 格式标识以兼容历史迁移协议，不代表连接或写入 v3 数据库。

### 8.3 四层质量闸门（全部通过方可交付）

> 验收分为**静态与契约**、**双库接口与竞态集成**、**前端单测与生产构建**、**实机产物与隔离烟测**四层，各层不可相互替代；真实外部 Docker/Registry/CCE/K8s 联调结果须在专题验收报告中单独记录。

1. **契约、静态分析与文档一致性**：
   - `make contract`（同步生成 `api/openapi.json` 与 `web/src/api/generated.ts`）
   - `go vet ./...` 与 `cd web && npm run typecheck`（`vue-tsc --noEmit`）
   - 脚本语法检查：`bash -n deploy/offline/*.sh scripts/package-arm64.sh scripts/collect-arm64-netfilter.sh` 与 `sh -n scripts/build-offline-images.sh scripts/offline-build.sh scripts/package.sh`
   - 根文档校验：`diff -u /data/swr/DESIGN.md /data/swr/swr-image-builder-v4/DESIGN.md` 必须零差异
2. **双库集成与竞态测试**（必须传入 `SWR_TEST_DATABASE_URL`，否则 DB 集成用例会被跳过；仅使用隔离临时库 `swr_v4_test*` 并在测后清理，严禁写入交付库 `swr_v4`）：
   - PostgreSQL 16：`SWR_TEST_DATABASE_URL='postgres://...' go test -race -count=1 ./...`（零失败、零数据竞态）
   - openGauss 5.0.3：`SWR_TEST_DATABASE_DRIVER=opengauss SWR_TEST_DATABASE_URL='opengauss://...' go test -count=1 ./...`（零失败）
3. **前端测试与生产构建**：
   - `cd web && npm test && npm run build`（Vitest 全量通过、Vite 产物生成至 `web/dist`）
4. **交付二进制与隔离实机冒烟**：
   - `make build` 生成 `bin/swr-builder` 与 `bin/swrctl`；
   - 针对隔离临时数据库启动 `bin/swr-builder`，验证 `/healthz`、`/api/auth/config`、前端静态与 Gzip 响应、登录会话 `swr_v4_session`、`/api/openapi.json` 及 `SIGTERM` 优雅退出（退出码 `0`），测后销毁临时库。

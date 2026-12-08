# SWR v4 系统设计（产品 · 领域 · 架构 · 业务契约）

> **版本**：`4.0.0-dev.1`（交付号形如 `4.0.0-dev.1-YYYYMMDD.N`）· **Schema**：`53` · **适用工程**：`swr-image-builder-v4` · **修订**：2026-12-08（`20261208.2`：现场 Edge 为 92，按 Chromium 92 逐页实测；弹窗的内边距与高度上限取自含 `dvh` 的样式变量，在旧浏览器里整体失效，改为 `@supports` 写法，见 §11.5、UI-R24；`20261208.1`：支持现场较旧的 Microsoft Edge / Chrome（Chromium 内核 88 及以上）——请求参数不再依赖 `URLSearchParams.size`、外壳高度带 `vh` 回退、样式不再用 `:has()`、补齐 `at` 等内置方法，过旧浏览器给出提示，见 §11.5、UI-R24）；2026-12-07（`20261207.1`：资源台账也不再有 Kafka 与 Nginx 网关，MQS 按参考平台只登记 MQS TCP 地址、区域路由与区域，不再按 RocketMQ 登记 NameServer 与访问密钥，见 §10.2、§10.4、§12.1、ENV-R23）；2026-12-04（`20261204.1`：部署配置不再有 Kafka 与 Nginx；部署架构按名称绑定——数据库、Schema、用户直接填写，新名称登记为待创建资源，「维护」就地补充详情；覆盖导入按参考平台处理（其他命名空间跳过、纳管单元可导入）；资源绑定按参考平台布局，每步底部「上一步 / 下一步」，见 §10.2、§10.8、§12.1、ENV-R20–R22、UI-R23）；2026-12-03（`20261203.2`：一个键只在一处——取值顺序「部署单元值 › 项目值 › 环境值 › 公共默认值」，公共默认值移到配置模板，部署单元配置默认不列集群快照、全局配置默认不列无人填写的预置键并带出项目值，`APIGW_HOST` / `DOMAIN_BACKEND` 只在全局配置，环境工具不再藏在 ⋯ 菜单，见 §10.2、§10.3、CFG-R02；菜单改为用户管理与系统管理，见 §11.2；发布审批可设「仅工作时间审批」，见 §8.3、REL-R01；`20261203.1`：全文与产品去除参考平台名称，见 §12.1、REF-R32；没有生产授权看不到生产，见 §1.2、§6.3；授权可改角色与范围、一次授予多个角色，见 §6.5；配置取消锁定、第三步列表与基础设施配置项一致，见 §10.2、§10.3；构建默认全量、交付概览一键检测、发布审批入口，见 §7.1、§10.2、§8.3）；2026-11-29（第三版：`.17` 起按“环境 → 基础设施 → 部署单元 → 配置 → 发布”主线重构环境与单元业务，见 §10.2、§10.9；`.18` 起部署单元在自己的页面完成全部编辑，快照中的工作负载登记为待核验单元，见 §3.5、§10.9、§11.2；`.19` 收口旧审查报告的发布执行与整套接管两组遗留项，见 §8、§3.5、§14.2 OLD-REL-* / OLD-SVC-*；`.20` 部署单元只从环境目录取配置（D-07 落到代码），并收口配置（CFG）与环境（ENV）两组遗留项；`.12`/`.13` 合入向参考平台对齐的主线收敛改动并逐项复核，涉及配置交付模式、部署单元标识、资源派生键、配置治理与当时的台账模式（现已迁至 CCE 待核验），见 §10.8、§14.2 REF-R*；`.14`–`.16` 收口旧审查报告阶段 0 的剩余项、阶段 1 的 6 项 P2 与构建模块全部遗留项，见 §14.2 OLD-*；`.10`/`.11` 系统设置业务与页面重排见 §6.5）
> **维护约定**：根目录 `/data/swr/DESIGN.md` 与 `/data/swr/swr-image-builder-v4/DESIGN.md` 必须逐字一致。本文与源码冲突时以源码为准并同步修订本文。未完成联调或存在已知缺陷的条目必须如实标注，不得写成已完成。
> **状态标记**：未加标记的条目均为**已实现**，并已与源码核对。其余标记含义：**【部分】** 已实现但有边界；**【缺口】** 已确认的缺陷或缺失；**【待决策】** 需产品负责人拍板；**【规划】** 目标设计，尚未实现。

**阅读顺序**：
- 第一部分（§1–§5）说明系统为什么这样设计、领域对象是什么、业务怎样流转。新成员和改动业务逻辑前必读。
- 第二部分（§6–§11）是各子系统的实现契约。
- 第三部分（§12–§14）覆盖数据、质量闸门与已知缺口。

**关联专题文档**（均位于 `swr-image-builder-v4/docs/`）：
- 问题与整改：`docs/v4问题诊断与整改清单-20261127.md`（P0/P1/P2 清单，§14.2 引用其编号）
- 现网现状：`docs/CCE现状快照分析-20261127.md`（三套集群 30 个工作负载的镜像位置矩阵、现网配置结构与推荐配置）
- 总体与验收：`docs/验收报告.md` · `docs/功能映射.md` · `docs/业务流程差异与优化.md` · `docs/全站交互专项/验收说明.md` · `docs/全站交互专项/逐页交互验收.xlsx`
- 构建与仓库：`docs/构建业务与builder-v2对照.md` · `docs/镜像仓库与v2行为对照.md` · `docs/镜像仓库后台诊断.md` · `docs/ERP构建与部署配置.md`
- 环境、参考平台与 CCE：`docs/环境部署配置开发与验收.md` · `docs/参考平台环境配置对照.md` · `docs/应用配置制品与华为Stack交付.md` · `docs/环境目录铺底清理对照.md`
- 离线与迁移：`docs/ARM64离线部署.md` · `docs/ARM64现场制作差量包.md` · `docs/旧库演练数据库.md`

---

## 目录

**第一部分 · 业务与领域**
1. [系统定位、范围与非目标](#1-系统定位范围与非目标)
2. [领域模型与术语](#2-领域模型与术语)
3. [端到端业务主线](#3-端到端业务主线)
4. [镜像仓库与组织模型](#4-镜像仓库与组织模型)
5. [关键设计决策](#5-关键设计决策)

**第二部分 · 子系统规范**

6. [总体架构与安全基线](#6-总体架构与安全基线)
7. [镜像构建引擎](#7-镜像构建引擎)
8. [服务发布、回滚、接管与运行时观测](#8-服务发布回滚接管与运行时观测)
9. [华为云 Stack CCE 25.3.0-HCS 集成](#9-华为云-stack-cce-2530-hcs-集成)
10. [环境配置与参考平台对齐](#10-环境配置与参考平台对齐)
11. [前端信息架构、交互与视觉规范](#11-前端信息架构交互与视觉规范)

**第三部分 · 数据与交付**

12. [数据架构](#12-数据架构)
13. [质量闸门与交付流程](#13-质量闸门与交付流程)
14. [已知缺口与演进路线](#14-已知缺口与演进路线)

---

# 第一部分 · 业务与领域

## 1. 系统定位、范围与非目标

### 1.1 定位
SWR v4 是面向华为云 Stack（HCS）的 **ERP 应用镜像构建与发布平台**。它把三件事串成一条可审计的主线：
- 把开发交付的 JAR 构建成带版本号的镜像（同时记录摘要），并推送到 SWR；
- 把镜像按审批策略发布到 CCE / Kubernetes 命名空间；
- 按参考平台《配置手册 1.6.4》的分层管理每套环境的资源与配置。

v4 独立替代 v2（Python）与 v3，使用独立数据库与数据目录，**禁止写入 v3 数据库**。

### 1.2 用户角色（`internal/access/catalog.json`，45 项权限、16 个内置角色，其中 1 个已停用）

平台分两类工作：**平台管理**只由全局内置 `platform_admin` 承担；**业务操作**按「构建（项目）/ 发布（环境）/ 生产（单独授权）」三条线授予。

| 业务线 | 授予范围 | 内置角色 | 能做什么 |
| --- | --- | --- | --- |
| 平台管理 | 全平台 | 平台管理员 | 全部权限。环境管理、配置模板、基础设施、应用配置、项目与应用维护、账号与系统设置只由平台管理员执行 |
| 全局 | 全平台 | 全局只读、全局只读（含生产）、发布审批员 | 只读查看全部项目的应用、构建与发布记录（全局只读看不到生产环境，含生产的版本可以）；审批全部非生产环境的发布 |
| 构建 | 项目 | 项目只读、开发者、构建负责人 | 查看应用、版本、构建与本项目的发布记录；构建非生产镜像；取消本人（构建负责人可取消任何人）的构建 |
| 发布 | 环境或命名空间 | 环境只读、部署员、环境负责人、环境审批员 | 查看运行状态、Pod 日志与发布记录；发布、重启与中止滚动；登记、核验、删除与回滚部署单元；审批非生产发布 |
| 生产 | 项目或生产环境 / 命名空间 | 生产构建员、生产部署员、生产运维员、生产发布审批员 | 构建生产镜像；在生产环境提交发布；生产重启、中止滚动与回滚；审批生产发布 |

- 角色定义有三种作用域（全平台、项目、命名空间）。命名空间角色既可按**环境**授予（覆盖环境内全部命名空间，之后关联的命名空间自动生效），也可按单个命名空间授予。
- 内置角色只列出实际生效的权限。旧版「配置管理员」已停用：已有授权保留原有的查看权限（项目与命名空间），不能再授予，建议改授「全局只读」。
- 应用与部署单元目录按业务范围显示，构建和发布选择器可以使用范围内的环境、应用及命名空间名称。
- **没有生产授权就看不到生产（2026-12-03）**：生产环境、生产命名空间里的部署单元、发布与审批、构建记录（构建环境为生产）、全局搜索与筛选里的生产环境，只对有生产查看权限（`production.view`）的账号显示，详情接口返回 404。生产查看来自：全平台授予（平台管理员、「全局只读（含生产）」）、任何绑定在生产环境或生产命名空间上的授权（不论角色）、生产角色（`production.*` 都隐含查看）。项目级授权（开发者、项目只读等）与「全局只读」「发布审批员」都不再带出生产；生产构建员仍能看到本项目构建生产镜像的记录。

### 1.3 范围与非目标
- **范围内**：
  - ERP 单 JAR 镜像构建，以及存量传统配方；
  - SWR/OCI 仓库读写与摘要校验；
  - 通用 K8s 与 CCE（网关 AK/SK、私网证书直连）发布、回滚、重启、纳管与整套接管；
  - 与参考平台对齐的环境资源台账、配置分层、敏感与证书管理、Excel 交接；
  - RBAC、审批、审计、回收站；
  - ARM64 离线安装与差量升级。
- **非目标**：
  - 不做源码拉取与编译，只接收已构建的 JAR；
  - 不内置镜像仓库；
  - 不调用 IAC / 资源编排创建云资源（资源以登记、Excel 导入或集群现状采集的方式进入台账，见 D-10）；
  - 不做通用 K8s 控制台，只读取与发布服务相关的对象；
  - 不对接 HCS IAM 登录，账号与会话由 SWR 自管。

---

## 2. 领域模型与术语

### 2.1 术语表

| 术语 | 含义 | 主要存储 |
| --- | --- | --- |
| 项目 | 权限与归属边界：拥有应用，被分配命名空间，持有镜像组织授权 | `projects`、`project_namespaces`、`project_registry_orgs` |
| 应用 | 可构建的制品单元，定义仓库路径、版本策略与组织映射。v4 新建应用一律为 ERP 配方，`legacy` 仅来自存量数据 | `apps`（关键字段在 `data` JSON 中） |
| 应用中文名称 | 应用的显示名称（如 `sip-ioa` → 集团ioa系统集成服务），用于列表、选择器、搜索与现状快照；不参与任何解析 | `apps.data.display_name` |
| 分环境镜像位置 | 应用在开发 / 测试 / 生产各级别使用的镜像组织与仓库路径，留空沿用默认组织与镜像仓库 | `apps.data.tier_organizations`、`apps.data.tier_repositories` |
| 构建任务 | 一次镜像构建与推送，成功后产出固定 `sha256` 摘要。ERP 构建记录构建环境 | `jobs` |
| 镜像仓库连接 | 一个 SWR/OCI 端点及凭据，作为平台资源登记。**同一 SWR 域名可登记多条连接**（例如开发、测试各一条） | `resources(type='swr')`、`resource_versions`、`registry_connections`、`registry_push_versions` |
| 镜像组织 | 仓库下的命名空间（SWR organization），即镜像路径的第一段，推送/拉取权限按组织授予 | 见 §4 |
| 环境 | 一套交付环境（如 `SIT15`、`uat15`），携带级别、ERP 基础镜像、预制资源槽位与分层配置 | `environments`、`environment_selections`、`environment_resource_slots`、`environment_catalog` |
| 环境级别 | `dev` / `test` / `prod`（历史 `staging` 仅保留审批约束），决定审批规则与组织映射 | `environments.tier`、`namespaces.tier` |
| 集群连接 | 通用 Kubeconfig 或 CCE 集群访问档案 | `clusters` |
| 命名空间 | 集群内工作负载和配置的归属范围。一个环境可关联多个命名空间，每个命名空间归属一个集群、最多关联一个环境并继承其级别，可分配给多个项目 | `namespaces`、`project_namespaces` |
| 服务 / 部署单元 | 应用在某命名空间中的部署实例。属于环境的命名空间里的工作负载都是该环境的「部署单元」：托管单元只能经环境的部署单元入口创建，纳管单元登记时即归属环境；快照中观测到的工作负载登记为待核验单元（§3.5、§10.9）。界面统一称「部署单元」，接口与表名沿用 `services` | `services`、`service_revisions` |
| 部署单元标识 | 对应参考平台的 originDuName / realDuName。`origin_du` 依次取单元、应用的设置，都为空时取单元名；`real_du_name` 未设置时按参考平台的 `standardDuToRealDuMap`（74 项）由 origin 推导，未命中则与 origin 相同（如 `hprod-item` → `S_ITEM`）。渲染为 `ORIGIN_DU_NAME` 与 `pcloud_subapp_name` | `services`、`apps` 的 `origin_du` / `real_du_name` |
| 配置交付模式 | CCE 共享配置包；log4j2 通过配置键独立控制（§10.8） | `services.config_delivery_profile`、`environments.config_delivery_profile` |
| 服务模式 / 生命周期 | `managed`（托管）：平台渲染完整对象；`image_only`（纳管）：已有工作负载，只改镜像；`draft`（待核验）：来自离线快照、尚未在线核验的工作负载，不能发布、接管或参与配置生效（§3.5） | 服务修订 `spec.mode`；`inventory`、`draft` 单独记在 `services.lifecycle_mode` |
| 发布单 | 对服务的一次变更执行，`kind` 取值为 `deploy` / `rollback` / `restart` / `adopt` / `config` | `deployments` 及 `deployment_*` 子表、`approvals` |
| 资源 | 外部基础设施登记（在用 17 类，§10.4），可绑定到部署单元 | `resources`、`resource_versions`、`resource_dependencies`、`service_resource_bindings` |
| 配置项 | 环境目录中的配置定义与值，涵盖申请参数、全局、敏感等（2026-12-03 起配置没有锁定） | `environment_catalog`、`unit_config_values` |
| 工作负载模板 | 渲染 K8s 对象的模板。内置「标准工作负载」（标准部署包的工作负载结构），可手动新建；环境、应用与部署单元引用模板本身，始终按其最新发布渲染，历史发布只在编辑时查看（§8.2「工作负载模板」） | `workload_templates`（`builtin_key`）、`workload_template_versions` |
| 配置制品 | ERP properties 制品（`config_global` / `config_secret`）。应用发布的最新一份由其部署单元跟随；部署单元可保存自己的「服务专属配置」并随时恢复跟随（§10.5） | `app_config_artifacts`（`service_id`）、`app_config_artifact_drafts`、`apps.config_artifact_id`、`services.config_artifact_own` |

### 2.2 实体关系（核心）

```mermaid
erDiagram
  PROJECT ||--o{ APP : "拥有"
  PROJECT }o--o{ NAMESPACE : "分配(project_namespaces)"
  PROJECT ||--o{ REGISTRY_GRANT : "组织授权(project_registry_orgs)"
  REGISTRY ||--o{ REGISTRY_GRANT : ""
  APP ||--o{ JOB : "构建"
  ENVIRONMENT ||--o{ JOB : "ERP 构建环境"
  CLUSTER ||--o{ NAMESPACE : "承载"
  ENVIRONMENT |o--o{ NAMESPACE : "关联(0..1)"
  ENVIRONMENT ||--o{ ENV_SELECTION : "预制资源槽位(swr/cluster/...)"
  REGISTRY ||--o{ ENV_SELECTION : "被选为环境仓库"
  APP ||--o{ SERVICE : "部署为"
  NAMESPACE ||--o{ SERVICE : "承载"
  SERVICE ||--o{ DEPLOYMENT : "发布单"
  JOB ||--o{ DEPLOYMENT : "固定摘要"
  ENVIRONMENT ||--o{ CATALOG_ITEM : "分层配置"
  SERVICE ||--o{ UNIT_CONFIG_VALUE : "部署单元配置"
  SERVICE }o--o{ RESOURCE : "资源绑定"
```

### 2.3 核心不变量（任何改动不得破坏）
1. **发布按版本号引用，按摘要核对**：只能发布成功的构建；下发到集群的镜像引用为 `仓库/组织/路径:版本号`，与现场工作负载和参考平台一致（`20261202.3` 起，此前的发布记录为 `@sha256:…`）。构建摘要写入发布记录，预检、提交和执行前都核对该版本号在目标仓库中仍指向这个摘要，版本号被重新推送时拒绝发布并说明原因。
2. **连接保存即生效，任务创建时快照**（D-03）：
   - 构建任务记录 `registry_id + registry_version`，按不可变的 `resource_versions` 读取凭据；
   - 发布单写入 `deployment_cluster_snapshots`，执行与续跑都使用快照。
3. **写集群前逐项复核**：审批人实时资格、冻结期 / 发布窗口、组织授权、目标摘要、Worker 租约与 fencing。
4. **同一服务 / 同一目标串行发布**：多副本之间依靠租约与 fencing 防脑裂。
5. **敏感值只存密文**：敏感值以 `enc:v2:` 密文落库，前端永不回填明文；查看明文需要 `secret.view`，并写入审计。
6. **级别一致**：命名空间最多关联一个环境并继承其级别；仓库与集群连接的 `tiers` 必须覆盖目标环境级别。
7. **数据库隔离**：交付库 `swr_v4` 不写测试夹具；集成测试只使用 `swr_v4_test_*` 临时库。

---

## 3. 端到端业务主线

### 3.1 主线总览

```mermaid
flowchart LR
  P["项目与应用<br/>(仓库路径/版本策略/组织映射)"] --> E["环境交付四步<br/>基础设施→部署单元→配置→发布"]
  E --> B["ERP 构建<br/>选环境→上传 JAR→预览→入队→推送"]
  B --> R["发布<br/>选服务+构建→预检→审批→下发→就绪"]
  R --> O["运行与回滚"]
  W["集群已有工作负载"] -->|"纳管 image_only"| R
  W -->|"整套接管 takeover→adopt"| R
```

### 3.2 ERP 构建主线
1. **选择目标**：在构建页选择应用与环境，前端调用 `GET /api/apps/{id}/build-targets`。候选目标为「环境 SWR 槽位仓库 × 项目已授权组织」，默认组织的解析见 §4.3。
2. **预览**：上传单个 JAR 后调用 `POST /api/apps/{id}/preview`，返回 Dockerfile、版本规划（tag、全量/增量、基线）与 `preview_token`。令牌绑定环境、连接、基础镜像摘要、基线与文件大小。
3. **入队**：`POST /api/builds`（multipart：JAR、`preview_token`，可选 `Idempotency-Key`）。任务先以 `uploading` 入库，制品落盘后转为 `queued`。
4. **执行**：`buildWorker` 领取任务，依次执行 build → login → push，并读取主标签摘要，成功后置为 `success`。推送阶段出现任何异常时置为 `unknown`，由 `POST /api/jobs/{id}/reconcile` 到仓库核对结果（§7.3）。

### 3.3 发布主线
1. **选择构建**：发布弹窗调用 `GET /api/services/{id}/builds`（数据库分页）。本环境构建（`scope=current`：构建环境与服务所在环境相同；存量构建按目标仓库判断）排在前面，其他环境构建（`scope=other`）排在后面；每条构建带构建环境、仓库与组织，弹窗分组显示。
2. **预检**：调用 `GET /api/services/{id}/release-target?job_id=&validate=true`，依次执行（`releaseTargetPreview`）：
   1. `prepareImageRelease`：按发布位置解析目标镜像并校验项目组织准入与命名空间策略（§4.4），渲染对象，锁定集群与基线；
   2. 确认目标仓库中存在该摘要（`artifactDigest`）；不存在时返回 `IMAGE_NOT_IN_TARGET`，并探测其他候选位置是否已有该摘要、给出推荐位置；
   3. 返回候选发布位置（`candidates`）及采用的位置（`target_location`）；
   4. 计算对象差异与发布影响，包括 `no_change` 观察；
   5. `validate=true` 时执行集群 Dry-run 并返回诊断；
   6. 签发 `preview_token`。
3. **提交**：`POST /api/services/{id}/deployments`（需携带 `preview_token`、预检采用的 `location` 与 `Idempotency-Key`），按审批规则（§8.3）进入 `pending_approval` 或 `queued`。
4. **执行**：审批通过后由 `deploymentWorker` 执行，状态依次经过 `applying` → `verifying`，结束于 `success`，或在已有写入后异常时置为 `unknown`。`unknown` 由授权人员核对后通过 `POST /api/deployments/{id}/resume` 续跑。

### 3.4 跨环境发布（dev → test → prod，D-05 已决策）
- **主线：按环境构建。** ERP 本来就按环境构建（各环境基础镜像不同）。现网快照也显示各环境的版本线相互独立，生产使用独立仓库。因此发布弹窗默认展示本环境构建。
- **同一仓库域名内复用其他环境的构建：显式选择，按授权放行。**
  - 预检会列出目标环境仓库下的候选发布位置（§4.4），每个位置标注是否已授权、是否符合命名空间策略、镜像是否存在。
  - 用户选择「构建原位置」或「推荐位置」后，以该位置重新预检，并按该位置提交。
  - 典型场景：开发与测试两条仓库连接指向同一 SWR 域名时，把开发组织（如 `metaerp-beta15`）授权给测试仓库后，就能直接发布同一摘要，无需复制镜像。发布弹窗对具备 `project.manage` 的用户提供一键授权。
- **缺镜像不再静默失败**：所选位置没有该摘要时返回 `IMAGE_NOT_IN_TARGET`，提示改用镜像所在位置，或在目标环境重新构建。
- **平台内镜像晋级【规划】**：按摘要复制镜像（同域名跨仓库挂载 blob 后 `PUT` 原始 manifest，摘要保持不变）需要在真实 HCS SWR 上验证跨组织挂载的授权行为，暂不实现。复用场景已由“显式位置 + 授权”覆盖。

### 3.5 纳管与整套接管
0. **快照登记与在线核验**（`.18`）：现场往往先有集群快照、后有在线访问。
   - CCE 铺底（§10.7）把快照中的每个 `Deployment` / `DaemonSet` 登记为**待核验部署单元**（`lifecycle_mode='draft'`，修订为 `image_only`，目标取快照的工作负载、容器、UID 与镜像）。此前已铺底的环境在「部署单元」页一键登记：`GET /api/environments/{id}/snapshot-units` 列出应用模板中记录的快照工作负载及处理结论（登记 / 已登记 / 需确认，附原因），`POST` 携带 `plan_hash` 提交，计划变化时 `409`；只登记操作者在该命名空间有 `service.create` 的工作负载，审计 `environment.units.register`。
   - 待核验单元占用工作负载（`workload_targets`），他人不能重复纳管；发布预检、发布、重新发布、回滚、整套接管和规格编辑都以 `409 UNIT_DRAFT` 拒绝，配置生效不包含它。
   - **在线核验** `POST /api/environments/{id}/units/{unit}/verify`：读取线上工作负载，核对 UID、容器与归属后写入线上镜像与仓库信息，单元转为纳管（新修订，`unit_version` 递增，审计 `environment.unit.verify`），并返回与纳管相同的 `suggestions`。线上对象已重建（UID 与快照不同）时返回 `409 UNIT_WORKLOAD_REPLACED`，操作者确认后带 `accept_replaced` 按线上对象核验。
1. **纳管（image_only）**：
   - 调用 `POST /api/namespaces/{id}/imports/analyze` 分析命名空间中的工作负载，解析容器镜像的域名、组织、仓库与标签，并匹配仓库连接与应用。
   - 调用 `POST .../imports/apply` 登记服务。之后发布只以 Strategic Merge Patch 更新目标容器镜像（§8.1）。
   - `apply` 只登记服务，并返回 `suggestions`（不写入任何治理配置，D-09），包括三类：
     - 应用分环境镜像位置：由 `app.manage` 通过 `PUT /api/apps/{id}/tier-targets/{tier}` 确认；
     - 项目仓库组织授权：由全局 `project.manage` 通过 `POST /api/projects/{id}/registry-orgs/grant` 确认；
     - 环境缺少的集群 / SWR 槽位：到环境「基础设施 → 资源清单」中关联。
   - 确认接口各自鉴权并独立审计（`app.tier_target.save`、`project.registry_orgs.grant`）。
2. **线上配置**：调用 `GET /api/services/{id}/live-config` 只读获取工作负载规格、环境变量、挂载的 ConfigMap（脱敏）、Secret 键名、Service、Ingress（含 ELB 注解）与 HPA。
3. **整套接管**：依次调用 `POST .../takeover/preview`（分析线上对象与差异）→ `POST .../takeover`（生成带 `plan_hash` 的待接管修订，服务转为 `managed` 并标记 `native_origin`）→ `POST .../adopt`（以 `fieldManager=swr-builder-takeover` 接管对象所有权）。
   - 待接管修订沿用服务当前引用的工作负载模板与模板参数（基线正是按它们渲染的），不会回退到原有布局。`adopt` 完成时再次核对 `service_takeovers` 的候选修订与 `plan_hash` 仍是提交时的那一份，否则收敛为 `unknown`。接管、规格编辑、模板切换与部署单元登记判断“在途接管”时都把 `unknown` 计入。
   - 接管完成后，环境内命名空间的服务会转为环境绑定。接管基线因此按“环境绑定”渲染，绑定状态与模板版本计入 `plan_hash` 并在预览中返回 `environment_bound`。这样环境配置缺项在预览阶段就会暴露，首次常规发布只包含用户真实的修改。
   - 引用为 `optional: true` 且对象不存在时跳过并在预览中注明“可选引用，当前不存在”；必需引用不存在时报出具体对象。不能无损映射的情况说明到容器与探针（如“容器 app 的 livenessProbe 不是 HTTP、TCP 或 exec 命令探针”）、HPA 指标或选择器；副本数为 0 时提示先扩容至少 1 个副本。重新分析生成新计划时删除上一份从未生效的候选修订；服务已移入回收站时不能准备接管。
   - 之后每次发布按“原线上对象 + （新生成 − 接管基线）”计算增量。接管的 ConfigMap 原值加密保存在 `x-swr-native-config`，平台删除某键时同步从原值中删除，不会在下发时被原值补回。列表成员按复合主键合并：`volumeMounts` 用名称加挂载路径，`volumeDevices` 用名称加设备路径，无名端口用端口号加协议。同一卷按 `subPath` 挂载多个文件时，平台模型之外的挂载原样保留；平台模型内主键重复时整表采用新生成的列表。
   - **外部共享引用**：多服务共用的 Ingress、同时被其他工作负载引用的 ConfigMap / Secret、环境共享配置包 `ConfigMap/production-deploy-config`，以及站点密钥，不再整体拒绝接管。站点密钥是显式名单：中核现网快照中的 `certificate-secret`（根证书）与 `paas.elb`（CCE ELB 凭据）；参考平台按 DU 命名的 `<du>-configcenter`、`<du>-key`、`<du>-env-secret`、`<du>-certs-secret` 只在前缀是本工作负载自己的名称时才算，`api-key` 这类业务 Secret 仍随单元接管。预览把它们列在 `external_shared_refs`（同时并入 `external_dependencies`）：工作负载继续引用原对象，平台不接管其所有权，不改写也不清理。Service 选择器同时匹配其他工作负载时仍然拒绝。

---

## 4. 镜像仓库与组织模型

> 本章是“镜像最终推送 / 拉取到哪里”的唯一口径。构建、发布、接管、纳管涉及组织时，都必须与本章一致。

### 4.1 概念
- **目标镜像**：`<仓库域名>/<组织>/<应用 repository>:<tag>`。发布写入这个版本号引用，摘要只记录在发布单上用于核对；判断「线上已是此镜像」时比较仓库与版本号（旧的摘要引用比较摘要）。
- **仓库连接 ≠ 仓库域名**：同一域名可以登记多条连接（凭据不同、可用组织不同、`tiers` 不同）。环境通过 SWR 槽位选择其中一条。
- **授权**分两层：
  - 项目能否使用「某连接下的某组织」，由 `project_registry_orgs` 决定，`base_prefixes` 进一步限制仓库路径前缀；
  - 命名空间可以再用 `allowed_registry_orgs` 收窄。

### 4.2 配置点

| # | 配置点 | 存储 | 编辑入口 / 权限 | 用于 |
| --- | --- | --- | --- | --- |
| 1 | 应用分环境镜像位置（组织 + 仓库路径） | `apps.data.tier_organizations` / `tier_repositories`（按 dev / test / prod） | 应用编辑「分环境镜像位置」或 `PUT /api/apps/{id}/tier-targets/{tier}` / `app.manage` | 构建推送位置与发布候选的第一优先 |
| 2 | 环境 SWR 槽位默认组织 | `environment_selections.target_organization` | 环境 → 基础设施 → 资源清单 / `environment.config` | 应用未按级别配置时的环境默认 |
| 3 | 纳管服务当前位置 | 服务修订 `spec.target.organization / repository` | 纳管时记录线上镜像 | 发布候选（保持与线上一致） |
| 4 | 应用默认组织 | `apps.data.organization` | 应用编辑 / `app.manage` | 兜底 |
| 5 | 项目仓库组织授权 | `project_registry_orgs` | 项目详情「允许的镜像组织」（`PUT /api/projects/{id}/registry-orgs`）、单项授权 `POST /api/projects/{id}/registry-orgs/grant` / 全局 `project.manage` | 构建、发布准入 |
| 6 | 命名空间组织策略 | `namespaces.policy_json.allowed_registry_orgs` | 命名空间发布策略 | 发布准入 |

> 解析代码集中在 `internal/server/app_targets.go`：`appRepositoryFor`、`releaseLocationCandidates`、`pickReleaseLocation`。构建（`erpPushOptions`、`erpDestination`）、发布（`releaseImage`）、接管（`takeoverAppTarget`）、纳管建议（`appTierTargetSuggestion`）都调用这些函数。

### 4.3 构建侧解析（ERP，`erpPushOptions` / `erpDestination`）
- **候选**：项目已授权、且可用于该环境级别的「仓库连接 × 组织」，环境 SWR 槽位绑定的连接排在前面。授权前缀按该级别的仓库路径校验。
- **默认组织**，按以下顺序取第一个有值的：
  1. 应用分环境组织（必须是已授权组织）；
  2. 环境槽位默认组织（必须是已授权组织，否则按后续规则）；
  3. 应用默认组织（必须是已授权组织）；
  4. 槽位连接下唯一的已授权组织；
  5. 连接配置的组织。
- **仓库路径**：应用该级别的分环境仓库路径，未配置时使用应用镜像仓库。版本规划、增量基线与标签预留都按此路径计算。例如在生产环境构建 `sip-pub`，推送目标为 `cnnc-erp-pro/cnnc-sip-pub-pro`。
- **查找镜像所在组织（`20261202.6` 起，`build_locate.go`）**：同一仓库常授权项目多个组织，应用镜像未必在默认组织（现场 SIT15 的 fin、hr、enc-dec 在 `metaerp-beta15`，默认为 `metaerp_sdk`）。构建页选定构建环境后、用户尚未自己选择组织时，以 `GET /api/apps/{id}/build-versions?environment_id=…&locate=1` 读取版本目录：先读默认组织；有此应用的标签即用默认组织；默认组织读取失败照常报错、不再查找；默认组织没有镜像时并行（最多 4 个）读取同一连接下其他已授权组织，选版本最新的有镜像组织；都没有则回到默认组织（首次构建在默认组织建仓）。响应带 `registry_id`、`organization`、`organization_source`（`default` / `located` / `fallback`）、`default_organization` 与 `searched_organizations`（每个组织的 `found` / `empty` / `unreadable` 及最新版本）。页面据此选中组织并说明「默认组织 X 中没有此应用镜像，已自动选择 Y（上一版本 v）」，可一键「改用默认组织」；下拉选项给有镜像的组织标「有此镜像」。用户自己选的组织不再被改动；查找只读不写，不改应用的分环境组织（建议型，D-09）。

### 4.4 发布侧解析与准入（`releaseImage` / `releaseTargetPreview`）
1. **独立命名空间**（未关联环境）：保留构建原镜像，只固定为 `@digest`。
2. **目标仓库**：取环境 SWR 槽位，要求连接已启用、非草稿、`tiers` 覆盖命名空间级别，且命名空间所属集群已绑定到该环境。
3. **候选位置**（同一目标仓库下的「组织 / 仓库路径」，按以下顺序排列，相同位置去重）：

   | 顺序 | 位置 | 组织 / 仓库路径来源 |
   | --- | --- | --- |
   | 1 | 应用分环境镜像位置 `app_tier` | 分环境组织 / 分环境仓库路径 |
   | 2 | 环境默认组织 `env_default` | 槽位组织 / 应用该级别仓库路径 |
   | 3 | 服务当前镜像位置 `service` | 纳管服务线上记录的组织 / 仓库路径 |
   | 4 | 构建原位置 `build` | 构建镜像的组织 / 仓库路径，仅在构建所在域名与目标仓库相同时列出 |
   | 5 | 应用默认组织 `app_default` | 应用默认组织 / 应用该级别仓库路径 |

4. **逐个评估候选**：
   - `grant_ok`：平台级仓库要求存在 `(项目, 目标仓库, 组织)` 授权，且仓库路径符合 `base_prefixes`；
   - `policy_ok`：命名空间的 `allowed_registry_orgs` 为空，或包含该组织。
5. **选定位置**：
   - 请求显式指定 `location` 时，必须是候选之一；
   - 否则自动取第一个同时满足 `grant_ok` 与 `policy_ok` 的位置；都不满足时取第一个候选，并返回对应错误。
6. **摘要存在性**：预检对选定位置调用 `artifactDigest`。没有该摘要时返回 `IMAGE_NOT_IN_TARGET`，同时只读探测其他候选的 `digest_present`，把第一个“已授权、符合策略、镜像存在”的位置作为 `recommended_location`。
7. **提交一致性**：提交时携带预检的 `location`，服务端重新解析，并与预览令牌比对。事务内仍会复核环境目标仓库与组织授权（`deployments.go`）。

### 4.5 错误与处理入口

| 现象 | 错误码 | 原因 | 处理入口 |
| --- | --- | --- | --- |
| 项目尚未获准使用目标仓库「X」的组织 Y | `403 REGISTRY_ORGANIZATION_DENIED` | 所选位置缺少 `(项目, 目标仓库, 组织)` 授权，或仓库路径不在 `base_prefixes` 内 | 发布弹窗一键授权（全局 `project.manage`）、项目详情「允许的镜像组织」，或改选其他位置 |
| 命名空间发布策略不允许镜像组织 Y | `403 REGISTRY_ORGANIZATION_NOT_ALLOWED` | 命名空间 `allowed_registry_orgs` 不含该组织 | 命名空间发布策略，或改选其他位置 |
| 目标仓库中没有镜像 … | `409 IMAGE_NOT_IN_TARGET`（预检以 `message_code` 返回） | 所选位置没有该摘要 | 使用推荐位置；或在目标环境重新构建（弹窗提供「去本环境构建」） |
| 所选发布位置已不可用 | `400 VALIDATION_ERROR` | 配置变化后，显式位置不再是候选 | 刷新发布计划 |
| 目标仓库无法校验镜像 | `502 REGISTRY_UNAVAILABLE` | 连接、凭据或网络问题 | 基础设施 → 镜像仓库 → 测试连接 |

### 4.6 演进【规划】
1. 把“应用 × 环境级别”镜像位置从 `apps.data` 提升为独立表 `app_registry_targets(app_id, tier, registry_id, organization, repository)`，便于约束、审计与查询（P2-4）。
2. 平台内镜像晋级（§3.4），待真实 SWR 验证后实施。

---

## 5. 关键设计决策

| 编号 | 决策 | 状态 | 理由与影响 |
| --- | --- | --- | --- |
| D-01 | 单进程，以数据库作为任务队列：不引入 MQ/Redis，Worker 以租约 + fencing 协调 | 已采纳 | 降低离线交付依赖；代价是轮询与表锁，Schema 26 已补充队列索引 |
| D-02 | 同一套 SQL 同时兼容 PostgreSQL 16 与 openGauss 5.0.3 | 已采纳 | `internal/store/compat.go` 做运行时 DDL 适配；集成测试在双库上执行 |
| D-03 | 基础设施连接“保存即生效，任务创建时快照”，取代旧的“环境固定连接版本” | 已采纳（2026-11-27） | 页面不再展示连接版本与漂移提示。`resource_versions` / `registry_push_versions` / `jobs.registry_version` / 发布单 `registry_version` 与 `deployment_cluster_snapshots` 是快照基础，必须保留；环境侧固定列 `environments.erp_base_registry_version` 与 `environment_selections.target_version` 已停止业务读写，仅保留存量兼容；新任务和新部署单元绑定在创建时记录当前版本（P1-4） |
| D-04 | 发布固定镜像摘要与对象清单，并绑定预览令牌 | 已采纳 | 预览到提交之间任何输入变化都会使令牌失效，提交与执行使用同一份清单 |
| D-05 | 跨环境发布方式 | 已决策（2026-11-27） | 以按环境构建为主线；同一仓库域名内复用其他环境构建时，须显式选择发布位置并获得组织授权（§3.4、§4.4）。平台内镜像晋级列为规划。依据：现网各环境版本线独立、生产使用独立仓库，测试环境存在直接使用开发组织镜像的实际用法 |
| D-06 | 环境配置对齐参考平台：部署单元 > 全局（2026-12-03 起取消「管控 / 锁定」层，用户确认不需要）；敏感、证书独立管理 | 已采纳 | 映射见 §10.1 |
| D-07 | 旧配置集 `config_sets` 与命名空间档案 `environment_profiles` 的去留 | 已决策（2026-11-27） | 环境内不再新增配置集（环境「配置集与文件」只保留存量编辑）；环境绑定服务统一走环境目录主体系。平台级配置集与非环境命名空间的档案保留兼容，确认生产无存量依赖后再迁移清理（P2-2） |
| D-08 | 托管对象用 SSA（`fieldManager=swr-builder`, `force=true`）写入；纳管只以 SMP 修改镜像 | 已采纳 | 兼容 CCE 控制器注入的字段；纳管不改动他人维护的对象 |
| D-09 | 纳管识别结果的使用方式 | 已采纳（2026-11-27 修正） | 识别结果只作为建议返回，由具备相应权限的用户逐项确认并独立审计；纳管本身不写入应用、项目授权与环境资源绑定 |
| D-10 | 不调用 IAC / 资源编排创建云资源 | 已采纳 | 资源以登记、Excel 导入或现状采集方式进入台账 |
| D-11 | v4 新建应用一律采用 ERP 配方，`legacy` 仅服务存量 | 已采纳 | 存量应用可通过 `/api/apps/{id}/build-migration` 单向迁移到 ERP |
| D-12 | 交付物必须可追溯到 git 提交 | 已采纳并落实 | 二进制注入提交号（`/healthz` 返回 `commit`），制包要求工作区干净并在包内写入 `COMMIT`（§13.3） |
| D-13 | 内置「ERP标准工作负载」与现网结构对齐 | **待联调** | 快照显示现网统一为：探针 9080、Service 8003/8443、共享 `production-deploy-config`（含 `application-iac.properties`）、hostPath 日志。改模板会影响已托管服务，因此先以环境与服务配置表达（见 `docs/CCE现状快照分析-20261127.md` §5），在真实 CCE 联调后再升级模板 v4 |
| D-14 | 应用中文名称存于 `apps.data.display_name` | 已采纳 | 只用于显示与搜索，不参与镜像位置解析；支持按“名称 中文名称”逐行批量导入（`POST /api/apps/display-names`，先预览再确认） |
| D-15 | CCE 离线快照铺底 | 已采纳（2026-11-27） | 管理员预览后原子合并项目、应用、命名空间、资源和可证明的配置；保护已有值，保留文件/namespace/DU 来源。离线观察与线上纳管分离，敏感值不从快照恢复 |

---

# 第二部分 · 子系统规范

## 6. 总体架构与安全基线

### 6.1 技术栈、运行边界与交付产物
- **后端**：独立 Go（`go 1.27.4`）服务，不依赖外部消息队列或 Redis。单进程内包含：
  - HTTP API；
  - 4 个后台调度 Worker；
  - OpenAPI 3.0.3 JSON 契约导出（`GET /api/openapi.json` 与 `swr-builder -openapi api/openapi.json`，不内置 Swagger UI）；
  - 前端静态资源托管。
- **交付二进制（2 个）**：
  - `bin/swr-builder`：`serve`、`-openapi`、`--version`、`db check|upgrade|status|apply-sql|backup|restore|import-v2`；
  - `bin/swrctl`：`pack|stage|verify|probe|version-compare|doctor|install|upgrade|rollback|status|version`。
- **静态资源托管**（`serveStaticFile()`）：
  - **压缩**：对 `>= 1024 B` 的 `.js/.mjs/.css/.html/.svg/.json/.map` 实时 Gzip（`gzip.BestSpeed`，附加 `Vary: Accept-Encoding`，跳过 `HEAD` 与 `Range` 请求）；不生成 `.gz` 预压缩产物，也不发 `ETag`。
  - **缓存**：`/assets/*` 强缓存（`public, max-age=31536000, immutable`）；`/index.html` 与 SPA 回退为 `no-cache`，配合 `Last-Modified` / `If-Modified-Since`。
- **前端**：
  - 技术栈：Vue 3（`3.5.44`）+ TypeScript（`5.6.3`）+ Pinia（`2.3.1`）+ Vue Router（`4.6.4`）+ 原生 Element Plus（`2.14.7`），Vite（`6.4.5`）构建到 `web/dist`，Vitest（`5.0.5`）单测。
  - 禁止引入 Vben、Ant Design Vue、VXE。
  - 纯中文界面，沿用 HCS 浅色风格；路由、鉴权与登录全部由 SWR 自行实现。
- **双数据库**：同一套 SQL 与嵌入式迁移清单（`internal/store/migrations.json`）同时兼容：
  - **PostgreSQL 16**（`pgx/v5/stdlib`）；
  - **openGauss 5.0.3**（`openGauss-connector-go-pq` + `internal/store/compat.go`）。
  - 迁移 SQL 编写规范（openGauss 适配只覆盖这些写法）：`ALTER TABLE … ADD/DROP COLUMN IF [NOT] EXISTS` 只能单子句，多子句或残留守卫直接拒绝；不依赖自动生成的约束名（历史上唯一需要删除的约束按列集合精确定位，且必须恰好命中一个）；不使用 `CREATE INDEX CONCURRENTLY`。
- **部署形态**：
  - 默认监听 `127.0.0.1:12821`，ARM64 离线交付默认端口为 `18180`；
  - 独立数据库、独立数据目录与凭据文件（权限 `0600`）。

  | 形态 | 适用 | 生命周期命令 | 配置位置 | 迁移与回退 |
  | --- | --- | --- | --- | --- |
  | 离线 ARM64（Docker，生产） | 现场交付 | 只用实例根目录下的 `install.sh` / `update.sh [--check]` / `rollback.sh --recover\|--confirm`，以及清空数据重新初始化的 `reset.sh --confirm`（随重置包或 `.20261202.2` 起的实例根目录提供）；`swrctl` 仅用 `pack`/`stage`/`verify`/`probe`/`doctor`，其 `install`/`upgrade`/`rollback` 在检测到 `.swr-v4` 时拒绝执行 | `<root>/config/config.yaml`、`runtime.env`、`host.env`；`<root>` 默认 `/data/swr-build`，随包安装的 Docker 数据目录为 `<root>/docker` | 更新前自动全量备份（库 + `config` + `data`）；`--check` 在当前库副本上演练迁移与 SQL，服务不停；回退恢复备份，并把回退前的库与文件归档到 `backups/*-displaced-*`（保留最近 3 份）；重置同样先全量备份，失败自动恢复，完成后 `rollback.sh --confirm` 可撤销重置 |
  | systemd（单机） | 开发、测试机 | `swrctl install/upgrade/rollback [--restart] [--config]` | `/data/swr-build/config.yaml`、`runtime.env` | 单元设 `BUILDER_AUTO_MIGRATE=false`，启动只核对 schema；`swrctl upgrade --restart` 依次用旧程序 `db backup`、新程序 `db upgrade`、重启并按发布号探活 60 秒，失败回切程序指针并提示用备份恢复 |

  - 离线实例的发布端口默认绑定 `0.0.0.0:18180`；同机 HTTPS 反代时在 `config/host.env` 设 `SWR_BIND_ADDR=127.0.0.1`，并在 `runtime.env` 设 `BUILDER_SECURE_COOKIE=true`、`server.trusted_proxies`。Docker 发布的端口绕过主机防火墙的 INPUT 链，需限制来源时使用 `DOCKER-USER` 链。应用容器挂载了 `docker.sock`，等同宿主机 root 权限：能登录平台并提交构建的人员属于同一信任边界。
  - 发布包的运行环境标识只描述宿主约定（离线 `linux-arm64-swr-v4-pg16-docker-v1`，systemd `linux-<arch>-swr-v4-systemd-v1`），依赖升级不改变它；旧版 systemd 包以依赖哈希作标识，首次跨越时须用全量代码包。

### 6.2 系统分层与并发架构

```mermaid
flowchart LR
  UI["Vue 3 SPA (web/dist)"] -->|"同源 /api/* + swr_v4_session + CSRF"| HTTP["HTTP 层 (internal/server)"]
  CLI["API / CLI 调用方"] -->|"Authorization: Bearer swrb_*"| HTTP

  subgraph Core["swr-builder 进程"]
    HTTP --> Auth["鉴权 / 作用域 RBAC / 幂等 / 审计"]
    Auth --> Biz["业务编排 (构建 / 发布 / 环境 / 配置 / 回收站)"]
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

- **13 个 `internal/` 包**：

| 包 | 职责 |
| --- | --- |
| `access` | RBAC 权限目录 |
| `build` | Docker 构建、上下文、ERP 配方、OCI v2 客户端与代理追踪 |
| `config` | YAML / 环境变量加载与 SWR AK/SK 派生 |
| `configartifact` | ERP properties 制品解包与安全投影 |
| `configxlsx` | Excel 8 类视图模板与参考平台导出表解析 |
| `contracts` | 共享契约结构与 OpenAPI / TS 代码生成 |
| `delivery` | K8s/CCE 客户端、清单渲染、模板、目录、策略与端点探测 |
| `migration` | v2 导入、备份恢复、SQL 补丁 |
| `offline` | 离线全量 / 差量包、校验与宿主机巡检 |
| `security` | PBKDF2 / Fernet / HMAC 预览令牌 |
| `server` | 路由、中间件、4 个 Worker、静态托管与请求日志 |
| `store` | 双库访问与 Schema 1–32 迁移 |
| `version` | 版本元信息 |

- **分层现状【部分】**：
  - 设计目标是 API / 业务编排 / 数据访问 / 外部适配四层，但实际 `internal/server`（95 个文件，约 3.2 万行）同时承担 HTTP、业务规则与 SQL。
  - `internal/store` 只提供通用查询助手（约 430 行）。
  - 领域对象以 `store.Row`（`map[string]any`）流转，字段错误只能在运行时暴露。
  - 新增与整改代码按 §14.3 的路线向领域包迁移（P2-1）。

### 6.3 安全基线
- **认证与会话**：
  - 浏览器会话使用同源 `HttpOnly`、`SameSite=Lax` 的 Cookie `swr_v4_session`；HTTPS 反代下配置 `secure_cookie: true` 或 `BUILDER_SECURE_COOKIE=true`。
  - API 令牌使用 `Authorization: Bearer swrb_*`。
  - 会话有效期 `session_hours`（默认 8，1–720）；勾选“记住登录”时取 `remember_hours`（默认 168，1–720），短于会话有效期时按会话有效期。安全策略页签可修改会话有效期，两个值均可通过设置接口修改，对之后的新登录生效。
  - 每次认证成功后节流（5 分钟）刷新 `sessions.last_seen_at` / `api_tokens.last_used_at`，个人会话与令牌列表据此显示最后活动；登录成功写 `users.last_login_at`。
  - 新建、导入或重置的账号须在 `initial_password_hours`（默认 72，1–720）内首次登录改密，超时返回 `403 INITIAL_PASSWORD_EXPIRED`，由管理员重新重置；空库引导的管理员不受此限。
  - 客户端地址：默认取连接的 `RemoteAddr`；仅当连接来自 `server.trusted_proxies`（IP 或 CIDR，也可用 `BUILDER_TRUSTED_PROXIES` 逗号分隔）时，才从 `X-Forwarded-For` 自右向左取第一个不可信地址。登录限速、会话来源与全部审计统一使用该地址。
  - `401` 会话过期与 `PASSWORD_CHANGE_REQUIRED` 首次改密门禁，在前端 `fetch` 与 `XHR upload` 两条链路上统一派发 `swr-v4:expired` / `swr-v4:password-required` 事件。
- **CSRF**：所有浏览器 Cookie 写接口强制校验 `X-Requested-With: XMLHttpRequest`（包括 XHR 上传）；携带 Bearer 令牌的请求豁免。
- **口令与静态加密**：
  - 密码使用 `PBKDF2-SHA256`（`200,000` 次迭代），普通密码最短 10 位（参数设置不能调低到 10 位以下）；`bootstrap_password_compat` 仅用于空库首次引导，并强制改密。
  - 配置文件里会悄悄关闭防护的取值，启动时回退为默认值并写告警日志：`lock_minutes`、`max_login_failures` 为 0 或超出范围（1–1440 分钟、1–100 次），`session_hours` 超出 1–720，`session_cookie` 不以 `swr_v4_` 开头（避免与同主机 v3 共用 Cookie）。`BUILDER_SECURE_COOKIE` 不是有效布尔值时忽略并告警。
  - 登录限速“先占位、再校验”：检查锁定窗口时就记入本次尝试，并发请求同样计数（账号 + IP 达 `max_login_failures`、同账号跨 IP 达 2 倍即返回 `429 ACCOUNT_LOCKED`）；同时校验口令的请求数上限为 `max(2, CPU/2)`，2 秒内拿不到名额返回 `429 RATE_LIMITED`，避免随机用户名并发耗尽 CPU。失败次数（3–20）与锁定时长（1–1440 分钟）可通过设置接口修改，保存后立即生效。
  - 仓库、集群、敏感配置与证书凭据用 **Fernet（`enc:v2:`，AES-128-CBC + HMAC-SHA256）** 加密落库，并兼容解密 `enc:v1:`。
  - 主密钥取自 `BUILDER_SECRET_KEY`（SHA-256 派生）或 `<data_dir>/secret.key`（32 字节 URL-safe Base64，权限 `0600`）。两者同时存在时以环境变量为准并告警；`secret.key` 权限宽于 `0600` 时告警。
  - 主密钥指纹（HMAC 派生的 16 位十六进制，不可反推密钥）在首次启动时写入 `settings` 的 `system.key_fingerprint`，之后每次启动先比对，不一致即拒绝启动并提示核对 `BUILDER_SECRET_KEY` 或 `secret.key` 备份，避免凭据在构建或发布中途才解密失败。该键不经设置接口返回。
- **作用域 RBAC**：`Can` 只判断全局权限；`In(scope,id,…)` 判断全局或指定项目 / 环境 / 命名空间权限。路由层先用 `Any` 预检，处理函数内再按对象作用域鉴权。
  - 管理页面、书签和管理接口共同校验平台管理员身份。目录中标记 `admin_only` 的操作（含新建、修改、删除项目）只属于平台管理员；内置角色不再列出这类权限，旧自定义角色列出的这类权限不生效，角色页会提示。个人账号、密码、会话与「我的权限」可由本人查看和维护。
  - **按环境授权**（Schema 39）：`role_bindings.scope_type` 增加 `environment`，只接受命名空间角色。权限加载时把环境授权展开到环境当前关联的全部命名空间，环境新关联的命名空间自动生效、解除关联即失效；环境回收时撤销其授权。
  - **授权限定（Schema 46，`20261202.6` 起）**：环境或命名空间授权可带 `limits`（`role_bindings.limits` JSON：`namespace_ids`、`project_ids`、`app_ids`；`limits_key` 为其摘要并进入两个唯一索引，同一角色同一对象可按不同范围各授一条）。`namespace_ids` 只用于单个环境，授权只覆盖所选命名空间；`project_ids` / `app_ids` 让发布类权限（`access.AppScoped`：`service.deploy`、`service.rollback`、`service.operate`、`deploy.approve` 及对应的 `production.*`）只对这些项目或应用的部署单元生效，查看类权限（`*.view`）仍覆盖整个命名空间，角色的其他权限（登记、删除等）不授予。例如「只能在 SIT15 的 sip 命名空间发布订单与结算」「只能审批结算项目的发布」。判定用 `Principal.ForApp(命名空间, 应用, 项目, 权限, 级别)`：命名空间级授权或匹配的限定授权均可，生产附加授权同样逐应用判定。发布、回滚、重启与中止滚动、审批、执行复核（提交人与审批人重载）、单元页按钮标志与待审批列表（`releaseScopeSQL`）都按此判定；`Any` / `All` 计入限定授权。授权向导在第 3 步各角色组内提供可选的限定范围（命名空间、项目、应用多选，并提示按应用限定后不授予的能力与适用的角色）；候选接口返回应用列表、命名空间所属环境与角色的 `app_scoped` / `limited_dropped`；授权列表与权限说明写明限定范围（`limits_text`）。2026-12-03 起限定范围与角色、授权对象一样可以在「修改」中更改（见 §6.5）。
  - **生产可见性（2026-12-03）**：新增权限 `production.view`（全平台 / 命名空间）。`namespace.view`、`deploy.view`、`pod.log.view`、`resource.view`、`certificate.view` 的生产守卫是它，所以 `In` 对生产命名空间、生产环境的查看要求同一范围的 `production.view`；绑定在生产环境或生产命名空间上的任何授权在加载时自动带上它（限定范围的授权按命名空间生效），`production.*` 均隐含它。`Principal.SeesProduction(scope,id)` / `HiddenProduction(scope)` 给出可见判定与需隐藏的生产命名空间 / 环境；单元（`serviceAllowed(view)` 与回收站范围）、发布列表与详情（`productionVisibleSQL`、`releaseVisible`）、构建列表与详情（生产环境的构建另允许本项目的 `production.build`）、工作台上下文、全局搜索、会话中的 `production_environments` 都按它过滤，项目级 `app.view` / `deploy.view` 不再带出生产命名空间。内置全局角色「全局只读（含生产）」（`production_auditor`）= 全局只读 + `production.view`；权限说明对绑定在生产对象上的授权列出「查看生产环境」。
  - 能发布、运维或回滚的权限隐含同一范围的 `deploy.view`，部署员和环境负责人可以查看自己发布的记录、日志并取消排队中的发布（此前内置角色缺少该权限，提交发布后看不到记录）。
  - **生产环境**单列七项附加授权。生产构建使用项目范围的 `production.build`。`production.config` 是生产单元登记、核验和删除的附加授权。平台管理员维护生产环境档案、基础设施和部署配置，并具有 `production.secret`。发布、重启及中止滚动、回滚、审批分别使用 `production.deploy`、`production.operate`、`production.rollback`、`production.approve`。每项操作仍需原有业务权限，并在同一对象范围内校验。
  - 生产构建员按项目授予；生产部署员、生产运维员（重启、中止滚动、回滚）与生产发布审批员标记为仅生产，只能授予生产环境或生产命名空间，目标不再是生产时授权显示为已停用。普通角色授予生产环境时，生产中的发布、运维、回滚和登记仍需对应的生产授权，权限概览会逐项指出。平台管理员通过内置通配权限获得生产授权。
  - 后端根据持久化的环境与命名空间级别判定生产。跨级修改检查原级别和目标级别。发布审批和执行复核同时考虑提交快照和当前级别。项目的生产环境构建与面向生产专用仓库的兼容构建分别在选目标、提交和执行时检查。
- **写操作幂等**（`Idempotency-Key`，8–128 字符）：
  - **必传**：服务发布、回滚、重启、接管（`deployments` / `rollback` / `restart` / `adopt`），环境准备（`preparations`），应用绑定登记（`app-bindings`），回收站移入与恢复。
  - **可选**：配置发布批次、新建环境、新建 ERP 应用、ERP 构建提交（`builds`），以及 `DELETE /api/<对象>/{id}` 快捷回收（带键时重试重放首次结果，不带键时每次视为新请求）。快捷回收只移入没有子对象的对象、不经预览令牌；需要级联时走 `/api/recycle/preview` + `/apply`。
  - 账号导入的预检令牌 24 小时内有效，过期须重新预检；已完成的导入仍按回执重放。回收预览令牌绑定对象状态摘要，状态一变即失效。
- **审计来源**：所有审计写入路径统一使用上述客户端地址（不含端口）。
- **审计保留**：`security.audit_retention_days`（YAML，默认 0 不清理；设置时至少 180 天）。后台每 10 分钟分批删除过期记录，并留下一条 `audit.purge` 审计；清理前请在审计页导出。
- **审计完整性**：账号新建 / 编辑 / 重置密码、角色保存、授权新建 / 修改 / 撤销、参数设置保存与业务变更写在同一事务内，审计写不进去就整体回滚；其余事务外审计使用不随客户端断开而取消的上下文。登录失败与被拒（锁定、限流、停用、初始密码过期）记录尝试的用户名，不像账号名的输入记为 `<无效用户名>`，避免把误输入的密码写进审计。
- **静态页面**：前端资源响应带 `Content-Security-Policy`（`default-src 'self'`，脚本仅限同源，`frame-ancestors 'none'`）；以 `.` 开头的路径段（`.well-known` 除外）与经符号链接指向 Web 根目录之外的文件一律 `404`。`/healthz` 免登录返回版本、发布号与提交号，供交付核验；该端口不应直接暴露到公网。
- **错误与日志**：
  - 所有响应带 `X-Request-ID`；API panic 统一收敛为 `500 INTERNAL_ERROR`，并记录堆栈。
  - SQLState 细分：`23505` → `409 CONFLICT`（名称已存在），`23503` → `409 REFERENCED`（仍被引用或依赖对象不存在），`23502` / `23514` → `400 VALIDATION_ERROR`，其余 `23*` → `409 CONFLICT`。
  - 未分类的内部错误与约束冲突记录脱敏后的原因（去除 `enc:v1/v2` 密文、连接串口令、Bearer / `swrb_` 令牌，截断到 512 字节）与 SQLState，响应只返回通用提示和 `X-Request-ID`。
  - 上游原始响应正文与凭据不回传前端（§9.4）。

### 6.4 多副本后台 Worker 协同

| Worker | 调度周期 | 并发度 | 协调与防脑裂机制 |
| --- | --- | --- | --- |
| `buildWorker` | `1s` | `build.max_concurrent`（默认 `2`），同一目标仓库串行 | `LOCK TABLE jobs IN EXCLUSIVE MODE` + `lease_owner` / `lease_until`（`90s`，每 `5s` 续期，`4s` 超时）+ `fencing_token`；续期遇到数据库瞬时错误只告警并在下个周期重试，只有执行权确已丢失或连续 `70s` 未续期成功才终止构建 |
| `deploymentWorker` | `1s` | `maxConcurrentDeployments = 6`，同一服务 / 目标串行；兼每 10 分钟清理过期会话、结束超过 24 小时的审批、自动恢复一次租约过期的发布（§8.3） | 领取事务先取咨询锁 `pg_advisory_xact_lock(deploy:claim)`，候选查询加 `FOR UPDATE OF d SKIP LOCKED`；提交事务按服务、目标键分别取咨询锁（`deploy:svc` / `deploy:target`），不再锁整张 `deployments` 表 + `lease_owner` / `lease_until`（`90s`，每 `20s` 续期）+ `fencing_token` |
| `preparationWorker` | `1s` | 逐项串行（受 `deploy_enabled` 门控）；同一命名空间已有排队或执行中的准备时拒绝再次提交 | `FOR UPDATE SKIP LOCKED` 领取 `queued` 或租约已过期的 `running` 任务，置为 `running` 并写入 `lease_owner` / `lease_until`（`90s`）；集群 I/O 放在事务外，回写前核对租约仍属本副本 |
| `configReleaseWorker` | `2s` | 按批次 `seq` 逐服务串行 | `FOR UPDATE` 行锁 + 确定性幂等键 `config-release-{batch}-{service}` |
| `settingsWorker` | `10s` | — | 只读比较 `settings_revision.version`，发现其他副本保存了更新的设置即重载；保存的副本在事务提交后直接替换本机设置 |

> **升级注意**：`.12` 起发布的提交与领取改用咨询锁，与旧版本的整表锁互不排斥。多副本部署升级时，须先停掉全部旧版本实例，再启动新版本。

### 6.5 平台治理（系统设置）业务契约
- **参数设置**（`GET` / `PUT /api/system/settings`，`settings.go`）：
  - 字段由声明式规则表统一校验：平台名称 1–60 字；应用发布开关；最大并发 1–20；上传上限 1–102400 MiB；构建超时 30–86400 秒；密码最少长度 10–128；会话有效期 1–720 小时；登录失败锁定 3–20 次；锁定时长 1–1440 分钟；默认初始密码按当前密码策略校验后加密保存。仓库四项沿用旧连接逻辑，由基础设施页面维护。
  - 只写入与当前值不同的字段。全部没有变化时返回 `changed: 0`，不升版本、不写审计；`base_version` 过期返回 `409`。
  - 审计 `settings.update` 记录 `changed_fields`；普通字段另记 `changes`（修改前后的值），默认初始密码与仓库口令只记字段名。
  - 提高密码最少长度导致现有默认初始密码不再可用时，响应带 `warnings`，页面以告警条提示。
- **账号**（`/api/users`，`accounts.go`）：
  - 列表在 SQL 中完成关键字（用户名、显示名称、邮箱，按字面匹配）与状态筛选（`enabled` / `disabled` / `password_pending` / `never_logged_in` / `admin`）及分页。`summary` 按关键字统计各状态数量，不受状态筛选影响，用作状态标签计数。
  - 每行返回 `grant_count`、`roles`（有效授权的角色名，范围大的在前）、`session_count` 与 `last_login_at`（登录成功时写入）。
  - 编辑是部分更新：只修改请求中出现的字段，没有变化时不写审计。显示名称最多 100 字，邮箱规则与批量导入一致（个人资料接口同此规则）。
  - 重置密码（`POST /api/users/{id}/reset-password`）的 `mode`：`generate`（默认；长度不少于 `max(16, 密码最少长度)`，明文只在本次响应中返回）、`default`（使用默认初始密码，不回显）、`manual`（指定密码，不回显）。重置后撤销该账号全部会话与 API 令牌，下次登录须改密；审计记录 `mode`，不记录密码。
- **角色**（`/api/roles`，`access_control.go`）：
  - 平台管理员查看角色的有效权限、`capabilities`（权限中文说明）、`permission_count`、`permission_groups`、`grant_count` 和 `account_count`；`production_only`、`retired` 标明仅生产与已停用，自定义角色中不生效的管理权限列在 `ignored_permissions`。只有可委派权限可加入自定义角色。
  - 保存时至少选择 1 项权限，说明最多 500 字；编码与内置角色或已有角色重复时分别给出明确提示。
  - 审计 `role.create` / `role.update` 记录实际变化的字段，以及 `permissions_added` / `permissions_removed`。
- **授权**（`/api/bindings`，账号、角色与授权接口只对平台管理员开放）：
  - `POST` 支持 `subject_ids`（最多 100 个）× `scope_ids`（同一类型最多 50 个，合计最多 500 组）一次授予同一角色。已有同一授权的组合跳过，并在 `skipped` 中列出账号、对象与角色（`role`、`role_name`、`scope_type`）；任一账号已停用或不存在、任一对象不可授予时整批拒绝。只传单个账号与对象时，重复授权仍返回 `409`。
  - **一次授予多个角色（2026-12-03）**：`grants: [{role, scope_type, scope_id | scope_ids, limits?}]` 与共享的 `subject_ids`、`expires_at`、`note`、`preview` 一起提交，最多 20 个角色、账号 × 对象合计最多 500 组，同一事务内逐角色按同样规则校验与跳过、逐条审计；`grants` 不能与顶层 `role` / `scope_*` / `limits` 混用，同一角色、作用域类型与限定不能重复出现。
  - `preview: true` 完整执行一次授权（含锁、校验与重复判断）后回滚，返回将新增的条数与将跳过的组合，授权向导据此显示确认按钮。
  - `POST /api/bindings/batch`：`action` 为 `renew` 或 `revoke`，`ids` 最多 100 条，同一事务内逐条处理并逐条审计（`binding.update` / `binding.revoke`，`detail.batch=true`）。续期二选一：`days`（1–3650，从原到期时间起延长，已过期的从现在起算；长期有效的跳过）或 `expires_at`（`null` 表示改为长期有效）。平台管理员身份、已撤销的授权在 `skipped` 中说明原因。
  - `GET /api/bindings/candidates` 返回启用的账号、可授予的角色（含可用的授权范围类型、仅生产标记、权限与中文能力说明）以及项目、环境（含级别、生产标记与命名空间数）、命名空间（含集群与所属环境）三类目标。
  - `GET /api/account/access`（本人）与 `GET /api/users/{id}/access`（平台管理员）返回有效授权的权限概览：角色、范围、覆盖的命名空间数、能做什么、是否生效及原因，以及生产目标上仍缺少生产授权的操作（`production_blocked`）。
  - `PUT /api/bindings/{id}` 可修改角色（`role`）、授权对象（`scope_type` + `scope_id`）、限定范围（`limits`，`null` 或 `{}` 去掉限定）、有效期（空串或 `null` 表示长期，否则须晚于当前时间）与说明，省略的字段不变，账号不可改；`preview: true` 只返回将发生的变化。新角色、新对象与新限定按新增授权的规则校验（账号须启用），原授权按撤销的委派边界校验；只改有效期与说明时规则不变（已停用角色的授权仍可续期）；平台管理员身份仍只能在账号中维护。与该账号另一条有效授权相同时返回 `409`「该账号已有相同的授权」；与一条已撤销或已过期的授权相同时接管那一条（以修改后的有效期与说明恢复，保留原授权人与时间），被修改的授权撤销，响应返回保留下来的 `id` 与 `replaced_id`。审计 `binding.update` 记录 `changed_fields` 与可读的前后值（角色、授权范围、限定范围），接管时另记 `binding.revoke`。
  - 列表状态分为有效（7 天内到期的同时标记 `expiring`）、已过期、已停用，`summary` 给出各状态数量与生产授权数；`production=1` 只看生产授权（仅生产角色、含生产权限的角色或生产目标上的授权）。每行带授权人与授权时间、角色能力说明，环境范围显示覆盖的命名空间数，命名空间范围显示“集群 / 命名空间”。
- **审计**（`/api/audit`、`/api/audit/export`）：
  - 登录、退出与会话撤销单列为对象类型 `login`（“登录与会话”），可用 `exclude_object_type` 排除；`username` 精确匹配操作者，`actor` 仍为模糊匹配。关键字按字面匹配。
  - 登录失败记录尝试使用的用户名（`object_name`），账号不存在时也会记录。
  - 导出与列表共用同一组筛选条件，生成 `.xlsx`，最多 10,000 条（超出时提示缩小时间范围）。导出本身记一条 `audit.export` 审计。
- **回收站**（`/api/recycle`）：每类对象一次查询，权限判断按服务缓存命名空间，不再逐条读取。`view=batches` 每个回收批次返回一条（批次的起始对象，加 `batch_size` 与按类型统计的 `batch_types`）；`batch_id` 列出批次内全部对象，供整批恢复使用。

---

## 7. 镜像构建引擎

> 历史差异与仓库诊断见 `docs/构建业务与builder-v2对照.md`、`docs/镜像仓库与v2行为对照.md`、`docs/镜像仓库后台诊断.md`。

### 7.1 构建工作区与交互契约
- **双栏布局**：
  - 桌面为 `minmax(0, 6fr) minmax(0, 5fr)` 双栏：左侧「构建目标 → 构建配置 → 上传制品」，右侧为实时任务日志 `BuildJobPanel`；
  - 宽度 `<= 1100px` 时改为上下布局，提交栏吸顶；
  - 表单禁止回车误提交（`@submit.prevent`）。
- **同屏追踪**：
  - 上传成功后停留在构建页，通过 `?job=` 展示真实任务号。
  - 右侧每 `2s` 轮询状态与增量日志（详情页按阶段 `1s/3s/20s`），终态自动停止轮询。
  - 分开展示「正在取消」「任务错误」「轮询 / 操作告警」。
  - 构建成功且具备发布权限与 `digest` 时，提供「发布此镜像」快捷入口。
- **文案**：页面只展示目标仓库、组织、tag 与构建方式；不展示连接版本、“与本次同一版本”之类的内部提示（D-03、§11.1）。

### 7.2 ERP 标准 Java 配方与存量传统配方

> `POST /api/apps` 一律创建 `build_profile = "erp"` 的应用。`legacy` 应用只来自旧库或迁移数据，可以继续编辑，或通过 `/api/apps/{id}/build-migration` 预览后单向迁移到 ERP。

| 维度 | ERP（`build_profile = "erp"`） | 存量传统（`build_profile = "legacy"`） |
| --- | --- | --- |
| **构建环境** | 必选 `environment_id`（`/build-targets` 预取单环境目标） | 不绑定环境，按项目授权的仓库组织构建 |
| **上传制品** | 仅**单个非空 `.jar`**（重选或拖拽自动替换）；后端校验其为合法 ZIP、含常规文件 `META-INF/MANIFEST.MF`，并核对 SHA-256 | 多文件与 `.zip`（同名文件后者覆盖）；单个非 ZIP 文件可指定 `target_name`；`extract_zip` 开启时自动解压（支持 GBK 文件名，保留空目录，但须至少含 1 个普通文件） |
| **镜像内路径** | 固定 **`/app/cnnc-erp-app.jar`** | `app.target_dir`（默认 `/app`）+ `target_name` / 解压结构 |
| **Dockerfile** | 固定不可定制（无 `ENTRYPOINT`）：`FROM <基础镜像:版本号>` / `MAINTAINER FAN` / `WORKDIR /app` / `COPY --chown=nonroot:nonroot ["<jar>","cnnc-erp-app.jar"]` / `EXPOSE 8080` / `CMD ["-jar","/app/cnnc-erp-app.jar"]` | 支持自定义 `full_template` / `incremental_template` 与 `chown`；变量白名单为 `BASE_IMAGE / COPY_FILES / TARGET_DIR / NEW_TAG / TAG / PREV_TAG / IMAGE / APP_NAME`。**执行边界**：修改模板时，只有全局权限 `build.template.manage` 可以写入 `RUN` / `ADD` / `SHELL` / `ONBUILD` 与 `# syntax=` 等解析器指令，其他用户只能使用 `FROM / ARG / WORKDIR / COPY / ENV / LABEL / EXPOSE / USER / CMD / ENTRYPOINT / VOLUME / STOPSIGNAL / HEALTHCHECK / MAINTAINER` 与独立一行的 `{{COPY_FILES}}`（未改动的存量模板不影响其他字段保存）。`COPY --from=<镜像>`、`RUN --mount=…,from=<镜像>` 与 `FROM` 一样校验项目仓库授权（阶段名与数字阶段除外） |
| **基础镜像** | 环境的 `environments.erp_base_image`，FROM 按其版本号引用（环境配置为摘要时沿用摘要）。预览读取版本号当时的摘要并记录为 `root_base_digest`，增量构建的基线为上次成功构建的版本；执行 `docker build` 前再核对一次，版本号已指向其他镜像时任务失败并提示重新预览。基础仓与目标仓是同一资源、同一域名时复用目标连接，否则使用环境选择的最新可用拉取连接（已入队的任务保留凭据快照） | 编辑时允许 `base_image` 留空（仅当 `full_template` 非空且不含 `{{BASE_IMAGE}}`）；查架构时，未带 tag 且无 `@` 的镜像自动补 `:latest` |
| **目标架构** | 必填：`linux/arm64`（默认）或 `linux/amd64`；校验根镜像、基线与产物的架构 | 可选；基线为单架构时自动推导并校验 |
| **默认构建方式（2026-12-03）** | 全量构建（第 49 版迁移把已有应用的默认方式改为全量；构建时仍可改选累加）；「推送仓库与组织」只显示「仓库 / 组织」，不带「默认」「有此镜像」后缀，自动选组织的说明在下拉框下方 | 同样默认全量构建 |
| **增量基线** | 只复用同应用、同环境、同目标仓库、同架构、同 `root_base_digest` 且当前摘要一致的成功任务；根基线变化或 `layers >= max_layers`（默认 `100`，取值 `0–127`）时自动切换为 `full` | 叠加仓库既有标签；`layers >= max_layers` 时自动切换为 `full`；读取基线 `r.Info` 失败时附带告警，跳过层数检查继续累加 |
| **预览令牌** | 预览传入 `artifact` 时渲染 Dockerfile，并签发 `preview_token`（绑定环境、连接及其版本、摘要、基线与文件大小）；提交必须携带，否则返回 `409 BUILD_PLAN_CHANGED`。支持 `Idempotency-Key` | 预览返回 Dockerfile，参数未变时前端复用缓存；不要求令牌 |
| **推送 `:latest`** | 强制禁用（避免可变别名） | 由 `app.push_latest` 控制（且 `new_tag != "latest"`） |

**制品文件名安全边界**：
- `persistBuildUploads`（落盘）：禁止空名、超过 `255 B`、`.` / `..`、路径分隔符、重名，以及字符 `\ : \x00 \r \n \t \x1b "`；每个文件落盘前检查 `ctx.Err()`。
- `safeArtifactPath`（ZIP 内路径）：禁止空路径、绝对路径、`.` / `..` / 空段，以及 `\ : \x00 \r \n`。
- `ValidERPArtifactName`（ERP JAR）：`<= 255 B`、无首尾空白、`.jar` 后缀（不区分大小写）、满足 `safeArtifactPath`，且不含 `/"$*?[]`。

### 7.3 构建任务状态机、日志分块与异常核对

```mermaid
stateDiagram-v2
  [*] --> uploading: POST /api/builds 事务入库 (step=upload, fencing=1)
  uploading --> queued: 制品落盘完成 (step=queued)
  uploading --> failed: 落盘失败 / 租约过期
  uploading --> cancelled: 用户取消 (200 OK)

  queued --> running: buildWorker 领取 (step=build, fencing+1, 90s租约)
  queued --> cancelled: 用户取消 (200 OK)

  running --> success: 主标签验证 (+可选push_latest) 成功 (step=done)
  running --> unknown: step=push / push_latest 期间任意失败/超时/取消/租约过期
  running --> cancelled: 非推送阶段且 cancel_requested=TRUE
  running --> failed: 非推送阶段失败

  unknown --> success: POST /api/jobs/{id}/reconcile 确认为本任务产物
  unknown --> failed: reconcile 确认仓库 404 / 摘要无效 / 非本任务产物 / 平台不符
```

- **结果核对（`reconcile`）**：构建时给镜像写入 `swr-builder.job=<任务号>` 与 `swr-builder.job-marker`（以平台主密钥派生的 HMAC，外部推送无法伪造）。核对时要求：摘要有效、与任务已记录的摘要一致、两个标签都属于本任务（升级前入队的任务没有 `job-marker`，只核对任务号）、平台与任务目标平台一致（ERP 取任务平台，其余取入队时的应用快照）。任一不满足即置为 `failed`，`error` 写明“核对未通过：原因”，接口返回 `reason`。待核对任务的标签继续占用，新任务不能复用同一镜像标签。
- **`jobs.step` 阶段序列**：`upload` → `queued` → `build` → `login` → `build` → `push` →（可选 `push_latest`，进入时即落库主标签 `digest`）→ `done`。版本镜像推送并核对后，`push_latest` 阶段的失败或执行者离线都置为 `unknown`，由核对确认结果；写成功结果时若租约刚过期、任务已被回收为 `unknown`，持有同一 `fencing_token` 的执行者直接补记成功。
- **活跃状态集合**：构建任务为 `uploading` / `queued` / `running`，发布单为 `queued` / `applying` / `verifying`。列表筛选 `status=active` 与工作台计数共用同一集合（`activeJobStatuses` / `activeDeploymentStatuses`）。回收对象与删除连接时的在途判定另外包含 `unknown`（待核对的构建或发布，回收后就无法再核对），`pending_approval` 也计入发布在途。
- **取消（`POST /api/jobs/{id}/cancel`）**：
  - `uploading` / `queued`：立即置为 `cancelled`，返回 `200`；
  - `running`：置 `cancel_requested=TRUE`，触发内存取消与进程组 `SIGKILL`，返回 `200`；
  - 已 `cancelled`：幂等返回 `200`；
  - `success` / `failed` / `unknown`：返回 **`409 REVISION_CONFLICT`**。
- **增量日志**：
  - `GET /api/jobs/{id}/log` 与 `GET /api/deployments/{id}/log` 共用 `readLog`，返回 `{text, offset, size, has_more}`。
  - 单块上限 `256 KiB`，满块时从末尾回退到最后一个字符的起始字节（最多 3 字节），只有该字符不完整时才截断，中文密集日志与 4 字节字符都不会被切开。
  - Docker 日志每个任务落盘上限 `32 MiB`，单行上限 `1 MiB`；前端只保留尾部 `512 KiB`。

### 7.4 版本规划、并发防冲突与核心限额
- **并发版本规划**：
  - `reservedBuildTags` 汇总活跃任务占用的标签（不含 `unknown`）。传统模式调用 `PlanWithReserved`，ERP 模式调用 `ReadVersionSnapshot`，底层共用 `planRankedTags`。
  - 入队事务内再次 `LOCK TABLE jobs IN EXCLUSIVE MODE` 查重。发生竞态时返回 `409 BUILD_PLAN_CHANGED`；ERP 显式指定的 tag 撞重时返回 `409 REVISION_CONFLICT`。
- **版本策略**：
  - `latest_strategy`：`version`（按数字序 `VersionLess`；核心版本号相同时，带字母后缀的标签视为预发布或变体，排在正式版之前：`1.0.0-rc1 < 1.0.0`，纯数字后缀如构建号仍视为更新）或 `time`（按配置 `created` 倒序，并发 6 读取，只读取版本序最新的 200 个标签）；
  - `version_increment`：`carry`（逢十进位）或 `last`（末段递增）；
  - `tag_template`：支持 `{date}`（`YYYYMMDD`，按 `Asia/Shanghai` 计算，不受容器时区影响）与恰好一个 `{seq}`；
  - 传统增量构建在规划时把基线固定为 `仓库@摘要`（`base_tag` 仍用于显示与 `{{PREV_TAG}}`），入队后基线标签被改写也不会改变叠加的基础层；
  - 标签正则：`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`。
- **上传与幂等**：前端把 `app_id` 同时放在查询串，服务端在读取上传正文前完成应用级鉴权；超过 16 MiB 的上传分片落在 `<data_dir>/tmp`（未设置 `TMPDIR` 时），不占用 tmpfs。ERP 与传统构建都接受 `request_key`（8–128 位）：同一键与同一文件、参数的重试返回首个任务，不会再占用一个新版本号。
- **仓库凭据缓存**：仓库对已缓存的令牌或 Basic 凭据返回 `401` 时立即作废该缓存再重新换取，令牌被撤销或密钥轮换后无需重启服务。日志脱敏始终覆盖口令与 `base64(用户名:口令)`；用户名只脱敏 SWR 形式 `区域@AK` 的 AK 部分，或长度不少于 8 位的用户名，避免把 `arm64` 等常见词从日志中抹掉。
- **文件保留（`build.log_retention_days`，默认 `180`，`0` 表示不清理）**：`buildWorker` 每 10 分钟删除结束时间超过保留期的构建目录（成功、失败、取消；待核对的保留）与发布日志，并清理崩溃遗留的上传分片。任务与发布记录本身保留。
- **本地镜像清理（`build.cleanup_local_images`，默认 `true`）**：
  - 失败、取消或全量成功时执行 `docker image rm <job.image>`；
  - 增量成功时清理旧基线 `job.base_image`，保留新镜像作为下次累加的缓存；
  - 开启 `push_latest` 时一并移除 `:latest`。
- **默认限额**：

| 项 | 默认值与范围 |
| --- | --- |
| `max_concurrent` | `2`（热更新 `1–20`） |
| `max_upload_mb` | `1024`（热更新 `1–102400`）；Multipart 上限再加 `1 MiB`；XHR 上传超时 `30m` |
| `max_extract_mb` | `4096`；ZIP 最多 `10,000` 个条目 |
| `timeout_seconds` | `3600` |
| `registry.timeout` | `30s`；标签分页 `n=1000`（失败时回退默认分页，最多 `1000` 页）；Manifest 上限 `8 MiB`；Blob 信息 256 项 LRU 缓存 |

---

## 8. 服务发布、回滚、接管与运行时观测

### 8.1 服务模式
- **托管服务（`managed`）**：由工作负载模板、环境配置、资源与证书绑定、服务规格共同渲染 7 类 K8s 对象：`ConfigMap`、`Secret`、`Service`、`Deployment`、`DaemonSet`、`Ingress`、`HorizontalPodAutoscaler`。工作负载模板还可以声明 `ServiceAccount`、`NetworkPolicy`、`PodDisruptionBudget`，共 10 类；`workloadAPIs` 与 `ObjectPath` 必须一一对应（`TestEveryTemplateKindHasAnAPIPath`）。模板节点可用 `$when`（布尔值、`参数名` 或 `!参数名`）按参数省略，`x-swr-role` 可显式指定对象角色。
- **镜像纳管（`image_only`）**：
  - 登记已有工作负载与目标容器；
  - 发布时以 **Strategic Merge Patch**（`application/strategic-merge-patch+json`）只更新目标容器的镜像；重启时同步更新 `swr-builder/deployment-id` 注解；
  - 遇到 `409 Conflict` 时重读 `resourceVersion` 并重试一次；
  - 识别结果的使用方式见 §3.5 与 D-09。
- **整套接管**：流程见 §3.5。接管后服务转为 `managed` 并标记 `spec.native_origin: true`。
- **CCE 在线核验**。Schema 37 将旧台账单元转为待核验，保留单元、应用、资源绑定和历史修订。线上确认工作负载及容器后才允许镜像发布，托管需要另行接管。

### 8.2 清单渲染、下发顺序与 Kubernetes 写入契约
- **下发顺序（`orderReleaseObjects`）**：
  - Rank 0：`ConfigMap` / `Secret` / `ServiceAccount`（Pod 引用的服务账号须先存在）；
  - Rank 1：`Service`；
  - Rank 2：`Deployment` / `DaemonSet`；
  - Rank 3：`Ingress` / `HPA` / `NetworkPolicy` / `PodDisruptionBudget`。
  - 新工作负载显式设置 `spec.replicas` 且需要移除旧 HPA 时，先删除旧 HPA 再下发工作负载。其余废弃的受管对象等工作负载就绪后，按 `UID` + `resourceVersion` 前置条件删除。
- **共享文件对象防碰撞**：作用域高于服务的 `ConfigMap` / `Secret`（服务独享的 `properties` 除外）省略 `swr-builder/service` 标签，写入 `swr-builder/shared: "true"`；工作负载模板（含 ERP 模板 v2/v3 的 `base: files`）沿用同一标签规则。`ValidateApplyTarget` 校验该对象不被其他服务独占、且没有外部 `ownerReferences` 后才放行更新；旧版本曾给共享对象误写服务标签，线上同为平台共享对象时允许纠正。
- **渲染规则**：
  - `LoadBalancer` Service 不论 `ingress.enabled` 是否开启，都装填环境或服务绑定的 `profile["ingress_entry"]`；规格未手写时，由 `delivery.Render()` 自动附加 `kubernetes.io/elb.class` / `kubernetes.io/elb.id` 注解。
  - `DaemonSet`：在 `NormalizeSpec` 阶段拒绝显式 `replicas` 或 `hpa.enabled`；渲染时剔除 `podAntiAffinity`、`topologySpreadConstraints` 与继承的默认副本数，改为 `updateStrategy: RollingUpdate`。
  - `node_pool_label` 默认为 `cce.cloud.com/cce-nodepool`；`node_pool` 与键名都非空时才写入 `nodeSelector`。
  - **调度规则**：实例反亲和默认是“尽量分散”（`preferredDuringScheduling`，权重 100），可用区分散默认 `whenUnsatisfiable: ScheduleAnyway`。“必须分散”需在命名空间档案中显式选择（`anti_affinity_mode` / `zone_spread_mode` 为 `required`）；选择必须反亲和时滚动策略改为 `maxSurge: 0`、`maxUnavailable: 1`，先停一个旧实例再起新实例，避免节点数等于副本数时滚动死锁（单副本会短暂中断）。集群现状快照同时记录现网规则是必须还是尽量（`anti_affinity_mode`、`topology_spread_mode`），铺底按此填入。
  - Service 端口保留协议（`TCP` / `UDP` / `SCTP`）与 `node_port`；整套接管时原样带入，平台修改 `target_port` 不会让 NodePort 重新随机分配。
  - Ingress 域名模板支持展开 `{base}` 与 `{namespace}`，并在规格校验前执行 `host_suffixes` 白名单校验（按域名标签边界匹配，忽略大小写与末尾的点：`example.com` 允许 `api.example.com`，不允许 `evilexample.com`）；空白 `host` 与空值注解省略。
- **两种布局（`spec.layout`，`.13` 起）**：
  - 纳管（`image_only`）与待核验单元沿用现网二开形态，平台只更新镜像，不渲染其他对象。
  - 在环境中新建的托管单元写入 `layout: standard`，按标准部署包（1.6.4 k8s 包，即 `pkg/image|global|secret/k8s` 的 `values.mustache` 与模板）渲染。未带标记的托管单元（此前创建的单元、命名空间档案服务、整套接管单元）沿用原渲染，输出不变。布局创建后不可更换：`PUT /api/services/{id}` 未提交时沿用原布局，显式更换返回 400。
  - **标准布局的对象**（单元名 D、命名空间 N）：`D-configmap`（标准部署包的运行变量，来源与默认值同 `values.mustache`；`JAVA_OPTS` 由默认、APM、cacerts、国密、MQ 与附加参数组成；`hae.config.enabled=false`）；`D-production-config`（`application.properties` 为 `spring.profiles.include=iac,global,custom`，单元有私有属性时追加 `secret`；`application-global.properties` 仅含制品引用的配置参数，不含镜像包计算的运行值；始终附带 `log4j2-std.xml`，内容取 `log4j2.content` 或平台默认，`image.log4j2.mount.enabled` 只作用于旧布局单元）；`D-properties`（制品原文）；`D-certs-secret`（证书逐个以 subPath 挂载到 `/opt/security/rootkeys`）；Deployment `D`、Service `D`、Ingress `D-ingress`、HPA `D-hpa`。各名称可由 `naming.*` 调整（新增 `naming.hpa`、`naming.production`、`naming.certs`）。
  - **工作负载**：标签 `app`、`hisappid`；滚动更新 25% / 25%；Prometheus 注解；终止宽限 180 秒；容器名为 D，`Always`，`stdin` / `tty`；`ADS_GRAY=pro` 写在容器环境变量上；探针端口 9080（启动 6s×`image.deploy.startupProbe.failureThreshold`、就绪 15s×3、存活 30s×3，超时 5s、成功 1 次）；资源取 `image.deploy.*`（默认请求 1000m / 2Gi、上限 2000m / 4Gi）；preStop 为 `/bin/bash -c sleep N`（`image.deploy.lifecycle.sleep`，默认 30）；必须的节点反亲和（`matchExpressions`）与可用区分散 `DoNotSchedule`，档案可改为“尽量”或关闭；配置了节点池时附加 `nodeSelector`（平台补充，标准部署包中没有）；每个配置对象一个卷（`production-deploy-v`、`app-configmap`、`certs-secret`），按文件 subPath 挂载，不设 `readOnly`；日志卷 `ekslog`（`/data01/log/ekslog`）挂载 `/applog`，子目录 `$(his_app_id)/$(docker_env)/erp/$(POD_NAMESPACE)/$(pcloud_subapp_name)/$(POD_NAME)`。HPA 启用时省略 `spec.replicas`。
  - **TLS_ENABLE**：决定探针协议（显式 `probe.scheme` 优先，空值即跟随）、Service 是否追加 https 8443（http 8003 始终存在，类型 NodePort）、ELB 监听端口（ELB 未指定端口时有 TLS 为 443、无 TLS 为 80）、证书注解与 `SERVER_SCHEMA`。Ingress 类为 `cce`，域名 `D.N`，需要 ELB，缺少时单元就绪检查提示绑定；`listener-master-ingress` 与 `url-match-mode` 只在 ELB 上设置了才渲染。
  - **与参考平台的有意差异**：参考平台把敏感值经华为 ACC 编码放进 `D-configcenter`，并挂载 `1.key` / `2.key` 根密钥；平台不实现该私有编码，单元使用的敏感变量进入 `D-secrets`（envFrom），制品私有属性进入 `D-secret-properties`。拉取凭据沿用平台的 `default-secret`（参考平台为 `pull-image-secret`）。
  - **档案与策略**：环境命名空间的初始档案取标准布局档案；旧档案中仍为旧默认值的项，在标准布局单元渲染时按标准布局取值。命名空间策略未作规定时，标准布局单元允许 NodePort、Ingress 与 HPA。Schema 43 把公共库中未改过的部署参数默认值改为标准布局取值（`probe.port` 9080、`service.type` NodePort、端口 8003、`ingress.enabled`、`image.pull_policy` Always、终止宽限 180、日志目录等）；部署参数的公共值只在被改过（版本大于 1）后才作用于单元，已有单元不受影响。
- **工作负载模板（`20261202.7` 起）**：
  - 平台只保留内置「标准工作负载」（标准部署包的工作负载结构，`builtin_key='standard'`）与手动新建的模板。「新建模板」复制所选模板（默认标准工作负载）的最新发布为草稿，保存并发布后即可选用；每行可「复制为新模板」。
  - 环境默认模板、应用部署模板与部署单元都引用模板本身：存储的版本号只用来定位模板，渲染时取该模板的最新发布（`renderedVersion`），模板发布即对所有引用生效，下次发布时下发。选择任何一个发布都记为该模板的当前发布；模板库的「发布历史」只读查看。
  - 已下线的「ERP标准工作负载」不再出现在模板库与选择器中：引用其第 2 版及以后的环境、应用和单元改按标准工作负载渲染；其第 1 版是模板出现之前的「原有布局」（不叠加模板对象），引用它的单元保持原样，可在「模板与参数」中改选模板。
  - 单元的「模板与参数」打开即带出当前模板与参数，同一对话框可只调参数或改选模板，预览后应用（生成新修订，预览令牌校验预览后未变化）。
- **SSA 与 HPA 副本权移交**：
  - 托管对象使用 `PATCH ?fieldManager=swr-builder&force=true`（`application/apply-patch+yaml`），并带上线上 `resourceVersion` 作为前置条件。返回 `409` 时重读线上对象、重新执行 `ValidateApplyTarget` 后重试，最多 3 次；重试时对象 `UID` 变化（期间被删除重建）即停止并报错；Dry-run 不重试。
  - 启用 HPA 时，期望的 Deployment 省略 `spec.replicas`。若线上 `managedFields` 显示 `swr-builder` 持有 `f:spec.f:replicas`，先以 `fieldManager=swr-builder-handover` 保持当前副本数完成移交，重读 `resourceVersion` 后再执行主 SSA，避免意外缩容。
- **服务端 Dry-run**：
  - `POST /api/services/{id}/render`（`dry_run: true`）返回 `validated: false` 时，前端以错误告警展示 `message` 与逐项 `diagnostics`。
  - 发布弹窗通过 `GET /api/services/{id}/release-target?validate=true` 获取预检诊断与固定的 `preview_token`。

### 8.3 发布状态机、审批治理与调度对账

```mermaid
stateDiagram-v2
  [*] --> pending_approval: 需审批 / 强制移除对象审批 (phase=planned)
  [*] --> queued: 免审批 (phase=planned)

  pending_approval --> queued: POST /approve 达有效审批人数
  pending_approval --> rejected: POST /reject (必填原因)
  pending_approval --> cancelled: 用户撤销 或 24h 超期自动取消（自最近一次待审批起）
  pending_approval --> unknown: 24h 超期且已有对象下发

  queued --> applying: deploymentWorker 领取 (max=6, 90s租约)
  queued --> cancelled: 撤销 或 关闭全局发布开关 (无需核对)
  queued --> unknown: 关闭全局发布开关 (已处recovering)

  applying --> verifying: 全部对象写入或观察no_change (phase=rollout)
  applying --> pending_approval: 执行前复核审批失效退回
  applying --> cancelled: 首次写入前撤销或停用发布开关
  applying --> failed: 首次写入前策略/摘要/校验失败
  applying --> unknown: 已有写入后任意失败 / 恢复后再次租约过期
  applying --> queued: 租约过期，自动恢复一次 (phase=recovering)

  verifying --> success: RolloutReady + 清理旧对象 + 事务提交 (phase=complete)
  verifying --> failed: no_change 二次核对失败
  verifying --> unknown: 就绪超时 / RolloutFailure / UID或deployment-id漂移 / 状态不可读 / 恢复后再次租约过期
  verifying --> queued: 租约过期，自动恢复一次 (phase=recovering)
  verifying --> failed: POST /abort-rollout 人工中止 (phase=aborted)

  unknown --> queued: POST /api/deployments/{id}/resume (phase=recovering)
  unknown --> failed: POST /api/deployments/{id}/resolve 人工核对结论 (phase=reconciled)
```

- **发布类型（`kind`）**：
  - `deploy`：常规发布；
  - `rollback`：读取历史成功快照，需要 `rollback-preview` 令牌；
  - `restart`：在当前生效清单上注入新的 `deployment-id`；
  - `adopt`：整套接管；
  - `config`：由配置发布批次内部派发。
- **审批规则（`delivery.RequiredApprovals`）**：
  - `dev` / `test`：默认 `require_approval=true`，需要 1 人审批；关闭 `require_approval` 且没有 `require_admin_approval` 时可以为 0 人。
  - 历史 `staging` 和生产 `prod` 至少需要 `max(1, min_approvals)` 人。生产审批与拒绝需要目标命名空间的生产审批授权。当前策略或提交快照显式要求平台管理员时，批准操作另需平台管理员身份。
  - 托管服务需要移除废弃的受管对象（非 HPA 对象，或模板版本 `> 1` 时的 HPA）时，强制进入 `pending_approval`。
  - 所需人数取「当前命名空间策略 / 级别」与「发布单策略快照」中的较大值。
  - **仅工作时间审批（2026-12-03，`approval_hours`）**：非生产命名空间的策略可带工作时间 `{days, start, end, tz}`（星期 1–7；时区缺省 `Asia/Shanghai`；与发布窗口含义相同：开始等于结束为所列日期全天，开始晚于结束跨越午夜）。只有在工作时间内提交的发布需要审批；工作时间外（例如周末、工作日 08:30 前与 17:30 后）提交的发布不需要审批，人数与平台管理员确认都免除（`delivery.ApprovalWaived` / `RequiredApprovalsAt`），直接排队，策略快照记 `approval_waived`，发布详情显示「免审批时段提交」。按发布单的提交时间（`created_at`）判断，执行前复核与详情的所需人数也按提交时间计算：提交时需要审批的，执行前复核退回或重新进入待审批时仍然需要；提交时免审批的，稍后执行（工作时间已开始）也不会被退回待审批；提交后收紧策略（去掉工作时间）的，执行前复核按新策略要求审批。生产（`prod`，或命名空间所属环境为生产）与历史 `staging` 全时段审批：工作时间对其不起作用，保存带工作时间的生产命名空间策略返回「生产命名空间始终需要审批，不能设置免审批时段」。发布要删除旧对象而强制审批时，快照去掉工作时间，工作时间外同样要审批。不识别法定节假日与调休。
  - 发起人不得自批，同一人不能重复审批，拒绝必须填写原因。
  - **设置入口（2026-12-03）**：环境第 4 步「发布」新增「发布审批」页签（`EnvironmentApprovalPolicies.vue`），逐个命名空间维护审批要求（「始终审批」「仅工作时间审批」「无需审批」；仅工作时间审批时勾选工作日并选择起止时间，半小时一档，默认周一至周五 08:30–17:30，「发布要求」列写明例如「周一至周五 08:30–17:30 提交需 1 人审批；其他时间（含周末）提交直接发布」）、最少审批人数、需要平台管理员确认与就绪超时，可多处修改后一起保存（只改这些键，策略的其他键保留；需要命名空间的 `cluster.manage`，否则只读）；生产命名空间显示提示并固定为「始终审批」。交付概览的发布步骤链接到它（「发布审批 · n / m 个命名空间需审批（k 个仅工作时间）」）；命名空间部署档案的「发布策略」页签显示当前的工作时间并链接回此页。只改命名空间自身设置（名称、集群、环境与级别不变）的 `PUT /api/namespaces/{id}` 不再要求集群连接可用，集群在发布时才检查。
  - `validApprovalsWith` 在提交审批时、Worker 执行前、写入前分别复核审批人的实时资格：`enabled=TRUE`、`must_change_password=FALSE`、`deleted_at IS NULL`、具备 `deploy.approve`，必要时还需 `platform.admin`。
  - `pending_approval` 自最近一次进入待审批（提交或执行前复核退回，`approval_requested_at`）起 24 小时未处理时自动结束：未下发过对象的取消，已下发过对象的转为 `unknown` 待核对；每次都写发布日志并审计 `deployment.expire`。已下发过对象的发布在审批失效时同样转为 `unknown`，不退回待审批。
- **Skip Write 与恢复对账**：
  - **Skip Write（`no_change`）**：`observeImageRelease` / `projectReleaseObject` 执行服务端 Dry-run，把 `live` 与 `admitted` 剥离易变字段（`status` / `resourceVersion` / `generation` / `managedFields` / `creationTimestamp`）后比对归一化 SHA-256。所有对象都一致才跳过写入，并记录只读核对回执。
  - **核对结论（`unknown` → `resolve`）**：发起人（具备对应发布权限）或平台管理员在集群中核对后，填写 1–2000 字结论，把发布标记为 `failed`（`error` 为“人工核对：结论”，审计 `deployment.resolve`）。仍持有执行租约时返回 `409`。不推进当前生效发布与目标基线，服务随即可以回滚或重新发布；配置批次按失败明细继续。服务已移入回收站时只能核对，不能恢复执行。
  - **中止滚动验证（`verifying` → `abort-rollout`）**：遇到镜像拉取失败、反复崩溃等情况，不必等待 `rollout_timeout`（默认 600s）。平台管理员或命名空间 `service.operate` 可调用 `POST /api/deployments/{id}/abort-rollout`（原因不超过 500 字）：发布单置为 `failed`、`release_phase='aborted'`，清除租约并立即取消本机执行上下文；在其他副本上的执行会在下一次租约校验时退出。当前生效发布不变，服务随即可以回滚或重新发布。审计动作为 `deployment.abort_rollout`，详情接口返回 `can_abort_rollout`。
  - **滚动诊断**：`verifying` 期间每 12 秒汇总一次 Pod 的等待原因（`ContainerCreating` / `PodInitializing` 除外）、非零退出与调度失败，最多 4 条，消息按字符截断到 160 字；内容变化时写入发布日志。就绪失败与超时的错误信息附带最近一次诊断。
  - **恢复对账（`unknown` → `resume`）**：`releaseStepJournal.reconcileApply` 复用已确认写入（`applied`）的步骤；写入中断、不确定是否落地的步骤一律重放（服务端 Apply 幂等，读回只能证明期望字段存在，看不出本次删除的键或列表项是否已删除）。整套接管的写入固定了线上版本、不能重放，仍按读回比对复用。比对只对资源量字段（容器 `requests` / `limits`、HPA `averageValue`、存储容量）按数值等值（`1000m == 1`、`1024Mi == 1Gi`），其他字符串精确比较；可按 `name` / `mountPath` / `containerPort` / `port` 主键乱序比对。
  - **执行租约**：每 20 秒续期 90 秒租约；单次数据库错误不中断发布，持续 60 秒无法续期才停止执行。租约过期（进程重启或与数据库失联）的发布自动重新排队一次（`release_phase='recovering'`，`lease_recoveries` 加 1，写发布日志），由下一个执行者先核对已写入的步骤并复核审批再继续；再次过期、属于配置批次或单元已在回收站时转为 `unknown`。
  - **就绪轮询**：每次读取写入滚动进度摘要（期望 / 已更新 / 就绪 / 可用），读取失败也记日志；`401` / `403` 立即转为 `unknown`（凭据失效或缺读取权限），连续 3 次 `404` 视为工作负载被删除。`DaemonSet` 没有可调度节点时立即失败，不再等到超时；超时信息附最近一次状态与诊断。
  - **改名后的旧目标**：工作负载改名或换类型（例如命名规则变化）后，发布把同一单元在同一集群、同一命名空间的旧工作负载及其独占对象并入删除计划并强制审批，成功后清除旧目标指针；旧目标在其他集群时不处理。
  - **删除确认**：删除旧对象后最多等待 30 秒；带 finalizer 的对象（CCE ELB Ingress、LoadBalancer Service）已被受理删除（有 `deletionTimestamp`、`UID` 不变）超过 10 秒即视为已提交删除并记日志，不再把发布拖成 `unknown`。清理前的引用检查分页列出（每页 500，超过 5 万个对象报错），同一阶段共用列表结果。
- **命名空间策略校验**：保存命名空间时校验策略：就绪超时 60–3300 秒（留出 1 小时发布上下文中预检与清理的时间）、最少审批人数 1–5、最大副本数 1–1000、开关为布尔值、发布窗口时区可加载且时间为 `HH:MM`、星期为 1–7 且至少一天、工作时间（`approval_hours`）为对象且时间为 `HH:MM`、星期为 1–7 且至少一天、时区（可省略）可加载、冻结截止为 RFC3339、Service 类型限 `ClusterIP` / `NodePort` / `LoadBalancer`。执行时就绪超时取发布单提交时的策略快照，并截断到上述范围。
- **发布窗口与不可逆保护**：
  - 冻结期与发布窗口（`freeze` / `deploy_windows`）在 Dry-run、HPA 预删与每个对象 `Apply` 前都要检查。开始与结束时间相同的窗口表示所列日期全天可发布；结束早于开始的窗口跨越午夜。工作负载就绪后清理废弃对象属于已批准发布的收尾，只校验租约与 fencing，窗口在此期间关闭不会把健康的发布变成 `unknown`。
  - `allowed_registry_orgs` 与固定的镜像摘要在写入前复核（`restart` 跳过组织复核）。
  - 进入 3 秒一次的就绪轮询（`verifying`）后改用 `leaseGuard()`，只校验租约、fencing 与活跃状态，避免因跨越发布窗口而中断已下发的 rollout。
  - 轮询中发现工作负载 `UID` 变更、`deployment-id` 被覆盖、就绪失败或超时：只要已经写入过集群，一律收敛为 **`unknown`**，不置为 `failed`。
  - 在途撤销由 `Server.cancelDeploy` 立即取消上下文并追加日志。
- **配置废弃门禁**：渲染时按环境的废弃规则检查有效配置中的键（§10.8）。已过截止时间的键阻断发布（`409`）；未到期的规则按键名排序写入发布计划的 `config_warnings`（参与预览令牌），并在发布预览中提示。

### 8.4 运行时观测
- **运行态接口**：`GET /api/services/{id}/runtime` 返回 `deployment`、`namespace`、`pods`、`events`（工作负载事件与 Pod 事件合并在同一数组）、`services`、`ingresses`、`access_points`，以及可选的 `*_error` 分项错误。Pod 事件按 Pod 名查询（不超过 20 个 Pod，并发 4），更多时改为一次命名空间查询并限 500 条；接管核验列 ReplicaSet 与 Pod 时按工作负载选择器过滤，再按 `ownerReferences` 确认归属。
- **展示**：`ServiceRuntime.vue` 展示健康指标、访问入口、Pod 列表（含容器退出 / 等待原因）与事件流。Deployment 省略 `spec.replicas` 时按默认副本数 1 解释。
- **发布历史**：标注 `active_deployment_id` 为「当前生效」，并禁止对其执行回滚。
- **线上配置**：平台管理员可通过 `GET /api/services/{id}/live-config` 查看线上配置。普通账号的运行状态接口按命名空间授权返回工作负载状态、Pod 状态和事件。
  - Secret 只返回键名。
  - ConfigMap 正文只对该命名空间或项目具备 `secret.view` 的用户返回，其他用户只看键名，响应中 `configmap_data_hidden=true`。
  - 返回的正文按键名规则脱敏，并统一遮蔽 `scheme://user:pass@` 形式的内嵌口令。
- **线上漂移**：`GET /api/services/{id}/live-drift`（平台管理员）用当前修订与最近镜像重新渲染期望对象，再与集群逐项比对：对象缺失、副本数、容器缺失与镜像、资源配额（只比较声明的 limits / requests，按数量语义等值，`0.5` 与 `500m`、K8s 由 limits 补全的 requests 都不算漂移）、ConfigMap 键（缺失 / 已被修改 / 集群多出）、Secret 键（只比较是否存在，不读取值）、HPA 副本范围。仅镜像纳管的服务直接返回提示，不做比对。

---

## 9. 华为云 Stack CCE 25.3.0-HCS 集成

> 所有云管面与数据面协议均依据《云容器引擎（CCE）25.3.0-HCS API 参考》核验。

### 9.1 集群档案与 APIGW 签名

| 接入形态 | `provider` | `access_mode` | `auth_type` | 目标地址（`server`） |
| --- | --- | --- | --- | --- |
| 通用 Kubeconfig | `generic` | `kubeconfig` | `sa_token` / `client_cert` | Kubeconfig 中的 `cluster.server` |
| CCE API 网关 | `cce` | `gateway` | `cce_ak_sk` | `https://{lowercase(cluster_id)}.{cce_endpoint}` |
| CCE 私网证书直连 | `cce` | `direct` | `cce_cert` | `/openapi` 或 `status.endpoints[Internal]` 私网地址 |

- **签名与 Region**（`signCCERequest` / `signCCERequestV11`）：
  - 集群连接支持 `cce_region`（可从 `https://cce.<region>.<domain>` 自动推断，也可手工填写）、可选的 `cce_domain_id`（`X-Domain-Id`）与 `cce_auth_algorithm`（`auto` / `sdk` / `v11`）。
  - 云管面 `CCEClient.call()` 与数据面 `Gateway()` 都强制注入 `X-Project-Id`（以及非空的 `X-Domain-Id`），并把它们纳入字典序 `SignedHeaders`；查询参数用保留 `+` 号的 `parseRawQueryPreservingPlus` 规范化。
  - `sdk` 为标准 `SDK-HMAC-SHA256`。`v11` 为 `V11-HMAC-SHA256`：用 HKDF-SHA256 派生 32 字节区域密钥，作用域为 `<YYYYMMDD>/<region>/cce`。
  - `auto` 先尝试 `SDK-HMAC-SHA256`；收到 `401` / `403` 且 Region 有效时回退到 `V11`，并记住协商结果。网关数据面同样在 `401` / `403` 时以 `V11` 重新签名并重试一次。连接测试把协商结果写入 `clusters.cce_negotiated_auth`，之后新建的客户端直接使用 `V11`。
- **网关数据面**：`clusterID` 转为小写后拼接成子域名，`X-Project-Id` 参与签名，满足 HCS 多项目 API Gateway 的路由要求。
- **连接默认最新生效**（D-03）：仓库与集群连接保存后立即全局生效，页面不展示版本号与漂移提示。已入队的构建、已创建的发布（`deployment_cluster_snapshots`）与环境准备任务保留凭据快照。

### 9.2 CCE API 映射

| 能力 | 平面 | 方法与路径 | 关键规则 |
| --- | --- | --- | --- |
| 集群发现 | 云管面 | `GET /api/v3/projects/{project_id}/clusters` | 解析 `uid` / `name` / `alias` / `version` / `phase` / `reason` / `status.endpoints[]`（区分 `Internal` / `External` / `ExternalOTC`）。保存集群与连接测试都阻断 `Deleting` / `Error` / `Unavailable` / `Hibernation` |
| 单集群详情 | 云管面 | `GET /api/v3/projects/{project_id}/clusters/{cluster_id}` | `PrivateServer` 回退读取 `status.endpoints[Internal].url` |
| 私网接入地址 | 云管面 | `GET /api/v3/projects/{project_id}/clusters/{cluster_id}/openapi` | 优先读 `status.privateEndpoint`；为空或返回 `404` / `405` 时回退到单集群详情 |
| 签发客户端证书 | 云管面 | `POST /api/v3/projects/{project_id}/clusters/{cluster_id}/clustercert` | `{"duration": days}`（`1–1827`，或 `-1` 表示最长 5 年，默认 `30`）；校验 `client_cert`、CA、私网地址匹配，以及 `NotBefore` ±5 分钟的时钟偏移 |
| K8s 数据面 | 数据面 | `/version`、`/api/v1`、`/apis/...` | 经网关（AK/SK + `X-Project-Id`）或直连（mTLS）调用标准 REST / SSA / SMP / Delete。CCE 预检使用 `fieldValidation=Warn`，通用集群使用 `Strict`。`/version` 返回 404 / 405 / 501 时回退到 `/api/v1` |
| 命名空间权限预检 | 数据面 | `GET /api/v1/namespaces/{ns}` + `selfsubjectaccessreviews` | 基础发布权限 `Deployment` / `Service` / `ConfigMap` / `Secret` × `get` / `create` / `patch` 决定结果；清理与扩展对象的权限（上述对象的 `delete` 与 `list`，`Ingress`、`HPA`、`DaemonSet` 的读写，`Pod` / `ReplicaSet` 的 `list`）一并预检，缺少时只作提醒、不判失败。并发度 4 |
| 现状采集 | 云管面 + 数据面 | `POST /api/clusters/{id}/snapshot`（`cluster.manage`）、`GET /api/namespaces/{id}/snapshot`（`namespace.view`） | 采集 CCE 元数据与业务命名空间内的工作负载、Service、Ingress、HPA、PVC、ConfigMap、Secret（只取键名），与平台台账对账（`managed` / `image_only` / `unmanaged`，并附应用中文名称），输出脱敏快照 `swr-cce-snapshot-v1`，并提炼镜像组织、ELB/TLS、共享配置、根密钥 Secret 键与中间件端点等洞察。ConfigMap 正文只在调用者具备 `secret.view` 时包含。分析示例见 `docs/CCE现状快照分析-20261127.md` |

### 9.3 证书生命周期、轮换与连接池
- **证书缓存（`cceCertificateCache`，上限 256 项）**：剩余有效期 `<= 1h` 时经 `singleflight`（15s 超时）续签；续签失败而旧证书尚未过期时，进入 60 秒 `failUntil` 冷却。
- **双 CA 零停机轮换（`SameTrustAs`）**：服务器地址必须一致；CA 池相等，或 PEM 证书 SHA-256 指纹有交集，即可放行。新旧 CA 并存的包可以通过，与原 CA 无关的替换会被拒绝。
- **续签证书回写**：直连模式续签得到的新客户端证书加密后回写集群凭据（同一集群取咨询锁 `cce:cert`，按旧密文比较后更新）。缓存按集群身份（云端点、项目、集群、API Server 地址）而不是凭据密文索引，历次发布固定的集群快照共用同一份续签证书；实例重启后先取集群记录中仍有效的已续签证书（同一 CA），不必向 CCE 重新签发。
- **数据面证书校验**：`k8s_skip_tls_verify` 单独控制直连数据面是否跳过证书校验；未设置时沿用云管面的 `insecure_skip_tls_verify`。
- **临期预警**：`publicCluster` 透出续签后的 `credential_expires_at`（自动续签时另带 `credential_renewed`）。剩余 `<= 7 天` 时前端提示「凭据即将到期」，过期后标红。
- **连接池与草稿**：
  - `kubeClientCache`（24 项 LRU）只在淘汰时调用 `CloseIdleConnections()`；临时 `CCEClient` 用完后 `defer` 关闭空闲连接。
  - 环境槽位、环境准备、命名空间发现与发布选集群都限定 `enabled=TRUE AND status<>'draft'`。手动「测试连接」阻断 `draft`，但允许测试已停用的集群。

### 9.4 Kubeconfig 加固与错误脱敏
- **Kubeconfig**：`hasNonEmptyKubeValue` 忽略空字符串、空对象形式的禁用字段（如空的 `exec` / `auth-provider`）；透传 `tls-server-name`；Base64 解码前剥离空白。
- **CCE Ingress 扩展字段**：`HTTPIngressPath.property`（`ingress.beta.kubernetes.io/url-match-mode`）触发的 `unknown/duplicate field` 警告降级为 `API_WARNING`。随后由 `cceIngressDiagnostics` 核对服务端回显：未保留该扩展时报 `FIELD_REJECTED`。
- **分层错误脱敏**：绝不向前端回传上游原始正文或凭据。

| 作用域与解析器 | 白名单代码 | 中文提示 |
| --- | --- | --- |
| CCE 云管面（`CCEClient.call` → `cceErrorHint`） | `APIGW.0301` | AK/SK 签名校验失败，请核对 AK/SK、时钟偏差与 Endpoint |
| 同上 | `APIGW.0302` / `0303` / `0305` | IAM 认证或权限不足，请检查项目 ID 与访问密钥权限 |
| 同上 | `APIGW.0308` | 触发 API 网关流控，请稍后重试 |
| 同上 | `CCE.01400001` | 请求参数格式无效，请检查项目 ID、集群 ID 与证书有效期 |
| 同上 | `CCE.01400003` / `CCE.01403001` | 鉴权失败，请核对 Region、签名算法、`X-Project-Id` 及 CCE 权限 |
| 同上 | `CCE.01401001` | CCE 身份认证失败，请核对 AK/SK、服务器时间、Region 与签名算法 |
| 同上 | `CCE.01400005` / `CCE.01404001` | 目标 CCE 集群或项目不存在 |
| K8s 数据面（`KubeClient.do` → `knownKubeReasons`） | `Unauthorized` / `Forbidden` / `NotFound` / `AlreadyExists` / `Conflict` / `Invalid` / `UnprocessableEntity` / `Timeout` / `TooManyRequests` / `ServiceUnavailable` | 对应的中文原因；Dry-run 另按 7 项 `knownCause` 输出结构化诊断 |

- **服务端日志**：用 `slog.Warn` 记录状态码与 `error_code`（剥离 `errorMessage`），客户端只收到脱敏后的原因与诊断码。

---

## 10. 环境配置与参考平台对齐

> 对齐参考平台《配置手册 1.6.4》与真实工程工作簿。对照细节见 `docs/参考平台环境配置对照.md`、`docs/环境部署配置开发与验收.md`、`docs/环境目录铺底清理对照.md`。

### 10.1 参考平台配置模型映射

| 手册层级（§2） | 手册含义 | v4 对应 | 状态 |
| --- | --- | --- | --- |
| 工具配置 | 部署工具自身依赖，跨环境（如制品 OBS 桶） | 系统设置（参数设置）与基础设施连接 | 已实现（v4 没有 OBS 制品桶） |
| 资源申请配置 | 环境级，用于与云底座 / IAC 交互（`REGION`、`ENVIRONMENT`、IAC 端点等） | 环境 → 资源申请 → 申请参数（内置 `ENVIRONMENT` / `ENVIRONMENT_UPPER` / `REGION`，可增补自定义项）。v4 不调用 IAC（D-10） | 已实现 |
| 系统配置 · 全局配置 | 最通用的配置层 | 系统配置 → 全局配置（`environment_catalog` 环境基础值，rank +0） | 已实现 |
| 系统配置 · 部署单元配置 | 单元客制化，覆盖全局 | 系统配置 → 部署单元配置（`unit_config_values` 与应用级预置，rank +100） | 已实现 |
| 系统配置 · 管控配置 | 最高优先级的全局管控层（如 `services.security.key1–4`、`workKey`，新建环境时随机生成，之后不可修改） | 不再提供（2026-12-03 用户确认不需要锁定）：原「控制配置（锁定）」视图与 `locked` 已取消，旧链接打开全局配置 | 不做 |
| 系统配置 · 敏感配置 | 数据库口令、认证密钥等 | 系统配置 → 敏感配置（`enc:v2:` 密文，按需审计查看明文） | 已实现 |
| 系统配置 · 证书配置 | `cacerts`、etcd 证书等 | 系统配置 → 证书配置（证书与挂载引用，无版本，挂载取当前文件） | 已实现 |
| 部署配置 · 资源绑定 | 部署单元关联基础设施（如 `redis_cluster`、`ingress_elb`、`gauss_cluster`、`etcd`、`elb_certificate`、`cce_cluster`；SWR 不纳入参考平台的 Kafka 与 Nginx） | 环境 → 资源绑定（项目 → 应用 → 部署单元树，资源按「基础设施 / 应用资源」分类） | 已实现（目录别名见 §10.4） |

### 10.2 环境模型与主线工作区
- **三级环境**：统一使用开发（`dev`）、测试（`test`）、生产（`prod`），字典由后端经 OpenAPI 生成前端选项。保留历史 `staging` 的审批约束，管理员可以转换级别。命名空间关联环境时继承其级别。
- **交付身份字段（Schema 28）**：环境新增 `arch`（`arm64` / `amd64`，默认 `arm64`）、`slice`（切片号，默认 `000`，`^[A-Za-z0-9_-]{1,32}$`）、`docker_env`（如 `cnnc_sit1501`、`cnnc_ua02`，可空，`^[A-Za-z0-9_.-]{0,64}$`）与 `config_delivery_profile`（§10.8）。更新时未提交的字段保持原值（说明、区域、平台同样如此，平台只能为 `kubernetes` 或 `hcs`），`arch` / `slice` 提交空值也保持原值，`docker_env` 与交付模式提交空值即清除。`docker_env` 渲染为同名运行时键（为空时取命名空间级别）；`slice` 只在 CNNC 模式下渲染为 `SLICE_ID` / `slice_id`。
- **主线工作区（`EnvironmentDetail.vue`，`.17` 起）**：交付概览是独立入口，后续业务页签以固定步骤号排列：1 基础设施 → 2 部署单元 → 3 配置 → 4 发布（对应参考平台「部署配置」的资源申请 → 资源绑定 → 系统配置 → 应用资源）。可直接跳步，权限决定步骤是否可见；与参考平台一样，每个步骤底部有「上一步 / 下一步」（最后一步为「完成」，回到交付概览；有未保存的修改时先确认），`20261204.1` 起。页头与参考平台一样给出当前环境、平台类型与系统类型（编码 · 级别 · 平台类型 · 系统类型）。
- **环境目录（`.10`）**：每个环境一张卡片，左侧色条区分级别；显示编码与更新日期（2026-12-03 起不再显示切片与架构），三项数字为部署单元（含待核验数）、命名空间与最近发布，底部直达四个步骤，「更多」中有导入集群快照与删除。`GET /api/environments` 向平台管理员返回 `unit_count`、`draft_unit_count`、`last_release_at`。
- **交付概览（`20261202.4` 起，`.6` 调整）**：顶部按参考平台的四步给出交付进度卡片（基础设施 / 资源申请、部署单元 / 资源绑定、配置 / 系统配置、发布 / 配置生效），每步有状态（已完成、待处理、异常、未开始）、要点数字和直达下一项工作的入口；第一个未完成的步骤高亮为当前步骤。下方左侧为资源申请清单，右侧为最近交付（最多 6 条）与命名空间；`.6` 起不再展示「部署架构」完成度卡片（各类型的关联情况在资源绑定页查看）。宽度 ≥ 1280px、高度 ≥ 640px 时概览占满一屏：两栏等高，每栏最后一张卡片撑满剩余高度并在卡片内滚动。
- **部署单元（`.10`）**：右侧先给出当前实例的摘要块（实例名、生命周期、命名空间、就绪状态、镜像），操作为「在线核验」「单元配置」「单元详情」；新增托管单元与登记已有工作负载收进「新增部署单元」菜单。部署单元配置页进入时自动打开第一个部署单元。
- **新增环境（`.10`）**：第一步分为环境标识、运行环境、镜像与预置三组，每组左侧给出用途说明。
  - **交付概览**（默认页签，保留 `?tab=overview`）：四步进度的判定——基础设施：必需资源有检测失败或台账有失败实例为异常，有未关联的必需资源为待处理，全部检测通过为已完成；部署单元：没有单元为待创建，已绑定资源检测失败或有发布异常为异常，有待核验单元或部署单元信息（项目ID、OP账号）未填齐为待完善；配置：敏感配置待补、公共证书 KEY 待上传或证书将到期为待处理；发布：最近配置生效批次失败或有发布异常为异常，有部署单元但从未生效配置为尚未生效。各步入口按待处理内容选择（如有待核验单元直达待核验筛选，敏感待补直达敏感配置）。资源申请清单优先展示待配置或检测失败的必需资源，区分已关联和检测通过，可选资源可展开。接口仍返回部署架构统计（`architecture`，部署单元一步的「部署单元信息」与「绑定资源检测」两项取自它），页面不再单独列出各类型的完成度。最近交付记录将配置生效批次和部署发布按时间倒序排列，发布历史限定在当前环境。数据取自 `GET /api/environments/{id}/overview`，其中 `architecture` 为 `{units, info_complete, resources_complete, missing{类型: 缺少的单元数}, types, failed_resources}`。
  - **基础设施**以**资源台账**为唯一入口，没有另一份资源清单。台账每行是一个资源项（类型名称加铺底 KEY）及其实例：已登记并关联的实例带对应 KEY，尚无实例的资源项以待关联行列出。状态统一为检测通过、已关联、已登记、待关联、按需、检测失败（`slotState`，台账行与资源项弹窗共用）。点击资源项就地打开弹窗（`EnvironmentSlotEditor.vue`，`?slot=KEY`）：显示状态、登记所需字段、用途与输出配置键，可选择实例并保存关联、检测、进入登记或连接配置，本环境添加的资源项可在此移除。登记实例后带 `focus_slot` 与 `choose_resource` 返回同一弹窗并预选新实例。
    - **按参考平台「资源管理」排列（`20261204.1`）**：筛选一行——资源类型、资源名称、状态（待创建 / 已登记 / 已关联）、添加方式（平台预置、环境预置、手工录入、集群快照、现场铺底、Excel 导入、部署架构）、检测结果状态（未检测 / 检测通过 / 检测失败），即时生效并写入地址（`ledger_state`、`ledger_source`、`ledger_check`），有条件时出现「重置」。工具栏：新增、批量删除（一次确认，逐项走回收站预览与删除，列出未能删除的项与原因）、一键检测（`POST /api/environments/{id}/resources/check`，`{ids}` 检测所选实例，不带时检测整个台账；与单项检测共用检测额度，超出的项返回 `skipped`）、导入、导出、添加资源项；导入集群快照从基础设施步骤条上的「集群快照」进入。表格列：勾选（仅实例）、序号、操作（编辑 / 查看 / 删除 / 检测图标，紧随序号）、资源名称、资源类型、状态、检测结果、添加方式、创建时间、创建人、最后更新时间、最后更新人；所属范围、绑定项目 / 应用移到「查看」弹窗（基本信息、参数——敏感参数只显示是否已填、待补充、服务的资源项与更换关联、绑定、输出配置键与引用）。尚无实例的资源项按 KEY 列出，状态「待创建」，编辑打开资源项弹窗，不可勾选或删除；缺少必填参数的实例同为「待创建」并提示「待补充：…」。`GET /api/environments/{id}/resources` 的行带 `state`、`check`、`source_label`、`missing`、`created_by_name`、`updated_by_name`；新登记的资源记录添加方式（快照导入 `baseline`、Excel 导入 `excel`、部署架构 `deploy_arch`）。停用的资源类型不出现在类型筛选、新增与添加资源项中。基础设施配置项维护环境标识、区域等输入，集群准备记录承载 Namespace / 拉取 Secret 的执行和回执。
    - 已选择的集群连接未完成配置或已停用时，资源项与交付概览给出具体原因（如「集群「开发集群」的连接尚未配置」），不再笼统提示引用失效。
    - **一键检测（2026-12-03）**：交付概览的基础设施卡片列出每个必需资源的结果（如「目标 CCE 集群 · 检测通过 / 未检测 / 检测失败（原因）」「环境命名空间 · 2 / 2 检测通过」），并提供「检测」（需要环境的 `environment.config`）。`POST /api/environments/{id}/checks/run` 检测全部已关联的必需资源与环境的**每一个**命名空间（按命名空间记录为 `namespace:<id>`），与单项检测共用同一探测函数；检测额度按实际访问的端点（一个集群 API 或一个登记资源）计，额度用尽的项返回 `skipped`，第一项就超额时返回 429；审计 `environment.resource.check`（`mode: all`）。命名空间要求只有全部命名空间最近一次检测通过才算通过（否则给出 `x / n`，有失败即失败）；CCE 集群取环境检测与「基础设施 → 集群连接」连接测试中较新的结果（`check_source`）。概览的命名空间卡片列出各命名空间的检测结果与审批要求。
    - 新环境自动列出目标集群和环境命名空间，另列镜像仓库、入口 ELB、入口证书等供按需配置（2026-12-04 起不再预置 Kafka 与 Nginx 网关，二者不属于部署配置；2026-12-07 起资源台账也不再有它们：类型 `kafka`、`kafka_app`、`nginx` 标为停用，不能新增资源或添加为资源项，也不出现在资源类型筛选里；此前登记的这三类资源与环境自加的这类资源项不在资源台账和资源列表中列出、不随导出，导入表中的这类行记为跳过并注明「不在资源台账中使用」；集群快照不再把 `KAFKA_SERVER` 等地址列为端点候选，已导入快照的结果也不再显示；Schema 52 删除平台预置项，Schema 53 删除其余这类资源项、关联选择与资源输出键定义）。与参考平台一样不再预置「镜像拉取 Secret」（Schema 44 删除已有环境的平台预置项）：工作负载引用部署参数 `image.pull_secret`（默认 `default-secret`，CCE 在每个命名空间自动创建，现场 221 处均为此名；参考平台模板为 `pull-image-secret`）。环境仍可显式声明该项，集群准备也仍可创建拉取凭据。已有环境在启动时补齐缺少的清单项。预置可追加要求。全局环境配置权限可通过 `POST /api/environments/{id}/resource-slots` 添加本环境的资源类型、可选实例名称和必需性。必需项进入概览及既有单元依赖检查，按需项单独列出。`DELETE /api/environments/{id}/resource-slots/{slot}` 可移除本环境添加的要求，并保留独立的台账与服务绑定。套用或更换预置保留本地项；同名要求仍被预置声明时继续保留该关联。
    - 台账与交付概览使用同一命名空间范围和有效凭据回执。一个默认检测目标与多个已关联命名空间分别展示。CCE 快照批量导入保留管理员预览、确认、审计，台账提供直接入口。
    - 交付概览的数字取自对应列表：「资源台账」只统计台账会列出的实例（环境与其命名空间范围的资源，以及按类型匹配到环境选择或被本环境单元绑定的平台资源；集群、命名空间的选择另有编号空间，不计入），「已启用全局配置」等于全局配置列表按「已启用」筛选的条数，并直接链接到该筛选。
    - **命名空间关联与默认检测目标**：在「集群与命名空间 → 登记或关联命名空间」可多选同一集群中的候选，`POST /api/environments/{id}/namespaces/batch` 在一个事务内追加关联，保留已有关系。集群中尚未登记的候选还需要集群管理权限并重新校验。资源选择中的「默认检测命名空间」供单目标检测使用；概览按可见关联统计命名空间，多命名空间的镜像拉取凭据按各自当前有效的准备回执计数。每个部署单元仍使用其所属的具体命名空间。
  - **部署单元 · 资源绑定**按参考平台「部署配置 → 资源绑定」（`.6` 起大屏上与交付概览一样占满一屏：左侧树与右侧单元面板等高、各自滚动；`20261204.1` 起左侧顶部为「覆盖导入」「导出」，下面是搜索、生命周期筛选与「部署配置」树，树头的 ＋ 新增部署单元；右侧「部署单元信息」「部署单元关联资源」为两个折叠区）：左侧「项目 → 应用（参考平台的产品）→ 部署单元」树，选择部署单元后维护「部署单元信息」（项目ID、运行时容器类型 cce、OP账号 / API集成账号；2026-12-03 起不再有「模板租户」，接口与导入表里的 `templateRenterScope` 被忽略，也不再生成 `TEMPLATE_RENTER_SCOPE`）和「部署单元关联资源」。关联资源为 11 行（参考平台资源绑定页的 13 行去掉 2026-12-04 起不用的 `kafka`、`kafka_app`）：基础设施 `redis_cluster`、`ingress_elb`、`gauss_cluster`、`etcd`、`elb_certificate`、`cce_cluster`，应用 `namespace`、`image_secret`（镜像鉴权密钥）、`gauss_user`、`gauss_schema`、`gauss_db`；`cce_cluster` 与 `namespace` 随单元所在位置，`image_secret` 随命名空间（显示工作负载引用的拉取 Secret 名，即部署参数 `image.pull_secret`），其余逐项关联，写入单元自己的属性和资源绑定（不改动单元的其他属性与绑定）。表格列为序号、操作、类别、类型、名称、状态、异常日志，底部「总条数」：
    - **按名称关联（`20261204.1`，参考平台「修改资源绑定」）**：操作列为图标按钮——编辑（打开「修改资源绑定」弹窗：可多选资源台账中的实例，也可输入新名称回车；数据未变化时提示后关闭）、维护（打开「维护资源」弹窗，就地填写所绑资源的参数，例如待创建资源的连接信息或数据库用户的密码；需要资源管理权限）、检测。保存时 `PUT …/units/{unit}` 的 `bindings` 可带 `{type, name}`：名称是本环境（或单元命名空间、本环境选用的平台资源）同类型资源的名称时绑定该资源；是资源项 KEY（如 `redis-cluster-uat15`）时绑定该资源项关联的实例；都不是时按参考平台登记为新资源（环境作用域，添加方式「部署架构」`source=deploy_arch`，审计 `resource.save`），同名资源项尚未关联实例时一并关联。新资源缺少必填参数时状态为「待创建」，异常日志与资源台账写明「待补充：…」，检测也返回同一原因，维护补齐后即可检测。
    - **数据库、Schema、用户直接填写**：三类应用资源以数据库标识命名（字母、数字、下划线、`$`、连字符，最长 63 位，如 `erp_db_uat15`、`ae`、`ae_uat`），关系与参考平台一致：数据库依赖本单元的 Gauss 集群（`attributes.database` 即名称，主机 / 端口可不填，取集群地址），用户依赖数据库，Schema 属于数据库并依赖与其顺序对应的用户（没有时取第一个）。同名 Schema 已属于另一数据库时拒绝并提示。数据库主机、端口与用户密码均改为选填；用户密码不填时取敏感配置 `gauss_password_<用户名>`（参考平台的做法：部署单元值、应用值、项目值、环境值依次取第一个有值的）。
    - **绑定没有版本（`20261202.5` 起，`.4` 先改为默认跟随）**：与参考平台的 DU-资源关系一样，绑定只指向资源本身，不再有固定版本或「跟随 / 固定」之分。渲染、检测与导出始终读取资源当前内容及其父链；资源更新后受影响的单元出现在「配置生效」中，经批次下发。保存接口为 `{resource_id, alias}`，旧客户端带来的 `version`、`follow` 被忽略；迁移 45 清空已有绑定的 `pinned_version` / `pinned_chain`（两列只为兼容保留，不再读写），环境隔离也不再冻结绑定。资源绑定表（Excel 与 DeployArch）不写版本，旧表中的 `@版本` 导入时忽略。界面上不显示资源版本（台账去掉版本列）；资源的历史仍保存在 `resource_versions`，只用于审计、并发保存（`base_version`）和检测结果的失效判断。
    - **状态与异常日志**：与参考平台一样，资源只有一个状态：取该单元对绑定资源当前内容的最近一次检测，没有时取本环境内其他单元或环境资源项对同一内容的最近检测（含原因），再没有时取资源台账的检测结果；检测失败时异常日志列给出原因。每行「检测」检测资源当前内容，请求体为空对象。资源的连接信息变化（属性摘要不同）时台账检测状态重置为未检测，之前的检测结果也不再适用。
    - **应用资源跟随上级**：`gauss_schema` 的上级为 `gauss_db`（较早登记的用户仍可挂在 Schema 下）。候选实例只列已绑定上级之下的实例；换绑上级时，同时移除不再属于新上级的下级绑定并提示数量（参考平台换绑上级时同样级联改写下级关系）。只绑定下级时，其上级随链路带出，以「随下级带出」显示。
    - **纳管单元**：部署架构（单元信息、资源绑定与所需资源）在接管前即可登记，`PUT …/units/{unit}` 只含 `attributes`、`bindings`、`unit_resource_requirements` 时不要求先接管，绑定检测同样不要求；其他单元设置仍需先完成整套工作负载接管。登记的部署架构在单元转为托管后参与渲染。
    - **复制到同应用单元**：「复制到同应用单元」把当前单元的部署单元信息和 / 或关联资源复制到同一应用的其他单元（参考平台新增 DU 时从同产品的已有 DU 复制属性与关系）。`POST /api/environments/{id}/units/{unit}/architecture/copy`，`{targets: [单元], info, resources}`，1–200 个目标；关联资源只替换资源绑定页中逐项选择的资源类型并保留目标单元的其他绑定，命名空间范围的资源只复制到同一命名空间。不属于同一应用、无权修改或绑定校验失败的目标逐个跳过并返回原因，其余在同一事务内逐单元写入并审计（`environment.unit.update`，带 `copied_from`）。
    - 「覆盖导入」直接接受参考平台导出的部署架构表（DeployArch），「导出」生成同样的 DeployArch 表（`GET …/config-transfer/export?view=bindings&format=deploy-arch`，15 列：参考平台的 18 列去掉 `templateRenterScope`、`infrastructure::kafka`、`application::kafka_app`；导入时这三列被忽略）。导入按参考平台的覆盖导入处理（`20261204.1`）：同一单元的多行（每个 Schema 一行）按顺序合并；命名空间不属于本环境的行（参考平台导出全站）记为「跳过」而不是错误，不阻止其余行导入；纳管（仅镜像）单元与页面一样可导入部署单元信息与关联资源；表中有的资源列替换单元该类绑定、空单元格即解除，表中没有的列与单元的其他绑定保留；名称按上一条规则解析，新名称在确认导入时登记，预览只列「将登记 …」；资源项 KEY 与其实例名视为同一绑定，同一份表再次导入为「未变化」；`containerType` 恒为 cce，导出写入的 cce 不算变化。应用级的「应用关联资源」与「架构字段」页已取消，旧链接转到资源绑定；单元详情仍可维护全部资源绑定、单元命名与服务编码（不显示版本）。
    - **配置项引用资源或证书**：系统配置中「绑定资源」的配置项同样只指向资源（可选其属性）或证书，没有「使用当前版本 / 保留固定版本」。配置项的值由对象当前内容派生；资源、镜像仓库或证书更新时，同一事务内重算所有引用它的配置项（值、对象名称与配置项版本，`refreshCatalogReferences`），变化经「配置生效」下发。对象缺少所引用的属性时保留原值，由配置项页提示修正。
  - **配置**包含「配置项」和「渲染模板」。配置项的范围可切换本环境、公共默认、部署单元，敏感通过筛选区分（2026-12-03 起没有锁定：不再有锁定开关、「管控项」筛选与「环境锁定」标记，部署单元总能覆盖环境值）。四个配置列表（全局、部署单元、敏感、证书）与「基础设施配置项」交互一致（2026-12-03）：筛选只有关键词与状态并即时生效（部署单元与证书保留单元、类型选择，来自其他页面的窄条件显示为可移除的标签）；工具栏依次为新增配置项、跨环境复制、导入、导出、批量修改、配置生效；新增在列表上方的行内面板逐行填写（文件类配置多一行文件名与挂载路径，保存前逐行校验、逐项提交，失败行留在面板）；行操作只有编辑和删除，恢复继承 / 恢复环境引用、恢复公共默认、复制为新配置项放在行编辑状态里。部署单元的配置列表只能删除该单元自己的配置项。
    - **一个键只在一处（`20261203.2`）**：取值顺序为「部署单元值 › 项目值 › 环境值 › 公共默认值」，全局与部署单元配置列表的工具栏下方写明这一顺序（平台管理员可点「公共默认值」进入配置模板）。每一层只列自己的值：
      - **部署单元配置**只列该单元自己的配置与覆盖；从集群快照读到的该单元文件内容（来源「集群快照」，只读参考）默认不列，列表下方写明「集群快照 N 项为只读参考，未列出」，可点「显示」（`snapshot=1`）。链接带入单个配置键（`key=`）时照常列出该键的快照行。
      - **全局配置**每个键一行。项目在本环境设了自己的值（Schema 28 的项目级目录，来自共享文件按命名空间不同的取值）时，行内显示「项目值 · 项目名：值」（敏感值只显示是否已配置），无环境值时状态为「按项目取值」，状态筛选可选「按项目取值」（`state=project`）。无人填写的预置键——没有值（含公共默认值）、没有项目值、不是必需项或被引用、未绑定资源，且未启用或只是继承了空的公共默认值——默认不列，列表下方写明「另有 N 个预置键无人填写，未列出」，可点「显示」（`unset=1`）；关键词搜索、状态筛选和链接带入的条件（配置键、描述、分组等）照常能找到它们。`GET …/system-config` 相应返回 `snapshot_count` / `unset_count` 与行上的 `project_values`。
      - **公共默认值**是全平台一份，在「平台管理 › 配置模板 › 公共默认值」维护（`GET /api/common-render-keys`，全局 `config.manage`），每个键显示默认值、渲染到的文件与「环境自设」（有自己值的可见环境及其值）。环境详情不再列公共默认值，旧链接（`tab=tools&panel=common`、`tab=config&panel=common`）转到配置模板。
      - `APIGW_HOST`、`DOMAIN_BACKEND` 只是全局配置的运行时键（渲染到 `application-global.properties`），不再同时是基础设施配置项（Schema 51，§10.8）。默认列本地配置，可勾选包含继承值。初始化参数在基础设施维护，架构关系在部署单元维护。模板按输出文件显示公共定义、选中 DU 的制品占位符、实际工作负载版本和可取得的渲染来源。
  - **发布**：`配置生效`（按配置变更预览受影响单元，批量提交配置发布与批次历史）。
  - **步骤工具（`20261203.2` 起不再有页头 ⋯ 菜单）**：不属于日常工作的工具显示在所属步骤页签条的右侧：基础设施有「集群快照」（`platform.admin`），配置有「渲染模板」「废弃与引用」「目录更新与迁移」，以及仍有旧配置集作用于本环境时的「旧配置集」（`GET /api/environments/{id}` 返回 `legacy_config_sets`）。打开工具时所属步骤保持选中，工具链接为当前页；地址仍为 `tab=tools&panel=…`，旧书签可用。快照导入另可从基础设施的资源台账直接进入。
  - 旧链接（`tab=resources|bindings|system|application-resources` 及更早的 `request` / `application` / `releases`）由路由层 `environmentRedirect` 统一改写到新页签，书签与历史链接继续可用。
- **跨环境复制**（`POST /api/environments/{id}/config-copy/preview` 与 `POST /api/environments/{id}/config-copy`，全局 `environment.config`，敏感项还需全局 `secret.manage`，复制时服务端重加密）：
  - 敏感项只允许同级或由低级别向高级别复制；敏感视图降级返回 `SENSITIVE_COPY_DOWNGRADE`，申请参数中的敏感项在预览与提交均跳过；
  - 两端敏感类型不同的配置项会跳过（2026-12-03 起没有锁定，覆盖模式会替换目标环境的值）；
  - 预览返回 `preview_token`，绑定用户、来源/目标环境、视图、合并策略及双方配置定义、值与版本。提交时锁定两端环境和目录并校验，变化返回 `CONFIG_COPY_PLAN_CHANGED`；页面恢复预览步骤。写入与键名审计同事务提交，相同令牌和键名选择重试返回原结果。
- **环境目录 v4 铺底（每个环境 60 项）**：
  - `environment-catalog.json` 38 项：`request` 3 项、`architecture` 13 项、`structure` 22 项；
  - `seedWorkspaceSpecs` 22 项：来自 `parameters.json` 的部署规格。

### 10.3 配置优先级（双体系现状与收敛）
- **用户看到的取值顺序（`20261203.2`）**：部署单元值 › 项目值 › 环境值 › 公共默认值。每个键在每一层最多一处：部署单元配置只列单元自己的值，全局配置每键一行并带出项目值，公共默认值在配置模板里全平台一份（§10.2）。集群快照只是参考，不是一层取值。
- **环境目录（主体系，`environment_catalog` + `unit_config_values`）**：`部署单元覆盖 / 应用级预置 (+100)` > `环境基础值 (+0)`（2026-12-03 取消环境锁定：写入忽略 `locked`，第 50 版迁移把已锁定的行解锁，`environment_catalog.locked` 只作兼容列保留）。托管预览与发布共用同一个解析器。
- **版本化配置集（旧体系，`config_sets`）**：`global 强制 (+200)` > `service (+100)` > `default (+0)`。非环境绑定的命名空间仍使用 `environment_profiles` 档案。
- **注入与继承**：部署单元属性注入有效配置时，附带 `source_label: "部署单元属性"`。结构参数继承是独立机制，“恢复继承”不等于写入空字符串。
- **同级排序（`delivery.Resolve`）**：rank 相同时，环境目录层（`source_priority=100`）排在旧体系配置集之后，冲突时目录值生效；目录层之间按目录 ID 升序叠加，后登记的覆盖先登记的。项目级目录覆盖（`level='project'`，Schema 28 新增 `environment_catalog.project_id`）以 `project_override` 作用域参与排序，介于环境基础值与应用预置之间。
- **D-07（已决策，`.20` 落到代码）**：部署单元的配置只从环境目录解析，旧配置集与结构参数集不参与部署单元的渲染；针对单个部署单元写旧配置集或结构参数返回 `409`。环境、命名空间级的旧配置集仍可编辑，供预置与尚未转为部署单元的服务使用。两套体系同时生效，是“部署配置与参考平台差距大”的主要来源之一。环境「配置工具 → 配置集与文件」已不再提供新增入口，只保留存量编辑；环境绑定服务统一在「系统配置」维护。平台级配置集保留给非环境命名空间，待确认生产无存量依赖后迁移清理（P2-2）。

### 10.4 资源台账与依赖图谱
- **注册资源类型**（`internal/delivery/resource-types.json`；Schema 28 为资源增加 `category`、`source`、`check_status`）：共 20 类，其中 `kafka`、`kafka_app`、`nginx` 已停用（2026-12-04 退出部署配置，2026-12-07 退出资源台账，见 §10.2），下表只列在用的 17 类：

| 分类 | 资源类型 | 父级 / 依赖 | TCP 探测字段 / 默认端口 |
| --- | --- | --- | --- |
| 数据库（GaussDB） | `gauss_cluster`（`user` / `password`、`dba_user` / `dba_password` 可选）、`gauss_db`（可填多节点 `servers`）、`gauss_schema`、`gauss_user` | `gauss_db → gauss_cluster`；`gauss_schema` 父级与依赖为 `gauss_db`，并依赖 `gauss_user`；`gauss_user` 父级为 `gauss_schema`，依赖 `gauss_db` | `gauss_cluster: servers/5432`；`gauss_db: host/5432`（为空时用 `servers`）；下级沿链路穿透 |
| 缓存与消息 | `redis`、`mqs`（与参考平台 MQS 参数一致：`servers` 即 MQS TCP 地址，「IP 或域名:端口」，多个用分号隔开，必填；`destination_dc` 区域路由默认 `HCS`；`destination_zone` 区域默认 `GREEN`；不再有 RocketMQ 的 NameServer 与访问密钥，2026-12-07 前登记的 `nameserver` 仍作地址读取） | 无 | `redis: host/6379`（为空时用 `servers`）、`mqs: servers`（地址须带端口，缺端口时检测按序号报「缺少端口」） |
| 入口与网关 | `elb`（可选「共享监听主 Ingress」`listener_master_ingress`，渲染为 `kubernetes.io/elb.listener-master-ingress`，用于与参考平台管理的主 Ingress 共用同一监听）、`frontend_elb` / `backend_elb`（实例 ID、监听端口、域名列表）、`elb_certificate`、`iam_endpoint`（可填 `enterprise`、`project`、`op_account` 与敏感的 `secret`）、`endpoint` | 无 | `iam_endpoint: endpoint/443`、`endpoint: url/443`（各类 ELB 不做直连探测） |
| 存储、配置与平台 | `obs`、`config_center`、`swr`、`etcd`、`log_manager` | 无 | `obs: endpoint/443`、`config_center: url/443`、`swr: server/443`、`etcd: endpoints/2379`（为空时用 `urls`）、`log_manager: endpoint/443` |

- **图谱与探测**：
  - 目录别名：`cce_cluster → cluster`、`ingress_elb → elb`、`redis_cluster → redis`、`iam → iam_endpoint`。
  - `resourceLayers` 与 `bindingIndex` 用带环检测的 BFS 联合遍历 `parent_id` 与 `resource_dependencies`。
  - 占位符 `${...}` 的绑定校验忽略 17 个运行时前缀：`SPRING / JAVA / JVM / APP / ENV / SERVER / POD / K8S / KUBERNETES / META / HOST / SYSTEM / LOGGING / MANAGEMENT / NACOS / CONFIG / SERVICE`。
  - TCP 探测（`CheckEndpoint`）按 `,`、`;`、空格、换行拆分端点，最多 8 个，每个 `3s` 超时。阻断回环地址（除非设置 `SWR_ALLOW_LOOPBACK_CHECK=true`）、链路本地、组播、未指定 IP 与华为云内部服务网段 `100.125.0.0/16`。失败信息只给端点序号，不回显地址；资源检测、单元绑定检测与环境检测共用每人每分钟 30 次的额度，超出返回 `429`。
  - 单资源探测（`POST /api/resources/{id}/check`）与单元绑定检测都支持沿依赖链多跳穿透。单元的资源绑定列表有「全部检测」，逐个检测有权限检测的已保存绑定（含架构项绑定，`20261202.7`）；资源台账检测后刷新所在行的状态。探测结果只写入 `check_status`，不改动 `updated_at`（探测不算编辑）。保存资源时若新版本的属性摘要与当前版本不同，`check_status` 清空为未检测（绑定跟随资源，旧连接信息的检测结果不再描述它）。

### 10.5 敏感治理、环境准备、结构参数与配置制品
- **拉取凭据**：
  - `reference` 模式引用已有 Secret，兼容 `kubernetes.io/dockerconfigjson` 与旧版 `kubernetes.io/dockercfg`；
  - `manage` 模式由平台创建或更新，只管理标准的 `dockerconfigjson`。
- **敏感闭环**：
  - （2026-12-03 起没有锁定，部署单元可以覆盖或停用环境的敏感项。）
  - 具备 `secret.view` 的用户可以调用 `POST /api/environments/{id}/system-config/{field}/reveal` 按需查看明文，审计动作为 `environment.system_config.reveal`。全局 `secret.view` 可查看环境内全部敏感项；命名空间级 `secret.view` 必须指定本命名空间的单元，并且只能查看该单元实际使用的值（单元自有覆盖值，或按单元投影后仍启用的环境值），其他应用专用的口令返回 `403`。
  - 切换环境、单元或视图时，前端立即清空内存中的明文。
- **结构参数与配置制品**：
  - `PUT /api/parameters` 校验 `constraints.choices` 与 `max_length`；前端按 `choices` 渲染下拉。
  - ERP 配置制品（`config_global` / `config_secret`）支持在线编辑、单文件上传与 ZIP 导入。编辑器左侧为两份文件（条目数、是否包含），右侧为带行号的代码编辑区；敏感文件默认隐藏，有权限时可查看原文。
  - **应用配置制品（`20261202.7` 起，无版本概念）**：应用在草稿中编辑，「发布」即成为应用当前制品（`apps.config_artifact_id`），平台按发布顺序命名（`r1`、`r2`…），内容未变化的发布沿用当前一份；ZIP 导入即发布。跟随应用的部署单元同步改用新制品，下次发布时下发。「发布历史」只读，可「以此为草稿」后再发布。应用部署模板不再选择「新服务的配置制品」。
  - **服务专属配置**：每个部署单元可在「配置制品」中「为此单元微调」：编辑器从单元当前使用的内容开始，也可载入应用配置或平台模板；保存即生成该单元的专属制品（`s<单元>.r<n>`，`app_config_artifacts.service_id` 记录所属单元）并改为专属（`services.config_artifact_own`），应用之后的发布不再影响它。「恢复跟随应用」改回应用当前制品；专属历史可逐条恢复。接口：`GET/PUT /api/services/{id}/config-artifact-draft`（`?source=app|template|<制品>`）、`POST …/reveal`（审计 `service.config_artifact.reveal`）；`PUT /api/services/{id}/config-artifact` 接受 `mode: follow`、历史制品 `config_artifact_version_id` 或只更新 `runtime_sources`（运行期来源只保留新制品仍声明的引用）。
  - `services.config_artifact_version_id` 始终是单元实际渲染的制品（跟随时即应用当前制品），渲染、发布核对与引用反查照常读取。新建、纳管、Excel 导入与从回收站恢复的部署单元跟随应用当前制品。Schema 47 以每个应用最新登记的制品为当前，与之不同（含未选用）的单元标为专属，保持原渲染。
  - `configartifact.Project` / `ResolvePrivate` 支持嵌套引用展开（最大深度 48，Secret 展开总量上限 `1 MiB`）。

### 10.6 兼容参考平台的 Excel 批量交接（`internal/configxlsx`）

| 视图 | 工作表 | 行数上限 | 兼容格式 |
| --- | --- | ---: | --- |
| `request` | `资源申请` | `5000` | 参考平台申请表（`配置项` / `配置项值`） |
| `global` | `全局配置` | `5000` | `RenterConfigExcelVO`、`CommonConfigExcelVO`、非敏感 `AppConfigExcelVO` |
| `unit` | `部署单元配置` | `5000` | `RenterConfigExcelVO`、`DuConfigExcelVO`、非敏感 `AppConfigExcelVO` |
| `sensitive` | `敏感配置` / `单元敏感配置` | `5000` | `RenterConfigExcelVO`、`AppConfigExcelVO`（须含 `类型` 列） |
| `resources` | `资源台账` | `5000` | SWR 标准模板 |
| `bindings` | `资源绑定` | `5000` | 部署架构表 `DeployArch`（自动合并同一单元的多 Schema 行） |
| `certificates` | `证书挂载` | `5000` | SWR 标准模板 |
| `accounts` | `账号导入` | `200` | SWR 4 列模板（`/api/users/import/{template,preview,apply}`） |

- **容量与安全上限**：
  - 单文件 `<= 10 MiB`，ZIP 解压总量 `<= 64 MiB`，单个 XML `<= 8 MiB`，最多 `512` 个 ZIP 条目、`64` 列；
  - 阻断任何 `<f>` 公式单元格；
  - 超长文本按 `30,000` 个 UTF-16 码元拆分到 `配置值` / `值续一` / `值续二`；
  - 多 Sheet 工作簿按当前视图匹配表头；
  - 兼容中英文 `ConfigType`。
- **预检与提交**：预检在 `RepeatableRead` 快照中生成 `enc:v2:` 确认令牌，令牌绑定操作人、环境、单元、视图、文件 SHA-256 与版本哈希。只要存在错误行，就不能确认提交。

---

### 10.7 CCE 快照铺底（Schema 27）
- 入口：基础设施 → 资源清单 → 导入集群快照，仅 `platform.admin` 可用。`GET /api/environments/{id}/cce-baseline` 查看最近基线，`POST .../preview` 和 `POST .../apply` 采用绑定用户、输入和目标状态的预览令牌。
- `internal/ccebaseline` 是不访问数据库和网络的确定性转换器；按实际 envFrom、卷和 subPath 读取源，保留 Java properties 文件边界、空值与引用，检查敏感值、截断、命名和作用域冲突。
- 只有可证明同值才提升为环境基础值或应用预置。共享配置文件（如 `production-deploy-config` 中的 `application-global.properties` / `application-iac.properties`）的属性：挂载该文件且采集完整的 DU 全部同值时，按环境级登记一次，不再在每个应用下重复；采集不完整（例如 custom 文件被截断）的 DU 仍逐个待确认，应用自己的 custom 文件不提升。单元差异保存在观察清单；文件属性保存为未启用的查找定义，等待配置制品引用，不能当作 env 自动生效。Secret 和证书只铺引用，不生成伪造的值或版本。
- 应用自己的 `application-custom.properties`：应用还没有配置制品草稿时，铺入加密草稿（`app_config_artifact_drafts`），不再逐项写入环境目录；已有草稿时不覆盖草稿，本环境的值照常登记为应用预置（未启用的查找定义），不会丢失。草稿属于应用而不属于环境，内容来自首个导入的环境，发布为制品版本前须人工核对其中与环境相关的取值。
- 中文名称对照与应用编辑、批量导入共用 `internal/appnames` 的解析规则：每行“应用名 [（别名）] 中文名称”，括号别名映射回应用名，不会混入显示名。
- 原有名称、归属、配置值、空串、锁定、密文与资源属性均保留；只补缺或替换未编辑、未启用的系统初始结构值。跨项目、跨 namespace 或资源绑定歧义明确拒绝/保留待处理。
- `environment_baselines` 保存来源摘要、计划及回执；写入与审计同事务，相同输入可重试。应用模板保存 `snapshot_observations`（含镜像），普通编辑保留此来源。快照中的工作负载登记为待核验部署单元（§3.5）：占用工作负载、不创建发布、不标记纳管成功；已登记（同名单元或同一工作负载目标）的保留，类型不是 `Deployment` / `DaemonSet`、应用未登记或项目未分配命名空间的列为待确认。
- 单个环境的快照包由 `scripts/cce-baseline.py` 生成并通过正常 API 导入。新装平台一次铺好全部环境改用现场铺底包（§10.10），它在启动时走同一套预览与确认。两种包都只在现场保存，不进入 Git 与通用安装包；为现场制作的首装包可用 `package-arm64.sh --full --seed-dir` 带上铺底包（包权限 `0600`，安装时 `SWR_SKIP_SEED=1` 可跳过）。真实快照的映射与验收见 `docs/CCE铺底与验收-20261127.md`。
- 应用自己的 custom 文件是该应用的配置制品：即使多个应用取值相同，也不提升为环境配置，只在各单元保留观测值（`.13` 起与本节规则一致，此前跨应用同值的 custom 属性会被提升）。

### 10.8 配置交付模式、部署单元标识与资源派生（Schema 28）
- 配置交付固定为 `cce-cnnc-shared`。升级会归一旧记录，兼容旧客户端写入，环境或单元无需选择模式。镜像纳管沿用已有对象；渲染单元的配置包，或整套接管后的变更，通过显式预览、发布生效。
- 命名空间共享 `ConfigMap/production-deploy-config`。其中 `application.properties` 指定 Spring profiles，`application-iac.properties` 装入环境所关联实例的公开派生键，`application-global.properties` 装入映射到该文件的公共默认和环境覆盖。命名空间级资源只在对应命名空间计算。共享包不带单元所有者标记；接管时保留现网共享对象的外部引用。
- 单元的 `application-custom.properties` 来自配置制品及其所需的单元级普通值。单元敏感属性物化为 Secret 的 `application-secret.properties`，证书按挂载点投递证书的当前文件（`20261202.5` 起不再固定证书版本）。log4j2 默认关闭，`image.log4j2.mount.enabled` 控制本单元是否生成与挂载 `log4j2-std.xml` 和是否生成对应 JVM 参数。启用可提供同名配置替换默认 XML。
- Schema 33 的 [预置 SQL](internal/store/seeds/033_render_keys.sql) 保存 52 个公共键。新环境保留可覆盖的字段引用。迁移将旧环境中未经编辑且匹配原始默认值的普通字段改为继承，其余值及敏感密文保留。公共值变更通过全局 `config.manage`、版本比较及审计；环境或单元可覆盖，环境锁定后沿用既有优先级。配置页可检查输出文件、模板输入和配置来源。
- Schema 38 的 [预置 SQL](internal/store/seeds/038_global_presets.sql) 为已有公共键补上参考平台全局预置（应用配置预置表的 `sys-global-config.csv` 与 `sys-extend-global-config.csv`）的中文说明 185 项和参考值 149 项。说明显示在配置列表的「描述」列，环境自己填写的描述优先；列表检索、Excel 导出与导入比对使用同一份描述（`fieldDescription`）。参考值保存在 `common_render_keys.preset_value`，在未填写的键下以「预置值」提示，编辑时可一键采用；它不是公共默认值，不参与渲染。
- Schema 40 的 [预置 SQL](internal/store/seeds/040_artifact_keys.sql) 按 CNNC ERP 配置制品 `application-global` / `application-secret` 1.5.1.B327（`/data/swr/file`）补齐铺底。制品引用的 111 个变量逐一核对来源：11 个是同一制品内的 Spring 自引用，15 个由资源绑定（`DeriveResourceConfig`、`infrastructure_config_keys`）、运行时输入与 K8s 下行 API 提供，6 个 `j2c.*` 被敏感文件中同名属性覆盖（`configartifact.Project` 以敏感文件覆盖全局文件），`application.subAppId` / `application.serviceCode` 在现网快照中逐单元取值，属于部署单元配置。其余缺口补入：
  - 全局键 5 个：`SERVICE_AUTHORIZATION_URL`、`STARLING_PROCESS_ENGINE_AUTH_TOKENTYPE`（带预置参考值）、`FDN_WRITE_RENTER_ID_LIST`、`META_ENCRYPTION_PROFILE`、`SENSITIVE_ENCRYPT`；
  - 敏感键 9 个：`JWT_PRIVATEKEY` / `JWT_PUBLICKEY` / `JWT_SIGNKEY`、`META_ENCRYPTION_ACCESSKEY` / `SECRETKEY` / `KEYID`、`SERVER_SSL_KEYSTORE_PWD`、`TEMP_META_FDN_REDIS_PASSWD`、`GUOMI_HMAC_KEY`。`common_render_keys.sensitive` 标记的键在各环境物化为 `kind=secret_env` 的敏感变量，出现在「敏感配置」（状态待填写），不进入共享 ConfigMap，不能设置公共默认值，填写后只以密文保存；
  - 资源申请参数 2 个：`APIGW_HOST`、`DOMAIN_BACKEND`（参考平台预置 `resource-application-config.csv`）。Schema 51 起二者只作全局配置的运行时键（公共渲染键，渲染到 `application-global.properties`）：基础设施配置项中的同名行在值已转入运行时值（或本就没有值）后删除，环境资源申请键的定义一并删除，新环境不再出现。
  - `EMPTY`（参考平台的「空值引用」）作为运行时输入渲染为空字符串，不需要填写。
  - 参考平台预置 `sys-secret-config.csv` 的其余 86 个敏感键属于 hops、hgc、ap 等其他产品，CNNC 制品不引用，不铺入，避免敏感配置出现大量无关的待填写项。
  - 启动时 `seedWorkspaceSpecs` 把新增铺底补到所有已有环境，已存在的同名行保持不变。
- 平台默认配置制品模板（`internal/configartifact/erp-*.properties`，`.13` 起）取自现网：30 个 ERP 二开单元的 `application-custom.properties` 共有 246 个属性，其中 233 个在所有单元取值相同（框架常量与 `${KEY}` 引用），作为模板的 `config_global`。按单元或环境不同的属性只保留能写成引用的：`application.appName`、`appfile_path` 由 `application.subAppId` 派生（现网 30/30 单元如此），`domainName.ccs` 等取多数单元的写法；`application.subAppId`（部署单元配置中填写）、`server.servlet.context-path`、`redis.host` / `redis.password` 由各应用自己的制品补充。口令、令牌与密钥类属性不再经 `j2c.*` 环境变量中转，而是按配置制品 1.5.1.B327 的写法放进 `config_secret`，引用 `IAM_OP_SECRET`、`JWT_*`、`SERVER_SSL_KEYSTORE_PWD`。已有平台仍保存原两行占位且未改过的，启动时替换为新模板并升版本（审计 `artifact_template.upgrade`）；改过的模板保留。制品属性名接受 Spring 列表下标（如 `meta.comp.message.mqs.sendTopicConfigs[0].topic`）。
- **配置状态**：已启用且有值显示「已启用」；已启用但没有值显示「待填写」（不会渲染）；来自集群快照、尚未确认的值显示「待确认」；其余为「未启用」。列表按有值在前排序（生效值、待确认、待填写、未启用），可按「未启用」筛选。
- **部署单元标识**（定义见 §2.1）：`ResolveOriginDU` / `ResolveRealDU` 按服务、应用的设置与参考平台 `SecretExportConstants` 映射表推导，渲染 `DU_NAME`（单元名）、`ORIGIN_DU_NAME` 与 `pcloud_subapp_name`（realDuName）。输入须符合 `^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`；只保存显式填写的值，留空即按规则推导，应用详情直接展示推导规则。
- **资源派生**（`delivery.DeriveResourceConfig`）：与参考平台的 `ConfigHandlers` 一致，只为配置制品实际引用、且环境中没有显式值的键派生。键表依据参考平台的 `HistoryConfigAdapter`：

| 来源 | 派生键 |
| --- | --- |
| GaussDB 绑定（每个数据源一组，按绑定顺序，第 N 个加后缀 `_N`；`20261204.1` 起一个数据源是没有其他数据库绑定建立在它之上的那条绑定——单元同时绑定 Gauss 集群、数据库、用户与 Schema 时只算 Schema 这一个；Gauss 集群只提供地址，除非它是唯一的数据库绑定） | `GAUSS_IP_PORT`、`GAUSS_URL`（仅第一个，`jdbc:opengauss://servers/db`，不带 schema）、`DATASOURCE_URL[_N]`（带 `?currentSchema=`；资源链上没有地址时取单元绑定的 Gauss 集群）、`GAUSS_USERNAME[_N]`、`DATASOURCE_USERNAME`（仅第一个）、`GAUSS_PASSWORD[_N]` 与 `DATASOURCE_PASSWORD`（密文；用户资源没有密码时取敏感配置 `gauss_password_<用户名>`） |
| Redis | `REDIS_URL`、`REDIS_PASSWORD`（密文） |
| Kafka（仅 2026-12-04 前的存量绑定；部署配置与资源台账已不含 Kafka，`KAFKA_SERVER` 在全局配置维护） | `KAFKA_SERVER` |
| etcd | `ETCD_URL`、`META_COMP_UIDGENERATOR_SERVERADDRESS`、`META_COMP_LITELOCK_ETCD_SERVERADDRESS` |
| MQS（`MQS_SERVER` 取 MQS TCP 地址 `servers`） | `MQS_SERVER`、`ERP_MQ_DESTINATIONDC`、`ERPMQ_MQS_DESTINATIONZONE` |
| OBS | `OBS_ENDPOINT`、`OBS_AK`、`OBS_SK` |
| IAM | `IAM_OP_SECRET` |
| 部署单元属性 | `APP_ID` / `PROJECT_ID`（取 `appId`）、`IAM_OP_ACCOUNT`（取 `opAccount`） |
| 其他 | `SERVER_PORT`：`TLS_ENABLE=true` 时为 `8443`，否则为 `8003` |

  - 参考平台把 `OBS_AK` 视为敏感项，而资源台账以明文保存 AccessKey：派生时以资源引用形式传递，不在每次渲染时重新加密，保证发布预览令牌稳定。
  - 渲染阶段不展开 `${...}` 占位符（现网保留了 2154 个未展开的占位符，由应用运行时解析）。`serviceCode.to.appId` 是环境级 APIG 映射，不是应用配置键，平台不派生。
- **配置治理**（环境 → 系统配置 → 配置工具 → 配置废弃与反查；维护需要 `environment.config`）：
  - 废弃规则（`config_deprecations`）：键名、截止时间（RFC3339，可空）、迁移提示（不超过 500 字）、状态 `active` / `resolved` / `disabled`。同一环境内键名唯一，重复登记即更新。发布门禁见 §8.3：截止时间已过阻断发布，未到期或未设截止的只在预览中告警。
  - 引用反查 `GET /api/environments/{id}/config-references?key=`：返回目录定义与占位引用、部署单元覆盖、配置制品引用和工作负载模板引用。`LIKE` 只用来缩小范围（转义 `%` 与 `_`），再用占位符正则逐条确认，只认 `${KEY}`、`${KEY:默认值}`、`${secret.KEY}`、`$(KEY)` 这几种对同名键的引用。
- **复核**：本节内容在合入前逐项对照参考平台反编译源码与现网快照核实，虚构或失真的部分已删除或改正，明细见 §14.2 REF-R*。

### 10.9 业务主线与部署单元统一（`.17` 起，持续收敛）
- **主线**：环境 → 基础设施（资源清单、资源台账、初始化参数）→ 部署单元（应用在环境中的实例）→ 配置（环境基础 → 项目 → 应用预置 → 单元覆盖 → 管控锁定）→ 发布（镜像发布按单元、配置生效按环境）。环境详情页签与交付概览中的发布准备清单都按这条线组织。
- **单元归属一致**：属于环境的命名空间中的工作负载一律是该环境的部署单元。
  - 托管单元只能从环境的部署单元入口创建（`POST /api/environments/{id}/app-bindings`，先预览后提交），通用 `POST /api/services` 在环境命名空间中创建托管服务时返回 `409`，提示改走环境入口；不属于环境的命名空间仍保留旧的档案式创建。
  - 纳管（`imports/apply` 与 `POST /api/services` 的 `image_only`）登记时即写入 `environment_id` 并标记为环境单元。
  - 迁移 29（`unify_environment_units`）：为缺失 `environment_id` 的服务补齐归属；把环境命名空间中的纳管服务与从未发布过的服务统一标记为环境单元。已发布过的旧式托管服务保持原渲染路径，避免存量清单变化。
- **单元在自己的页面编辑**（`.18`）：部署单元页是单元的唯一工作台，环境里不再有第二套单元编辑器。
  - 概览：状态、修订、目标与单元标识。显示 CCE 运行平台与共享配置包，DU 命名及应用标识、运维账号、服务编码、租户范围在原处编辑（`PUT /api/environments/{id}/units/{unit}` 只提交改动字段，留空即沿用应用或环境）。
  - 配置：本单元配置与敏感配置（环境配置视图固定到本单元）、生效结果、配置制品。资源与证书：有序资源绑定（可逐项检测）与证书引用。可绑定资源由 `GET /api/environments/{id}/binding-resources` 提供，不再加载整个环境的单元目录。工作负载：部署规格与对象清单（模板切换、集群预检）。发布：发布记录与规格修订。运行与线上：运行状态、线上配置、配置漂移。
  - 页头可切换同一环境的其他单元，并保持当前页签；有未保存修改时先确认。旧书签（`?tab=spec`、`manifest`、`bindings`、`effective`、`live-drift` 等）自动落到对应页签与视图。
- **环境的「部署单元」页**：按「项目 → 应用 → 实例」分组列出全部单元，显示命名空间、生命周期、发布条件（就绪 / 待补 N 项 / 核验后可发布）、镜像与最近发布，可按生命周期筛选、为应用新增实例（托管或纳管）、登记快照工作负载、对待核验单元在线核验，点击单元进入单元页。原「对象预览」页并入单元页，旧链接带 `unit_id` 时直接打开该单元的对象清单。
- **后续收敛（规划）**：环境级默认值取代按命名空间保存的部署档案（`environment_profiles`）；旧配置集、结构参数集、环境预置停止读写并迁入环境目录；铺底同时把环境配置交付模式与配置层对齐现网（§10.7）。

### 10.10 现场铺底包（Schema 41–42，`.13` 起）
- **用途**：新装平台默认带上现场的环境。现场铺底包（`swr-site-seed-v1`）放在 `<data_dir>/seed/`（配置项 `seed_dir` 或环境变量 `BUILDER_SEED_DIR` 可改），由 `site-seed.json` 与各环境的集群快照文件组成。平台每次启动、完成其余引导后检查该目录，按环境逐个铺底；`site_seed_receipts`（包名 + 环境编码唯一）记录已完成的环境，之后不再重复，管理员删除或修改环境后也不会被重新铺回。
- **生成**：`scripts/site-seed.py` 只用 Python 标准库，输入站点定义（环境编码、名称、级别、对应快照与导出表前缀、集群连接名）、CCE 快照目录与参考平台导出表目录（`<前缀>-global-config-*.xlsx`、`<前缀>-deploy-arch-*.xlsx`），输出目录权限 0700、文件 0600，另附 `report.json` 说明取舍。包与输入都是现场数据，只在现场与 `artifacts/` 保存。
- **只铺真正用到的键**：
  - 现网工作负载挂载的共享配置包（`production-deploy-config` 的 `application-global.properties` / `application-iac.properties`）中的属性。所有被挂载的包取值相同的记为环境值；取值不同的按挂载该包的工作负载所属项目记为项目覆盖（`level='project'`）；同一项目的工作负载挂载了取值不同的包时不铺，写入报告。
  - 标准部署包的 CCE 模板（`pkg/image|global|secret/k8s`）读取的输入：`image.deploy.*`、`image.hpa.*`、`TLS_ENABLE`、`config.tenantid`、`configcenter.url` / `region`、`docker.env` / `version`、`guomi.*`、`APM2_*`、`SW_CONFIG`、`KMS_SERVICEBASE_URL`、`RASP_*`、`schema.suffix`、`hwenvironment`、`slice_id`、`log4j2.content`（平台键名 `log4j2-std.xml`）等。取值来自该环境的参考平台导出表；导出表没有而该环境全部工作负载取值一致的，用工作负载的值。
  - 导出表中其他产品（AP、MRS、DGC 等）的键不铺。示例站点三个环境的导出分别有 266 / 265 / 250 个键，铺入 45–47 个工作负载用到的键与 37–38 个模板输入。
  - 部署架构导出（DeployArch）只用来给环境的资源项取现场的实例名（如 Redis 集群在参考平台中的实例名）。
- **敏感值**：包内不出现敏感值。快照已隐藏的值与键名像口令、密钥、令牌且不是引用的值，只声明为敏感键（无值）；加载时敏感键一律不写值，由管理员在敏感配置中填写。
- **加载顺序**（单个环境一个事务链，任一步失败不写回执，下次启动重试，每一步都可重复执行）：
  1. 环境：编码不存在时经 `POST /api/environments` 同一处理函数创建；已存在时沿用。沿用的环境还没有命名空间、资源选择与部署单元时把级别改为包内级别并审计，否则级别不一致视为失败。
  2. 集群快照：按包内集群连接名找到唯一的集群，经 `cce-baseline` 的预览与确认导入（§10.7）。
  3. 快照中的工作负载登记为待核验部署单元（§3.5）。
  4. 配置值：只写没人定过的行，即没有值、继承公共库或由快照提议而未确认的行；已锁定、管理员填过值或敏感的行保留。同一个键在多个类别都有环境级行时（如结构参数）全部写入，避免旧的快照提议压过包内取值。项目覆盖写入前，快照为整个环境提议的同键取值会被清空。
  5. 资源项名称：仍是平台初始名（`<环境编码>-<类型>`）的改为包内的实例名。
- **审计与操作者**：写入以「现场铺底」名义审计（`environment.site_seed.apply`、`environment.create`、`environment.cce_baseline.apply`），需要归属账号的记录挂在第一个启用的平台管理员名下。多副本同时启动时以事务级咨询锁排队，后到的副本直接看到回执。
- **失败不影响启动**：包格式错误、摘要不符、集群连接缺失或级别冲突只记日志与该环境的错误，平台照常启动；修正包或环境后重启即可补做。
- **现场使用**：离线部署的数据目录是宿主机的 `<安装根目录>/data`（默认 `/data/swr-build/data`，挂载到应用容器的 `/var/lib/swr-v4`）。首装包或重置包带有 `seed/` 时由 `install.sh` / `reset.sh` 放入 `data/seed/`；已运行的实例也可把包内文件复制到 `data/seed/` 后重启应用容器。重置包（`scripts/package-reset-arm64.sh` 组装：代码包、`reset.sh`、`common.sh`、`seed/`、手册与 `SHA256SUMS`）用于清空旧数据后重新初始化，见 `docs/ARM64离线部署.md`「清空数据重新初始化」。
- **Schema 42**：Schema 35 公共库中的 89 个键（APIG、CRM、LiveEvent、LiveFlow、租户网络等产品键）没有任何现网工作负载、ERP 配置制品或标准部署包的 CCE 模板使用，退役：各环境里仍只继承空公共值、未改过的行随之删除；有值、锁定、绑定、改过版本或有单元覆盖的行保留为环境自己的配置（不再继承）。

## 11. 前端信息架构、交互与视觉规范

### 11.1 设计原则与文案规范
1. **围绕工作流组织页面**：主线为「项目 → 应用 → 构建 → 环境与命名空间 → 服务 → 发布 → 运行」，每个页面直接回答三件事：当前状态、变更内容、下一步做什么。
2. **先结论后明细**：状态与告警置顶；日志、YAML 与历史放进标签页或弹窗。
3. **概念处处一致**：同一对象全站名称一致、状态色调一致；时间统一为 `Asia/Shanghai`；字节数 `<1024` 显示为 `字节`，否则用 `KB/MB/GB/TB`。
4. **默认安全**：危险操作二次确认；敏感明文默认掩码、不回填；按钮按权限显隐，最终授权以后端为准。
5. **文案克制**（用户 2026-11-27 明确要求“减少页面的废话”）：
   - 不展示内部实现细节，例如连接版本号、“与本次同一版本”、“实际仓库 `*.v*`”。
   - 表单只保留标签与校验信息；确需说明时不超过一行，优先放进 tooltip。
   - 占位符不得使用特定客户的数据（如真实组织名）。
   - 告警条只用于需要用户处理的错误或风险，并且必须给出处理入口，格式为“原因 + 去哪里处理”。
6. **一个能力一个主入口**：同一能力只保留一个主入口，其他位置只展示状态与链接。**【缺口】** 现状采集目前出现在 4 个页面（P2-5）。

### 11.2 信息架构、侧栏导航与全局搜索
- 环境管理和整组平台管理仅在平台管理员侧栏显示。普通账号打开应用详情时直接看到部署实例，项目详情优先展示有权查看的应用目录。管理页直链返回无权访问，发布预览保留变更对象、镜像摘要及执行结果，渲染 YAML、配置来源和资源参数仅向平台管理员返回。
- **四大分组**（强制改密状态下自动清空侧栏，锁定在 `/account/password`）：
  1. **工作空间**：`工作台`（`/workbench`）、`待办中心`（`/inbox`，顶栏铃铛显示待办数）。
  2. **构建与发布**：
     - `镜像构建`：默认进入 `/build`，页内可直接跳转 `/jobs`；只有查看权限时直达 `/jobs`。
     - `发布中心`（`/releases`）。首页列发布记录，同一服务的发布按编号倒序。发起发布时按项目、应用、服务选择目标，再进入与部署单元共用的版本和预览表单。服务登记、配置与运行在部署单元管理。记录与部署单元的桌面表格和移动卡片都按项目、应用、服务显示。来自构建记录的链接保留应用和构建版本。
  3. **应用与环境**：`应用管理`（`/products`，项目 → 应用两级树）、`环境管理`（`/environments`）、`部署单元`（`/services`，跨环境的单元列表，含生命周期列）。
  4. **平台管理**：
     - `基础设施`（`/connections`：镜像仓库 / 集群连接）；
     - `配置模板`（`/templates`，仅全局 `config.manage`：工作负载模板 / 应用配置制品模板 / 公共默认值，`20261203.2` 起公共默认值从环境详情移到这里）。「环境预置」已下线（`20261202.7`）：`/presets` 与 `/settings?tab=presets` 重定向到工作负载模板，新建环境不再有预置步骤（第 3 步为「基础目录」），环境详情不再有「套用环境预置」，`/api/presets*`、`/api/environments/{id}/apply-preset*` 与创建时的 `preset_id` 一并移除（传入 `preset_id` 返回 400）；已有环境沿用的预置数据只读保留；
     - `用户管理`（`/users`、`/roles`、`/bindings`，页顶一级页签切换账号 / 角色 / 授权；`20261203.2` 前名为「访问控制」）；
     - `系统管理`（`/settings`、`/audit`、`/recycle`，页顶一级页签切换参数设置 / 操作审计 / 回收站，`20261203.2` 起；此前三者各是侧栏一级入口）。操作审计的模块名随之改为「用户管理」「系统管理」。
- **标题**：列表页通过面包屑展示主标题，详情页展示对象标题；浏览器标签格式为 `${title || "SWR"} · ${siteName}`。
- **全局搜索（`WorkspaceSearch.vue`）**：
  - 调用 `GET /api/workspace/search`，`220ms` 防抖。平台管理员可检索环境管理页，普通账号可检索已授权项目、应用与部署单元。
  - 按 `/` 聚焦（输入框聚焦、IME 组合输入、按修饰键、模态弹窗打开时不响应），上下键选择，回车定位，Esc 收起；
  - 无相关查看权限、处于强制改密状态或打开全页编辑器时隐藏。
- **页面层级**：环境详情默认打开「交付概览」，另有 4 个业务页签，非日常工具收进“更多”（§10.2），其中「部署单元」页签为分组单元列表与部署模板（环境工作负载模板、应用部署模板与环境模板库）；平台管理员的部署单元详情有 6 个页签（概览、配置、资源与证书、工作负载、发布、运行与线上，纳管与待核验单元没有配置和资源页签，§10.9）；应用详情的「部署实例」页签列出该应用在各环境的单元。
- **应用中文名称**：应用管理列表、产品树、应用详情、构建页、服务列表、全局搜索、服务归属条与现状快照，都显示为「名称（中文名称）」或单独一列。批量设置入口在「应用管理 → 选中项目 → 批量设置中文名称」。

### 11.3 视觉令牌（以 `web/src/styles/tokens.scss`、`index.scss`、`overlays.scss`、`environment.scss` 为准）

| 类别 | CSS 变量 | 取值 | 用途 |
| --- | --- | --- | --- |
| 品牌主色 | `--el-color-primary`；`--hi-brand-gradient` | `#1d63f0`（`dark-2 #174fc0`，`light-9 #e8effe`，主按钮悬停 `#3a77f2`）；渐变 `#4f8cf7 → #1d63f0 → #1748c4` | 主操作、链接、当前导航；渐变用于侧栏品牌标、顶栏头像和登录页 |
| 状态语义色 | `--el-color-success` / `warning` / `danger` / `info` | `#16834f` / `#f57c00` / `#d93026` / `#64748b`；`--el-color-error-*` 映射到 danger 色阶 | 图标、状态点与填充（配合 `--hi-p1..p4` / `--hi-ok` / `--hi-unknown` 浅底） |
| 状态文字色 | `--el-color-*-dark-2` / `--hi-warning-text` | 进行中 `#174fc0`、成功 `#12693f`、警告 `#a84d00`、失败 `#ae261e`、中性取 `--hi-text-2` | 浅色标签与浅色告警的文字；在各自浅底上对比度均不低于 4.5:1（WCAG AA） |
| 页面与表面 | `--hi-bg-page` / `card` / `soft` / `hover` | `#f4f6fa` / `#ffffff` / `#f6f8fb` / `#f2f6ff` | 页面底色、卡片、柔和底与表头、行悬停；条纹行用 `--el-fill-color-lighter #f9fafc` |
| 文字层级 | `--hi-text-1` / `2` / `3` / placeholder | `#1d2129` / `#4e5969` / `#657386` / `#717d8d` | 正文、次文字、辅助说明、占位 |
| 边框、阴影与聚焦 | `--hi-border` / `border-light` / `--el-border-color`（悬停 `-hover`）；`--hi-shadow` / `shadow-hover` / `focus-ring` | `#e5e8ef` / `#eef0f4` / `#d9dee7`（`#b6bfcc`）；`0 1px 2px rgba(16,24,40,.04)` / `0 8px 24px -6px rgba(16,24,40,.14)` / `0 0 0 3px rgba(29,99,240,.14)` | 卡片、分隔与控件描边；输入框、下拉框、文本域聚焦时外加 3px 聚焦环（校验失败时为红色） |
| 壳层几何 | `--hi-sider-width` / `collapsed` / `header-height` | `220px` / `64px` / `56px` | 白底侧栏：顶部渐变品牌标；选中项 `#eef4ff` 底，项内左侧加 `3px` 主色竖线；底部显示 `version`。顶栏头像为渐变圆标 |
| 字体族 | `--el-font-family` / `--hi-font-num` / `--hi-font-mono` | 英文、中文和正文数字使用系统 UI 字体，配置键、资源项 KEY、命名空间与单元名称同样使用正文字体（`.config-key`，与参考平台列表一致）。指标数字使用数字字体栈。等宽字体栈只用于代码、镜像地址、摘要与日志，不含 Lucida Console。 | 正文、指标、镜像地址、摘要、YAML 与日志 |
| 字号阶梯 | `--hi-type-title` / `body` / `label` / `caption` | `16` / `14` / `13` / `12px`；对象标题 `22px`（手机 `19px`），页内编辑器标题 `22px`（手机 `20px`），环境工作区头部 `16px` | 区块标题、正文、表单与表格、辅助说明 |
| 间距与圆角 | `--hi-gap` / `panel-y` / `panel-x`；`--hi-radius` / `radius-sm` | `16` / `18` / `20px`（手机 `16` / `14px`）；卡片 `10px`（环境工作区与页内编辑器相同）、控件 `6px`、告警 `8px`、导航项 `8px`、弹窗 `12px`、登录卡片 `20px` | `4px` 基准栅格 |
| `z-index` | 粘性操作列 `1`、吸顶提交栏 `2`、页内编辑器底栏 `3`、顶栏 `10`、搜索下拉 `20`、无障碍跳转 `3000` | — | 避免遮挡冲突 |

组件层约定（Element Plus 覆盖集中在 `index.scss`，选择器比库多一层或加 `:root` 前缀，不依赖样式表加载顺序）：
- **表格**：全站表头统一为柔和底 + `600` 字重次级文字，正文用一级文字；环境工作区表格保留条纹行与网格线。只有表头的空表不显示固定列阴影。
- **标签与告警**：浅色标签不描边，浅底配深色文字；`info` 告警改为品牌蓝浅底，各类告警加对应色阶 `light-8` 描边，图标保持基础色。
- **导航层级**：一级用下划线标签（`family-links` 第一级、`SectionNav`）；二级用分段控件（`family-links` 第二级；页内分类可用 `SectionNav class="is-pill"`）。访问控制的账号 / 角色 / 授权是一级页签，面包屑在首页「账号」上同样显示「访问控制」上级。
- **状态计数筛选（`StatusFilter`）**：胶囊形单选标签，带色点与数量，键盘左右键切换。用于账号状态、授权状态、审计时间范围和回收站展示方式。
- **列表筛选（`SearchForm`）**：环境工作区内（或传 `inline`）筛选条件排成一行，标签只保留给读屏，屏幕上由占位文字说明条件；页面传入条件草稿 `values` 时每次修改约 300 ms 后自动生效，不再显示「查询 / 重置」，有条件时才出现「清空筛选」。`ListSearch` 用 `instant` 开启同样的行为（环境目录）。没有传 `values` 的页面保持原来的查询 / 重置按钮。
- **配置行内编辑（`.11`）**：状态列的开关写明「启用 / 停用」（「锁定 / 未锁」开关已随锁定取消）；按键与确认规则见 §11.5「列表编辑」。没有值的敏感键直接显示新值输入框；有值时才提供「保留 / 填写新值」。铺底键的分组不能在行内改写，自定义键可以。批量修改模式下新增、导入导出与配置生效暂时隐藏，底部为「已修改 N 项 · 放弃 · 保存」（`.13` 起，原「保存 N 项修改」按钮取消）；批量启用 / 停用放在选择栏。基础设施配置项的取值方式（填写值 / 绑定资源 / 设为待填写）放在取值列内，分组列只读；固定分类的页面不把分类算作筛选条件。公共默认值页面对敏感键不提供「编辑默认」，改为「填写敏感值」直达敏感配置。
- **其余环境页（`.12`）**：部署单元的「部署单元关联资源」（`20261202.3` 起与参考平台一样逐单元维护，取代应用级「应用关联资源」）在表格上方汇总「N / 12 项已关联」；渲染模板左侧的输出文件列表显示每个文件的输入项数，有待填写项时标出「缺 N」，输入行的待填写与敏感用色标；资源台账的行内编辑在表单末尾也提供「保存 / 取消」，Ctrl / ⌘ + 回车保存、Esc 取消；旧配置集的搜索即时生效并去掉与页签重复的标题；配置迁移检查的变化明细折叠显示。
- **滚动容器**：只有 `main.content` 滚动。它同时是绝对定位元素的包含块，读屏用的隐藏文字（`.visually-hidden`）等绝对定位内容不会撑高整个文档、带着侧栏和顶栏一起滚动（角色页曾因此出现双重滚动与底部空白）。
- **平台管理各页编排**：
  - 参数设置（`20261202.6` 起）为单页：通用设置、构建配置、安全策略三组卡片依次排列（各有图标与说明，修改过的组描边并标「已修改」），底部常驻操作条显示「有 N 组修改未保存 / 所有设置均已生效」并提供撤销与保存；一次保存把各组改动的字段合并为一个请求（`PUT /api/system/settings` 支持多组）。通用设置包含平台名称和应用发布开关，构建配置包含最大并发、上传上限和构建超时，安全策略包含密码最少长度、会话有效期和默认初始密码。`?tab=build` / `?tab=security`（审计中的「查看系统设置」）滚动到对应分组。数值校验使用当前服务端范围，默认初始密码只显示配置状态。
  - 账号：头像加「显示名称 / 用户名」合并为一列，另有授权概况、状态（已启用 / 待改密 / 已停用）与最近登录列。可勾选多个启用的账号后「为所选账号授权」；未授权的账号和「更多 → 授予角色」直接打开授权向导。点击账号打开详情抽屉（基本信息、权限概览、最近操作），权限概览按全平台 / 项目 · 构建 / 环境 · 发布分组列出能做什么，可就地新增授权。编辑与重置密码使用弹窗；重置结果中的随机密码只显示一次，可一键复制。批量导入后「前往授权」会把导入的账号一次带入授权表单。
  - 角色：左侧按「全局 / 构建 · 按项目授权 / 发布 · 按环境授权 / 生产 · 单独授权 / 已停用」分组的角色列表（显示获授权账号数，可搜索），右侧为角色详情（授予方式、仅生产、旧角色标记）与按权限分组的矩阵（已授予打勾，隐含权限标注来源）。可授予的角色提供「授予此角色」，打开预选该角色的授权向导。编辑器使用分组勾选，选中权限时自动带入隐含权限，不能授予的权限置灰；内置角色只能「复制为新角色」。
  - 授权：关键词、作用域、角色筛选，状态计数标签与「只看生产授权」。新增授权使用向导：选择账号 → 按业务线分组的角色卡片（可多选，已选角色显示为可移除的标签）→ 授权范围按所选角色分组（全平台角色无需选择；项目角色选项目；环境 / 命名空间角色按环境或命名空间多选并可限定范围；仅生产角色单独一组、只列生产目标；非生产角色选到生产目标时提示授权后可见该生产目标、操作仍需生产授权）→ 有效期与说明；右侧预览实时显示账号 × 角色 × 对象将新增的条数、各角色范围、限定与将跳过的已有授权（带角色名），确认按钮写明条数。列表的授权范围列在限定的授权下写明「限 命名空间 … · 应用 …」，权限说明同样标出。列表可勾选后批量续期（各自延长 30 / 90 / 180 天或改为长期）与批量撤销；单行「续期」下拉直接显示延长后的到期日；「修改」打开完整的修改表单（账号只读，可改角色、授权范围与对象、限定范围、有效期与说明，保存前列出将发生的变化）。新建或续期的记录高亮一次。
  - 个人账号新增「我的权限」页签，列出本人的有效授权与生产提示。
  - 审计：时间快捷范围（今天 / 近 7 天 / 近 30 天 / 自定义）与「隐藏登录与退出记录」；详情改为右侧抽屉，展示变更前后对照、权限增减与关联对象；按当前筛选导出。
  - 回收站：默认按删除批次展示（起始对象及连带对象统计），可整批恢复；「按对象」视图保留逐个勾选与批次筛选。
- **其他控件**：分页当前页用 `light-9` 浅底；下拉菜单与下拉选项为内缩圆角项；空状态沿用 Element Plus 插画，填充改为蓝灰；带右侧按钮的数字输入框左对齐；保留原生下拉的位置（分页条数、渲染模板的单元与文件选择）使用 `.native-select`，外观与 Element Plus 输入框一致。
- **操作列**：所有表格的操作列居中并在两侧留白。`DataTable` 的操作列（`.13` 起为 CSS Grid 固定列）、仍手写的 `el-table-column`（`class-name="operation-column"`）与 `.env-sheet` 表格的操作单元格共用一组规则；行内操作一律使用文字按钮，次要操作收进「更多」。状态一律用色标标签，不用纯文本。
- **工作台指标卡**：图标按对象区分色调（项目蓝、应用靛、服务青、待审批橙），悬停时卡片上浮。
- **登录页**（`Login.vue`，`20261202.8` 起精简）：居中的单张卡片，只有品牌标识、平台名称、用户名、密码与「登录」按钮，不放定位语、能力介绍或帮助说明。
  - 提交时同时检查用户名（去空格）和密码，错误显示在各自字段下方；顶部告警只显示服务端返回的原因。
  - 密码框检测到大写锁定时给出提示；`prefers-reduced-motion` 下取消入场动画。
  - 页面不显示版本号：登录页、侧栏底部都不展示；登录前的 `GET /api/auth/config` 只返回平台名称，发布号仍由 `/healthz` 供运维核对。

### 11.4 `StatusTag` 五态语义（`StatusTag.vue` + `format.ts`）

| 色调 | 覆盖状态 | 中文 |
| --- | --- | --- |
| `success` | `success`、`connected`、`approved`、`ready`、`completed` | 成功、已连接、已批准、已就绪、已完成 |
| `primary` | `active`、`running`、`uploading`、`applying`、`verifying`、`queued`、`waiting`、`deploying` | 进行中、执行中、上传中、下发中、检查就绪、排队中、待下发、已创建发布单 |
| `warning` | `pending_approval`、`unknown` | 待审批、结果待核对 |
| `danger` | `failed`、`rejected`、`disconnected` | 失败、已拒绝、未连接 |
| `info`（回退） | `cancelled`、`skipped`、`unverified`、`draft` 及其他 | 已取消、已跳过、未验证、草稿（空值显示 `—`） |

视觉上为浅底胶囊加前置 `6px` 状态点：状态点用基础色，文字用上表「状态文字色」。正在执行的状态（`active`、`running`、`uploading`、`applying`、`verifying`、`deploying`）的状态点带呼吸动画；`queued`、`waiting` 不动；`prefers-reduced-motion` 下全部静止。

禁止在界面上裸露英文枚举。

### 11.5 布局、响应式、列表、表单与覆盖层
- **浏览器支持**（`20261208.1`）：Chromium 内核的 Microsoft Edge / Chrome 88 及以上（现场为 Edge 92，以 Chromium 92 实测 40 个页面、10 个弹窗与主要操作）。构建目标 `es2020` + `chrome88`/`edge88`（`vite.config.ts`）；`dvh` 等动态视口单位由 PostCSS 插件 `scripts/viewport-unit-fallback.mjs` 改写为 `vh`，原值放进紧随其后的 `@supports (height: 1dvh)` 规则（样式变量和含 `var()` 的值在读取样式表时不校验、使用时才失效并取初始值，前置一条回退写法不起作用；`20261208.1` 的弹窗内边距与高度上限因此在旧浏览器里为 0 / 不限）；样式表以外（模板、脚本里的行内样式）不写 `dvh`；样式不用 `:has()`（由组件给出 `is-empty`、`has-primary-action`、`has-editor`、`data-fields` 等类与属性，页框类由 `usePageFrame` 给出）；`at`、`findLast`、`Object.hasOwn` 在 `src/polyfills.ts` 按需补齐（单独成块，入口最先加载）；深拷贝用 `cloneData`（JSON）而非 `structuredClone`；查询串用 `URLSearchParams.toString()` 判断是否为空，不用 `size`（Chrome 113 才有，旧版 Edge 曾因此把所有请求的参数丢掉）。`tests/browser-compat.test.ts` 扫描源码中 Chrome 88 之后才有的选择器与接口并校验以上兜底；页面加载时 `public/browser-check.js`（ES5）发现过旧浏览器（含旧版 Edge、IE）即在顶部提示升级。
- **高度与执行输出**：外壳固定 `100dvh`（旧浏览器取 `100vh`），主内容区滚动。构建工作区、构建详情与发布详情共用 `ExecutionOutput`：浅灰底，等宽文字，独立滚动，支持复制与跟随。
- **响应式**：

| 宽度 | 行为 |
| --- | --- |
| `>= 1440px` | 标准桌面 |
| `768–1280px` | 紧凑工具栏 |
| `<= 1100px` | 构建页改为上下布局 |
| `768–1050px` | 顶栏隐藏次级面包屑与用户名，搜索框收缩到 `140–225px` |
| `768–1023px` | 平板默认收起侧栏，状态记在 `localStorage['swr-v4:tablet-collapsed']` |
| `<= 767px` | 移动端抽屉导航、`44×44` 搜索按钮；列表转为卡片记录，卡片内可直接编辑和保存；表单单列 |

  容器查询：`search`（`780/470/455/280px`）、`environment`（`870/650px`）。
- **列表（`DataTable`，`web/src/components/list/`、`web/src/composables/list/`，`.13` 重写）**：
  - 服务端分页列表统一使用 `DataTable`，筛选用 `SearchForm` / `ListSearch`，分页用 `ListPager`。宽屏为表格：每行是同一列模板的 CSS Grid，弹性列按最小宽度比例分配剩余宽度；选择、序号、操作列固定，只在有内容滚到其下方时显示阴影；表头吸顶，截断的单元格共用一个悬停提示。窄屏（`<= 767px`）为卡片。环境工作区内的列表在自身框内滚动，表头、分页栏、批量修改条与步骤导航保持可见。
  - 长列表的分页栏停靠在可视区域底部，显示总数和桌面记录区间，窄栏可输入页码或选择每页条数。筛选和更改每页条数回到第 1 页。
  - 首次加载显示占位行，不显示遮罩；重新加载保留现有记录并显示轻量加载态。保存成功的行闪烁一次（减少动态效果时为静态底色）。
  - 选择：`selectable` 打开选择列，`v-model:selected` 为本页所选行；有选择时在表头位置显示统一选择栏（本页全选、「已选择 N + 计量词」、页面经 `#selection` 提供的操作、取消选择）。重新加载、翻页或筛选清空选择。
  - 键盘：带编辑或选择的列表中，同一时间只有一行在 Tab 顺序里；↑ / ↓ / Home / End 移动，Enter 或 F2 打开编辑，空格勾选。
- **列表编辑（`useRowEditor`）**：
  - 页面声明行如何生成草稿（`draft`）与如何保存（`save`），可选 `prepare`（打开前加载详情）、`validate`、`canSave`、`writable`（只读打开时显示「关闭」）、`guardQuery`（需要确认的 URL 键），交给 `DataTable` 的 `editor`。
  - 列以 `editor` 声明单元格编辑器（`text`、`textarea`、`number`、`select`、`switch`、`password`），支持 `required`、`validate`、`disabled`、`when`、`placeholder`、`options`；复杂单元格用 `edit-<字段>` 插槽；放不下的字段用 `#row-editor` 在行下展开表单（底部同样为「取消 / 保存」与快捷键提示）；`#editing-actions` 在操作列追加按钮；`#row-detail` 按 `detail-key` 在行下展开详情。
  - 单行编辑：「编辑」、双击行或在聚焦行上按 Enter / F2 打开，焦点落到第一个文本输入，操作列变为「取消 / 保存」。单行输入中 Enter 保存，多行输入与行下表单用 Ctrl / ⌘ + Enter，Esc 取消（下拉展开时先收起下拉）。保存中锁定输入；未修改直接收起。校验信息显示在单元格下（`role="alert"`、`aria-invalid`、`aria-describedby`），焦点移到第一个出错的输入；整行问题与保存失败显示在行下并保留草稿。保存后静默刷新、该行闪烁，焦点回到打开编辑的按钮或行。
  - 有修改时，取消、打开其他行、翻页、筛选、切换页签或离开页面都先确认「放弃未保存的修改？」。
  - 批量修改（页面提供 `saveBatch` 时，目前为环境配置）：本页可编辑单元格直接成为输入框，改动的单元格带底色与角标，行操作出现「还原」，列表底部吸附「已修改 N 项 · 放弃 · 保存」（N 按行计）；失败的行保留修改并在行下说明原因（批量接口目前整体成功或整体失败，失败时在底栏给出一条说明）。批量模式中打开单行编辑，「确定」把修改并入批量。
  - 窄屏卡片使用同一套编辑：编辑器在卡片内，编辑中的卡片显示全部可编辑字段。新建记录仍使用弹窗。
- **轮询与缓存**：
  - 环境公共配置、模板输入、发布中心及待办中心将页码保存在 URL。公共配置和模板输入还分别保留搜索条件与输出文件，刷新或返回可恢复查看位置。部署单元导航树独立滚动，窄屏上方选择单元、下方查看详情。
  - 后台定时轮询的页面（`Inbox` 15s、`Delivery`、`EnvironmentPreparations`、`EnvironmentReleases`）静默刷新，不闪烁遮罩；网络瞬断时只显示告警条。
  - 对象增删改与恢复后调用 `invalidateWorkspace()`，刷新 `30s` TTL 的 `/api/workspace/context` 缓存。
- **请求超时（`web/src/api/http.ts` 的 `timeouts`）**：读取默认 `20s`；写操作默认 `90s`（集群预检、纳管分析与登记、接管预览等需要逐个访问集群）；集群类读取（发布预检 `release-target?validate=true`、集群命名空间发现）显式使用 `90s`；表单上传 `120s`，构建上传 `30m`。写操作超时提示“请求等待超时，结果未知，请刷新核对后再操作”，避免盲目重复提交。
  - 构建记录（`/api/jobs`）、发布记录（`/api/deployments`）和发布候选（`/api/services/{id}/builds`）均使用数据库 `COUNT` 与 `LIMIT/OFFSET`；权限、关联对象、关键字、状态和审批条件先于分页。工作台汇总及其余低频列表仍保留既有读取方式，后续按数据量优化。
- **表单与脏状态（`useLeaveGuard` / `useDraft`）**：
  - 业务表单使用顶置标签。个人账号和参数设置使用 `Fields` 行式表单，桌面标签宽 `148px`，手机标签位于控件上方。
  - 下拉框在 `change` 时校验，文本校验 `whitespace: true`。
  - `useLeaveGuard` 统一离开确认：路由离开、页面声明的查询键变化和关闭标签页时，有未保存修改先确认，确认后丢弃；`useDraft` 在其上按草稿快照判断修改，弹窗关闭与列表编辑的取消同样先确认。
- **弹窗宽度阶梯**：

| 层级 | 组件 | 宽度 | 场景 |
| --- | --- | --- | --- |
| 确认 | `confirmAction()` | `440px` | 放弃草稿、停用发布等危险确认 |
| 简表单 | `EditorDialog size="small"` | `560px` | 新建 / 编辑账号、重置密码、修改授权有效期、CCE 测试、新建模板 |
| 常规 | `size="medium"` | `640px` | 回收、发布、审批、证书、Excel 上传 |
| 长表单 | `size="large"` | `760px` | 新建项目、资源登记、环境基本资料、回滚、构建预览 |
| 宽表 | `size="wide"` | `960px` | Excel 逐行预览、工作负载模板编辑、角色编辑（分组权限）、授权向导（含右侧预览） |
| 详情抽屉 | `el-drawer` | `440–480px` | 账号详情、审计详情 |
| 页内编辑 | `presentation="page"` | 正文最大宽度 `1160px` | `/environments*`、`/connections`、`/templates` 下的新建与编辑 |

- **页面细节约定**：表格与工作台的空状态贴近顶部（`padding-top: clamp(32px, 10vh, 88px)`），不沉到全高卡片底部；`Account` 等短表单的操作按钮紧随最后一个输入框，与输入框左缘对齐；文件选择统一使用按钮加文件名，不直接露出原生控件；配置键使用正文字体；时间一律经 `formatValue` 格式化；窄屏下环境子页签条可横向滚动，右缘渐隐提示还有内容，切换后自动把当前页签滚入可见区域。
- **错误展示**：前端 `ApiError` 提取 `code` 与 `requestId`。通用提示用 `errorMessage()`；构建与服务详情中的关键诊断用 `requestErrorText()`，附带请求编号。

---

# 第三部分 · 数据与交付

## 12. 数据架构

### 12.1 Schema 1–53 演进（`internal/store/migrations.json`）

| Schema | 迁移标识 | 核心演进 |
| --- | --- | --- |
| 1 | `v2-postgresql-baseline` | 身份、会话、API 令牌、角色授权、审计、项目 / 应用 / 构建任务、集群 / 命名空间 / 服务 / 发布与审批基表 |
| 2–4 | `v2-environment-profiles...` / `manifests` / `patch-script` | 环境档案、Ingress 档案、证书与版本、配置集与版本、发布清单与补丁记录 |
| 5–6 | `v2-resource-management...` / `parents` | 资源与版本、服务资源绑定（`alias`）、环境预置、父子资源 `parent_id` |
| 7 | `v2-soft-delete` | 12 张核心表引入 `deleted_at` 与部分唯一索引 |
| 8–10 | `v2-environments...` / `parameter` / `v3-config-levels` | 独立 `environments`、配置发布批次、结构参数集 / 版本、配置集 `level`、预置版本与迁移评审 |
| 11–13 | `v4-environment-delivery...` / `catalog` / `version-pins` | 申请 / 选择 / 检测 / 准备、`resource_dependencies`、`environment_catalog`、工作负载归属、接管与资源版本固定 |
| 14–15 | `environment-deployment-unit...` / `app-templates` | 锁定项 `locked`、部署单元配置与证书挂载、`environment_app_templates` |
| 16 | `versioned-workload-templates-and-environment-resource-slots` | `workload_templates` / `workload_template_versions`、`environment_resource_slots`、`deployment_object_receipts` |
| 17 | `delivery-connections-and-immutable-targets` | `registry_connections`、`registry_push_versions`、`deployment_cluster_snapshots`、集群多环境标签与测试记录 |
| 18 | `application-config-artifacts-and-cce` | `app_config_artifacts`、CCE 集群字段与 `cce_cert` / `cce_ak_sk` 认证类型 |
| 19 | `erp-workload-template` | 内置模板 #1 升级为「ERP标准工作负载」v2 |
| 20 | `environment-erp-image-builds` | 环境 `erp_base_image`、应用 `build_profile`、任务的 ERP 字段 / `request_key` / `cancel_requested` |
| 21 | `account-import-receipts` | `user_imports` 批量建号幂等回执 |
| 22 | `business-object-recycle-and-build-leases` | `jobs` 租约与 `fencing_token`、`custom_roles` 代理主键、回收站三表 |
| 23 | `pinned_release_plans_and_execution_receipts` | `deployments` 目标键 / 基线 / `release_phase`、`services.active_deployment_id`、`deployment_active_targets`、`deployment_execution_steps` |
| 24 | `erp-workload-exec-pre-stop` | 「ERP标准工作负载」v3：`pre_stop_action: "exec"` 与 `java_opts_refs: true` |
| 25 | `application-config-artifact-template-and-drafts` | `config_artifact_template` 与 `app_config_artifact_drafts` |
| 26 | `performance-and-worker-indexes` | 21 项覆盖队列租约、外键、审计、会话与制品查询的 B-tree 及部分索引 |
| 27 | `cce_baseline_provenance` | `environment_baselines` 保存离线基线来源、观察计划及幂等导入回执 |
| 28 | `mainline_convergence_and_seeding` | 环境 `arch` / `slice` / `docker_env` / `config_delivery_profile`；服务 `environment_id` / `origin_du` / `real_du_name` / `lifecycle_mode` / `config_delivery_profile`；应用 `display_name` / `origin_du` / `real_du_name`；资源 `category` / `source` / `check_status`；集群 `cce_negotiated_auth` / `k8s_skip_tls_verify`；绑定 `resource_order` / `resource_type`；证书 `is_common` / `default_mount_path`；环境准备租约；目录 `project_id`（唯一索引加入该列）；`config_deprecations`；内置标准工作负载模板 |
| 29 | `unify_environment_units` | 补齐服务的 `environment_id`；环境命名空间中的纳管服务与从未发布的服务统一标记为环境部署单元（§10.9） |
| 30 | `deployment_approval_clock` | `deployments.approval_requested_at`（最近一次进入待审批的时间，审批超时由此起算）与 `lease_recoveries`（执行租约过期后自动恢复的次数，§8.3） |
| 31 | `operation_receipts_and_check_index` | `operation_receipts`（导入与跨环境复制的确认回执，按类型、回执与用户回放，§10.2）；`environment_checks (environment_id, requirement, id)` 索引 |
| 32 | `drop_redundant_indexes` | 删除被 Schema 26 复合索引覆盖的 `idx_jobs_status`、`idx_sessions_user` |
| 33 | `shared-cce-render-keys` | 公共渲染键的版本化 SQL、环境继承标记、统一 CCE 配置交付身份 |
| 34 | `unit-resource-requirements-and-infrastructure-keys` | `services.unit_resource_requirements`、`infrastructure_config_keys`（资源属性到配置键的映射）、证书的 `config_group` 与 `metadata_version` |
| 35 | `cce-global-keys` | 公共渲染键增加 `seed_group` 与 239 个全局键定义，补充命名空间、拉取凭据、仓库与 ELB 的输出键 |
| 36 | `cce-common-certificate-keys` | `common_certificate_keys`（10 个公共证书 KEY）与 `certificates.common_key` |
| 37 | `cce-unit-verification` | 历史台账单元与标记旧平台的单元转为待核验，运行平台统一为 CCE |
| 38 | `global-preset-descriptions` | `common_render_keys.preset_value`；为已有公共键补上参考平台全局预置的说明与参考值（§10.8） |
| 39 | `environment-role-bindings` | `role_bindings.scope_type` 增加 `environment`（检查约束改为 `ck_role_bindings_scope`），命名空间角色可按环境授予（§6.3） |
| 40 | `artifact-reference-keys` | `common_render_keys.sensitive`；按 ERP 配置制品 1.5.1.B327 补 5 个全局键、9 个敏感键与 2 个资源申请参数（§10.8） |
| 41 | `site-seed-receipts` | `site_seed_receipts`（包名 + 环境编码唯一）记录现场铺底包已完成的环境（§10.10） |
| 42 | `retire-unused-render-keys` | 退役 Schema 35 公共库中无人使用的 89 个键，删除各环境中仍只继承空值、未改过的对应行（§10.10） |
| 43 | `standard-deployment-defaults` | 公共库中未改过的部署参数默认值改为标准布局取值（§8.2） |
| 44 | `drop-image-secret-preset` | 删除各环境平台预置的「镜像拉取 Secret」资源项，与参考平台一致（§10.2） |
| 47 | `latest-templates-and-unit-artifacts` | `workload_templates.builtin_key`（`erp` / `standard`），内置标准工作负载模板改名「标准工作负载」；`apps.config_artifact_id` 取最新登记的制品；`app_config_artifacts.service_id`；`services.config_artifact_own`，选用制品与应用当前不同的单元标为专属（§8.2、§10.5） |
| 48 | `remove-reference-platform-names` | 去除数据中的参考平台名称：环境 `config_policy` 改为 `levels-v1`（列默认值同步；`review-required` 保留）；规格中的布局标记改为 `layout: standard`（`service_revisions.spec_json`、接管规格、应用与环境应用模板、回收站快照）；配置目录、CCE 基线计划与结果、继承快照、回收站、铺底回执、配置生效快照与预置版本里的分组「CCE 铺底」与描述前缀「log4j2.content」。发布清单（`deployment_manifests`）有校验和，保持原样；代码按 `config_policy` 是否非空识别配置层级快照，按旧布局名的 SHA-256 识别旧规格（`delivery.Layout`） |
| 49 | `full-build-by-default` | 默认构建方式改为全量构建：`apps.data` 中 `"default_mode":"incremental"` 改为 `"full"`；新建应用、构建页与引擎缺省同样取全量（§7.1） |
| 50 | `configuration-without-locks` | 配置不再有锁定：`environment_catalog.locked` 全部置为 `FALSE`（列保留为兼容），结构参数集条目中的 `"locked":true` 改为 `false`；写入接口忽略 `locked`（§10.3） |
| 52 | `no-kafka-or-nginx-in-deployment-config` | 部署配置不再使用 Kafka 与 Nginx：删除各环境 `kafka`、`nginx` 两个「平台预置」资源项及其实例关联（资源本身保留）；资源类型 `kafka`、`kafka_app`、`nginx` 标为停用，不能再新增或添加为资源项（§10.2） |
| 53 | `mqs-is-mqs-and-no-kafka-or-nginx-in-resource-ledger` | 资源台账不再有 Kafka 与 Nginx 网关，MQS 按参考平台登记：资源输出键 `MQS_SERVER` 改为取自 `servers`（说明「MQS TCP 地址」），`ERP_MQ_DESTINATIONDC`、`ERPMQ_MQS_DESTINATIONZONE` 说明改为「MQS 区域路由」「MQS 区域」；删除 `kafka`、`kafka_app`、`nginx` 的资源输出键定义，以及各环境这三类资源项（任何来源，KEY 为类型本身或「类型/名称」）和它们的实例关联选择；已登记的这类资源保留在库中但不再列出（§10.2、§10.4） |
| 51 | `apig-and-backend-domain-are-runtime-keys` | `APIGW_HOST`、`DOMAIN_BACKEND` 只作全局配置：补入公共渲染键（运行时、`application-global.properties`，无默认值）；基础设施配置项中有值而运行时值为空的，值转入运行时行（没有运行时行时新建）；随后删除没有自身密文、绑定与单元覆盖且值已转入（或无值）的同名基础设施配置项行，并删除两键的环境资源申请定义（§10.2、§10.8） |
| 46 | `grant-limits` | `role_bindings` 增加 `limits` 与 `limits_key`，两个授权唯一索引加入 `limits_key`（§6.3「授权限定」） |
| 45 | `references-name-the-object` | 绑定与证书挂载不再有版本：清空 `service_resource_bindings` 的 `pinned_version` / `pinned_chain`，证书挂载的 `version_id` 对齐证书当前文件（§10.2） |

- **已发布迁移的改写（2026-12-03）**：第 10、27、28、34、35、38、42、43、47 版的名称、注释、标签与 `config_policy` 默认值改写为不含参考平台名称（建出的结构不变，第 48 版补齐数据）。`store.rewrittenMigrations` 保存旧文本的名称哈希与内容哈希：执行过旧文本的库首次启动时被识别，记录改登记为当前定义；`SchemaStatus` 不把它们算作不一致；其他不一致仍拒绝启动。`migrations.lock` 登记改写后的内容哈希。启动时平台配置制品模板与应用草稿注释里的旧名称也被改写（审计「升级平台配置制品模板」/「保存制品草稿」），已发布的制品不变。
- **迁移防篡改**：`schema_migrations.checksum` 只对迁移名称做哈希（v2 导入要逐行比对第 1–9 版，算法保持不变）。另有 `content_checksum` 覆盖名称与全部 SQL：升级前执行过的版本首次按当前定义登记，之后严格比对，不一致时拒绝启动并提示“已发布的迁移不得修改，请新增迁移版本”。`internal/store/migrations.lock` 登记每个已发布版本的内容哈希，单测 `TestReleasedMigrationsImmutable` 在 CI 阶段拦截对已发布迁移的修改；新增版本时在末尾追加一行。加载清单时还校验版本从 1 连续递增、名称唯一、SQL 非空，且末版本等于 `SchemaVersion`，否则拒绝启动，避免跳号或忘改常量导致迁移被静默跳过。
- **v2 导入**：源库按连接用户的 `current_schema()` 读取表结构（openGauss 业务用户的表通常在同名 schema 中），第 9 版的任一表缺失即拒绝导入；每张表复制后与源库只读快照的行数核对。数据目录在目标事务提交前切换（暂存目录与目标同级，目标不得是挂载点），切换失败则整体回滚，提交失败则把目录退回暂存位置，重试从干净状态开始。
- **运维命令**：`swr-builder db check` 只读比对，输出 `{db_version, program_version, pending, mismatched}`，有待执行迁移返回 2，已执行迁移不一致或库比程序新返回 3；`db status` 列出已执行版本。`db apply-sql --plan` 把全部文件放在同一外层事务中按序试跑（每个文件一个保存点，便于定位），结束整体回滚，已执行过的文件报 `skipped`；正式执行仍是一个文件一个事务。`--dir` 指向含多个组的 SQL 根目录时按“组 → ddl/dml → 路径”排序。`db backup/restore` 只接受 `postgres://` 形式的连接串（口令只经 `PGPASSWORD` 传递，非 libpq 参数被丢弃），openGauss 请使用 `gs_dump`/`gs_restore`。
- **契约**：响应中契约结构体的必填数组为 `nil` 时统一输出 `[]`，与生成的 TypeScript 类型一致；`make verify` 检查脚本语法，并比对 `api/openapi.json`、`web/src/api/generated.ts` 是否与 Go 定义同步。

Schema 37 将历史台账单元及标记旧平台的部署单元归入待核验。构建和发布的业务数据、已有环境的调度档案保留。新环境的运行平台为 CCE，集群凭据与 CCE 云服务接口是两种连接方式。

### 12.2 表分类（业务表共 80 张，另有 schema_migrations 元表；按 Schema 42 隔离库核对）

| 分类 | 表 | 规则 |
| --- | --- | --- |
| 核心 · 身份与治理 | `users`、`sessions`、`api_tokens`、`custom_roles`、`role_bindings`、`user_imports`、`audit_logs`、`settings`、`settings_revision`、`recycle_batches`、`recycle_items`、`recycle_restorations` | 正常演进 |
| 核心 · 项目 / 应用 / 构建 | `projects`、`project_namespaces`、`project_registry_orgs`、`apps`、`jobs`、`app_config_artifacts`、`app_config_artifact_drafts`、`config_artifact_template` | 正常演进。`apps.data` 承载组织等治理字段，规划改为独立表（§4.6） |
| 核心 · 连接与资源 | `resources`、`resource_versions`、`resource_dependencies`、`registry_connections`、`registry_push_versions`、`clusters`、`certificates`、`certificate_versions` | 版本列语义见 D-03 |
| 核心 · 环境与配置 | `environments`、`environment_selections`、`environment_resource_slots`、`environment_requests`、`environment_checks`、`environment_preparations`、`environment_catalog`、`environment_app_templates`、`environment_baselines`、`environment_cluster_connections`、`environment_inherited`、`unit_config_values`、`unit_certificates`、`config_releases`、`config_release_items`、`config_certificate_refs`、`config_deprecations`、`common_render_keys`、`common_certificate_keys`、`infrastructure_config_keys`、`site_seed_receipts`、`operation_receipts` | 正常演进 |
| 核心 · 服务与发布 | `namespaces`、`services`、`service_revisions`、`service_resource_bindings`、`service_takeovers`、`workload_targets`、`workload_templates`、`workload_template_versions`、`application_binding_requests`、`app_template_certificates`、`deployments`、`approvals`、`deployment_manifests`、`deployment_cluster_snapshots`、`deployment_active_targets`、`deployment_execution_steps`、`deployment_object_receipts` | 正常演进 |
| 兼容（v2/v3 路径仍在引用） | `config_sets`、`config_set_versions`、`environment_profiles`、`ingress_profiles`、`environment_presets`（`.7` 起只读）、`preset_versions`（只读）、`parameter_sets`、`parameter_versions`、`registry_history`、`patch_scripts`、`service_secrets`、`migration_reviews` | 冻结新增功能，去留见 D-07 |
| 废弃候选 | `deploy_targets` | 业务代码已无引用，只保留在 v2 导入表序（`internal/migration/copy.go`）中。删除前须再次核对，并通过 Schema 迁移处理 |

### 12.3 业务对象统一回收与批量恢复
- **覆盖 16 类对象**：`project`、`app`、`environment`、`namespace`、`service`、`cluster`、`registry`、`resource`、`certificate`、`config_set`、`parameters`、`config_field`、`preset`、`workload_template`、`user`、`role`。
- **移入流程**：影响预览 → 勾选关联子对象 → 幂等移入。存在外部引用或在途任务时阻塞，并给出具体原因。移出后原名称可以重新登记，获得新的 ID。服务移出时，集群中的工作负载继续运行。
- **按批次恢复**：
  - 按 `batch_id` 批量预览与恢复，不同批次之间互斥；
  - 恢复前复核父对象、名称冲突、权限，以及线上工作负载的 UID 与所有者；
  - 账号移入时自动停用，并撤销会话、令牌与角色绑定；恢复后仍保持停用，需要重新启用与授权。旧墓碑（`batch_id=0`，v2 导入或早期软删除）恢复时同样强制停用，并删除该账号的会话与 API 令牌。
- **批次视图**：回收站默认按批次列出（`view=batches`）。批次的起始对象是同批中没有上级对象也在该批的那一个；整批恢复时先按 `batch_id` 取全批对象，再走同一套恢复预览与幂等恢复。

---

## 13. 质量闸门与交付流程

### 13.1 全站路由与核心验收矩阵

| 业务域 | 前端路由 | 关键验收标准 |
| --- | --- | --- |
| 认证与个人 | `/login`、`/account`、`/account/password`、`/unavailable`、`/:pathMatch(.*)*` | 动态站点名；首次改密锁定与安全的 `next` 跳转；令牌一键复制；撤销当前会话后自动登出 |
| 工作空间 | `/`、`/workbench`、`/inbox` | 后端统计数字与最近交付；待办 4 个标签 + 15s 静默轮询；审批资格分离，拒绝必填原因 |
| 镜像构建 | `/build`、`/jobs`、`/jobs/:id` | 6:5 双栏；ERP / 传统预览与并发 tag 预留；`has_more` 增量日志；`unknown` 核对仓库；成功后一键发布 |
| 发布与服务 | `/releases`、`/releases/:id`、`/services`、`/services/:id`、`/services/:method(new\|import)`、`/services/:id(\d+)/takeover`、`/environments/:environmentId(\d+)/services/:id(\d+)` | Dry-run 诊断真实展示；运行态含事件与退出原因；接管二步确认；当前生效版本禁止回滚 |
| 应用管理 | `/products`、`/projects`、`/projects/:id`、`/apps`、`/apps/:id`、`/apps/new`、`/apps/:id(\d+)/edit` | 树搜索防抖；校验错误精确定位；组织授权与分环境组织可编辑；配置制品草稿与发布 |
| 环境管理 | `/environments`、`/environments/new`、`/environments/:id`、`/namespaces`、`/namespaces/:id`、`/environments/:environmentId(\d+)/namespaces/:id(\d+)` | 交付概览、基础设施、部署单元、配置与发布；60 项目录初始化；全视图筛选、批量暂存与 Excel 双向交接；准备与配置批次自动轮询 |
| 资源与配置工具 | `/resources`、`/certificates`、`/configs`、`/configs/:setId(new\|\d+)`、`/environments/:environmentId(\d+)/config-sets/:setId(new\|\d+)`、`/parameters` | 资源跨级绑定与连通探测；证书到期预警与版本历史；结构参数 `choices` 下拉 |
| 平台管理 | `/connections`（`/clusters` 重定向）、`/templates`（`/presets` 重定向）、`/settings`、`/users`、`/roles`、`/bindings`、`/audit`、`/recycle` | CCE 状态与 7 天凭据预警；参数设置按页签编辑并保存本分类的改动项，关闭发布开关需二次确认；账号状态计数、详情抽屉与重置密码；角色权限矩阵与分组编辑；批量授权与续期；审计时间快捷范围、导出与变更前后对照；回收站按批次整批恢复 |

### 13.2 四层质量闸门（全部通过方可交付）
1. **契约、静态分析与文档一致性**：
   - `make contract`：同步生成 `api/openapi.json` 与 `web/src/api/generated.ts`；
   - `go vet ./...`；`cd web && npm run typecheck`；
   - 脚本语法检查：`bash -n deploy/offline/*.sh scripts/package-arm64.sh scripts/collect-arm64-netfilter.sh`，`sh -n scripts/build-offline-images.sh scripts/offline-build.sh scripts/package.sh`；`make verify` 同时检查契约漂移；
   - `diff -u /data/swr/DESIGN.md /data/swr/swr-image-builder-v4/DESIGN.md` 必须没有差异。
2. **双库集成与竞态**：
   - 必须设置 `SWR_TEST_DATABASE_URL`，否则数据库用例会被跳过；只使用 `swr_v4_test*` 临时库，测完清理。
   - PostgreSQL 16：`go test -race -count=1 ./...`，零失败、零竞态。
   - openGauss 5.0.3：`SWR_TEST_DATABASE_DRIVER=opengauss … go test -count=1 ./...`，零失败。
3. **前端**：`cd web && npm test && npm run build`。
4. **二进制与隔离冒烟**：
   - `make build`；
   - 用隔离临时库启动服务，验证 `/healthz`、`/api/auth/config`、静态资源与 Gzip、登录会话、`/api/openapi.json`；
   - `SIGTERM` 后优雅退出，退出码为 0。

> 真实 Docker / Registry / CCE / K8s 联调结果须在专题验收报告中单独记录，不能用单元测试代替。

### 13.3 交付与追溯要求（D-12）
1. **先提交再制包**：`scripts/package-arm64.sh` 在工作区不干净时拒绝制包（紧急情况可设 `SWR_PACKAGE_ALLOW_DIRTY=1`，提交号会带 `-dirty` 后缀）。每个交付号对应一个提交并打 tag（例如 `v4.0.0-dev.1-20261127.4`）。
2. **制品可回溯**：二进制通过 `-ldflags` 注入 `version.Commit`，`/healthz` 与 `swr-builder --version` 都会输出提交号；包内的 `COMMIT` 文件会纳入 manifest 文件哈希。为保持差量包基线身份的兼容，manifest 结构本身不变。
3. **一会话一进程**：同一个 Agent 会话只能由一个进程驱动，打包、重启等有副作用的步骤不得并发执行。
4. **固定收尾顺序**：修复 → 四层闸门 → 提交推送 → 制包 → 重启交付实例 → 回复中给出提交号、制品路径与 SHA256。

---

## 14. 已知缺口与演进路线

### 14.1 实现边界（既有，仍然有效）
1. **外部联调边界**：代码级测试使用隔离的模拟 OCI 仓库、K8s 与 CCE 桩服务。真实环境中的 Docker 构建、SWR 推送与 CCE 发布须单独留证。
2. **常驻与回滚**：detached 方式只用于本地验证，长期运行使用 `deploy/swr-builder-v4.service` 或离线安装脚本（形态对照见 §6.1）。`swrctl rollback` 只恢复程序文件；数据库已迁移时须用升级前备份恢复。
3. **配置制品投影**：只读的 `Project()` 阶段不解密敏感属性。渲染时在服务端内存中解密敏感输入（不回传、不写日志），只用于发现其中嵌套的 `${...}`：引用的环境值补入物化输入，找不到的键作为待补充敏感项在对象预览与 Dry-run 中报出。真正的展开仍在发布物化（`ResolvePrivate()`）时进行。敏感值中的字面量 `${` 会被当作表达式，含此字符的口令须改写。`runtime_sources` 只能绑定公开的 `config_global` 键。
4. **导出兼容标识**：环境 JSON 导出保留 `swr-environment-v3` 格式标识，只为兼容迁移协议，并不连接或写入 v3 数据库。

### 14.2 整改状态（2026-11-27 复核清单，详见 `docs/v4问题诊断与整改清单-20261127.md`）

| 编号 | 级别 | 问题 | 关联章节 | 状态 |
| --- | --- | --- | --- | --- |
| P0-1 | P0 | 发布候选不区分环境；缺镜像时提示不明确；没有跨环境复用路径 | §3.3、§3.4、D-05 | **已整改**：候选按环境分组；`IMAGE_NOT_IN_TARGET`；显式位置与一键授权。平台内镜像晋级列为规划 |
| P0-2 | P0 | 组织配置点多，解析逻辑分散，优先级不一致 | §4 | **已整改**：构建、发布、接管、纳管建议统一调用 `app_targets.go`，新增分环境仓库路径。独立表 `app_registry_targets` 列为规划 |
| P0-3 | P0 | 纳管导入越权写入治理配置 | §3.5、D-09 | **已整改**：只返回建议，确认接口独立鉴权与审计 |
| P0-4 | P0 | 交付物不可追溯到提交 | §13.3、D-12 | **已整改**：`.4` 已提交并打 tag，制包门禁与提交号注入已上线 |
| P1-1 | P1 | 命名空间组织策略拒绝时提示不明确 | §4.5 | **已整改**：`REGISTRY_ORGANIZATION_NOT_ALLOWED` |
| P1-2 | P1 | 跨环境复制的敏感项降级与锁定项覆盖 | §10.2 | **已整改**：预览令牌、敏感申请参数防降级、空值锁定保护及事务内幂等审计已补齐 |
| P1-3 | P1 | ConfigMap 正文的可见性与脱敏 | §8.4、§9.2 | **已整改**：`secret.view` 门控，并遮蔽 URL 内嵌口令 |
| P1-4 | P1 | 连接版本语义只拆了一半 | D-03 | **已整改**：环境固定列停止业务读写；新任务使用最新连接，旧任务快照保持不变 |
| P1-5 | P1 | “进行中”筛选误用状态集合（共 3 处） | §7.3 | **已整改** |
| P1-6 | P1 | 列表接口在内存中分页 | §11.5 | **已整改**：构建、发布、发布候选三类接口均在 SQL 内完成权限筛选和分页 |
| P2-1…6 | P2 | 单包巨石与动态 Map、双配置体系、遗留表、测试反馈慢、页面层级过深、文案 | §6.2、§10.3、§12.2、§11 | 持续收敛（D-07 已冻结环境内新增配置集） |

**旧审查报告的 P0/P1（`SWRV$多维度代码审查与修改建议.md`，2026-11-27 逐项复核，`.8` 起整改）**。每项都补了先失败、修复后通过的回归测试。

| 编号 | 级别 | 问题 | 关联章节 | 状态 |
| --- | --- | --- | --- | --- |
| REL-01 | P0 | 审批事务没有取命名空间 ID，命名空间级审批员的审批永远不计入人数 | §8.3 | **已整改**：复核缺少命名空间时拒绝执行 |
| REL-02 | P0 | `unknown` 只有“恢复”一个出口，坏版本发布后服务被永久锁死，无法回滚 | §8.3 | **已整改**：新增 `resolve` 核对结论出口与详情页入口 |
| REL-03 | P1 | 模板路径给共享文件对象补写服务标签，第二个服务发布被拒绝 | §8.2 | **已整改** |
| SVC-01 | P1 | 接管基线按非环境绑定渲染，首次发布写入未预览的环境配置差异 | §3.5 | **已整改** |
| SVC-02 | P1 | 原生增量只按 `name` 合并列表，同卷多 `subPath` 挂载被删除 | §3.5 | **已整改** |
| BLD-01 | P1 | 构建核对把外部同名推送、回执或平台不符的镜像确认为成功 | §7.3 | **已整改**：任务私有标记，以及摘要与平台核对 |
| BLD-02 | P1 | 存量模板可写任意 `RUN`；`COPY --from` / `--mount from=` 绕过来源授权 | §7.2 | **已整改**：新增 `build.template.manage` 与来源授权 |
| CFG-01 | P1 | 命名空间级 `secret.view` 可借任意单元查看环境内其他应用的敏感值 | §10.5 | **已整改** |
| CFG-02 | P1 | 敏感值内嵌 `${...}` 在预览阶段不可见，审批后物化才失败 | §14.1 | **已整改**：预览阶段补齐或报缺。字面量 `${` 的转义约定待定 |
| SEC-01 | P1 | 回收与删除连接的在途判定漏掉 `unknown` | §7.3、§12.3 | **已整改**：服务已回收时只能核对、不能恢复执行 |
| SEC-02 | P1 | 旧墓碑账号恢复时不停用，也不清理会话与令牌 | §12.3 | **已整改** |
| SEC-03 | P1 | 登录限速先检查后记录，并发可突破阈值；PBKDF2 无并发上限 | §6.3 | **已整改** |
| OPS-01 | P1 | 迁移校验和只覆盖名称，已发布迁移被改动时无法发现 | §12.1 | **已整改**：`content_checksum` + `migrations.lock` |
| OPS-02 | P1 | v2 导入写死 `public` schema，缺表时静默跳过 | §12.1 | **已整改** |
| FE-01 | P1 | 前端统一 20 秒超时，短于集群类操作耗时 | §11.5 | **已整改** |
| FE-02 | P2 | 错误告警与错误消息沿用 Element Plus 默认 `#f56c6c`（未覆盖 `--el-color-error`），浅底对比度约 2.9:1；警告标签橙字对比度约 2.5:1 | §11.3 | **已整改**：error 色阶映射到 danger；浅色标签和告警改用深色文字 |
| ENV-01 | P1 | 集群连接更新后环境固定凭据不刷新 | D-03 | **已不适用**：集群更新时同一事务刷新环境固定连接（P1-4） |
| CX-1 | P1 | CCE 铺底：括号别名混入中文名称，名称解析存在两套实现 | §10.7 | **已整改**：统一到 `internal/appnames` |
| CX-2 | P2 | CCE 铺底：共享配置文件属性按应用重复登记 | §10.7 | **已整改（新铺底生效）**：本机已导入的存量记录未自动清理 |

报告中的 P2/P3 项（共 120 余项）按模块排入第三阶段，路线可参考报告的“阶段 0–3”。阶段 0 已全部收口：SEC-10 随 `.10` 的 SYS-03 整改，其余 9 项在 `.14` 整改；`.15` 又处理了阶段 1 中 6 项工作量小的 P2；`.16` 收口构建模块，`.18`、`.19` 收口服务（SVC）与发布执行（REL）两个模块，`.20` 收口配置（CFG）与环境（ENV）两个模块，`.21` 收口安全（SEC）与运维（OPS）模块，`.22` 收口前端（FE）模块。均补了回归测试（`internal/server/phase0_fixes_test.go`、`internal/server/phase1_fixes_test.go`、`internal/server/phase2_release_test.go`、`internal/server/service_api_fixes_test.go`、`internal/config/security_normalize_test.go`、`internal/store/migration_manifest_test.go`）：

| 编号 | 级别 | 问题 | 关联章节 | 状态 |
| --- | --- | --- | --- | --- |
| OLD-BLD-05 | P2 | 日志 256 KiB 分块用固定 4 字节窗口判断 UTF-8，中文密集日志在块边界被切成乱码 | §7.3 | **已整改** |
| OLD-SEC-09 | P2 | Ingress 域名后缀用 `HasSuffix` 判断，`evilexample.com` 能通过 `example.com` 白名单 | §8.2 | **已整改**：按标签边界匹配 |
| OLD-SEC-10 | P2 | 编辑账号未传 `enabled` 时会重新启用停用账号并清空资料 | §6.5 | **已整改（`.10` SYS-03）** |
| OLD-ENV-05 | P2 | 环境更新不校验平台，未提交的说明、区域、平台被写成空串 | §10.2 | **已整改** |
| OLD-FE-07 | P2 | 参数设置可把密码最少长度调到 8，低于 10 位基线 | §6.3、§6.5 | **已整改**：前后端下限 10 |
| OLD-FE-13 | P3 | 应用部署模板保存失败时提示“加载证书版本失败” | §11.1 | **已整改** |
| OLD-REL-16 | P3 | 开始等于结束的发布窗口永远不放行 | §8.3 | **已整改**：定义为全天窗口 |
| OLD-BLD-10 | P3 | 取消上传后后台记 ERROR，接口返回未分类的 `context canceled` | §7.3 | **已整改**：返回 `409`，日志降为 INFO |
| OLD-SEC-13 | P2 | `lock_minutes`、`max_login_failures` 为 0 时静默关闭登录锁定；`session_cookie` 可改名；`BUILDER_SECURE_COOKIE` 写错被静默忽略 | §6.3 | **已整改**：回退默认值并告警 |
| OLD-OPS-08 | P2 | 迁移清单的版本连续性与 `SchemaVersion` 一致性都不校验，可能静默漏执行 | §12.1 | **已整改** |
| OLD-OPS-03 | P2 | systemd 升级不备份，启动即迁移，重启失败不回切 | §6.1 | **已整改（`.21`）**：`BUILDER_AUTO_MIGRATE=false` + 备份、显式迁移、按发布号探活与回切 |
| OLD-OPS-04 | P2 | 回退后立即删除被替换的库与数据目录 | §6.1 | **已整改（`.21`）**：归档到 `backups/*-displaced-*`，保留 3 份 |
| OLD-OPS-05 | P2 | 库名交换非原子，中途失败后 `--recover` 无法自愈 | §6.1 | **已整改（`.21`）**：单事务改名 + 入口自检 |
| OLD-OPS-06 | P2 | 更新前磁盘检查固定 2 GiB | §6.1 | **已整改（`.21`）**：按 data 与库大小估算，并检查 Docker 数据根 |
| OLD-OPS-07 | P2 | `update.sh --check` 不演练 SQL | §6.1 | **已整改（`.21`）**：在当前库副本上演练迁移与 SQL |
| OLD-OPS-09 | P2 | `apply-sql --plan` 逐文件回滚导致跨文件依赖误报 | §12.1 | **已整改（`.21`）** |
| OLD-OPS-10 | P2 | openGauss 适配覆盖不全且无单测 | §6.1 | **已整改（`.21`）**：纯函数解析 + 单测，未覆盖写法直接拒绝 |
| OLD-OPS-11 | P2 | `db backup` 的 key=value DSN 口令进入命令行，openGauss 无法备份 | §12.1 | **已整改（`.21`）**：只接受 URL，明确提示 `gs_dump` |
| OLD-OPS-12 | P2 | 离线实例端口无法配置绑定地址 | §6.1 | **已整改（`.21`）**：`SWR_BIND_ADDR`，写明 Docker 端口与 `docker.sock` 信任边界 |
| OLD-OPS-13 | P2 | import-v2 提交后才切换数据目录 | §12.1 | **已整改（`.21`）** |
| OLD-OPS-14 | P2 | systemd 包以依赖哈希作运行环境标识，二进制无发布号 | §6.1 | **已整改（`.21`）** |
| OLD-OPS-15 | P2 | 数据层、离线交付和脚本缺自动化测试 | §13.2 | **已补齐（`.21`、`.22`）**：openGauss 适配、迁移不变量、`ApplySQL` 计划、`db check`、备份连接串、SQL 排序单测与 `make verify`；`.22` 增加 `deploy/offline/tests/recovery_test.sh`（桩 Docker/PostgreSQL，覆盖中断改名自愈、回退归档与保留、绑定地址、磁盘检查），纳入 `make verify` |
| OLD-OPS-16 | P3 | SQL 排序跨组按 ddl/dml 全局分级 | §12.1 | **已整改（`.21`）** |
| OLD-OPS-17 | P3 | `db check` 与 `db status` 相同 | §12.1 | **已整改（`.21`）** |
| OLD-OPS-18 | P3 | `swrctl probe` 不校验发布号 | §6.1 | **已整改（`.21`）**：`--release` |
| OLD-OPS-19 | P3 | systemd 与 Docker 两种形态说明混杂 | §6.1 | **已整改（`.21`）**：形态矩阵，`swrctl` 拒绝操作 Docker 实例；单元仍以 root 运行（需访问 `docker.sock` 与构建目录） |
| OLD-OPS-20 | P3 | 契约 `nil` 切片输出 `null`，生成结果无漂移检查 | §12.1 | **已整改（`.21`）** |
| OLD-OPS-21 | P3 | Schema 26 的索引与已有索引前缀重复 | §12.1 | **已整改（`.21`，迁移 32）** |
| OLD-OPS-22 | P3 | 演练脚本只接受 schema 10/11 | §12.1 | **已整改（`.21`）** |
| OLD-SVC-05 | P2 | 规格编辑、模板切换、单元登记判断在途接管时漏掉 `unknown`；`adopt` 完成时不复核接管计划 | §3.5 | **已整改（`.15`）** |
| OLD-SVC-03 | P2 | 待接管修订不继承模板版本与参数，托管服务接管后模板静默回退到内置 v1 | §3.5 | **已整改（`.15`）** |
| OLD-BLD-03 | P2 | 构建租约续期失败一次就终止构建，数据库抖动会让推送中的任务落入 `unknown` | §6.4 | **已整改（`.15`）** |
| OLD-BLD-06 | P2 | `push_latest` 阶段执行者离线被回收为 `failed`，已推送并核对的版本镜像无法核对 | §7.3 | **已整改（`.15`）** |
| OLD-REL-06 | P2 | 就绪后的旧对象清理仍受发布窗口约束，窗口关闭时健康的发布被收敛为 `unknown` | §8.3 | **已整改（`.15`）** |
| OLD-SEC-14 | P2 | 主密钥来源切换没有指纹校验，`secret.key` 权限不检查 | §6.3 | **已整改（`.15`）** |
| OLD-SEC-04 | P2 | 账号管理员能重置或接管审批人、设置管理员等权限更大的账号 | §6.3 | **已整改（`.21`）**：目标权限须在操作者范围内 |
| OLD-SEC-05 | P2 | 客户端 IP 只取 `RemoteAddr`，经反代时可锁死所有人、审计失真 | §6.3 | **已整改（`.21`）**：`trusted_proxies` + 统一客户端地址 |
| OLD-SEC-06 | P2 | 关键操作事务提交后才写审计；登录被拒不记尝试的用户名 | §6.3 | **已整改（`.21`、`.22`）**：账号、角色、授权、设置审计入事务；记录尝试的用户名；`.22` 增加 `security.audit_retention_days`（默认 0 不清理，设置时至少 180 天） |
| OLD-SEC-07 | P2 | 默认初始密码长期有效，可抢先激活他人账号 | §6.3 | **已整改（`.21`）**：`initial_password_hours`，默认 72 小时 |
| OLD-SEC-08 | P2 | “记住登录”固定 30 天；最后活动时间从不更新 | §6.3 | **已整改（`.21`）**：`remember_hours`，节流刷新活动时间 |
| OLD-SEC-11 | P2 | 恢复回收对象时在持锁事务里读取 Kubernetes | §6.3 | **已整改（`.21`）**：集群读取移到加锁前 |
| OLD-SEC-12 | P2 | 回收站列表逐条读取、全量扫描且无上限 | §6.3 | **已整改（`.21`）**：按类型整行读取、服务范围缓存，每类只读最近 2000 条。**不提供彻底删除**（决定）：墓碑行被构建、发布、审计与回执引用，物理删除会破坏追溯；更早的对象仍可按批次恢复 |
| OLD-SEC-15 | P3 | 未分类错误与约束冲突不留日志 | §6.3 | **已整改（`.21`）**：脱敏后记录原因 |
| OLD-SEC-16 | P3 | 静态资源无 CSP，隐藏文件与符号链接可被读取 | §6.3 | **已整改（`.21`）** |
| OLD-SEC-17 | P3 | 账号导入预检令牌、回收预览令牌没有有效期 | §6.3 | **已整改（`.21`）**：导入 24 小时；回收令牌绑定状态摘要 |
| OLD-SEC-18 | P3 | SQLState `23*` 一律提示“名称已存在或仍被引用” | §6.3 | **已整改（`.21`）** |
| OLD-SEC-19 | P3 | `DELETE` 快捷回收用随机幂等键、跳过预览令牌 | §6.3 | **已整改（`.21`）**：支持可选 `Idempotency-Key`，写明快捷回收语义 |
| OLD-SEC-20 | P3 | 安全关键路径缺回归测试 | §13.2 | **已补齐（`.21`）**：并发登录计数、初始密码过期、记住登录、活动时间、委派边界、`unknown` 发布阻塞回收、可信代理 |
| OLD-BLD-04 | P2 | 仓库拒绝缓存的令牌（401）后仍重复使用，直到本地过期 | §7.4 | **已整改（`.16`）** |
| OLD-BLD-07 / FE-04 | P2 | 传统构建丢弃幂等键，前端上传也不带键，重试会重复入队并占用新版本号 | §7.4 | **已整改（`.16`）** |
| OLD-BLD-08 | P2 | `latest_strategy=time` 每次预览都读取全部历史标签 | §7.4 | **已整改（`.16`）**：只读最新 200 个 |
| OLD-BLD-09 | P2 | 构建目录与日志无保留策略；上传先落盘再鉴权 | §7.4 | **已整改（`.16`）** |
| OLD-BLD-11 | P3 | 传统增量基线以可变标签引用 | §7.4 | **已整改（`.16`）**：固定为摘要 |
| OLD-BLD-12 | P3 | 用户名按子串全局脱敏，短用户名抹掉正常日志 | §7.4 | **已整改（`.16`）** |
| OLD-BLD-13 | P3 | `{date}` 使用进程本地时区 | §7.4 | **已整改（`.16`）** |
| OLD-BLD-14 | P3 | `1.0.0-rc1` 排在 `1.0.0` 之后成为 latest | §7.4 | **已整改（`.16`）** |
| OLD-BLD-15 | P3 | 构建关键路径缺测试（核对成功、push_latest、传统增量、心跳、中文分块） | §13.2 | **已补齐**（`.8`/`.14`–`.16` 各批回归测试） |
| OLD-BLD-16 | P3 | 多副本部署时上传与执行可能落在不同节点 | §6.4 | **不适用**：生产为单实例部署；多副本需共享 `data_dir`，写入部署前提 |
| OLD-SVC-13 | P3 | `POST /api/services/preview` 把整个请求体当作服务行渲染，可注入 `environment_bound`、模板与制品版本等内部字段 | §3.5 | **已整改（`.18`）**：只取名称、项目、应用、命名空间与规格；环境命名空间改走环境单元预览 |
| OLD-SVC-16 | P3 | `GET /api/services/{id}/builds` 不分页、不按环境区分 | §3.4 | **已整改**：SQL 分页，本环境的构建排在前面并标注范围 |
| OLD-SVC-17 | P3 | `GET /api/services/templates` 返回硬编码的「Web 服务 v1」 | §8.1 | **已整改（`.18`）**：返回已发布的平台工作负载模板 |
| OLD-FE-09 | P2 | 配置、构建和部署单元大组件混合多项职责 | §11 | **已整改（`.23`）**。环境系统配置拆出筛选、单元目录、批量暂存、值单元格与新建弹窗。构建页拆出目录、预览提交与预览弹窗。部署单元六个页签分别组织，运行状态加载和轮询独立。托管接入的绑定继承、纳管分析和容器选择可独立测试 |
| OLD-FE-02 | P2 | 轮询在“隐藏→快速恢复”时叠加第二条链 | §11.5 | **已整改（`.22`）**：每次轮询带序号，过期结果不再续排 |
| OLD-FE-03 | P2 | 会话过期先清会话再跳转，被草稿拦下后反复弹窗 | §11.5 | **已整改（`.22`）**：同一时间只处理一次过期；到达登录页后才清会话，被拦下时提示复制未保存内容 |
| OLD-FE-05 | P2 | 大日志逐块追赶且丢弃前文 | §7.3 | **已整改（`.22`）**：首次打开长日志直接跳到尾部（从下一整行开始），有积压时 50ms 续读，追赶已结束任务时不重复读任务 |
| OLD-FE-06 | P2 | 命名空间档案等单页读取被 100 条上限截断 | §11.5 | **已整改（`.22`）**：`fetchAll` 分页读全，替换资源、资源槽、同环境单元、绑定与环境列表 |
| OLD-FE-08 | P2 | 通用 `Row` 掩盖接口字段和可空性 | §11 | **原审查四项已落地（`.23`）**。Go/OpenAPI 生成按方法、路径推导的响应类型，覆盖构建、发布、审批、回收与配置传输。会话返回版本，ERP 连接返回可选 endpoint。`npm run typecheck` 与 CI 同时执行严格类型检查和新增弱类型检查。28 个存量页面及组件仍通过 `LegacyFields` 读取动态字段，逐文件上限记录于 `web/scripts/legacy-api-usage.json`；新文件和新增调用使用具体类型 |
| OLD-FE-10 | P2 | 关键前端基础设施缺测试 | §13.2 | **已补齐（`.22`）**：轮询可见性竞争、会话过期路由、日志跳尾、`fetchAll`、待办铃铛轮询、明文自动隐藏、敏感文件折叠、按账号记忆 |
| OLD-FE-11 | P3 | “查看明文”长期驻留页面 | §10 | **已整改（`.22`）**：60 秒自动隐藏；切后台、翻页、保存、卸载时清除 |
| OLD-FE-12 | P3 | 详情路由 `:id` 未限定数字 | §11 | **已整改（`.22`）** |
| OLD-FE-14 | P3 | `EntityList` 保留不可达的集群明文录入分支 | §11 | **已整改（`.22`）**：删除；`/clusters` 只用于旧链接重定向 |
| OLD-FE-15 | P3 | 构建选择记忆未按账号隔离、存储无容错、单位不一致 | §11.3 | **已整改（`.22`）** |
| OLD-FE-16 | P3 | 敏感文件掩码依赖 `-webkit-text-security`，明文仍在 DOM | §10 | **已整改（`.22`）**：默认只显示字节数，点“编辑内容”才渲染输入框 |
| OLD-REL-04 | P2 | 托管对象 SSA 遇到控制器写入导致的 `409` 没有重试 | §8.2 | **已整改**：既有 3 次冲突重试；`.19` 补充重试时 `UID` 不得变化 |
| OLD-REL-05 | P2 | 恢复对账只做子集比较，并把所有字符串按资源量比较，删除型变更被误判为已下发 | §8.3 | **已整改（`.19`）**：写入中断的步骤一律重放；资源量等值只用于资源字段 |
| OLD-REL-07 | P2 | 审批 24 小时超时按创建时间计算，退回待审批的单可能立即被取消，且不写日志与审计 | §8.3 | **已整改（`.19`）**：迁移 30 `approval_requested_at`；已下发对象的转 `unknown`；写日志并审计 `deployment.expire` |
| OLD-REL-08 | P2 | 命名空间策略落库前不校验；就绪超时 ≤0 立即超时、超过 3600 秒被 1 小时上下文截断 | §8.3 | **已整改（`.19`）**：保存时校验；执行取提交时的策略快照并截断到 60–3300 秒 |
| OLD-REL-09 | P2 | 工作负载换类型或改名后旧工作负载不进入移除计划，继续运行 | §8.3 | **已整改（`.19`）**：同集群同命名空间的旧目标并入删除计划并强制审批，成功后清除旧指针 |
| OLD-REL-10 | P2 | 默认必须反亲和与默认滚动更新组合，节点数等于副本数时滚动死锁 | §8.2 | **已整改（`.19`）**：默认尽量分散；必须分散时改为先停后起 |
| OLD-REL-11 | P2 | 进程重启或心跳单次失败就让发布进入 `unknown` | §8.3 | **已整改（`.19`）**：续期容忍 60 秒；租约过期的发布自动恢复一次（迁移 30 `lease_recoveries`） |
| OLD-REL-12 | P2 | 集群连接测试不预检清理与扩展对象需要的权限 | §9.2 | **已整改（`.19`）**：一并预检，缺少时只提醒 |
| OLD-REL-13 | P2 | 关键发布路径缺少回归测试 | §13.2 | **已补齐**（`.8`、`.15`、`.19` 各批回归测试） |
| OLD-REL-14 | P3 | 删除等待固定 30 秒，带 finalizer 的对象反复把发布拖成 `unknown` | §8.3 | **已整改（`.19`）**：已受理删除超过 10 秒即视为已提交 |
| OLD-REL-15 | P3 | 就绪轮询吞掉读取错误，`DaemonSet` 没有快速失败，超时看不到最后状态 | §8.3 | **已整改（`.19`）** |
| OLD-REL-17 | P3 | CCE 直连续签证书只在内存中按密文缓存，重启后历史快照逐个重新签发 | §9.3 | **已整改（`.19`）**：按集群身份共用；重启后复用集群记录中的续签证书 |
| OLD-REL-18 | P3 | 清理预检全量列出命名空间对象，没有分页 | §8.3 | **已整改（`.19`）**：分页并在同一阶段共用 |
| OLD-REL-19 | P3 | 资源端点探测可用来探测内网端口 | §10.4 | **已整改（`.19`）**：每人每分钟 30 次额度，失败信息不回显地址。端口不做白名单：资源须先登记，登记与修改都有审计 |
| OLD-SVC-04 | P2 | 接管后的 ConfigMap 无法通过平台删除原生键 | §3.5 | **已整改（`.19`）** |
| OLD-SVC-06 | P2 | 接管把 `optional` 的配置引用视为必需，对象不存在时整次失败 | §3.5 | **已整改（`.19`）** |
| OLD-SVC-07 | P2 | Service 无名端口整表替换，接管后改 `targetPort` 丢失 `nodePort` 与协议 | §8.2 | **已整改（`.19`）**：接管规格保留协议与 `node_port`，渲染支持 UDP / SCTP |
| OLD-SVC-08 | P2 | 运行态与接管核验每次拉取整个命名空间的事件、ReplicaSet 与 Pod | §8.4 | **已整改（`.19`）** |
| OLD-SVC-09 | P2 | 接管主链路缺少单元与集成测试 | §13.2 | **已补齐**（`.15`、`.19`） |
| OLD-SVC-10 | P3 | 站点密钥按 `-key` 等后缀启发式排除，误判业务 Secret | §3.5 | **已整改（`.19`）**：显式名单，按 DU 命名的后缀只认本工作负载前缀 |
| OLD-SVC-11 | P3 | 重复准备接管遗留孤儿候选修订；已回收服务仍可准备 | §3.5 | **已整改（`.19`）** |
| OLD-SVC-12 | P3 | 规格保存用事务外读取的行复制模板版本；解绑不存在的绑定也记审计 | §3.5 | **已整改（`.19`）** |
| OLD-SVC-14 | P3 | 接管不支持场景的提示笼统；0 副本无法核验时提示不符 | §3.5 | **已整改（`.19`）** |
| OLD-SVC-15 | P3 | 模板对象开关冲突按类型粗粒度判断，模板额外的 Service 误报冲突 | §8.1 | **已整改（`.19`）**：只看档案命名的基础对象 |
| OLD-CFG-03 | P2 | 配置集与目录层合并后同级以编号决胜，服务级配置集会压过单元覆盖 | §10.2 | **已整改（`.20`）**：部署单元不再读取配置集（D-07）；目录层同级优先于配置集 |
| OLD-CFG-04 | P2 | 绑定引用不支持默认值与连字符属性，`${CACHE.host:default}` 被静默保留 | §10.8 | **已整改（`.20`）**：支持默认值；别名或属性不存在而有默认值时交给运行时，否则报错 |
| OLD-CFG-05 | P2 | 敏感值嵌套展开没有记忆化，可构造指数级展开 | §10.8 | **已整改（`.20`）** |
| OLD-CFG-06 | P2 | 配置生效把数据库瞬时错误永久置为失败，终态消息是英文状态码 | §10.2 | **已整改（`.20`）**：非业务错误最多重试 30 次并记日志；终态消息中文化 |
| OLD-CFG-07 | P2 | 配置影响列表串行渲染全部单元，一个失败整页报错 | §10.2 | **已整改（`.20`）**：并发 4，失败单元单独标注原因 |
| OLD-CFG-08 | P2 | 单元绑定检测读上级资源当前版本，并暴露无权查看的上级资源 | §10.4 | **已整改**：固定版本早已按绑定链读取；`.20` 补上级资源可见性 |
| OLD-CFG-09 | P3 | 恢复继承但保留敏感引用在无覆盖行时静默丢失引用 | §10.5 | **已整改（`.20`）** |
| OLD-CFG-10 | P3 | 敏感条目 `binding_ref` 内嵌全部绑定资源属性与密文 | §10.8 | **已整改（`.20`）**：只保留实际引用的属性 |
| OLD-CFG-11 | P3 | Excel 导入幂等回放依赖审计表模糊匹配 | §10.2 | **已整改（`.20`）**：迁移 31 `operation_receipts`，跨环境复制同样改用回执表 |
| OLD-CFG-12 | P3 | 配置批次需全局权限，列表却对命名空间级用户显示可发布 | §10.2 | **已整改（`.20`）**：保留全局权限要求，列表同口径 |
| OLD-CFG-13 | P3 | 结构参数整数校验不检查 JSON 类型 | §10.3 | **已整改（`.20`）** |
| OLD-CFG-14 | P3 | 从已登记版本派生草稿时模板版本被置 0 | §10.6 | **已整改（`.20`）** |
| OLD-CFG-15 | P3 | 关键配置路径缺测试 | §13.2 | **已补齐**（`.12`、`.20`） |
| OLD-ENV-02 | P2 | 绑定固定版本只冻结父链，依赖链按实时数据解析 | §10.4 | **已整改**：绑定链早已包含依赖闭包；`.20` 起按绑定时的资源图解析，后加或移除的关联不影响已固定的绑定 |
| OLD-ENV-03 | P2 | 修改仓库地址时沿用旧口令，测试连接会把旧凭据发往新地址 | §4 | **已整改（`.20`）**：地址变更须填写新口令或勾选清空 |
| OLD-ENV-04 | P2 | 环境目录 PUT 缺省 enabled 视为 false，并隐式推导锁定 | §10.2 | **已整改（`.20`）**：部分更新，锁定只按显式值 |
| OLD-ENV-06 | P2 | 环境准备每秒只处理 1 个任务、集群调用无独立超时、发布关闭时静默排队 | §10.2 | **已整改（`.20`）**：每次最多 4 个、按更新时间轮转、单步 20 秒超时；发布关闭时拒绝提交 |
| OLD-ENV-07 | P2 | 启动时任一环境隔离或目录升级失败即中止整个服务 | §6.4 | **已整改（`.20`）**：逐环境记录，隔离失败转为待处理 |
| OLD-ENV-08 | P2 | 环境检测探测 swr 资源时没有回环与链路本地拦截 | §10.4 | **已整改（`.20`）**：环境与命名空间登记的仓库沿用端点检测的地址规则 |
| OLD-ENV-09 | P2 | 资源列表逐条判断权限（N+1） | §10.4 | **部分整改（`.20`）**：同一请求内按作用域缓存判断；服务与绑定仍全量读取 |
| OLD-ENV-10 | P3 | 全局搜索先截取 200 条再做权限过滤 | §11.2 | **已整改（`.20`）**：分页读取直到凑够可见结果（最多 2000 行）；排除已删除环境中的服务 |
| OLD-ENV-11 | P3 | 端点探测串行、无总时限，文案与“全部连通”不一致 | §10.4 | **已整改（`.20`）**：并发 4、总时限 8 秒，文案改为全部端点 |
| OLD-ENV-12 | P3 | 解除命名空间关联不检查命名空间级资源仍被引用 | §10.2 | **已整改（`.20`）** |
| OLD-ENV-13 | P3 | 检测记录无保留策略，就绪清单读取全部历史 | §10.4 | **已整改（`.20`）**：只读每项最新一条，保留最近 20 条，迁移 31 加索引 |
| OLD-ENV-14 | P3 | 目录升级预览看不到新增的部署规格 | §10.3 | **已整改（`.20`）**：预览列出缺少的部署规格，启动时为所有环境补齐 |
| OLD-ENV-15 | P3 | 关键环境边界缺测试 | §13.2 | **已补齐**（`.20`） |

**系统设置专项复核（`.10`，2026-11-27）**：对参数设置、账号、角色、授权、审计、回收站六个页面及其接口逐项核对后整改，均有回归测试（`internal/server/system_settings_test.go`、`web/tests/system-settings.test.ts`、`web/tests/access-audit-recycle.test.ts`）。

| 编号 | 级别 | 问题 | 关联章节 | 状态 |
| --- | --- | --- | --- | --- |
| SYS-01 | P1 | 后端有重置密码接口但前端没有入口，登录页却提示“联系管理员重置”；接口在密码最少长度 ≥ 20 时生成的随机密码必然不满足策略，且会把管理员指定的密码原样回传 | §6.5 | **已整改**：账号页与详情抽屉提供三种重置方式；随机密码按策略长度生成，只回传随机密码 |
| SYS-02 | P2 | 参数设置只在保存它的实例生效，其他副本要重启才能读到 | §6.4 | **已整改**：`settingsWorker` 每 10 秒按版本号同步 |
| SYS-03 | P2 | 编辑账号时请求缺少的字段会被清空；管理员侧不校验显示名称与邮箱 | §6.5 | **已整改**：改为部分更新，校验规则与批量导入一致 |
| SYS-04 | P2 | 设置、账号、角色的审计不论是否变化都列出全部字段；设置未变化也会升版本并写审计 | §6.5 | **已整改**：只记录实际变化，并补充修改前后的值与权限增减 |
| SYS-05 | P2 | `last_login_at` 从未写入；账号列表看不到授权、会话与登录情况 | §6.5 | **已整改** |
| SYS-06 | P2 | 账号列表全表读入内存再过滤分页；回收站逐条读取对象（N+1） | §6.5、§11.5 | **已整改**：账号在 SQL 中筛选分页；回收站按类型批量读取。授权列表的权限与关键字过滤仍在内存中进行 |
| SYS-07 | P3 | 登录失败锁定参数只能改配置文件；审计来源地址混有端口；失败登录不记录尝试的用户名 | §6.3、§6.5 | **已整改** |
| SYS-08 | P3 | 9 类审计事件（CCE 铺底、跨环境复制与导入配置、集群与命名空间快照、构建核对、批量中文名等）在审计页显示为“其他操作”；面向集合的事件显示为“#0” | §6.5 | **已整改（`.11`）**：补齐中文名；测试扫描服务端源码，新增事件码缺少中文名即失败 |

**主线收敛复核（`.12`，2026-11-28）**：合入另一会话完成的主线收敛改动（向参考平台对齐）前，逐项对照参考平台反编译源码与中核现网快照复核。以下问题均已整改并补充回归测试（`internal/server/standard_review_fixes_test.go`、`internal/server/mainline_test.go`、`internal/delivery/resource_deriver_test.go`、`internal/delivery/standard_shape_test.go`、`internal/delivery/mainline_delivery_test.go`、`web/tests/mainline-refactor.test.ts`）。

| 编号 | 级别 | 问题 | 关联章节 | 状态 |
| --- | --- | --- | --- | --- |
| REF-R01 | P1 | 新增的 5 个接口（中止滚动验证、废弃规则 2 个、引用反查、线上漂移）没有进入 OpenAPI 契约 | §13.2 | **已整改**：重新生成契约 |
| REF-R02 | P1 | 引用反查的 `LIKE` 未转义；`${KEY` 前缀匹配会把 `${KEY_RO}` 等其他键算作引用 | §10.8 | **已整改**：转义后逐条用占位符正则确认 |
| REF-R03 | P2 | 线上漂移按 JSON 摘要比较容器资源，`0.5` 与 `500m`、K8s 补全的 requests 都被报为漂移 | §8.4 | **已整改**：只比较声明项，按数量语义等值 |
| REF-R04 | P3 | 滚动诊断按字节截断，会切断中文 | §8.3 | **已整改**：按字符截断 |
| REF-R05 | P2 | `services.lifecycle_mode` 与修订 `spec.mode` 重复且不同步；部署单元标识没有格式校验 | §2.1、§8.1 | **已整改**：显示值由规格推导，待核验状态单独存储；标识统一校验 |
| REF-R06 | P0 | DU 映射表 `StandardDuToRealDu` 是虚构数据，与参考平台不符 | §10.8 | **已整改**：按参考平台 `SecretExportConstants` 生成 74 项 |
| REF-R07 | P0 | J2C 配置交付模式自造 J2C 信封与 PBKDF2 / AES-GCM 加密，应用侧无法解密 | §10.8 | **已整改**：删除该模式及代码，接口拒绝该取值 |
| REF-R08 | P1 | CNNC 模式把 `application-global.properties` 改名为 `application-iac.properties`，虚构 `REAL_DU_NAME`，不挂载 log4j2 却仍在 `JAVA_OPTS` 中指向它 | §10.8 | **已整改**：保持文件名，删除虚构键，不挂载时不带 log4j 参数 |
| REF-R09 | P2 | 证书上限放宽到 10 MiB，超过请求体上限（2 MiB）与 Secret 上限（约 1 MiB） | §10.5 | **已整改**：上限 1 MiB，提示说明原因 |
| REF-R10 | P3 | 连通检测刷新资源的 `updated_at`，被当成一次编辑 | §10.4 | **已整改**：只写 `check_status` |
| REF-R11 | P1 | 模板新增 4 类对象，但 `ObjectPath` 只认识 7 类，校验通过的模板到发布时失败；`StatefulSet` 绕过工作负载判断 | §8.1 | **已整改**：补齐 SA / NetworkPolicy / PDB 路径并加测试，去掉 `StatefulSet` |
| REF-R12 | P1 | 渲染时对所有模式展开 `${KEY}`：未知键被写死默认值，普通值引用敏感键直接报错，与现网保留占位符的做法相反 | §10.8 | **已整改**：删除渲染期展开 |
| REF-R13 | P1 | CCE 铺底的 11 张表锁被换成其他写入方从不获取的咨询锁，保留 / 新建判断在提交前可能失效 | §10.7 | **已整改**：恢复表锁，并补上 `app_config_artifact_drafts` |
| REF-R14 | P2 | 铺底命名空间的默认策略关闭了就绪探针要求，而现网 30 个工作负载全部配置了就绪探针 | §10.7 | **已整改**：保持 `require_readiness_probe: true` |
| REF-R15 | P1 | `obs.access_key` 改为敏感属性但没有迁移，存量明文会被当作密文解密，渲染与查看都会失败 | §10.4 | **已整改**：恢复为普通属性，`OBS_AK` 在派生时按敏感处理 |
| REF-R16 | P2 | 漂移、铺底、废弃页面直接显示 `present`、`critical` 等原始取值 | §11.1 | **已整改**：全部中文化 |
| REF-R17 | P2 | 环境字段口径不一：后端默认 `hcs_arm64`，前端为 `arm64` / `amd64`；切片、`docker_env`、生命周期的说明与现网不符；迁移无故取消 `services.namespace_id` 的非空约束 | §10.2 | **已整改**（迁移 28 尚未发布，直接修正） |
| REF-R18 | P3 | 部署单元帮助文字引用虚构的 `metaerp-core`；“中止卡死滚动”等文案口语化 | §11.1 | **已整改** |
| REF-R19 | P3 | 废弃截止时间要手输 RFC3339；列表显示原始时间串，“引用方式”列是英文 | §10.8 | **已整改**：日期时间选择器与格式化显示 |
| REF-R20 | P1 | 未到期的废弃告警在渲染中被丢弃，页面承诺的“仅告警”从未出现 | §8.3 | **已整改**：写入 `config_warnings` 并在发布预览中展示 |
| REF-R21 | P1 | `OBS_AK` 等明文来源的派生敏感值每次渲染重新加密，预览令牌随之变化，提交必然报发布计划已变化 | §10.8 | **已整改**：以资源引用传递 |
| REF-R22 | P3 | 模板声明的 `ServiceAccount` 排在工作负载之后下发，Pod 首次创建会因找不到服务账号而重试 | §8.2 | **已整改**：与 ConfigMap / Secret 同批先下发 |
| REF-R23 | P1 | CCE 铺底时应用已有配置制品草稿（例如先导入 SIT15 再导入 UAT15），后一个环境的 `application-custom.properties` 既不写入草稿也不进环境目录，被静默丢弃 | §10.7 | **已整改（`.13`）**：已有草稿时本环境的值登记为应用预置 |
| ENV-R01 | P2 | 交付概览的「资源台账」把集群选择的编号当作资源编号，统计进不相干的平台仓库资源（`environment_selections.target_id` 未按类型匹配），与台账实际行数不符；命名空间解绑校验存在同样的编号空间混用 | §10.2 | **已整改（`20261201.7`）**：两处查询按 `target_type` 匹配；概览同时计入环境命名空间范围和被本环境单元绑定的平台资源，测试覆盖 |
| ENV-R02 | P2 | 交付概览的「已启用配置」把应用预置和单元覆盖一并计数（示例环境显示 364），与所链接的全局配置列表（189）对不上 | §10.2 | **已整改**：只统计环境级非敏感项，名称改为「已启用全局配置」并链接到同一筛选 |
| ENV-R03 | P2 | 保存资源关联时，事务内的环境级别复核取不到 `tier`（查询漏选该列），集群与仓库的适用级别只在事务外校验，期间的调整不会被拦截 | §10.2 | **已整改**：事务内读取并复核环境级别，测试覆盖 |
| ENV-R04 | P2 | 配置列表的「更多操作」菜单在桌面端不出现：`EnvironmentConfigTransfer` 的局部变量遮蔽了同名属性 `compact`，「跨环境复制」「查看渲染模板」只能在手机宽度下找到 | §10.2、§11.5 | **已整改**：属性与窄屏判断分开，桌面端菜单恢复 |
| ENV-R05 | P2 | 全局配置的公共键只有键名：描述显示键名本身，参考平台预置的说明与默认值没有带入；已启用但无值的键显示「已启用」 | §10.8 | **已整改**：Schema 38 补说明与参考值；状态区分已启用、待填写、待确认 |
| ENV-R06 | P3 | 资源台账与资源清单两套界面并存：台账上方悬空链接进入逐项查看页，名称与类型重复显示，状态为纯文本，行操作是无标签图标 | §10.2、§11.5 | **已整改**：台账按资源项展示，资源项就地弹窗，状态改色标，操作改文字 |
| ENV-R07 | P3 | 未完成配置的集群连接被选为目标集群时，页面只提示「原引用已失效或无权访问」，选择框露出裸编号 | §10.2 | **已整改**：给出集群名称与原因，选择框不再显示无效编号 |
| ENV-R09 | P2 | 登记快照工作负载的预览与提交不一致：原部署单元在回收站时仍保留工作负载归属，预览把它算作可登记（页面长期显示「登记快照工作负载（1）」），提交却整批被拒；集群快照导入的计划有同样的盲区 | §10.7、§10.9 | **已整改（`20261201.8`）**：预览与快照导入计划都把这类工作负载列为待确认，并说明需恢复或彻底删除原单元 |
| ACC-R01 | P1 | 内置角色列出大量只属于平台管理员的权限，计算时被静默剔除：「配置管理员」实际只能查看，「审计员」看不到审计，「项目管理员」不能管理成员和应用，角色页与实际权限对不上 | §1.2、§6.3 | **已整改**：内置角色只列实际生效的权限并按实际能力改名（全局只读、构建负责人、环境只读、环境负责人）；配置管理员停用，已有授权保留原查看权限 |
| ACC-R02 | P1 | 内置部署员与命名空间管理员能提交发布，却没有「查看发布记录」：看不到自己提交的发布、日志，也不能取消 | §6.3 | **已整改**：发布、运维、回滚权限隐含同范围的查看发布记录 |
| ACC-R03 | P2 | 发布类权限只能逐个命名空间授予，环境新增命名空间后原有人员没有权限；生产重启与回滚没有内置角色 | §6.3 | **已整改**：Schema 39 按环境授权；新增仅生产的「生产运维员」 |
| ACC-R04 | P2 | 授权表单按「作用域 → 对象 → 角色」倒序选择，看不到角色能做什么，重复授权保存后才提示；没有批量续期与撤销，账号与角色页不能就地授权 | §11.3 | **已整改**：授权向导与实时预检、多对象授权、批量续期撤销、账号与角色页就地授权、权限概览与「我的权限」 |
| ACC-R05 | P3 | 委派授权（项目 / 命名空间成员管理员授权他人）的代码仍在，但相关接口只对平台管理员开放，逻辑无法到达 | §6.5 | **已整改**：授权判断收敛为平台管理员，去除不可达分支 |
| UI-R11 | P2 | 角色页整页随文档滚动、底部露出空白：权限矩阵中读屏用的隐藏文字绝对定位且没有定位祖先，逃出内容区滚动容器撑高文档；权限分组按行排列，短分组被最高分组顶开留出空白 | §11.3 | **已整改（`.10`）**：内容区作为包含块；权限分组按列流式排布 |
| UI-R12 | P3 | 环境管理各页的筛选区为两行高的表单（标签在上、查询 / 重置按钮）；部署单元配置进入后是空白页；集群准备记录标题与说明重复；环境卡片显示恒定的运行平台而缺少单元与发布信息；导入集群快照页把字段来源整段平铺（页面长达 2.6 万像素） | §11.3 | **已整改（`.10`）**：单行即时筛选、默认打开第一个部署单元、环境卡片与概览重排、来源折叠、新增环境分组 |
| SEED-R01 | P1 | 新环境的敏感配置为空，ERP 配置制品 1.5.1.B327 引用的 JWT、KMS、SSL 等口令要逐个手工新增；制品引用的 5 个全局键与 2 个资源申请参数也没有铺底 | §10.8 | **已整改（`.11`）**：Schema 40 铺底，敏感键按敏感变量物化，EMPTY 作为运行时输入 |
| SEED-R02 | P3 | 平台默认配置制品模板只有两行占位；可提供的真实制品 1.5.1.B327 属于 mit-base-mgmt 一个应用，含该应用的子应用编号、schema 与引擎名称，直接作为模板会带给所有应用 | §10.8 | **已整改（`.13`）**：模板改取现网全部二开单元共有的 233 个属性，单元专属的属性留给各应用制品，敏感属性按参考平台的敏感键放入 `config_secret`；未改过的旧占位模板在启动时替换 |
| UI-R13 | P3 | 配置行内编辑的两个开关没有文字；敏感键没有值时仍要先选「填写新值」；没有键盘保存 / 取消；批量模式工具栏拥挤；资源申请参数的取值方式显示在分组列 | §11.3 | **已整改（`.11`）** |
| UI-R14 | P3 | 渲染模板的文件列表看不出各文件的输入数量与缺值；资源台账行内编辑的保存按钮远离表单且没有键盘操作；应用关联资源没有关联进度汇总；旧配置集仍是两行筛选 | §11.3 | **已整改（`.12`）** |
| ENV-R08 | P1 | **【缺口，待决策】** 全局配置每个环境只有一份取值，而共享配置包按命名空间渲染。一个环境关联多个命名空间且它们的现网共享文件取值不同（示例环境的两个命名空间有 33 个共享文件键，命名空间内各单元一致、命名空间之间不同）时，这些值无法归入全局，只能作为每个单元的快照观测重复出现在部署单元配置里；按当前模型发布共享配置会让两个命名空间得到同一份全局文件 | §10.3、§10.8 | **部分整改（`.13`）**：现场铺底包把命名空间之间不同的共享文件值记为项目覆盖（示例站点各项目只在一个命名空间），按标准布局渲染的新部署单元按单元的有效配置生成自己的全局文件。一个项目跨两个取值不同的命名空间时仍无法表达，铺底包把这类键列入报告而不铺 |
| UI-R15 | P2 | 列表编辑在各页各写一套：编辑行状态、草稿、按键、脏检查与批量条各不相同，有的页面取消直接丢弃修改，选择栏在授权页与配置页样式不一致；`el-table` 的展开行承载编辑器，窄屏卡片不能编辑 | §11.5 | **已整改（`.13`）**：`DataTable` 拆为 `list/` 部件与 `useRowEditor` 等组合函数，七个可编辑页面改用同一套单行编辑、批量修改、校验、键盘与离开确认；选择栏统一；首次加载为占位行 |
| REF-R24 | P1 | 平台新建的托管单元按平台自定的形态渲染（`-app` / `-service` 名称、ClusterIP 8080、HTTP 探针 8080、终止宽限 30 秒、三个卷挂同一共享 ConfigMap、默认无 Ingress 与日志目录），与参考平台部署的标准 DU 和现网二开都不一致 | §8.2 | **已整改（`.13`）**：新建托管单元写入 `layout: standard`，按标准部署包（1.6.4 k8s 包）渲染；纳管与旧单元保持原形态；唯一有意差异是敏感值不走参考平台私有的 ConfigCenter 编码 |
| SEED-R03 | P1 | 新装平台没有任何环境，SIT15 / UAT15 / PROD 的环境、命名空间、应用、待核验单元与全局配置要逐个环境手工导入快照、逐键填写；参考平台导出的全局配置中大量是其他产品的键 | §10.10 | **已整改（`.13`）**：现场铺底包在启动时一次铺好全部环境，只铺工作负载用到的键与标准部署包 CCE 模板的输入，敏感键只声明不带值，每个环境只铺一次 |
| SEED-R04 | P2 | 公共库中 89 个键（APIG、CRM、LiveEvent、租户网络等）不被任何现网工作负载、配置制品或标准部署包的 CCE 模板使用，却出现在每个环境的全局配置里 | §10.10 | **已整改（`.13`）**：Schema 42 退役这些键，未改过的环境行随之删除 |
| SEED-R05 | P1 | 现场要清空旧数据、以新版本从空库开始并铺好环境，离线脚本只有安装、更新与回退；手工删库会丢掉回退点和主密钥的对应关系 | §6.1、§10.10 | **已整改（`.20261202.2`）**：`reset.sh --confirm` 按更新的流程先全量备份，再重建空库、清空数据目录、放入铺底包、迁移并启动；失败自动恢复，`rollback.sh --confirm` 可撤销；重置包由 `scripts/package-reset-arm64.sh` 组装 |
| REF-R25 | P1 | 发布写入集群的镜像为 `仓库/组织/路径@sha256:…`，构建 FROM 也锁定摘要；现场 30 个工作负载与参考平台模板（`{{IMAGE_URL}}`）都按版本号引用 | §2.3、§4.1 | **已整改（`20261202.3`）**：构建与发布按版本号引用，摘要写入记录；预检、提交、执行与构建前核对版本号仍指向记录的摘要 |
| REF-R26 | P2 | 环境资源台账把「镜像拉取 Secret」列为必需项并要求「准备」，参考平台没有这类资源项（拉取凭据随镜像仓资源） | §10.2 | **已整改**：平台不再预置该项（Schema 44），工作负载引用部署参数 `image.pull_secret`（默认 `default-secret`） |
| REF-R27 | P1 | 部署架构与参考平台模式不一致：应用级「应用关联资源」列 20 类资源并由单元继承，另有平铺的「架构字段」页；导出不是参考平台的 DeployArch 格式 | §10.2 | **已整改**：资源绑定与参考平台一样按部署单元维护单元信息与 12 类关联资源，DeployArch 覆盖导入、导出往返一致 |
| REF-R28 | P1 | 资源绑定固定资源版本：参考平台的 DU-资源关系指向资源本身，资源更新即对所有 DU 生效；平台新绑定一律写入固定版本，资源改了地址或口令后各单元仍渲染旧值，只能逐个「更新版本」，配置生效也看不到这类变化 | §10.2 | **已整改（`20261202.4`）**：新绑定跟随资源当前版本，资源更新经配置生效下发；显式版本仍可固定并标出 |
| REF-R29 | P2 | 应用资源不跟随上级：`kafka_app`、`gauss_schema`、`gauss_user` 可绑定任意上级下的实例，换绑 `kafka` / `gauss_db` 后旧上级的下级绑定仍留在单元上，渲染出不一致的连接 | §10.2 | **已整改**：候选只列已绑定上级下的实例，换绑上级时移除不匹配的下级并提示；只绑下级时上级随链路带出 |
| REF-R30 | P2 | 资源绑定页与参考平台有差距：状态列只表示「已关联」，没有资源状态与异常日志，不能逐行检测；缺少「镜像鉴权密钥」行；新单元不能从同应用的已有单元复制部署架构 | §10.2 | **已整改**：状态与异常日志取自资源检测，可逐行检测；补镜像鉴权密钥行（随命名空间）；新增复制到同应用单元 |
| ENV-R10 | P2 | 交付概览与参考平台的四步主线脱节：只有四张数字卡片，不说明当前处在哪一步、下一步做什么，部署架构的完成情况看不到 | §10.2 | **已整改（`20261202.4`）**：按参考平台的四步给出进度、状态与处理入口，高亮当前步骤；新增部署架构完成度；页头给出平台类型与系统类型 |
| ENV-R11 | P3 | 资源更新连接信息后，台账仍显示上一次的「检测通过」 | §10.4 | **已整改**：属性摘要变化时检测状态重置为未检测 |
| REF-R31 | P1 | 资源绑定、配置项引用与证书挂载都带「版本」：绑定可固定 vN、配置项要点「使用当前版本」、证书挂载要选「固定版本」；参考平台的资源绑定与证书配置都没有版本，用户反馈「不要有版本的概念，没意义」 | §10.2、§10.4 | **已整改（`20261202.5`）**：绑定、配置项引用与证书挂载只指向对象本身，读取当前内容，更新经配置生效下发；迁移 45 清空已有固定；界面与交换表不再出现版本 |
| ENV-R13 | P2 | 交付概览与资源绑定页高度不随屏幕：概览左栏（资源申请 + 部署架构完成度）远高于右栏，资源绑定页左侧树比右侧面板短，两栏底部不齐 | §10.2 | **已整改（`20261202.6`）**：大屏上两页占满一屏，两栏等高、各自滚动；概览去掉部署架构完成度卡片 |
| UI-R20 | P3 | 平台管理入口层级深：参数设置、访问控制、操作审计、回收站藏在「系统设置」下两级页签里；参数设置每个分类只有两三项，按钮离表单很远 | §11.2、§11.5 | **已整改（`20261202.6`）**：四项改为侧栏一级入口，访问控制保留账号 / 角色 / 授权页签；参数设置改为单页三组、底部常驻保存条 |
| BUILD-R01 | P2 | 构建页总用默认组织：应用镜像在同一仓库的其他已授权组织时，版本显示「暂无历史版本」，构建会在默认组织另起 1.0.0 | §4.3 | **已整改（`20261202.6`）**：默认组织没有镜像时自动查找其他已授权组织并选中，均无则回默认组织，页面说明并可改回 |
| TPL-R01 | P2 | 工作负载模板与配置制品都要「选版本」：环境 / 应用 / 单元固定模板 vN，模板发布后要逐个升级；应用配置制品要填版本号登记，单元从版本列表中选；配置模板中还有无人使用的「环境预置」与 ERP、标准工作负载两个内置模板 | §8.2、§10.5 | **已整改（`20261202.7`）**：引用模板本身、始终按最新发布渲染；只保留「标准工作负载」并可手动新建；配置制品发布即生效、单元默认跟随，可为单元微调专属配置并恢复跟随；环境预置下线 |
| TPL-R02 | P2 | 旧逻辑把任一内置模板的第 1 版都当作「模板之前的原有布局」，选择内置标准工作负载模板的单元不会叠加模板对象 | §8.2 | **已整改（`20261202.7`）**：原有布局只指已下线 ERP 模板的第 1 版 |
| ENV-R14 | P3 | 集群尚未配置连接时，单元的运行状态与线上配置显示红色错误「集群连接尚未配置」 | §8.4 | **已整改（`20261202.7`）**：错误码 `CLUSTER_UNCONFIGURED`，界面显示「集群尚未接入」及配置指引 |
| ACC-R06 | P1 | 发布与审批授权只能整命名空间：无法表达「只能发某几个命名空间的几个应用」「只能审批某几个应用的发布」 | §6.3 | **已整改（`20261202.6`）**：授权可限定命名空间与项目 / 应用（Schema 46），发布、运维、回滚、审批与待审批列表按应用判定 |
| ENV-R12 | P1 | 纳管（仅镜像）单元在资源绑定页保存「部署单元信息」被拒（「请先完成整套工作负载接管」），而同页的关联资源可以保存；现场 30 个二开单元均为纳管，部署架构无法完整登记 | §10.2 | **已整改（`20261202.4`）**：单元信息与资源绑定、所需资源一样可在接管前登记，登记的绑定也可逐行检测 |
| REF-R32 | P1 | 产品、文档与数据里到处是参考平台的名称（界面「部署架构（… DeployArch）」、分组「CCE / … 铺底」、描述前缀、布局与策略取值、迁移名称、文档与需求编号） | §12.1、全文 | **已整改（`20261203.1`）**：代码、界面、文档、脚本与铺底包不再出现该名称（编号改为 `REF-Rnn`，文档以「参考平台」指代）；取值改为 `layout: standard`、`levels-v1`、`format=deploy-arch`；已发布迁移改写并保留旧哈希兼容（§12.1），第 48 版转换数据；Git 历史中的旧提交未改写 |
| ACC-R07 | P1 | 没有生产权限也能看到生产：项目级授权与全局只读能看到生产环境的部署单元、发布与构建记录 | §1.2、§6.3 | **已整改（`20261203.1`）**：新增 `production.view`，生产对象只对有生产授权的账号显示（绑定在生产对象上的授权、生产角色、「全局只读（含生产）」） |
| ACC-R08 | P2 | 授权的「修改」只能改有效期与说明，换项目、环境或角色要撤销重授；一次只能授予一个角色 | §6.5、§11.2 | **已整改（`20261203.1`）**：修改可改角色、授权对象与限定范围，与已撤销授权重复时接管；向导可多选角色并按角色分组选择范围 |
| UI-R21 | P2 | 环境第三步的配置列表与「基础设施配置项」交互不一致：更多条件抽屉、「更多操作」下拉、行内「更多」菜单、新增用弹窗 | §10.2 | **已整改（`20261203.1`）**：即时筛选、平铺按钮、列表上方的行内多项新增面板、编辑 / 删除直接显示，少用的操作在行编辑状态里 |
| ENV-R15 | P2 | 部署单元的配置列表对环境级配置项也显示「删除」，点击会删除整个环境的配置项 | §10.2 | **已整改（`20261203.1`）**：单元的配置列表只能删除该单元自己的配置项 |
| ENV-R16 | P3 | 部署架构的部署单元信息含「模板租户」，现场不用 | §10.2 | **已整改（`20261203.1`）**：界面、导入导出、单元复制与概览统计去掉模板租户，接口与导入表中的该字段被忽略 |
| BUILD-R02 | P3 | 构建页「推送仓库与组织」的选项带「（默认）」「 · 有此镜像」后缀 | §7.1 | **已整改（`20261203.1`）**：选项只显示「仓库 / 组织」，自动选组织的说明留在下拉框下方 |
| BUILD-R03 | P2 | 默认构建方式是累加构建 | §7.1、§12.1 | **已整改（`20261203.1`）**：新建应用、构建页与引擎缺省全量构建，第 49 版迁移把已有应用改为全量 |
| ENV-R17 | P3 | 环境卡片显示切片与架构等现场不关心的信息 | §11.5 | **已整改（`20261203.1`）**：卡片只显示编码与更新日期 |
| ENV-R18 | P1 | 交付概览没有检测入口；在资源台账检测过、或在集群连接测试过，概览仍显示「未检测」（多命名空间环境只检测默认命名空间，集群要求不认连接测试） | §10.2 | **已整改（`20261203.1`）**：概览基础设施卡片可一键检测（`checks/run`，覆盖每个命名空间），逐项显示结果；集群取环境检测与连接测试中较新的结果 |
| ENV-R19 | P2 | 「发布需要审批」只在命名空间的部署档案页「发布策略」页签里能设，用户找不到 | §8.3 | **已整改（`20261203.1`）**：环境第 4 步新增「发布审批」页签，逐命名空间设置审批人数、平台管理员确认与就绪超时；只改策略时不再要求集群连接可用 |
| REL-R01 | P2 | 发布审批不能按时段放开：测试环境（如 UAT）周末与工作日 8:30–17:30 以外发布也要等人审批；生产则必须全时段审批 | §8.3 | **已整改（`20261203.2`）**：发布审批新增「仅工作时间审批」，按提交时间判断，工作时间外提交的非生产发布免审批（含平台管理员确认）；生产与历史 staging 全时段审批，不能设置工作时间；删除旧对象的发布仍强制审批 |
| ENV-R20 | P1 | 部署架构的数据库、Schema、用户只能从资源台账已有实例中选，而资源名称不允许下划线，`ae_uat` 这类名称根本登记不了 | §10.2、§10.8 | **已整改（`20261204.1`）**：按参考平台按名称关联，三类数据库资源以数据库标识命名，直接填写即登记（数据库依赖 Gauss 集群、用户依赖数据库、Schema 属于数据库并依赖用户）；用户密码可取敏感配置 `gauss_password_<用户名>`；数据源推导按叶子绑定，一个 Schema 一个数据源 |
| ENV-R21 | P1 | 资源绑定「覆盖导入」报错：本平台导出的表原样导回，每行都报「请先按接管流程处理仅纳管镜像的服务」；参考平台导出的表每行都报「没有匹配到有权使用的分配」，有任何错误行就不能导入 | §10.2 | **已整改（`20261204.1`）**：纳管单元可导入部署架构；不属于本环境的命名空间记为跳过；按名称绑定并登记新名称，资源项 KEY 与实例名视为同一绑定；只替换表中有的资源列，其他绑定保留；Kafka 列忽略；原样导回为「未变化」 |
| ENV-R22 | P2 | 部署架构与资源台账里有现场用不到的 Kafka、Nginx | §10.2、§12.1 | **已整改（`20261204.1`）**：部署架构去掉 `kafka`、`kafka_app` 两行与两列，资源台账不再预置 Kafka、Nginx（Schema 52 删除已有环境的预置项），三类资源类型停用 |
| ENV-R23 | P2 | 资源台账里还能看到 Kafka、Nginx 网关，MQS 显示为「MQS (RocketMQ)」并要求填写 RocketMQ 的 NameServer 与访问密钥 | §10.2、§10.4、§12.1 | **已整改（`20261207.1`）**：资源台账、资源类型筛选、新增与添加资源项都不再有 Kafka、Kafka 应用与 Nginx 网关，此前登记的不再列出或导出，导入时跳过，集群快照不再给出 Kafka 端点候选（Schema 53 清理资源项与输出键定义）；MQS 类型名为「MQS」，按参考平台登记 MQS TCP 地址（带端口、分号分隔）、区域路由（默认 HCS）与区域（默认 GREEN），导出 `MQS_SERVER`、`ERP_MQ_DESTINATIONDC`、`ERPMQ_MQS_DESTINATIONZONE` |
| UI-R23 | P2 | 部署配置的交互和参考平台差距大 | §10.2 | **已整改（`20261204.1`，持续）**：资源绑定按参考平台布局（左侧覆盖导入 / 导出 / 搜索 / 树与 ＋，右侧两个折叠区，操作列图标在序号之后，「修改资源绑定」弹窗可输入新名称，「维护」就地补参数，待创建状态，总条数）；每个步骤底部「上一步 / 下一步」（最后一步「完成」回到交付概览）；资源台账按参考平台「资源管理」排列（筛选一行、新增 / 批量删除 / 一键检测、图标操作紧随序号、状态 / 检测结果 / 添加方式 / 创建人分列、查看详情，见 §10.2） |
| CFG-R02 | P1 | 配置参数到处都是、关系不清：环境页头 ⋯ 里藏着公共默认值等参数入口，全局配置几百项、部署单元配置又几百项，`APIGW_HOST` 在全局、部署单元和基础设施配置项里都出现，还另有一份「默认值」 | §10.2、§10.3、§10.8 | **已整改（`20261203.2`）**：取值顺序写明为部署单元值 › 项目值 › 环境值 › 公共默认值，每层只列自己的值——部署单元配置默认不列集群快照、全局配置默认不列无人填写的预置键并带出项目值（均可一键显示），公共默认值移到配置模板全平台一份，`APIGW_HOST` / `DOMAIN_BACKEND` 只在全局配置（Schema 51），环境工具放到所属步骤的页签条上，去掉 ⋯ 菜单 |
| UI-R22 | P3 | 平台管理菜单零散：访问控制、操作审计、回收站、参数设置各占一个入口 | §11.2 | **已整改（`20261203.2`）**：「访问控制」改名「用户管理」；参数设置、操作审计、回收站合为「系统管理」，页顶页签切换 |
| UI-R24 | P1 | 在现场的 Microsoft Edge 里页面显示错乱、业务报错：外壳不满一屏、页面底部一大块空白，列表筛选与工具栏换行错位，资源台账、构建等页面数据不全或报错 | §11.5 | **已整改（`20261208.1`）**：现场 Edge 早于 108（不支持 `dvh`）。根因有三：请求封装用 `URLSearchParams.size`（Chrome / Edge 113 才有）判断是否带查询串，旧版 Edge 里所有 GET 请求都丢掉了参数（分页、筛选、环境、`include_requirements` 等），资源台账只剩 3 条、构建目标缺环境；`100dvh` 被忽略，外壳只有内容高；`:has()`（105 才有）写的样式整条失效。改为 `toString()` 判断、`vh` 回退、去掉全部 35 处 `:has()`、补齐 `at` 等内置方法与 `structuredClone`，构建目标定为 Chrome / Edge 88；用 Chromium 88 与 100 实测 16 个主要页面满屏、无脚本错误，资源台账 14 条完整；`20261208.2`：现场确认为 Edge 92。补测发现弹窗的内边距与高度上限取自含 `dvh` 的样式变量，在 92 里整体失效（标题贴边、底部按钮错位），插件改为 `@supports` 写法，构建结果中 `@supports` 之外不再有 `dvh`；Chromium 92 下 40 个页面满屏、无接口错误与脚本错误，10 个主要弹窗内边距与高度正常，构建选环境、资源台账新增与筛选、全局配置搜索与行内编辑、资源绑定修改弹窗、账号新增与搜索等操作正常 |
| CFG-R01 | P2 | 配置的「锁定 / 管控项」用户认为没有必要 | §10.2、§10.3 | **已整改（`20261203.1`）**：取消锁定——界面去掉锁定开关、「管控项」筛选、「环境锁定」标记与「控制配置」视图，写入忽略 `locked`，导入导出去掉「锁定」列，结构参数去掉「锁定 / 可覆盖」，第 50 版迁移解锁已有配置；部署单元的值总是优先于环境值 |
| UI-1…10 | P3 | 空状态沉底、短表单保存按钮远离输入框、关键词与反查输入框过窄、原生文件控件、原始时间串、配置键字体不一致、DU 推导规则不可见、环境抬头重复显示切片号、窄屏子页签被截断 | §11.5 | **已整改**：在隔离候选实例上按 1440 / 390 两种宽度逐页走查 108 个视图，无失败请求、控制台错误或页面级横向溢出 |

复核后保留的改动：发布提交与领取改用咨询锁和 `SKIP LOCKED`、环境准备租约（§6.4）；接管外部共享引用（§3.5）；存量台账转 CCE 待核验（§8.1）；中止滚动验证与滚动诊断（§8.3）；线上漂移（§8.4）；CCE 签名协商持久化与续签证书回写（§9）；20 类资源（§10.4）；环境交付身份字段（§10.2）；配置废弃与反查（§10.8）。

### 14.3 演进路线
1. **第一阶段（止血）【已完成 2026-11-27】**：
   - 提交现状并做到制品可追溯；
   - 去除纳管导入的越权写入；
   - 发布候选按环境分组，缺镜像时使用专用错误码；
   - 修正命名空间策略的报错与“进行中”筛选。
2. **第二阶段（统一口径）**：
   - 已完成：统一镜像目标解析与界面来源展示、分环境仓库路径、D-05 / D-07 决策与落地、ELB 共享监听；旧审查报告的 P0/P1 异常路径闭环（§14.2）；主线收敛改动的源码级复核与合入（`.12`，§10.8）；
   - 待完成：组织映射独立成表；补齐管控配置的内置密钥（随机生成、不可修改，§10.1）；按 D-13 联调后更新标准工作负载。
3. **第三阶段（结构收敛）**：
   - 新功能落在领域包，核心实体强类型化；
   - 列表接口改为数据库分页；
   - 清理遗留表与遗留版本列；
   - 页面改为以任务为中心，合并重复入口。


### 环境配置与部署单元资源绑定（2026-11-30）

环境的配置步骤直接列出全局配置、部署单元配置、敏感配置和证书配置。列表列为配置键、值、状态、描述、分组和操作。环境锁定保留在状态筛选和行编辑中，公共默认、渲染输入和引用规则仍可从环境菜单访问。普通配置、敏感配置使用带版本检查的事务批量保存。证书的分组和描述有独立的元数据版本，批量修改保留文件及挂载固定版本。

基础设施资源清单登记环境可用实例，资源申请参数维护区域、云账号、VDC 和资源空间等输入。迁移 34 使用 SQL 为参数与资源输出键建立公共索引。新建及升级环境补齐缺少的参数，沿用已登记项及其值。Redis、数据库、etcd、MQS、OBS、IAM 的公有连接键可以由已关联的环境实例派生至 `application-iac.properties`，敏感键仅供部署单元的 Secret 引用。ELB 与云证书提供 Ingress 字段。实例属性、所需参数和可生成的键分别在资源清单与配置页可查。

参考平台的应用配置预置清单、`HistoryConfigAdapter` 和 `DuResourceQueryService` 分别提供资源申请键、资源属性到配置键的映射、以及按环境/产品/DU 和顺序读取绑定的依据。产品树选择 DU 后，可以声明仅本单元需要的资源类型和可选实例名或别名，再绑定实际实例并固定版本（`20261202.4` 起新绑定跟随资源当前版本，显式版本才固定，见 §10.2）。应用模板要求共同参与该单元的就绪检查。环境预选实例只表示环境关联，新建单元及 Excel 导入以明确选择的实例为准。旧绑定保留原实例和版本，镜像纳管单元可登记依赖，实际配置交付遵循其托管模式。


## 环境配置与部署单元归属

环境资源台账以环境资源要求为底表。清单和台账按同一资源项 KEY 匹配，已经关联的实际实例携带对应 KEY，未关联的项直接打开该项的绑定编辑。登记、Excel 交接、资源要求和绑定引用均接受 ELB、前端 ELB、后端 ELB 及 ELB 证书的显示名称。Ingress 域名和云实例 ID 使用各自字段。

部署单元的绑定树按项目、应用两级展示。选中应用即按该项目和应用维护固定资源版本，可先绑定再登记实例（此后改为与参考平台一样按部署单元维护部署架构，绑定跟随资源，见 §10.2）。在同一环境内，部署实例继承应用的架构绑定，命名空间资源仅在该命名空间内生效。实例已有绑定、别名和固定版本单独保留。架构目录 v5 覆盖 20 类可登记资源。

迁移 35 使用 SQL 在公共渲染库新增 239 个普通配置键定义，来自参考平台的 PUBLIC / TP 全局预置和 CCE 共享文件。按输出文件区分全局属性、IaC 属性和运行变量。新建与已有环境沿用同一个公共定义，环境值、锁定及单元覆盖使用原有版本控制。预置 SQL 只包含键定义。核对快照时，同环境内跨应用的同来源、同值项可以归入全局。只能证明定义相同的项在全局待填，保留能够确认的单元差值、身份字段和显式覆盖。文件级观测值默认待确认，敏感来源保留脱敏规则。读取当前命名空间最新回执时按项目应用、命名空间、工作负载、容器和 UID 识别实例，列表和 Excel 共用同一归属判定。

2026-11-27 的三份 CCE 快照共含 30 条工作负载记录。按实际引用的 ConfigMap 统计，四个文件分别出现 106、34、1 和 363 个不同属性键。各文件独立计数，同名键依据挂载来源和单元有效值判定归属。


### CCE 环境公共证书

三份 CCE 快照中，5 个命名空间均提供 `certificate-secret`。30 个工作负载整目录挂载到 `/opt/security/rootkeys`。环境证书配置通过迁移 36 的公共字典展示 10 个文件 KEY，保留文件名大小写。包括 `ca.pem`、`cacerts`、`client-key.pem`、`client.pem`、`dcs-redis-ca.crt`、`gauss-ca.pem`、`gaussForRedisCa.crt`、`kafka.client.truststore.jks`、`mqs-ca.pem`、`te.pfx`。快照另有两个根密钥文件 `1.key` 和 `2.key`。

字典只保存文件名、类型和顺序。已有环境和新建环境都能看到待上传的公共 KEY。文件上传后在该环境的证书库中加密保存，部署单元按公共路径继承该证书的当前文件；同证书或同路径的应用、单元引用优先。与参考平台证书配置一样，证书没有版本：应用模板与单元的证书挂载只指向证书（`unit_certificates` / `app_template_certificates.version_id` 仅为兼容列，读取时一律取证书当前文件），重新上传后经「配置生效」下发；证书库保留「上传记录」（时间、文件、摘要、说明）供审计，界面不显示版本号。证书挂载 Excel 去掉「版本」列，旧表中的该列导入时忽略。证书目录、渲染输入及 Excel 元数据使用同一组公共键。空 KEY 不产生 Secret 内容或挂载。

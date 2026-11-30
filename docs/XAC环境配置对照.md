# XAC 与 SWR v4 环境配置对照

## 当前的环境资源与配置流程（交付 .27）

XAC 在 `XacEnvServiceImpl.initOnEnvCreated` 中依次初始化资源基线、配置、证书和 APIG 插件。资源基线导入部署架构，随后初始化 SWR 和 Nginx 的 IMPORT 记录，状态为 INIT。记录带有模板名称和输入字段，后续可以补齐实例信息。[外部资源初始化](../../xac-recovered/modules/xac-platform-config/src/main/java/com/huawei/meta/xac/config/service/impl/ResourceInitServiceImpl.java#L51) · [初始状态与字段](../../xac-recovered/modules/xac-platform-config/src/main/java/com/huawei/meta/xac/config/service/impl/InfraManagerServiceImpl.java#L168)

资源管理的 `IMPORT` 录入已有实例，`LOAD` 和 `CREATE` 分别交由对应策略加载或创建。初始化参数在环境的 `INIT / GLOBAL_COMMON` 阶段保存，部署单元绑定另外记录消费关系。[环境创建](../../xac-recovered/modules/xac-platform-infra/src/main/java/com/huawei/meta/xac/infra/env/domain/XacEnvServiceImpl.java#L270) · [资源登记与执行](../../xac-recovered/modules/xac-platform-config/src/main/java/com/huawei/meta/xac/config/service/impl/InfraManagerServiceImpl.java#L104) · [INIT 参数](../../xac-recovered/modules/xac-platform-config/src/main/java/com/huawei/meta/xac/config/service/ResourceApplicationConfigService.java#L57)

SWR 的基础设施首屏按这个顺序组织操作。

1. **资源清单**先给出环境预置及实际缺项。镜像仓库和 Nginx 网关默认列为按需项。可添加资源类型、指定实例名称并标为必需或按需。环境自定义项随环境保存，更换预置也会保留。
2. **资源台账**登记真实实例、连接属性和所属范围。从清单进入登记会预填类型和指定名称，保存后返回原项确认关联。登记表根据资源类型列出必填字段。部署单元在自己的绑定页选择实际消费的资源。[SWR 资源类型和字段](../internal/delivery/resource-types.json)
3. **初始化参数**维护环境标识、区域等输入。准备集群中的 Namespace 或拉取 Secret 时，从相应铺底项选择具体命名空间、执行方式，并查看回执。管理员可从清单单独进入 CCE 快照批量铺底，预览后确认写入。

配置键由版本化 SQL 直接预置。一份公共定义记录键、类型、默认值和渲染目标。本环境只维护差异，单元级工作区管理显式覆盖。左侧产品 / DU 树选中部署单元，右侧编辑该单元的属性与有序资源绑定。申请阶段的区域等输入、基础设施实例、工作负载模板、敏感文件和公共配置分别保留其来源。[预置 SQL](../internal/store/seeds/033_render_keys.sql) · [XAC 产品 / DU 资源绑定流程](../../xac-recovered/docs/go-rewrite/frontend/02-deploy-architecture-pages.md)

| 文件或对象 | 当前值从哪里来 |
| --- | --- |
| `production-deploy-config/application.properties` | CCE 共享包的 profiles 顺序 |
| `production-deploy-config/application-iac.properties` | 当前环境和命名空间已关联资源的公开派生键，例如 Redis、Kafka 和数据库连接；口令、密钥保留在单元敏感链路 |
| `production-deploy-config/application-global.properties` | 指向此文件的公共配置及环境覆盖 |
| `<单元>-properties/application-custom.properties` | 应用制品和该单元实际使用的普通配置、绑定覆盖 |
| `<单元>-secret-properties/application-secret.properties` | 敏感制品及已授权的敏感引用，仅在物化时读取 |
| `log4j2-std.xml` | 配置键 `image.log4j2.mount.enabled` 控制单元文件挂载及 JVM 参数；可单独填写 XML |
| Deployment / DaemonSet、Service、Ingress、HPA | 所选工作负载模板、结构配置、命名空间、镜像、凭据引用和入口资源等 |

XAC 通用镜像模板将生产配置卷命名为 `<DU>-production-config`。本项目按照现场 CCE 选择了命名空间共享的 `production-deploy-config`。两者的对象归属不同，单元特有的值保存在各自单元对象，保证不同 DU 的发布次序不会改变共享文件。[XAC 通用挂载模板](../../xac-recovered/modules/xac-platform-starter/src/main/resources/pkg/image/k8s/templates/deployment.mustache#L49) · [现场快照的对象结构](CCE现状快照分析-20261127.md#L94)

## 早期版本对照

下文记录 schema 13 的历史对照。schema 15 的当前页面和配置优先级见[环境部署配置开发与验收](环境部署配置开发与验收.md)。XAC 会话 01a1cd87-44cb-7ac1-92ec-c5172667c419 的设计交付以 go-rewrite 为依据，SWR 会话 01a1ddbd-c00f-72f0-a932-decc9476fc07 的旧库基线用于迁移回归。兼容目标是镜像交付所需的业务与页面，接口使用 SWR 的同源 /api。[XAC 交接总表](/data/xac/xac-recovered/docs/go-rewrite/GO_REWRITE_HANDOFF.md) · [设计结论及证据边界](/data/xac/xac-recovered/docs/go-rewrite/COMPLETION_AUDIT.md)

## 选择环境与配置范围

XAC 从环境列表进入指定环境，后续功能携带 envId。SWR 将其落实为一个主导航入口“环境配置”。从卡片选择环境后，地址中的环境 ID 决定配置表单和可选对象。服务绑定与命名空间部署档案也按该环境校验归属。[XAC 环境首页与上下文](/data/xac/xac-recovered/docs/go-rewrite/frontend/27-legacy-environment-home-dialog-and-context.md)

| 环境内入口 | 可操作内容 |
| --- | --- |
| 资源配置 | 资源申请、登记、服务绑定、命名空间登记与准备任务 |
| 应用配置 | 配置集、敏感项、结构参数、有效值来源与迁移检查 |
| 配置发布 | 预览当前环境的受影响服务、提交批次、查看发布记录 |

新环境使用自己的配置目录。存量平台和项目配置通过逐环境校验后复制为环境快照，复制来源可在“配置来源与迁移”查看。集群连接、证书库、环境预置和平台级资源、配置、参数从环境列表的“公共设置”维护。项目默认值从项目详情维护。原有带环境编号的配置链接可直接进入相应环境和栏目。

## 从环境到发布

| 用户动作 | XAC 依据 | SWR 实现 |
|---|---|---|
| 新建环境、申请资源 | [按平台初始化台账](/data/xac/xac-recovered/docs/go-rewrite/resources/10-environment-resource-initialization.md) | 向导加载有权限的已有记录，预览必需、可选、已选和待补项。创建只写本地环境、引用、预置配置及申请参数。 |
| 维护申请参数 | [INIT 阶段规则](/data/xac/xac-recovered/docs/go-rewrite/backend/04-resource-application-config.md) | 在环境工作区独立维护。普通值原样保存，敏感值加密并支持保留原值；同一环境、同一敏感类别的申请键与默认/管控变量校验重名。申请参数供运维登记，服务渲染使用运行配置。 |
| 绑定服务资源 | [产品和 DU 的绑定页](/data/xac/xac-recovered/docs/go-rewrite/frontend/02-deploy-architecture-pages.md) | 按环境筛选项目与应用，进入具体服务绑定可见资源和别名。区分历史父链导出与创建依赖；删除前展示引用，并在事务内复核。 |
| 配置与证书 | [普通与敏感配置的读取规则](/data/xac/xac-recovered/docs/go-rewrite/backend/11-config-read-priority-and-source-selection.md) | 环境全局优先于服务覆盖，再取环境内应用值和环境默认。普通变量、敏感变量及文件保留既有规则；结构参数另按平台、项目、环境、命名空间、服务继承。在线查看有效值来源、证书固定版本与脱敏清单。 |
| 准备应用资源 | [Namespace 与 image_secret](/data/xac/xac-recovered/docs/go-rewrite/resources/06-application-resource-semantics.md) | 明确目标后提交准备任务。命名空间和 Secret 各记一份回执；托管 Secret 验证平台归属并使用对象版本更新，引用模式读取已有 Secret。成功后把名称写入命名空间部署档案。 |
| 选择服务生效 | [影响确认与在线生效](/data/xac/xac-recovered/docs/go-rewrite/backend/05-config-effect-k8s.md) | 按当前渲染清单与上次成功发布快照比较，显示变化对象；用户勾选后固定清单、镜像摘要与版本，通过原有审批、执行和就绪观察完成批次。 |
| 模板与状态 | [镜像制品模板](/data/xac/xac-recovered/docs/go-rewrite/artifacts/02-k8s-workload-template-contract.md) | 复用 SWR 渲染器。托管服务可查看 ConfigMap、Secret、Deployment、Service、Ingress、HPA；可选对象由服务规格和命名空间策略决定。仅更新镜像的服务在影响列表说明管理方式。 |

## 逐类型映射

XAC 的 35 个枚举分为 25 类基础设施、10 类应用资源。SWR 登记目录在原有 12 类基础上新增了拉取仓库和 Gauss 集群，共 14 类。下表的来源模式取 HCS 环境目录，字段明细、平台变体、输入和输出边界可追溯到对应合同。XAC 类型能否连通检测与它能否申请或创建是独立能力。[35 类及处理器](/data/xac/xac-recovered/docs/go-rewrite/resources/00-resource-coverage.md) · [参数与模式](/data/xac/xac-recovered/docs/go-rewrite/resources/02-parameter-catalog.md) · [分类、状态与持久化](/data/xac/xac-recovered/docs/go-rewrite/resources/03-management-state-and-persistence.md)

| XAC 类型 | 类别 | XAC HCS 参数目录模式 | SWR 对象或阶段 | 参数、页面动作及交付边界 |
|---|---|---|---|---|
| `cce_cluster` | 基础设施 | import / load | 集群 | 单文件集群连接；环境申请选择；向集群 API 检测版本 |
| `redis_cluster` | 基础设施 | import | redis | 按 SWR 登记地址、端口与敏感凭据；绑定、配置引用和全部端点 TCP 检测 |
| `gauss_cluster` | 基础设施 | import | gauss_cluster | 登记服务地址，检测全部端点，作为数据库的创建依赖 |
| `ingress_elb` | 基础设施 | create / import / load | elb | 引用已有实例；服务绑定、命名空间选择、环境默认依次取值，渲染 Ingress 注解 |
| `elb_certificate` | 基础设施 | create / import / load | elb_certificate | 云证书实例 ID；与 ELB 一起生成入口注解；文件证书通过独立的版本目录引用 |
| `kafka` | 基础设施 | import / load | kafka | 登记 broker 地址、绑定和全部端点 TCP 检测 |
| `iam` | 基础设施 | import | iam_endpoint | 登记已有 IAM 端点和账号，通过绑定导出应用运行参数并检查首个登记端点 |
| `etcd` | 基础设施 | create / import | 后续 | etcd 专属集群部署与运维 |
| `nginx` | 基础设施 | create / import | 后续 | Nginx 基础设施安装及路由配置 |
| `log_manager` | 基础设施 | create / import | 后续 | 日志管理基础设施安装 |
| `backend_elb` | 基础设施 | create / import / load | elb（入口用途） | 已有实例可按 SWR 入口登记；后端 ELB 的云侧创建及后端服务器编排列入后续 |
| `frontend_elb` | 基础设施 | create / import / load | elb（入口用途） | 已有实例可按 SWR 入口登记；按前端 ELB 类型纳管与创建列入后续 |
| `obs` | 基础设施 | import | obs | 登记对象存储端点、桶和访问凭据，供服务绑定和全部端点检测 |
| `swr` | 基础设施 | import | swr | 仓库主机、独立拉取账号和凭据；环境申请选用，TCP 检测，准备任务消费固定版本 |
| `mqs` | 基础设施 | import | mqs | 登记 NameServer、访问标识与密钥，供服务绑定和全部端点检测 |
| `functiongraph` | 基础设施 | import | 后续 | 函数计算平台接入与角色配置 |
| `mrs` | 基础设施 | create / import | 后续 | 大数据 MRS 集群接入 |
| `dgc` | 基础设施 | create / import | 后续 | 数据治理实例接入 |
| `dws` | 基础设施 | create / import | 后续 | 数据仓库集群接入 |
| `mbi` | 基础设施 | create / import | 后续 | 商业智能实例接入 |
| `etl` | 基础设施 | create / import | 后续 | ETL 平台管道接入 |
| `obs_object` | 基础设施 | create / import | obs（已有桶） | 可登记已有桶供应用读取；对象桶云侧开通列入后续 |
| `obs_posix` | 基础设施 | create / import | obs（已有桶） | 可登记已有端点和桶名；并行文件桶专属开通及语义列入后续 |
| `cdm` | 基础设施 | create / import | 后续 | 数据迁移集群接入 |
| `namespace` | 应用 | 见类型执行合同 | 命名空间 | 已有登记可选择；按环境关联；显式准备时查询并按需创建 Namespace |
| `gauss_db` | 应用 | 见类型执行合同 | gauss_db | 登记地址和端口，支持绑定与 DB_HOST/DB_PORT 导出，可关联 Gauss 集群 |
| `gauss_schema` | 应用 | 见类型执行合同 | gauss_schema | 登记库名和 Schema，记录对数据库、用户的依赖；引用导出 DB_NAME/DB_SCHEMA |
| `gauss_user` | 应用 | 见类型执行合同 | gauss_user | 登记账号与密文，可指定数据库依赖；历史绑定沿原父链生成连接参数 |
| `kafka_app` | 应用 | 见类型执行合同 | 后续 | Kafka App 创建、共享凭据及云任务观察 |
| `image_secret` | 应用 | 见类型执行合同 | 应用资源准备任务 | 目标命名空间、Secret 名、模式、拉取仓库固定版本；引用已有或维护本环境所属的拉取 Secret |
| `cae_env` | 基础设施 | create / import | 后续 | CAE 环境接入 |
| `cae_app` | 应用 | 见类型执行合同 | 后续 | CAE 应用创建 |
| `cae_component` | 应用 | 见类型执行合同 | 后续 | CAE 组件发布 |
| `mqs_bridge` | 应用 | 见类型执行合同 | 后续 | LiveFunction 消息桥接配置 |
| `redis_bridge` | 应用 | 见类型执行合同 | 后续 | LiveFunction 缓存桥接配置 |

SWR 类型目录另含通用端点 endpoint 和配置中心 config_center。集群、命名空间、文件证书和准备任务使用各自的业务实体。云侧 ELB、Gauss 建库/建用户、CAE、HIS 和 AP 专属执行留在后续规划。

## 接口与存量数据

接口以已登录用户的项目、环境、命名空间和资源权限为准。写请求使用现有 CSRF 保护，准备操作要求全局环境配置与集群管理权限。

| 操作 | 接口 | 约定 |
|---|---|---|
| 资源预览与保存 | POST /api/environments/preview、POST /api/environments、GET/PUT /api/environments/{id}/resource-request | selections 为“需求键 → 本地对象 ID”，entries 为申请参数。编辑资源申请带 base_version。预置支持字符串和含 type/name/required 的对象。预览返回按平台解释的字段提示与可执行动作，无法映射的保留类型显示缺项原因。 |
| 检测与资源引用 | POST /api/environments/{id}/checks、GET /api/resources/{id}/usage | 检测已选择的对象，回执绑定对象及当时版本。集群、Namespace、Secret 调 Kubernetes API；有服务地址的登记类型验证首个 TCP 端点，其余登记项核对类型和版本。引用详情按权限显示。 |
| 准备任务 | POST/GET /api/environments/{id}/preparations、GET /api/environments/{id}/preparations/{task}、POST …/{task}/retry | 提交携带 Idempotency-Key。namespace 模式只准备 Namespace，reference 引用已有 Secret，manage 使用独立拉取仓库的固定版本。失败重试复用目标和已记录步骤。 |
| 发布预览与批次 | GET /api/environments/{id}/config-releases/preview、POST /api/environments/{id}/config-releases、GET /api/config-releases/{id} | 支持搜索、affected、limit 和 offset。每批显式选择 1–100 个服务，传 service_ids 和所选 preview_tokens。过期预览返回 409，重复幂等键可回读原批次。旧 SWR 调用可仅传 service_ids。 |

在现有 v4 库执行 schema 10 → 11 的增量迁移。新表记录申请、选择、检测、外部准备任务与创建依赖，已有 ID、父链和发布历史原样沿用。旧环境继续使用迁移复核流程。旧库演练凭据是占位数据，真实集群验收使用独立凭据与独立数据库。 [旧库说明](旧库演练数据库.md)


## 环境基础目录和产品树

目录版本 1 来自 SIT 和 UAT 的资源申请、部署架构、全局配置及敏感配置导出。按原始键名分别得到 40 个申请键、273 个全局表键、373 个敏感表键。两份 SIT 全局表逐行相同。业务范围单独保存，普通与敏感重名的 4 个键按敏感项处理。该版本每环境生成 40 条申请定义、623 条运行定义、22 条部署参数和 16 条架构定义，共 701 条。打包文件只保留键名、作用域、流程、分组和用途。环境标识取新环境编码，区域取创建时的选择。凭据、客户资源实例名、业务地址与掩码均不作为环境初值。

历史目录版本 2 使用同一批工作簿逐行复核业务流程与分组。剔除 AP 流程或 AP 分组的来源行后，97 条定义失去全部来源，29 条混合来源定义仅保留 TP 元数据。每环境共 604 条 XAC 目录定义，包括申请 40 条、运行 526 条、部署规格 22 条和架构 16 条。SWR 自有的部署字典单独管理。升级时，已填写或绑定资源、被部署单元引用或由模板声明的 AP 参数转为本环境自定义项，保留原有标识、数据和保密规则。

每个目录项独立保存版本、是否启用、显式空值、加密值或固定版本绑定。项目与应用在产品树中维护，架构项与应用关联后，Gauss、Redis、Kafka 等绑定可参与该应用在本环境的配置解析。环境内应用设置通过目录的“适用应用”维护。CAE 字段可登记。Kubernetes 的 22 项分别映射到 Deployment、DaemonSet、三种探针、退出等待和 HPA。CPU/内存指标来自资源指标 API，JVM 与 QPS 来自自定义指标 API，集群能力在发布前核对。

接口包括产品树 `GET /api/product-tree`、目录查询与修改 `/api/environments/{id}/catalog`、目录升级预览与确认 `/api/environments/{id}/catalog-upgrade`、接管预览与待接管修订 `/api/services/{id}/takeover`，以及沿用审批队列的接管发布 `/api/services/{id}/adopt`。环境与配置集的旧链接可继续访问。系统设置请求支持 `base_version`，浏览器每次保存带上最近读取的版本，成功回执包含生效版本。


旧版发布包的服务登记、原地镜像更新、既有对象导入和首次接管分别对应 services/catalog.py、deploy/worker.py、services/imports.py 与 services/manifests.py。v4 将新建托管、仅镜像纳管和整套接管分为独立操作；系统设置借鉴旧版 sysconfig.py 的持久化后生效机制，使用带版本的配置快照和动态构建限额。版本化环境预置通过 `POST /api/environments/{id}/apply-preset/preview` 计算差异后提交，依据旧版本、最新版本与当前环境配置逐项保留本地修改。


## 历史环境目录 v3

从版本 2 退役 32 条运行项和 1 条申请项。MRS 组的 27 项包含 DataFabric、ModernBI、帆软、特定 CSB 租户空间及大数据 KMS 实例地址，DGC 组有 3 项。跨组专用项为 `DOMAINNAME_DGC`、`DWS_DBURL` 和申请项 `services.bds.projectId`。精确身份与源分组见[退役清单](../internal/delivery/retired-analytics-catalog.json)。

目录 v3 铺设 39 条申请、494 条运行、22 条结构、16 条架构和 22 条 SWR 原生部署参数。通用 Kafka、OBS、IAM、KMS、Gauss 密码及历史敏感键的脱敏规则继续适用。升级会识别上一次 AP 迁移归一化过的源行。环境内已填值、显式空串、绑定、锁定、模板声明、申请镜像或单元引用均有保护。

## 当前实现

版本 4 的环境目录默认保留 60 条。应用按制品声明选择环境输入，运行参数、全局属性、原生敏感文件和证书分别生成到 Kubernetes 对象。[应用制品与六份现场清单](应用配置制品与华为Stack交付.md) · [保留和退役项目](环境目录铺底清理对照.md)

# SWR v4 开发约定

独立 Go + Vue 3 / TypeScript / Element Plus 工程；采用 HCS 浅色设计系统。中文界面与文档。

- 仅修改本目录；相邻所有工程为只读参考，根 DESIGN.md 是授权例外。
- 前端在 web/src，npm 锁文件；禁止 Vben、Ant Design Vue、VXE。产物 web/dist。
- 前端须在 Chromium 内核 88 及以上的 Edge / Chrome 里可用（现场为 Edge 92，交付前用 `.tools/opt/old-chromium/92` 实测）：不用 `:has()`、`URLSearchParams.size`、`structuredClone` 等新特性；`dvh` 只写在样式表里，由构建改写为 `vh` 并把原值放进 `@supports`；`at` 等内置方法见 `src/polyfills.ts`；`tests/browser-compat.test.ts` 守护。
- API / 业务 / Store / 外部适配分层；PostgreSQL 与 openGauss 公共 SQL。
- Cookie 会话 swr_v4_session、CSRF、范围权限、幂等、审批分离与 fencing 不得省略。
- 取值顺序：部署单元值 › 项目值 › 环境值 › 公共默认值，每个键在每层最多一处（部署单元列表不列集群快照，全局列表每键一行并带出项目值，公共默认值只在配置模板）；配置没有锁定（2026-12-03 起取消）。旧配置集的 global 代表强制层级。托管预览和发布共用解析器。
- 独立数据库、数据目录、worker；禁止写入 v3。凭据仅忽略的 0600 本地配置。
- 用真实接口与隔离测试证明完成，不用样例冒充数据。
- 验证 Go test/race/vet、前端 test/typecheck/build 与本地隔离浏览器。

## runtime 与验收边界

- 版本 4.0.0-dev.1；默认监听 12821、静态目录 web/dist；npm ci / npm run build。
- 本地运行使用忽略的 .tools/runtime.env 与 .tools/runtime.yaml（0600）、.tools/data；交付库（runtime.env 中 BUILDER_DATABASE_URL 所指的库，2026-12-01 起为 swr_v4_20261201，原 swr_v4 保留不动）不得写入测试业务夹具。
- PostgreSQL/openGauss 集成测试使用各自管理连接创建 swr_v4_test_* 临时库并清理；不得对 v3 库执行迁移。
- 首次引导兼容密码仅限空库并强制改密；不得降低普通密码策略。外部 Docker/registry/Kubernetes 联调必须与代码级验证分开记录。
- 根 /data/swr/DESIGN.md 与本目录 DESIGN.md 保持一致；功能映射按源码证据记录缺口，未验证不可标完成。
- 当前 detached 运行不等于已安装 systemd 或已验证离线镜像；继承限制详见 README.md。

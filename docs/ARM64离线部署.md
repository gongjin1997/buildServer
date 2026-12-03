# SWR v4 ARM64 离线安装与更新

部署形态为单机 Linux ARM64，应用对外监听 TCP **18180**，PostgreSQL 16.15 只监听容器网络。全新服务器需要支持容器和 netfilter 的 Linux 内核、systemd、Bash、tar/gzip、GNU coreutils、find、diff 和 flock。首次启动和后续更新可在无公网、无 DNS 的内网执行。使用普通 rootful Docker 和本机 Unix socket。业务构建任务通过此 socket 操作 Docker，请只授予可信人员平台构建权限。安装前为数据卷、上传文件、升级快照及恢复时的临时数据库预留空间。

## 首次安装

将同一版本的 `*-install.tgz` 和 `*-install.tgz.sha256` 复制到服务器的同一目录。以下命令使用本次发布号。

```bash
pkg=swr-v4-4.0.0-dev.1-20261202.8-linux-arm64-install
sha256sum -c "$pkg.tgz.sha256"
tar -xzf "$pkg.tgz"
cd "$pkg"
sudo bash ./install.sh
```

首装包带有 `seed/`（现场铺底包）时，安装器把它放入 `data/seed/`，平台首次启动即铺好其中的环境；不需要这些环境时用 `sudo env SWR_SKIP_SEED=1 bash ./install.sh` 安装。

浏览器打开 `http://服务器IP:18180/`。初始账号为 `admin`，通过下列命令在目标机读取随机密码。首次登录会要求修改密码。

```bash
sudo cat /data/swr-build/data/admin-initial-password.txt
curl -fsS http://127.0.0.1:18180/healthz
sudo docker ps --filter name=swr-v4
```

安装器校验包内文件，复用可用的本地 Docker。没有 Docker 的系统使用随包的 ARM64 Docker Engine 28.5.2 和 systemd 服务，包内另带私有 iptables-nft 兼容工具；随包 Docker 的数据目录（镜像与数据库卷）设在 `<安装根目录>/docker`，已有 Docker 沿用其原数据目录。可用的系统 Docker 需要支持 `docker run --pull=never`。使用已有 Docker 时请启用其开机启动。应用和数据库容器均设置为随 Docker 自动重启。应用镜像内含发布版 Go 服务、管理工具、静态页面、Docker CLI、Buildx 和 PostgreSQL 客户端。两张镜像在 `images/platform-arm64.tar` 中，`images.lock` 记录镜像标签和摘要。

默认安装根目录为 `/data/swr-build`。需要其他数据路径时，**仅首装**指定 `sudo env SWR_ROOT=/data/swr-v4 bash ./install.sh`，后续用该目录中的脚本。每台服务器部署一个实例。以相同首装包重试会沿用本实例的凭据和数据。数据库密码、平台主密钥都在目标机生成。平台初始化空库和待配置的连接档案。投产业务构建和发布前，在平台内登记现场内网仓库、基础镜像、集群、凭据与命名空间，并让 Docker 信任现场仓库 CA。带 `--pull` 的业务构建应能从内网仓库拉取相应平台的基础镜像。

| 位置 | 内容 |
| --- | --- |
| `/data/swr-build/current`、`releases/` | 指向活动发布的链接，以及按发布号保存的完整代码目录 |
| `/data/swr-build/config/`、`data/` | 数据库连接、只读配置、加密主密钥、上传与构建文件；`data/seed/` 为现场铺底包（每个环境只铺一次） |
| Docker 卷 `swr-v4-pgdata` | PostgreSQL 数据，数据库名为 `swr_v4`，应用角色为 `swr` |
| `/data/swr-build/backups/`、`history/` | 每次更新前的数据库逻辑备份、配置和文件快照，以及新版本对应的回退点 |

## 后续更新

运维接收 `*-code.tgz` 或 `*-delta.tgz` 和同名 `.sha256`。代码包包含该版完整后端、前端和附加 SQL 历史，可跨过中间版本。差量包根据指定基线的完整清单生成，仅传新增和变动的文件，删除的旧静态文件会从新版本消失。两者均使用同一命令，沿用已安装的 Docker、数据库、运行镜像、配置、用户和数据卷。

```bash
pkg=swr-v4-4.0.0-dev.1-20261201.1-linux-arm64-delta.tgz  # 换成本次收到的包名
sha256sum -c "$pkg.sha256"
sudo /data/swr-build/update.sh --check "$pkg"
sudo /data/swr-build/update.sh "$pkg"
sudo readlink /data/swr-build/current
curl -fsS http://127.0.0.1:18180/healthz
```

`--check` 在临时目录重建并校验目标文件、架构、运行环境、基线及历史 SQL，估算备份与回退所需磁盘空间，并把当前数据库复制为临时库 `swr_v4_check`，用目标程序在副本上演练内置迁移和全部业务 SQL，结束后删除副本。业务服务继续运行；演练失败时正式更新会在同一步失败，应先修正 SQL。正式更新请使用维护窗口，等在途构建和发布结束。脚本串行执行以下步骤。

1. 完整校验已安装版本及目标文件，每个发布号对应唯一内容。
2. 停止应用，备份整个数据库、配置和数据目录。数据库容器和卷贯穿更新。
3. 用目标程序执行内置 schema 迁移，再按组名升序执行业务 SQL。组内先执行 DDL，再执行 DML。同一类型按文件名升序执行，每个文件与其执行记录在一个事务内提交。
4. 使用已有应用镜像挂载新版本，检查发布端口上的数据库健康和登录页原文。检查通过后切换 `current`。重新执行相同包会核对已安装版本，已执行的 SQL 有账可查。

此次提供的基线代码包与首装包版本相同，可用于保存发布基线或核对部署。将来发布新内容时使用递增、唯一的发布号。

## 清空数据重新初始化（重置）

需要丢弃实例上的全部旧数据、以新版本从空库开始时，使用重置包 `*-reset.tgz`。包内有该版本的代码包 `code.tgz`、重置脚本 `reset.sh` 与 `common.sh`、本手册，以及（如有）现场铺底包 `seed/`。

**会清空**：数据库 `swr_v4` 的全部业务数据（账号与授权、项目与应用、环境与配置、集群和镜像仓库连接、构建与发布记录、审计等），以及数据目录 `data/` 下的上传文件、构建日志、平台主密钥和初始密码。**会保留**：`config/`（数据库口令、`runtime.env`、`host.env`）、Docker 引擎与镜像、数据库容器和数据卷、`releases/`、`backups/`。

```bash
pkg=swr-v4-4.0.0-dev.1-20261202.2-linux-arm64-reset   # 换成本次收到的包名
sha256sum -c "$pkg.tgz.sha256"
tar -xzf "$pkg.tgz"
cd "$pkg"
sudo bash ./reset.sh --confirm
```

脚本在维护窗口内串行执行：

1. 校验包内文件、已安装版本与目标代码包，确认没有在途的构建、发布、配置批次和环境准备。
2. 停止应用，按更新相同的方式完整备份数据库、配置和数据目录到 `backups/<时间>-reset-<进程号>/`。
3. 删除并重建空数据库 `swr_v4`（属主 `swr`），清空 `data/`；包内有 `seed/` 时把铺底包放入 `data/seed/`。
4. 用目标程序执行内置迁移，启动新版本。平台首次启动时生成新的主密钥和管理员初始密码，创建开发、测试、生产三个待配置的集群连接与镜像仓库，再按铺底包逐个铺好环境。
5. 切换 `current` 并记录回退点，输出已铺底的环境与管理员初始密码的位置（`sudo cat /data/swr-build/data/admin-initial-password.txt`；`config/runtime.env` 设置了 `BUILDER_ADMIN_PASSWORD` 时为该值）。

任一步失败时脚本自动恢复原数据库、文件、配置和原版本。重置完成后若需撤销，在停写后执行 `sudo /data/swr-build/rollback.sh --confirm`，恢复到重置前的数据与版本。不带铺底包重置用 `--no-seed`；使用其他目录的铺底包用 `--seed 目录`；安装根目录不是 `/data/swr-build` 时在命令前加 `SWR_ROOT=/路径`。

重置后需要在平台中重新维护：集群连接凭据、镜像仓库凭据、账号与授权、敏感配置。旧数据只在 `backups/` 的重置备份中，确认无需找回后可删除该备份目录。

## 回退和断电恢复

正式更新失败时，脚本会自动尝试恢复升级前的数据库、文件、配置和旧代码，并重新检查服务。断电或进程被强制结束后，可续办已有维护记录。再次正式更新也会先处理该记录。

```bash
sudo /data/swr-build/rollback.sh --recover
```

**主动回退会撤回更新成功后产生的业务写入。** 在维护窗口停写并确认可撤回后，执行下面的命令恢复上一次更新前的快照。恢复先还原到临时数据库，成功后交换数据库名，再切换文件及代码。

```bash
sudo /data/swr-build/rollback.sh --confirm
```

回退会把回退前的数据库与上传文件归档到 `backups/<时间>-displaced-<发布号>/`（含 `SHA256SUMS`），只保留最近 3 份，便于事后核对或找回更新期间的写入。

前置同机 HTTPS 反向代理时，在 `config/host.env` 写入 `SWR_BIND_ADDR=127.0.0.1`，在 `config/runtime.env` 写入 `BUILDER_SECURE_COOKIE=true` 与 `BUILDER_TRUSTED_PROXIES=127.0.0.1`，下次更新或恢复时生效。Docker 发布的端口不经过主机防火墙的 INPUT 链，需要限制来源时使用 `DOCKER-USER` 链。

回退点含密码、主密钥和业务数据，按受限备份保管。建议将 `backups/<回退点>/`、相应 `releases/<发布号>/` 和首装包一起备份到独立介质。数据库损坏、整盘丢失等灾备场景需要另行恢复安装根目录和数据库卷或逻辑备份。运行日志可用 `sudo docker logs --tail 100 swr-v4-app` 和 `sudo docker logs --tail 100 swr-v4-db` 查看。

## 查看后台请求和构建日志

从 `4.0.0-dev.1-20261123.3` 起，应用容器输出 API 路由、请求编号、HTTP 状态、耗时和错误代码。打开构建页或服务运行状态页，按一次刷新。遇到仓库超时，可用页面上的请求编号定位同一次读取。下面命令在离线服务器执行。

```bash
sudo docker logs --since 15m -f swr-v4-app
# 将下面的值替换为页面显示的请求编号
sudo docker logs --since 30m swr-v4-app 2>&1 | grep -F '请求编号的实际值'
```

构建任务按 `job_id` 输出入队、执行、推送和结束阶段。Docker 构建工具的逐行输出保存在任务详情的「构建日志」及安装目录 `data/jobs/<任务编号>/build.log`。历史请求只能查询当时已写入且仍在保留期内的日志。

## 维护方制作下一版

在 v4 **源码工程根目录**运行制包脚本。制包机需有 Go、Node/npm 和锁定依赖的缓存或访问途径。目标机直接使用交付的 ARM64 二进制和前端生产文件。普通代码包与差量包的生成均无需 Docker。现场只有 SQL 或已构建的程序、静态文件时，可直接用首装包内的 `swrctl` 制作差量包。[ARM64 现场制包步骤](ARM64现场制作差量包.md)

```bash
# 后端、前端或数据库变更均可按完整代码快照发布
./scripts/package-arm64.sh 4.0.0-dev.1-20261201.1

# 也可按现场当前版本只传变更文件。清单取自归档旁的 .manifest.json 或实例 current/manifest.json
./scripts/package-arm64.sh 4.0.0-dev.1-20261201.1 \
  --base-manifest artifacts/arm64/swr-v4-4.0.0-dev.1-20261123.1-linux-arm64-code.tgz.manifest.json
```

重置包在代码包制好后组装，`--seed-dir` 指向 `scripts/site-seed.py` 生成的铺底包目录（只取 `site-seed.json` 与其引用的快照文件）。铺底包是现场数据，重置包权限为 0600，只在受控介质上流转。

```bash
./scripts/package-reset-arm64.sh 4.0.0-dev.1-20261202.2 --seed-dir artifacts/site-seed-20261202/bundle
```

应用内置 DDL 继续追加到 `internal/store/migrations.json` 并同步 `SchemaVersion`。另外随发布交付的 DDL、数据订正或字典 DML 放入 `deploy/offline/sql/`，也可通过 `--sql-dir` 指定包含全部历史组的目录。例如，一次变更可包含以下两个文件。

```text
deploy/offline/sql/20261201_001_dictionary/ddl/001_create_dictionary.sql
deploy/offline/sql/20261201_001_dictionary/dml/001_seed_dictionary.sql
```

组名为八位日期、三位顺序号和小写名称。新增组排在所有历史组之后。已经发布的目录、文件名及原文随每个代码包保留，修正另建新组。使用可在事务内执行的 PostgreSQL SQL，避免在文件里自行提交事务。业务 SQL 的执行记录在 `patch_scripts`，内置 schema 在 `schema_migrations`。当前版本通过内置迁移初始化至 schema 43（含现场铺底回执 `site_seed_receipts`）。

版本比较已切换为 SemVer 语义比较（`swrctl version-compare`），确保从预发布版本（如 `4.0.0-dev.1-*`）升级到正式版（`4.0.0`）顺畅通过。更新完成后会自动同步升级宿主机 `/data/swr-build/tools/swrctl` 及维护脚本；容器日志默认启用 `json-file` 轮转（`max-size=50m, max-file=5`），如需调整日志级别（如 `BUILDER_LOG_LEVEL=debug`），可写入 `/data/swr-build/config/runtime.env` 后重启容器。现场排查 Docker 与私有仓库证书问题可运行：

```bash
sudo /data/swr-build/tools/swrctl doctor --registry https://<现场仓库域名>
```

重新制作完整镜像包时，在制包环境准备 ARM64 PostgreSQL 16.15 镜像、Docker 28.5.2 CLI 镜像、Docker 官方 aarch64 静态发行包和网络工具归档。网络工具可在 Debian 12 ARM64 上用 `scripts/collect-arm64-netfilter.sh netfilter.tgz` 生成。默认镜像名为 `swr-postgres:16.15-bookworm-arm64` 和 `docker:28.5.2-cli`，可用 `SWR_PG_IMAGE`、`SWR_CLI_IMAGE` 指向同版本本地镜像。完整包由 `scripts/package-arm64.sh 发布号 --full --docker-tgz 路径 --netfilter-tgz 路径` 生成。运行时接口、数据库大版本或 Docker 平台依赖变化时，另行制作和验证对应的基础设施升级方案。

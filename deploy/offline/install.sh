#!/usr/bin/env bash
set -Eeuo pipefail
HERE=$(cd -- "$(dirname -- "$0")" && pwd -P)
source "$HERE/common.sh"
[[ $# == 0 ]] || fail '用法：sudo bash ./install.sh，默认安装到 /data/swr-build。'
init_host "${SWR_ROOT:-/data/swr-build}"
for cmd in tar gzip sha256sum flock find diff realpath od; do
    command -v "$cmd" >/dev/null 2>&1 || fail "目标主机缺少必要命令：$cmd"
done
(cd "$HERE" && sha256sum --quiet -c SHA256SUMS)
mkdir -p "$ROOT"
lock_root
check_disk_space "$ROOT" 2048
if [[ ! -f $ROOT/.swr-v4 ]]; then
    [[ -z $(find "$ROOT" -mindepth 1 -maxdepth 1 ! -name .lock -print -quit) ]] || fail "首装需要空目录：$ROOT"
    printf '%s\n' "$ROOT" > "$ROOT/.swr-v4"
fi
[[ $(<"$ROOT/.swr-v4") == "$ROOT" ]] || fail '安装根目录与已登记实例不一致。'

ensure_engine() {
    if type -P docker >/dev/null && docker info >/dev/null 2>&1; then return; fi
    if systemctl cat docker.service >/dev/null 2>&1; then
        systemctl enable --now docker.service
    else
        if command -v dockerd >/dev/null || { type -P docker >/dev/null && [[ $(readlink -f /usr/local/bin/docker) != "$ROOT/engine/bin/docker" ]]; }; then
            fail '检测到现有 Docker 文件但本地服务不可用，请启动已有 Docker 后重试。'
        fi
        note '正在从包内安装 Docker Engine 和本地网络工具。'
        mkdir -p "$ROOT/engine"/{bin,netfilter}
        tar -xzf "$HERE/tools/docker-arm64.tgz" -C "$ROOT/engine/bin" --strip-components=1
        tar -xzf "$HERE/tools/netfilter.tgz" -C "$ROOT/engine/netfilter"
        mkdir -p /usr/local/bin /etc/docker
        ln -sfn "$ROOT/engine/bin/docker" /usr/local/bin/docker
        if [[ ! -f /etc/docker/daemon.json ]]; then
            # The bundled engine keeps its images and volumes (the database included) under the install root.
            cat > /etc/docker/daemon.json <<JSON
{
  "data-root": "$ROOT/docker",
  "log-driver": "json-file",
  "log-opts": {
    "max-size": "50m",
    "max-file": "5"
  }
}
JSON
            chmod 644 /etc/docker/daemon.json
        fi
        cat > /etc/systemd/system/docker.service <<UNIT
[Unit]
Description=Docker Engine (SWR offline distribution)
After=network-online.target
Wants=network-online.target
[Service]
Type=notify
Environment="PATH=$ROOT/engine/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:$ROOT/engine/netfilter/bin"
ExecStart=$ROOT/engine/bin/dockerd
ExecReload=/bin/kill -s HUP \$MAINPID
Restart=always
RestartSec=3
TimeoutStartSec=0
Delegate=yes
KillMode=process
LimitNOFILE=1048576
TasksMax=infinity
[Install]
WantedBy=multi-user.target
UNIT
        systemctl daemon-reload
        systemctl enable --now docker.service
    fi
    docker info >/dev/null || fail '本机 Docker 未就绪，请检查 systemctl status docker。'
}

STAGE=''
trap 'if [[ -n $STAGE ]]; then rm -rf "$STAGE"; fi' EXIT
ensure_engine
[[ $(docker version -f '{{.Server.Arch}}') == arm64 ]] || fail '本机 Docker daemon 架构须为 arm64。'
if [[ -L $ROOT/current ]]; then
    require_instance
    [[ ! -e $ROOT/pending ]] || fail "请先运行 $ROOT/rollback.sh --recover 完成中断的维护。"
    [[ $(current_id) == "$(<"$HERE/release-id")" ]] || fail "该实例已安装 $(current_id)，新版本请使用 update.sh。"
    stage_code "$HERE/code.tgz" "$ROOT/releases/$(current_id)"
    save_stage
    if ! probe "$VERSION"; then launch "$VERSION"; fi
    note "实例已通过检查，端口 18180，发布号 $VERSION。"
    exit 0
fi
install -d -m 700 "$ROOT"/{tools,releases,history,backups,data}
for f in common.sh update.sh rollback.sh reset.sh; do install -m 700 "$HERE/$f" "$ROOT/$f"; done
install -m 700 "$HERE/tools/swrctl" "$ROOT/tools/swrctl"

note '正在导入 ARM64 应用和 PostgreSQL 镜像。'
docker load -i "$HERE/images/platform-arm64.tar"
while read -r kind tag manifest config; do
    read -r id arch < <(docker image inspect --format '{{.Id}} {{.Architecture}}' "$tag")
    [[ $arch == arm64 && ( $id == "$manifest" || $id == "$config" ) ]] || fail "镜像校验失败：$tag"
    case $kind in runtime|postgres) ;; *) fail '未知镜像类型。';; esac
    printf '%s %s\n' "$tag" "$id" > "$ROOT/$kind.lock"
done < "$HERE/images.lock"
read_images
for resource in "container $DB" "container $APP" "container $MIG" "network $NET" "volume $VOL"; do
    read -r kind name <<< "$resource"
    if owns "$kind" "$name"; then
        [[ -f $ROOT/config/config.yaml ]] || fail '已有实例资源但配置缺失，请核对备份。'
    fi
done
if [[ ! -d $ROOT/config ]]; then
    work=$(mktemp -d "$ROOT/.config-XXXXXXXX")
    for key in postgres-password app-password; do od -An -N32 -tx1 /dev/urandom | tr -d ' \n' > "$work/$key"; done
    cat > "$work/config.yaml" <<CFG
server:
  host: 0.0.0.0
  port: 18180
  session_cookie: swr_v4_session
database:
  driver: postgres
  url: postgres://swr:$(<"$work/app-password")@db:5432/swr_v4?sslmode=disable
  pool_size: 25
data_dir: /var/lib/swr-v4
web_dir: $MOUNT/web/dist
CFG
    mv -T "$work" "$ROOT/config"
fi
if ! owns network "$NET"; then docker network create --label "$LABEL=$ROOT" "$NET" >/dev/null; fi
if ! owns volume "$VOL"; then docker volume create --label "$LABEL=$ROOT" "$VOL" >/dev/null; fi
if ! owns container "$DB"; then
    docker run --pull=never --platform linux/arm64 -d --name "$DB" --network "$NET" --network-alias db \
        --label "$LABEL=$ROOT" --restart=unless-stopped \
        --log-driver json-file --log-opt max-size=50m --log-opt max-file=5 \
        -e TZ=Asia/Shanghai -e POSTGRES_PASSWORD_FILE=/run/secrets/pg-password \
        -e POSTGRES_INITDB_ARGS=--auth-host=scram-sha-256 \
        --mount "type=bind,src=$ROOT/config/postgres-password,dst=/run/secrets/pg-password,readonly" \
        --mount "type=volume,src=$VOL,dst=/var/lib/postgresql/data" "$PGIMAGE" >/dev/null
fi
wait_db
password=$(<"$ROOT/config/app-password")
[[ $password =~ ^[0-9a-f]{64}$ ]] || fail '数据库引导密码文件无效。'
psql_db postgres <<SQL
SELECT format('CREATE ROLE swr LOGIN PASSWORD %L', '$password') WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname='swr') \gexec
SELECT 'CREATE DATABASE swr_v4 OWNER swr' WHERE NOT EXISTS (SELECT 1 FROM pg_database WHERE datname='swr_v4') \gexec
SQL
unset password
stage_code "$HERE/code.tgz" ''
[[ $VERSION == "$(<"$HERE/release-id")" ]] || fail '初始发布版本不匹配。'
save_stage
schema_upgrade "$VERSION"
# A site seed bundle shipped with the installer is applied by the platform on its first start (SWR_SKIP_SEED=1 skips it).
if [[ -f $HERE/seed/site-seed.json && ${SWR_SKIP_SEED:-} != 1 ]]; then place_seed "$HERE/seed"; fi
launch "$VERSION"
switch_current "$VERSION"
note "安装完成，发布号 $VERSION，访问 http://服务器地址:18180/ 。"
note "账号 admin，首次密码保存在 $ROOT/data/admin-initial-password.txt。"

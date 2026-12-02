#!/usr/bin/env bash
set -Eeuo pipefail
umask 077
export LC_ALL=C
export PATH="/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:$PATH"
export DOCKER_HOST=unix:///var/run/docker.sock
unset DOCKER_CONTEXT DOCKER_TLS_VERIFY DOCKER_CERT_PATH
shopt -s nullglob
APP=swr-v4-app
DB=swr-v4-db
MIG=swr-v4-migrate
NET=swr-v4
VOL=swr-v4-pgdata
CONTRACT=linux-arm64-swr-v4-pg16-docker-v1
MOUNT=/opt/swr-v4/release
LABEL=io.swr.v4.install-root
fail() { echo "$*" >&2; exit 1; }
note() { echo "$*" >&2; }

# A surviving Docker client must not keep the installer lock if its parent is killed.
docker() { command docker "$@" 9>&-; }

init_host() {
    [[ $(id -u) == 0 ]] || fail '请使用 sudo 或 root 运行。'
    case $(uname -m) in aarch64|arm64) ;; *) fail '目标主机须为 Linux ARM64。';; esac
    [[ $(uname -s) == Linux ]] || fail '目标主机须为 Linux。'
    ROOT=$(realpath -m -- "$1")
    [[ $ROOT =~ ^/[a-zA-Z0-9_./-]+$ && $ROOT != / ]] || fail '安装路径须为绝对路径，使用字母、数字、点、下划线或连字符。'
}

lock_root() {
    exec 9>"$ROOT/.lock"
    flock -n 9 || fail '本实例另一个安装、更新或恢复进程正在运行。'
}

read_images() {
    read -r runtime_tag RUNTIME < "$ROOT/runtime.lock"
    read -r postgres_tag PGIMAGE < "$ROOT/postgres.lock"
    [[ $RUNTIME =~ ^sha256:[0-9a-f]{64}$ && $PGIMAGE =~ ^sha256:[0-9a-f]{64}$ ]] || fail '镜像锁定文件损坏。'
}

# 所有固定名称资源都要有本实例的所有权标签。
owns() {
    local kind=$1 name=$2 value
    if ! docker "$kind" inspect "$name" >/dev/null 2>&1; then return 1; fi
    if [[ $kind == container ]]; then
        value=$(docker inspect -f "{{index .Config.Labels \"$LABEL\"}}" "$name")
    else
        value=$(docker "$kind" inspect -f "{{index .Labels \"$LABEL\"}}" "$name")
    fi
    [[ $value == "$ROOT" ]] || fail "同名资源 $name 属于其他实例，请核对。"
}

require_instance() {
    [[ -f $ROOT/.swr-v4 && -L $ROOT/current ]] || fail "未找到完成首装的实例 $ROOT"
    docker info >/dev/null
    read_images
    owns container "$DB" && owns volume "$VOL" && owns network "$NET" || fail '实例数据库容器、数据卷或网络缺失。'
    wait_db
}

check_disk_space() {
    local dir=$1 min_mb=${2:-2048} avail_mb
    avail_mb=$(df -Pm "$dir" 2>/dev/null | awk 'NR==2 {print $4}')
    [[ -n $avail_mb ]] || return 0
    (( avail_mb >= min_mb )) || fail "磁盘可用空间不足：$dir 仅余 ${avail_mb} MiB，至少需要 ${min_mb} MiB。"
}

wait_db() {
    local n
    docker start "$DB" >/dev/null
    for ((n=0; n<150; n++)); do
        if docker exec "$DB" pg_isready -h 127.0.0.1 -U postgres -d postgres >/dev/null 2>&1; then return 0; fi
        [[ $(docker inspect -f '{{.State.Running}}' "$DB" 2>/dev/null || echo false) == true ]] || break
        sleep 1
    done
    fail 'PostgreSQL 未就绪，请查看 docker logs swr-v4-db。'
}

psql_db() { docker exec -i "$DB" psql -X -qAt -v ON_ERROR_STOP=1 -U postgres -d "$1"; }
# Single-transaction variant: database renames either all happen or none do.
psql_db1() { docker exec -i "$DB" psql -X -qAt -1 -v ON_ERROR_STOP=1 -U postgres -d "$1"; }
db_exists() { [[ $(psql_db postgres <<<"SELECT count(*) FROM pg_database WHERE datname='$1'") == 1 ]]; }

# Space for a backup (data/ plus a compressed dump) under $ROOT/backups, and for a second restored copy of the
# database in Docker's data root, which rollback and failed-update recovery both need.
check_backup_space() {
    local data_mb db_mb docker_root
    data_mb=$(du -sm "$ROOT/data" 2>/dev/null | awk '{print $1}')
    db_mb=$(psql_db swr_v4 <<<"SELECT (pg_database_size('swr_v4')/1048576)::bigint")
    check_disk_space "$ROOT/backups" $(( ${data_mb:-0} + ${db_mb:-0} * 12 / 10 + 1024 ))
    docker_root=$(docker info -f '{{.DockerRootDir}}' 2>/dev/null || true)
    if [[ -n $docker_root && -d $docker_root ]]; then
        check_disk_space "$docker_root" $(( ${db_mb:-0} * 2 + 1024 ))
    fi
}

current_id() { basename -- "$(readlink "$ROOT/current")"; }

switch_current() {
    ln -sfn "releases/$1" "$ROOT/.current-next"
    mv -Tf "$ROOT/.current-next" "$ROOT/current"
    sync -f "$ROOT"
}

probe() { "$ROOT/tools/swrctl" probe --origin http://127.0.0.1:18180 --source "$ROOT/releases/$1/web/dist/index.html" --release "$1"; }

# Listen address of the published port. Behind an HTTPS reverse proxy on the same host set SWR_BIND_ADDR=127.0.0.1
# in config/host.env (and BUILDER_SECURE_COOKIE=true in config/runtime.env). Docker-published ports bypass the host
# firewall's INPUT chain; restrict sources in the DOCKER-USER chain when the port must stay on all interfaces.
bind_addr() {
    local addr=0.0.0.0 line
    if [[ -f $ROOT/config/host.env ]]; then
        while IFS= read -r line; do
            [[ $line =~ ^SWR_BIND_ADDR=([0-9a-fA-F.:]+)$ ]] && addr=${BASH_REMATCH[1]}
        done < "$ROOT/config/host.env"
    fi
    printf '%s' "$addr"
}

remove_container() {
    if owns container "$1"; then docker rm -fv "$1" >/dev/null; fi
}

stop_app() {
    if owns container "$APP"; then docker stop -t 45 "$APP" >/dev/null; fi
}

wait_app() {
    local n
    for ((n=0; n<120; n++)); do
        if probe "$1" >/dev/null 2>&1; then return 0; fi
        [[ $(docker inspect -f '{{.State.Running}}' "$APP") == true ]] || break
        sleep 1
    done
    fail '应用或登录页检查失败，请查看 swr-v4-app 的容器日志。'
}

app_args() {
    ARGS=(--pull=never --platform linux/arm64 --network "$NET" --label "$LABEL=$ROOT"
          --tmpfs /var/lib/postgresql/data
          --mount "type=bind,src=$ROOT/releases/$1,dst=$MOUNT,readonly"
          --mount "type=bind,src=$ROOT/config/config.yaml,dst=/etc/swr-v4/config.yaml,readonly"
          -e BUILDER_CONFIG=/etc/swr-v4/config.yaml
          -e TZ=Asia/Shanghai)
    if [[ -f $ROOT/config/runtime.env ]]; then
        ARGS+=(--env-file "$ROOT/config/runtime.env")
    fi
}

launch() {
    local v=$1
    remove_container "$APP"
    app_args "$v"
    docker run -d --name "$APP" "${ARGS[@]}" --restart=no --label "io.swr.v4.release=$v" \
        --log-driver json-file --log-opt max-size=50m --log-opt max-file=5 \
        -p "$(bind_addr):18180:18180" --mount "type=bind,src=$ROOT/data,dst=/var/lib/swr-v4" \
        --mount type=bind,src=/var/run/docker.sock,dst=/var/run/docker.sock \
        "$RUNTIME" >/dev/null
    wait_app "$v"
    docker update --restart=unless-stopped "$APP" >/dev/null
}

schema_upgrade() {
    local v=$1 group
    app_args "$v"
    remove_container "$MIG"
    docker run --rm --name "$MIG" "${ARGS[@]}" "$RUNTIME" db upgrade
    for group in "$ROOT/releases/$v/sql/"*; do
        docker run --rm --name "$MIG" "${ARGS[@]}" "$RUNTIME" db apply-sql \
            --dir "$MOUNT/sql/${group##*/}" --patch "offline/${group##*/}"
    done
}

stage_code() {
    local archive=$1 base=$2 group prevlast='' name f rel
    STAGE=$(mktemp -d "$ROOT/releases/.stage-XXXXXXXX")
    VERSION=$("$ROOT/tools/swrctl" stage --archive "$archive" --out "$STAGE" --base "$base" --contract "$CONTRACT")
    [[ -x $STAGE/bin/swr-builder && -x $STAGE/bin/swrctl && -s $STAGE/web/dist/index.html ]] || fail '代码包缺少可执行程序或前端入口。'
    for group in "$STAGE/sql/"*; do
        [[ -d $group && ${group##*/} =~ ^[0-9]{8}_[0-9]{3}_[a-z0-9][a-z0-9_-]*$ ]] || fail "SQL 迁移目录名称不正确：$group"
        while IFS= read -r -d '' f; do
            rel=${f#"$group/"}
            [[ -f $f && ! -L $f && $rel =~ ^(ddl|dml)/[0-9]{3}_[a-z0-9][a-z0-9_-]*\.sql$ ]] || fail "SQL 目录含非法文件：${group##*/}/$rel"
        done < <(find "$group" -mindepth 1 ! -type d -print0)
    done
    if [[ -n $base ]]; then
        for group in "$base/sql/"*; do
            name=${group##*/}
            diff -qr "$group" "$STAGE/sql/$name" >/dev/null || fail "历史 SQL 迁移缺失或内容发生变化：$name"
            prevlast=$name
        done
        for group in "$STAGE/sql/"*; do
            name=${group##*/}
            if [[ ! -d $base/sql/$name && $name < $prevlast ]]; then fail "新增 SQL 目录须排在已发布目录 $prevlast 之后。"; fi
        done
    fi
}

save_stage() {
    local dest="$ROOT/releases/$VERSION"
    if [[ -d $dest ]]; then
        "$ROOT/tools/swrctl" verify --source "$dest" >/dev/null
        cmp -s "$dest/manifest.json" "$STAGE/manifest.json" || fail "版本号 $VERSION 已对应其他内容。"
        rm -rf "$STAGE"
    else
        mv -T "$STAGE" "$dest"
    fi
    STAGE=''
}

check_idle() {
    local count
    count=$(psql_db swr_v4 <<'SQL'
SELECT (SELECT COUNT(*) FROM jobs WHERE status IN ('uploading','running'))
     + (SELECT COUNT(*) FROM deployments WHERE status IN ('applying','verifying','running'))
     + (SELECT COUNT(*) FROM config_releases WHERE status='running')
     + (SELECT COUNT(*) FROM environment_preparations WHERE status='queued');
SQL
)
    [[ $count == 0 ]] || fail '存在正在执行的构建、发布、配置批次或环境准备任务，请待其结束后进入维护窗口。'
}

compare_version_ge() {
    local old=$1 next=$2 cmp
    if cmp=$("$ROOT/tools/swrctl" version-compare "$old" "$next" 2>/dev/null); then
        [[ $cmp == -1 || $cmp == 0 ]]
        return
    fi
    [[ $(printf '%s\n' "$old" "$next" | sort -V | tail -1) == "$next" ]]
}

sync_host_tools() {
    local v=$1 snap=${2:-} f
    if [[ -n $snap && -d $snap ]]; then
        mkdir -p "$snap/host-tools"
        [[ -f $ROOT/tools/swrctl ]] && cp -f "$ROOT/tools/swrctl" "$snap/host-tools/swrctl"
        for f in common.sh update.sh rollback.sh reset.sh; do
            [[ -f $ROOT/$f ]] && cp -f "$ROOT/$f" "$snap/host-tools/$f"
        done
    fi
    if [[ -x $ROOT/releases/$v/bin/swrctl ]]; then
        install -m 700 "$ROOT/releases/$v/bin/swrctl" "$ROOT/tools/.swrctl.next"
        mv -Tf "$ROOT/tools/.swrctl.next" "$ROOT/tools/swrctl"
    fi
    for f in common.sh update.sh rollback.sh reset.sh; do
        if [[ -f $ROOT/releases/$v/scripts/$f ]]; then
            install -m 700 "$ROOT/releases/$v/scripts/$f" "$ROOT/.$f.next"
            mv -Tf "$ROOT/.$f.next" "$ROOT/$f"
        fi
    done
}

restore_host_tools() {
    local snap=$1 f
    [[ -d $snap/host-tools ]] || return 0
    if [[ -x $snap/host-tools/swrctl ]]; then
        install -m 700 "$snap/host-tools/swrctl" "$ROOT/tools/.swrctl.next"
        mv -Tf "$ROOT/tools/.swrctl.next" "$ROOT/tools/swrctl"
    fi
    for f in common.sh update.sh rollback.sh reset.sh; do
        if [[ -f $snap/host-tools/$f ]]; then
            install -m 700 "$snap/host-tools/$f" "$ROOT/.$f.next"
            mv -Tf "$ROOT/.$f.next" "$ROOT/$f"
        fi
    done
}

cleanup_orphans() {
    rm -rf "$ROOT"/backups/.creating-* "$ROOT"/.restore-* 2>/dev/null || true
}

begin_journal() {
    local dir
    dir=$(mktemp -d "$ROOT/.journal-XXXXXXXX")
    printf '%s\n' "$1" > "$dir/mode"
    printf '%s\n' "$2" > "$dir/from"
    printf '%s\n' "$3" > "$dir/to"
    printf '%s\n' "$4" > "$dir/backup"
    mv -T "$dir" "$ROOT/pending"
    sync -f "$ROOT"
}

backup_instance() {
    local dest=$1 work
    work=$(mktemp -d "$ROOT/backups/.creating-XXXXXXXX")
    if ! (
        docker exec "$DB" pg_dump -U postgres -Fc swr_v4 > "$work/database.dump" &&
        docker exec -i "$DB" pg_restore --list < "$work/database.dump" >/dev/null &&
        tar -czf "$work/files.tgz" -C "$ROOT" config data &&
        cp "$ROOT/pending/"{from,to} "$work/" &&
        (cd "$work" && sha256sum database.dump files.tgz from to > SHA256SUMS)
    ); then
        rm -rf "$work"
        fail '实例备份失败，已清理临时目录。'
    fi
    mv -T "$work" "$dest"
    sync -f "$dest"
}

restore_snapshot() {
    local snap=$1 work entry rel
    (cd "$snap" && sha256sum -c SHA256SUMS >/dev/null)
    # A previous attempt may have stopped between the two renames: put the live name back first.
    if ! db_exists swr_v4 && db_exists swr_v4_displaced; then
        psql_db postgres <<<'ALTER DATABASE swr_v4_displaced RENAME TO swr_v4' >/dev/null
    fi
    if db_exists swr_v4; then
        psql_db postgres <<<'ALTER DATABASE swr_v4 WITH ALLOW_CONNECTIONS true' >/dev/null
    fi
    work=$(mktemp -d "$ROOT/.restore-XXXXXXXX")
    if ! (
        tar -xzf "$snap/files.tgz" -C "$work" &&
        [[ -f $work/data/secret.key && -f $work/config/config.yaml ]]
    ); then
        rm -rf "$work"
        fail '备份缺少主密钥或配置。'
    fi
    docker exec "$DB" dropdb -U postgres --if-exists --force swr_v4_restore
    docker exec "$DB" createdb -U postgres -O swr -T template0 swr_v4_restore
    if ! docker exec -i "$DB" pg_restore -U postgres --exit-on-error --single-transaction -d swr_v4_restore < "$snap/database.dump"; then
        rm -rf "$work"
        fail '数据库快照还原失败。'
    fi
    psql_db swr_v4_restore <<<'SELECT max(version) FROM schema_migrations' >/dev/null
    docker exec "$DB" dropdb -U postgres --if-exists --force swr_v4_displaced
    psql_db1 postgres <<'SQL' >/dev/null
ALTER DATABASE swr_v4 WITH ALLOW_CONNECTIONS false;
SELECT pg_terminate_backend(pid, 5000) FROM pg_stat_activity WHERE datname='swr_v4' AND pid<>pg_backend_pid();
ALTER DATABASE swr_v4 RENAME TO swr_v4_displaced;
ALTER DATABASE swr_v4_restore RENAME TO swr_v4;
SQL
    # The replaced files are kept until recover_pending has decided whether they must be archived.
    if [[ -e $ROOT/data ]]; then rm -rf "$ROOT/.displaced-data"; mv -T "$ROOT/data" "$ROOT/.displaced-data"; fi
    mv -T "$work/data" "$ROOT/data"
    # Keep the PostgreSQL bootstrap secret's host path and inode stable when unchanged.
    while IFS= read -r -d '' entry; do
        rel=${entry#"$ROOT/config/"}
        if [[ ! -e $work/config/$rel && ! -L $work/config/$rel ]]; then rm -f -- "$entry"; fi
    done < <(find "$ROOT/config" -mindepth 1 ! -type d -print0)
    while IFS= read -r -d '' entry; do
        rel=${entry#"$work/config/"}
        mkdir -p "$ROOT/config/$(dirname -- "$rel")"
        if [[ $rel == postgres-password && -f $ROOT/config/$rel ]] && cmp -s "$entry" "$ROOT/config/$rel"; then
            rm -f -- "$entry"
            continue
        fi
        mv -Tf "$entry" "$ROOT/config/$rel"
    done < <(find "$work/config" -mindepth 1 ! -type d -print0)
    restore_host_tools "$snap"
    rm -rf "$work"
}

# Whether the maintenance recorded in a journal finished. An update is done once current points at the new release.
# A reset may keep the release, so it records done explicitly; a rollback to the same release records restored.
journal_complete() {
    local j=$1 mode old new
    mode=$(<"$j/mode"); old=$(<"$j/from"); new=$(<"$j/to")
    case $mode in
        update) [[ $(current_id) == "$new" ]] ;;
        rollback) [[ -f $j/restored ]] || [[ $old != "$new" && $(current_id) == "$old" ]] ;;
        reset) [[ -f $j/done ]] ;;
        *) return 1 ;;
    esac
}

recover_pending() {
    local j="$ROOT/pending" mode old new snap
    [[ -d $j ]] || return 0
    cleanup_orphans
    mode=$(<"$j/mode"); old=$(<"$j/from"); new=$(<"$j/to")
    snap="$ROOT/backups/$(<"$j/backup")"
    if journal_complete "$j"; then
        probe "$(current_id)" >/dev/null 2>&1 || launch "$(current_id)"
    else
        note "正在恢复 $old"
        stop_app
        remove_container "$MIG"
        if [[ $mode == rollback || -f $j/changing ]]; then restore_snapshot "$snap"; fi
        launch "$old"
        switch_current "$old"
        if [[ $mode == rollback ]]; then touch "$j/restored"; sync -f "$j"; fi
    fi
    if [[ $mode == rollback ]]; then archive_displaced "$new"; fi
    if [[ $mode == rollback || -f $j/changing ]]; then
        docker exec "$DB" dropdb -U postgres --if-exists --force swr_v4_displaced
        rm -rf "$ROOT/.displaced-data"
    fi
    mv -T "$j" "$ROOT/.done-$$"
    rm -rf "$ROOT/.done-$$"
}

# A deliberate rollback discards what happened after the update; keep that state as a backup so it can still be
# inspected or restored. Only the three most recent of these are kept.
archive_displaced() {
    local new=$1 keep old
    db_exists swr_v4_displaced || return 0
    keep="$ROOT/backups/$(date -u +%Y%m%dT%H%M%SZ)-displaced-$new"
    [[ -d $keep ]] && return 0
    mkdir -m 700 "$keep.creating"
    if ! (
        docker exec "$DB" pg_dump -U postgres -Fc swr_v4_displaced > "$keep.creating/database.dump" &&
        { [[ ! -d $ROOT/.displaced-data ]] || tar -czf "$keep.creating/files.tgz" -C "$ROOT/.displaced-data" .; } &&
        (cd "$keep.creating" && sha256sum -- * > SHA256SUMS)
    ); then
        rm -rf "$keep.creating"
        fail '回退前的数据归档失败，被替换的数据库与文件仍保留，请检查磁盘后执行 rollback.sh --recover。'
    fi
    mv -T "$keep.creating" "$keep"
    sync -f "$keep"
    note "回退前的数据库与上传文件已归档到 $keep"
    for old in $(ls -1d "$ROOT"/backups/*-displaced-* 2>/dev/null | sort | head -n -3); do
        rm -rf -- "$old"
    done
}

# Copy a site seed bundle (site-seed.json and the cluster snapshots it names) into the data directory. The platform
# applies it on its next start, once per environment. Only plain .json files are taken.
place_seed() {
    local src=$1 f name
    [[ -f $src/site-seed.json && ! -L $src/site-seed.json ]] || fail "铺底包目录缺少 site-seed.json：$src"
    install -d -m 700 "$ROOT/data/seed"
    for f in "$src"/*.json; do
        name=${f##*/}
        [[ -f $f && ! -L $f && $name =~ ^[A-Za-z0-9][A-Za-z0-9._-]{0,127}\.json$ ]] || fail "铺底包含不支持的文件：$name"
        install -m 600 "$f" "$ROOT/data/seed/$name"
    done
}

# Clear the instance's business data: the database is recreated empty for the same owner and the data directory
# (uploads, build logs, master key, initial password) starts empty. Configuration stays. The caller has taken a
# verified backup first; scratch databases of earlier maintenance go as well.
reset_instance_data() {
    local seed=${1:-} db
    for db in swr_v4_check swr_v4_restore swr_v4_displaced; do
        docker exec "$DB" dropdb -U postgres --if-exists --force "$db"
    done
    docker exec "$DB" dropdb -U postgres --if-exists --force swr_v4
    docker exec "$DB" createdb -U postgres -O swr -T template0 swr_v4
    rm -rf "$ROOT/.reset-data"
    if [[ -e $ROOT/data ]]; then mv -T "$ROOT/data" "$ROOT/.reset-data"; fi
    install -d -m 700 "$ROOT/data"
    rm -rf "$ROOT/.reset-data"
    if [[ -n $seed ]]; then place_seed "$seed"; fi
    sync -f "$ROOT/data"
}

# Rehearse the migrations and SQL groups of a staged release on a scratch copy of the live database while the
# service keeps running, so bad SQL shows up before the maintenance window.
check_sql() {
    local v=$1 group rc=0 envfile
    [[ -f $ROOT/config/app-password ]] || { note '未找到应用数据库口令，跳过 SQL 演练。'; return 0; }
    docker exec "$DB" dropdb -U postgres --if-exists --force swr_v4_check
    docker exec "$DB" createdb -U postgres -O swr -T template0 swr_v4_check
    docker exec "$DB" sh -c 'pg_dump -U postgres -Fc swr_v4 | pg_restore -U postgres --exit-on-error --single-transaction -d swr_v4_check' || rc=$?
    # The scratch URL goes through a private env file so the password never appears on a command line.
    envfile=$(mktemp "$ROOT/.check-env-XXXXXXXX")
    printf 'BUILDER_DATABASE_URL=postgres://swr:%s@db:5432/swr_v4_check?sslmode=disable\n' "$(<"$ROOT/config/app-password")" > "$envfile"
    app_args "$v"
    ARGS+=(--env-file "$envfile")
    remove_container "$MIG-check"
    if ((rc == 0)); then docker run --rm --name "$MIG-check" "${ARGS[@]}" "$RUNTIME" db upgrade || rc=$?; fi
    for group in "$ROOT/releases/$v/sql/"*; do
        ((rc == 0)) || break
        docker run --rm --name "$MIG-check" "${ARGS[@]}" "$RUNTIME" db apply-sql \
            --dir "$MOUNT/sql/${group##*/}" --patch "offline/${group##*/}" || rc=$?
    done
    rm -f "$envfile"
    ARGS=()
    docker exec "$DB" dropdb -U postgres --if-exists --force swr_v4_check
    return "$rc"
}

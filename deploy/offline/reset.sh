#!/usr/bin/env bash
# 清空已安装实例的业务数据，以本包的版本重新初始化，并放入现场铺底包。
# 清空：数据库 swr_v4（账号、环境、应用、构建与发布记录、审计等全部业务表）、data/ 下的上传与构建文件、主密钥和初始密码。
# 保留：config/（数据库口令、runtime.env、host.env）、Docker 引擎、镜像、数据库容器与数据卷、releases/ 与 backups/。
# 清空前先做与 update.sh 相同的完整备份；任一步失败自动恢复原数据与原版本。完成后可用 rollback.sh --confirm 撤销本次重置。
set -Eeuo pipefail
HERE=$(cd -- "$(dirname -- "$0")" && pwd -P)
source "$HERE/common.sh"
usage() {
    fail "用法：sudo bash ./reset.sh --confirm [--seed 铺底包目录 | --no-seed] [代码包.tgz]
  在重置包目录内执行时默认使用包内的 code.tgz 与 seed/；安装根目录默认 /data/swr-build，可用 SWR_ROOT 指定。"
}
confirm=false seed='' no_seed=false archive=''
while (($#)); do
    case $1 in
        --confirm) confirm=true; shift;;
        --seed) [[ $# -ge 2 ]] || usage; seed=$2; shift 2;;
        --no-seed) no_seed=true; shift;;
        -*) usage;;
        *) [[ -z $archive ]] || usage; archive=$1; shift;;
    esac
done
$confirm || usage
if [[ -z $archive && -f $HERE/code.tgz ]]; then archive="$HERE/code.tgz"; fi
[[ -n $archive && -f $archive ]] || fail '请指定要安装的代码包（*-code.tgz 或 *-delta.tgz）。'
archive=$(realpath -- "$archive")
if $no_seed; then
    [[ -z $seed ]] || usage
elif [[ -z $seed && -f $HERE/seed/site-seed.json ]]; then
    seed="$HERE/seed"
fi
if [[ -n $seed ]]; then
    seed=$(realpath -- "$seed")
    [[ -f $seed/site-seed.json ]] || fail "铺底包目录缺少 site-seed.json：$seed"
fi
if [[ -f $HERE/SHA256SUMS ]]; then (cd "$HERE" && sha256sum --quiet -c SHA256SUMS); fi
init_host "${SWR_ROOT:-/data/swr-build}"
[[ -f $ROOT/.swr-v4 ]] || fail "未找到已安装的实例 $ROOT；新服务器请使用首装包的 install.sh。"
lock_root
require_instance
[[ ! -e $ROOT/pending ]] || fail "存在中断的维护，请先执行 $ROOT/rollback.sh --recover。"
old=$(current_id)
base="$ROOT/releases/$old"
STAGE=''
cleanup() {
    local rc=$?
    trap - EXIT HUP INT TERM
    if [[ -n $STAGE ]]; then rm -rf "$STAGE"; fi
    if ((rc != 0)) && [[ -d $ROOT/pending ]]; then
        note '重置中断，开始在持锁状态下恢复原数据与原版本。'
        recover_pending || note "恢复待续，请运行 $ROOT/rollback.sh --recover。"
    fi
    exit "$rc"
}
trap cleanup EXIT
trap 'exit 130' HUP INT TERM
"$ROOT/tools/swrctl" verify --source "$base" >/dev/null
stage_code "$archive" "$base"
compare_version_ge "$old" "$VERSION" || fail "重置只能使用当前或更新的版本（当前 $old，包内 $VERSION）。"
check_backup_space
check_idle
save_stage
backup="$(date -u +%Y%m%dT%H%M%SZ)-reset-$$"
note "将清空 $ROOT 的全部业务数据并以 $VERSION 重新初始化：数据库 swr_v4、上传与构建文件、主密钥。配置保留。"
begin_journal reset "$old" "$VERSION" "$backup"
stop_app
check_idle
note "正在备份数据库、主密钥、上传文件和配置到 $ROOT/backups/$backup"
backup_instance "$ROOT/backups/$backup"
touch "$ROOT/pending/changing"
sync -f "$ROOT/pending"
note '正在清空业务数据。'
reset_instance_data "$seed"
schema_upgrade "$VERSION"
launch "$VERSION"
printf '%s\n' "$backup" > "$ROOT/history/.$VERSION"
mv -Tf "$ROOT/history/.$VERSION" "$ROOT/history/$VERSION"
switch_current "$VERSION"
touch "$ROOT/pending/done"
sync -f "$ROOT/pending"
sync_host_tools "$VERSION" "$ROOT/backups/$backup"
mv -T "$ROOT/pending" "$ROOT/.done-$$"
rm -rf "$ROOT/.done-$$"
note "重置完成：$old → $VERSION，原数据备份在 $ROOT/backups/$backup（撤销重置：$ROOT/rollback.sh --confirm）。"
if [[ -n $seed ]]; then
    seeded=$(psql_db swr_v4 <<<"SELECT string_agg(environment_code, '、' ORDER BY id) FROM site_seed_receipts")
    expected=$(grep -o '"code": *"[^"]*"' "$seed/site-seed.json" | wc -l)
    if [[ -n $seeded ]]; then note "已铺底环境：$seeded"; fi
    if [[ $(psql_db swr_v4 <<<"SELECT count(*) FROM site_seed_receipts") != "$expected" ]]; then
        note '部分环境没有铺底，请查看：sudo docker logs swr-v4-app 2>&1 | grep 铺底'
    fi
fi
if [[ -f $ROOT/data/admin-initial-password.txt ]]; then
    note "管理员账号 admin，初始密码：sudo cat $ROOT/data/admin-initial-password.txt（首次登录须修改）。"
else
    note '管理员账号 admin，密码为 config/runtime.env 中 BUILDER_ADMIN_PASSWORD 的值（首次登录须修改）。'
fi
note '集群凭据、镜像仓库凭据、账号授权等需在平台中重新维护。'

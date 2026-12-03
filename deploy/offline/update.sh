#!/usr/bin/env bash
set -Eeuo pipefail
HERE=$(cd -- "$(dirname -- "$0")" && pwd -P)
source "$HERE/common.sh"
check=false
if [[ ${1:-} == --check ]]; then check=true; shift; fi
[[ $# == 1 && -f $1 ]] || fail '用法：sudo /data/swr-build/update.sh [--check] 代码包.tgz'
archive=$(realpath -- "$1")
init_host "${SWR_ROOT:-$HERE}"
[[ -f $ROOT/.swr-v4 ]] || fail '请使用已安装实例根目录下的 update.sh。'
lock_root
require_instance
if [[ -d $ROOT/pending ]]; then
    if $check; then fail '存在中断的维护，请先执行 rollback.sh --recover。'; fi
    recover_pending
fi
old=$(current_id)
base="$ROOT/releases/$old"
STAGE=''
cleanup() {
    local rc=$?
    trap - EXIT HUP INT TERM
    if [[ -n $STAGE ]]; then rm -rf "$STAGE"; fi
    if ((rc != 0)) && [[ -d $ROOT/pending ]]; then
        note '更新中断，开始在持锁状态下恢复旧版本。'
        recover_pending || note "恢复待续，请运行 $ROOT/rollback.sh --recover。"
    fi
    exit "$rc"
}
trap cleanup EXIT
trap 'exit 130' HUP INT TERM
"$ROOT/tools/swrctl" verify --source "$base" >/dev/null
stage_code "$archive" "$base"
if [[ $VERSION == "$old" ]]; then
    cmp -s "$base/manifest.json" "$STAGE/manifest.json" || fail '当前版本号对应不同内容，请使用新的发布号。'
    probe "$old"
    note "已是 $VERSION，代码与页面校验通过。"
    exit 0
fi
compare_version_ge "$old" "$VERSION" || fail '升级包版本较旧，回退请使用 rollback.sh。'
check_backup_space
if $check; then
    note "正在用当前数据库的副本演练 $VERSION 的迁移与 SQL（服务不停）……"
    check_sql "${STAGE##*/}" || fail 'SQL 演练失败，正式更新会在同一步骤失败；请修正 SQL 后重新打包。'
    note "校验通过：$old → $VERSION，迁移与 SQL 已在副本上演练成功。"
    exit 0
fi
check_idle
save_stage
backup="$(date -u +%Y%m%dT%H%M%SZ)-$$"
begin_journal update "$old" "$VERSION" "$backup"
stop_app
check_idle
note "正在备份数据库、主密钥、上传文件和配置到 $ROOT/backups/$backup"
backup_instance "$ROOT/backups/$backup"
touch "$ROOT/pending/changing"
sync -f "$ROOT/pending"
schema_upgrade "$VERSION"
launch "$VERSION"
printf '%s\n' "$backup" > "$ROOT/history/.$VERSION"
mv -Tf "$ROOT/history/.$VERSION" "$ROOT/history/$VERSION"
switch_current "$VERSION"
sync_host_tools "$VERSION" "$ROOT/backups/$backup"
mv -T "$ROOT/pending" "$ROOT/.done-$$"
rm -rf "$ROOT/.done-$$"
note "更新完成：$old → $VERSION。回退点 $backup。"

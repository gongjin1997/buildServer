#!/usr/bin/env bash
set -Eeuo pipefail
HERE=$(cd -- "$(dirname -- "$0")" && pwd -P)
source "$HERE/common.sh"
[[ $# == 1 ]] || fail '用法：rollback.sh --recover（续办中断维护）或 --confirm（将数据库和文件恢复到上一次更新前）。'
init_host "${SWR_ROOT:-$HERE}"
[[ -f $ROOT/.swr-v4 ]] || fail '请使用已安装实例根目录下的 rollback.sh。'
lock_root
require_instance
case $1 in
    --recover)
        if [[ ! -d $ROOT/pending ]]; then note '没有中断的维护。'; exit 0; fi
        recover_pending
        ;;
    --confirm)
        [[ ! -e $ROOT/pending ]] || fail '请先执行 rollback.sh --recover。'
        new=$(current_id)
        [[ -s $ROOT/history/$new ]] || fail '该版本没有更新前回退点。'
        backup=$(<"$ROOT/history/$new")
        snap="$ROOT/backups/$backup"
        (cd "$snap" && sha256sum --quiet -c SHA256SUMS)
        old=$(<"$snap/from")
        [[ $(<"$snap/to") == "$new" ]] || fail '回退点对应的活动版本不一致。'
        "$ROOT/tools/swrctl" verify --source "$ROOT/releases/$old" >/dev/null
        check_idle
        begin_journal rollback "$old" "$new" "$backup"
        recover_pending
        ;;
    *) fail '参数须为 --recover 或 --confirm。';;
esac
note "恢复完成，当前发布号 $(current_id)。"

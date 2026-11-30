#!/usr/bin/env bash
# Offline maintenance helpers against a stubbed Docker/PostgreSQL (OLD-OPS-15). Run: bash deploy/offline/tests/recovery_test.sh
set -Eeuo pipefail
HERE=$(cd -- "$(dirname -- "$0")" && pwd -P)
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT
# shellcheck source=../common.sh
source "$HERE/../common.sh"
set +e +o pipefail
set -u
STATE="$WORK/state"
mkdir -p "$STATE/dbs"
ROOT="$WORK/root"
mkdir -p "$ROOT/backups" "$ROOT/config" "$ROOT/data"

# docker stub: databases are files under $STATE/dbs; psql understands the few statements the scripts send.
docker() {
    local args=("$@") sql line name
    [[ ${args[0]} == exec ]] || return 0
    if [[ ${args[1]} == -i ]]; then args=("${args[@]:1}"); fi
    case ${args[2]} in
        dropdb) rm -f "$STATE/dbs/${args[-1]}" ;;
        createdb) touch "$STATE/dbs/${args[-1]}" ;;
        pg_restore) cat >/dev/null ;;
        pg_dump) [[ -f $STATE/dbs/${args[-1]} ]] && echo "dump of ${args[-1]}" ;;
        psql)
            sql=$(cat)
            while IFS= read -r line; do
                if [[ $line =~ datname=\'([a-z0-9_]+)\' ]]; then
                    [[ -f $STATE/dbs/${BASH_REMATCH[1]} ]] && echo 1 || echo 0
                elif [[ $line =~ ALTER\ DATABASE\ ([a-z0-9_]+)\ RENAME\ TO\ ([a-z0-9_]+) ]]; then
                    [[ -f $STATE/dbs/${BASH_REMATCH[1]} ]] || { echo "no database ${BASH_REMATCH[1]}" >&2; return 1; }
                    mv "$STATE/dbs/${BASH_REMATCH[1]}" "$STATE/dbs/${BASH_REMATCH[2]}"
                elif [[ $line =~ max\(version\) ]]; then
                    echo 32
                fi
            done <<<"$sql"
            ;;
    esac
}
fails=0
check() { if eval "$2"; then echo "ok   $1"; else echo "FAIL $1"; fails=$((fails + 1)); fi; }
dbs() { (cd "$STATE/dbs" && ls | sort | tr '\n' ' '); }

# bind address
check 'bind address defaults to all interfaces' '[[ $(bind_addr) == 0.0.0.0 ]]'
printf 'SWR_BIND_ADDR=127.0.0.1\n' > "$ROOT/config/host.env"
check 'bind address read from host.env' '[[ $(bind_addr) == 127.0.0.1 ]]'
printf 'SWR_BIND_ADDR=$(id)\n' > "$ROOT/config/host.env"
check 'malformed bind address ignored' '[[ $(bind_addr) == 0.0.0.0 ]]'

# snapshot fixture
snap="$ROOT/backups/snap"
mkdir -p "$snap" "$WORK/files/data" "$WORK/files/config"
echo key > "$WORK/files/data/secret.key"; echo cfg > "$WORK/files/config/config.yaml"
tar -czf "$snap/files.tgz" -C "$WORK/files" data config
echo dump > "$snap/database.dump"
(cd "$snap" && sha256sum database.dump files.tgz > SHA256SUMS)

# A restore interrupted between the renames left only swr_v4_displaced: the next attempt heals and completes.
touch "$STATE/dbs/swr_v4_displaced"
echo new-data > "$ROOT/data/upload"
restore_snapshot "$snap" >/dev/null 2>&1
check 'interrupted rename is healed and the restore completes' '[[ $(dbs) == "swr_v4 swr_v4_displaced " ]]'
check 'restored files are in place' '[[ -f $ROOT/data/secret.key ]]'
check 'replaced files are kept for archiving' '[[ -f $ROOT/.displaced-data/upload ]]'

# A rollback archives the displaced state and keeps only the three newest archives.
for i in 1 2 3 4; do mkdir -p "$ROOT/backups/2026010${i}T000000Z-displaced-old$i"; done
archive_displaced v-new >/dev/null 2>&1
archived=$(ls -d "$ROOT"/backups/*-displaced-v-new 2>/dev/null | head -1)
check 'displaced database and files are archived with checksums' '[[ -n $archived && -s $archived/database.dump && -s $archived/files.tgz ]] && (cd "$archived" && sha256sum --quiet -c SHA256SUMS)'
check 'only the three newest archives remain' '[[ $(ls -d "$ROOT"/backups/*-displaced-* | wc -l) == 3 && ! -d $ROOT/backups/20260101T000000Z-displaced-old1 ]]'

# disk check
check 'disk check passes with room' '( check_disk_space "$WORK" 1 )'
check 'disk check fails without room' '! ( check_disk_space "$WORK" 999999999 ) 2>/dev/null'

((fails == 0)) || { echo "$fails 项失败"; exit 1; }
echo '离线恢复脚本检查通过'

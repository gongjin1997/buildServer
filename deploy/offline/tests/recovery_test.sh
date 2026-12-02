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

# journal completion: an update is done once current moves; a reset and a same-release rollback need their marker
mkdir -p "$ROOT/releases/v1" "$ROOT/releases/v2"
ln -sfn releases/v1 "$ROOT/current"
journal() { rm -rf "$WORK/j"; mkdir -p "$WORK/j"; echo "$1" > "$WORK/j/mode"; echo "$2" > "$WORK/j/from"; echo "$3" > "$WORK/j/to"; echo snap > "$WORK/j/backup"; }
journal update v0 v1; check 'update finished when current is the new release' 'journal_complete "$WORK/j"'
journal update v1 v2; check 'update unfinished while current is the old release' '! journal_complete "$WORK/j"'
journal rollback v1 v2; check 'rollback finished when current is the old release' 'journal_complete "$WORK/j"'
journal rollback v1 v1; check 'same-release rollback needs the restored marker' '! journal_complete "$WORK/j"'
touch "$WORK/j/restored"; check 'same-release rollback finished with the marker' 'journal_complete "$WORK/j"'
journal reset v1 v1; check 'reset unfinished without the done marker' '! journal_complete "$WORK/j"'
touch "$WORK/j/done"; check 'reset finished with the done marker' 'journal_complete "$WORK/j"'
journal unknown v1 v1; check 'unknown journal is never complete' '! journal_complete "$WORK/j"'

# seed placement copies plain .json files only, owner-readable
seedsrc="$WORK/seedsrc"; mkdir -p "$seedsrc"
echo '{}' > "$seedsrc/site-seed.json"; echo '{}' > "$seedsrc/baseline-a.json"
place_seed "$seedsrc"
check 'seed files are copied with mode 600' '[[ -f $ROOT/data/seed/site-seed.json && $(stat -c %a "$ROOT/data/seed/baseline-a.json") == 600 ]]'
ln -s /etc/hostname "$seedsrc/evil.json"
check 'a symlinked seed file is refused' '! ( place_seed "$seedsrc" ) 2>/dev/null'
rm -f "$seedsrc/evil.json"; rm -f "$seedsrc/site-seed.json"
check 'a seed directory without site-seed.json is refused' '! ( place_seed "$seedsrc" ) 2>/dev/null'
echo '{}' > "$seedsrc/site-seed.json"

# reset recreates an empty database and data directory and keeps the configuration
rm -f "$STATE/dbs/"*; touch "$STATE/dbs/swr_v4" "$STATE/dbs/swr_v4_check" "$STATE/dbs/swr_v4_displaced"
echo old > "$STATE/dbs/swr_v4"
mkdir -p "$ROOT/data/jobs/1"; echo log > "$ROOT/data/jobs/1/build.log"; echo key > "$ROOT/data/secret.key"; echo cfg > "$ROOT/config/config.yaml"
reset_instance_data "$seedsrc" >/dev/null 2>&1
check 'reset leaves only a fresh swr_v4' '[[ $(dbs) == "swr_v4 " && ! -s $STATE/dbs/swr_v4 ]]'
check 'reset empties the data directory except the seed' '[[ ! -e $ROOT/data/secret.key && ! -e $ROOT/data/jobs && -f $ROOT/data/seed/site-seed.json && $(stat -c %a "$ROOT/data") == 700 ]]'
check 'reset keeps the configuration' '[[ $(cat "$ROOT/config/config.yaml") == cfg ]]'
reset_instance_data '' >/dev/null 2>&1
check 'reset without a seed leaves an empty data directory' '[[ -z $(ls -A "$ROOT/data") ]]'

# an unfinished reset is undone from its snapshot and the previous release starts again
stop_app() { :; }
remove_container() { :; }
probe() { return 1; }
launch() { echo "$1" > "$WORK/launched"; }
rm -f "$STATE/dbs/"*; touch "$STATE/dbs/swr_v4"
rm -rf "$ROOT/data"; mkdir -p "$ROOT/data"
journal reset v1 v2; touch "$WORK/j/changing"; echo snap > "$WORK/j/backup"
rm -rf "$ROOT/pending"; mv "$WORK/j" "$ROOT/pending"
ln -sfn releases/v2 "$ROOT/current"
recover_pending >/dev/null 2>&1
check 'unfinished reset restores the snapshot files' '[[ -f $ROOT/data/secret.key ]]'
check 'unfinished reset starts and selects the previous release' '[[ $(cat "$WORK/launched") == v1 && $(current_id) == v1 && ! -e $ROOT/pending ]]'
# a finished reset only makes sure the service runs
rm -f "$WORK/launched"; rm -rf "$ROOT/data"; mkdir -p "$ROOT/data"
journal reset v1 v2; touch "$WORK/j/changing" "$WORK/j/done"; mv "$WORK/j" "$ROOT/pending"
ln -sfn releases/v2 "$ROOT/current"
recover_pending >/dev/null 2>&1
check 'finished reset keeps the new data and release' '[[ ! -e $ROOT/data/secret.key && $(cat "$WORK/launched") == v2 && $(current_id) == v2 ]]'

# disk check
check 'disk check passes with room' '( check_disk_space "$WORK" 1 )'
check 'disk check fails without room' '! ( check_disk_space "$WORK" 999999999 ) 2>/dev/null'

((fails == 0)) || { echo "$fails 项失败"; exit 1; }
echo '离线恢复脚本检查通过'

#!/usr/bin/env bash
# reset.sh end to end against stubbed Docker, PostgreSQL and swrctl: a successful reset, then a reset whose schema
# upgrade fails and is undone. Run: bash deploy/offline/tests/reset_flow_test.sh
set -Eeuo pipefail
HERE=$(cd -- "$(dirname -- "$0")" && pwd -P)
WORK=$(mktemp -d)
trap '[[ -n ${KEEP:-} ]] || rm -rf "$WORK"' EXIT
fails=0
check() { if eval "$2"; then echo "ok   $1"; else echo "FAIL $1"; fails=$((fails + 1)); fi; }

# The package directory holds copies of the scripts; the copied common.sh gets the stubs appended, so they replace
# the real id, uname and docker only inside this test.
PKG="$WORK/pkg"
mkdir -p "$PKG"
cp "$HERE/../reset.sh" "$HERE/../common.sh" "$PKG/"
cat >> "$PKG/common.sh" <<STUB
# --- test stubs ---
id() { echo 0; }
uname() { case \$1 in -m) echo aarch64;; *) echo Linux;; esac; }
docker() { bash "$WORK/docker" "\$@"; }
STUB

cat > "$WORK/docker" <<'DOCKER'
# Databases are files under $STATE/dbs, containers files under $STATE/containers; every call is logged.
STATE=$(cat "$(dirname "$0")/state-dir"); ROOT=$(cat "$STATE/root")
echo "docker $*" >> "$STATE/log"
last=${!#}
case $1 in
    info) if [[ ${2:-} == -f ]]; then echo "$STATE"; fi ;;
    start|stop|update) ;;
    rm) rm -f "$STATE/containers/$last" ;;
    container|volume|network)
        if [[ $1 == container && ! -f $STATE/containers/$last ]]; then exit 1; fi
        if [[ ${3:-} == -f ]]; then echo "$ROOT"; fi ;;
    inspect)
        case $3 in *State.Running*) echo true ;; *Labels*) echo "$ROOT" ;; esac ;;
    run)
        if [[ " $* " == *" db upgrade"* ]]; then
            if [[ -f $STATE/fail-upgrade ]]; then echo 'upgrade failed' >&2; exit 1; fi
            echo upgrade >> "$STATE/events"
        elif [[ " $* " == *" -d "* ]]; then
            for a in "$@"; do
                if [[ $a == type=bind,src=*/releases/*,dst=* ]]; then r=${a#*/releases/}; echo "launch ${r%%,*}" >> "$STATE/events"; fi
            done
            touch "$STATE/containers/swr-v4-app"
        fi ;;
    exec)
        shift; if [[ $1 == -i ]]; then shift; fi
        shift
        case $1 in
            pg_isready) ;;
            dropdb) rm -f "$STATE/dbs/$last"; echo "dropdb $last" >> "$STATE/events" ;;
            createdb) : > "$STATE/dbs/$last"; echo "createdb $last" >> "$STATE/events" ;;
            pg_dump) cat "$STATE/dbs/$last"; echo "pg_dump $last" >> "$STATE/events" ;;
            pg_restore)
                if [[ " $* " == *" --list "* ]]; then cat > /dev/null; else cat > "$STATE/dbs/$last"; fi ;;
            psql)
                sql=$(cat)
                if [[ $sql == *'FROM jobs'* ]]; then echo 0
                elif [[ $sql == *pg_database_size* ]]; then echo 1
                elif [[ $sql == *'string_agg(environment_code'* ]]; then echo SIT
                elif [[ $sql == *'count(*) FROM site_seed_receipts'* ]]; then echo 1
                elif [[ $sql == *'max(version)'* ]]; then echo 43
                else
                    while IFS= read -r line; do
                        if [[ $line =~ datname=\'([a-z0-9_]+)\' ]]; then
                            if [[ -f $STATE/dbs/${BASH_REMATCH[1]} ]]; then echo 1; else echo 0; fi
                        elif [[ $line =~ ALTER\ DATABASE\ ([a-z0-9_]+)\ RENAME\ TO\ ([a-z0-9_]+) ]]; then
                            mv "$STATE/dbs/${BASH_REMATCH[1]}" "$STATE/dbs/${BASH_REMATCH[2]}"
                        fi
                    done <<< "$sql"
                fi ;;
        esac ;;
esac
exit 0
DOCKER

cat > "$WORK/swrctl" <<'SWRCTL'
#!/usr/bin/env bash
case $1 in
    stage)
        while (($#)); do if [[ $1 == --out ]]; then out=$2; fi; shift; done
        mkdir -p "$out/bin" "$out/web/dist"
        cp "$0" "$out/bin/swrctl"; printf '#!/bin/sh\n' > "$out/bin/swr-builder"; chmod 755 "$out/bin/swr-builder"
        echo '<!doctype html>' > "$out/web/dist/index.html"; echo '{"version":"v2"}' > "$out/manifest.json"
        echo v2 ;;
    version-compare) if [[ $2 == "$3" ]]; then echo 0; else echo -1; fi ;;
esac
exit 0
SWRCTL
chmod 755 "$WORK/swrctl"

# An installed instance on v1 with business data, configuration and a seed bundle to place.
setup() {
    STATE="$WORK/state-$1"; ROOT="$WORK/root-$1"
    rm -rf "$STATE" "$ROOT"
    mkdir -p "$STATE/dbs" "$STATE/containers" "$ROOT"/{releases/v1,tools,config,data/jobs/7,history,backups}
    echo "$STATE" > "$WORK/state-dir"; echo "$ROOT" > "$STATE/root"
    touch "$STATE/containers/swr-v4-db" "$STATE/containers/swr-v4-app"
    echo 'old business data' > "$STATE/dbs/swr_v4"; : > "$STATE/dbs/swr_v4_check"
    echo "$ROOT" > "$ROOT/.swr-v4"
    ln -s releases/v1 "$ROOT/current"
    echo '{"version":"v1"}' > "$ROOT/releases/v1/manifest.json"
    printf 'swr-v4-app:x sha256:%064d\n' 1 > "$ROOT/runtime.lock"
    printf 'swr-v4-postgres:x sha256:%064d\n' 2 > "$ROOT/postgres.lock"
    cp "$WORK/swrctl" "$ROOT/tools/swrctl"
    echo 'database: {url: x}' > "$ROOT/config/config.yaml"
    echo key > "$ROOT/data/secret.key"; echo log > "$ROOT/data/jobs/7/build.log"
    mkdir -p "$PKG/seed"
    echo '{"format":"swr-site-seed-v1","environments":[{"code": "SIT"}]}' > "$PKG/seed/site-seed.json"
    : > "$PKG/code.tgz"
}
run_reset() { SWR_ROOT=$ROOT bash "$PKG/reset.sh" --confirm > "$STATE/out" 2>&1; }

setup ok
rc=0; run_reset || rc=$?
check 'reset succeeds' '[[ $rc == 0 ]]'
check 'the new release is current and the journal is gone' '[[ $(readlink "$ROOT/current") == releases/v2 && ! -e $ROOT/pending ]]'
backup=$(cat "$ROOT/history/v2" 2>/dev/null || true)
check 'the pre-reset backup is the rollback point of the new release' '[[ $backup == *-reset-* && -s $ROOT/backups/$backup/database.dump ]] && (cd "$ROOT/backups/$backup" && sha256sum --quiet -c SHA256SUMS)'
check 'the backup holds the old data and records v1 → v2' '[[ $(cat "$ROOT/backups/$backup/database.dump") == "old business data" && $(cat "$ROOT/backups/$backup/from") == v1 && $(cat "$ROOT/backups/$backup/to") == v2 ]] && tar -tzf "$ROOT/backups/$backup/files.tgz" | grep -q data/secret.key'
check 'the database is recreated empty and scratch copies are gone' '[[ -f $STATE/dbs/swr_v4 && ! -s $STATE/dbs/swr_v4 && ! -e $STATE/dbs/swr_v4_check ]]'
check 'business files and the master key are cleared, the seed is placed' '[[ ! -e $ROOT/data/secret.key && ! -e $ROOT/data/jobs && -f $ROOT/data/seed/site-seed.json ]]'
check 'the configuration is kept' '[[ -f $ROOT/config/config.yaml ]]'
order=$(grep -E '^(pg_dump swr_v4|dropdb swr_v4|createdb swr_v4|upgrade|launch v2)$' "$STATE/events" | tr '\n' ',')
check 'backup, wipe, upgrade and start happen in that order' '[[ $order == "pg_dump swr_v4,dropdb swr_v4,createdb swr_v4,upgrade,launch v2," ]]'
check 'the operator is told about the seeded environments and the admin password' 'grep -q "已铺底环境：SIT" "$STATE/out" && grep -q "BUILDER_ADMIN_PASSWORD" "$STATE/out"'

setup fail
touch "$STATE/fail-upgrade"
rc=0; run_reset || rc=$?
check 'a failed reset reports failure' '[[ $rc != 0 ]]'
check 'a failed reset restores the old data and files' '[[ $(cat "$STATE/dbs/swr_v4") == "old business data" && -f $ROOT/data/secret.key && -f $ROOT/data/jobs/7/build.log ]]'
check 'a failed reset starts the previous release again' '[[ $(readlink "$ROOT/current") == releases/v1 && $(grep "^launch" "$STATE/events" | tail -1) == "launch v1" && ! -e $ROOT/pending ]]'

setup usage
rc=0; SWR_ROOT=$ROOT bash "$PKG/reset.sh" > "$STATE/out" 2>&1 || rc=$?
check 'reset refuses to run without --confirm' '[[ $rc != 0 && $(cat "$STATE/dbs/swr_v4") == "old business data" ]]'

((fails == 0)) || { echo "$fails 项失败"; cat "$WORK"/state-*/out >&2; exit 1; }
echo '重置流程检查通过'

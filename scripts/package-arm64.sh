#!/usr/bin/env bash
# 制包机运行。现场安装和更新使用预编译产物。
set -Eeuo pipefail
export LC_ALL=C
repo=$(cd -- "$(dirname -- "$0")/.." && pwd -P)
cd "$repo"
out="$repo/artifacts/arm64"
sql="$repo/deploy/offline/sql"
pg=${SWR_PG_IMAGE:-swr-postgres:16.15-bookworm-arm64}
cli=${SWR_CLI_IMAGE:-docker:28.5.2-cli}
base='' docker_tgz='' netfilter='' seed='' full=false
usage() { echo '用法：package-arm64.sh 发布号 [--out 目录] [--sql-dir 目录] [--base-manifest 文件] [--full --docker-tgz 文件 --netfilter-tgz 文件 [--seed-dir 铺底包目录]]' >&2; exit 2; }
[[ $# -ge 1 ]] || usage
version=$1; shift
[[ $version =~ ^[a-z0-9][a-z0-9._-]{0,95}$ ]] || usage
while (($#)); do
    case $1 in
        --full) full=true; shift;;
        --out) out=$(realpath -m "$2"); shift 2;;
        --sql-dir) sql=$(realpath "$2"); shift 2;;
        --base-manifest) base=$(realpath "$2"); shift 2;;
        --docker-tgz) docker_tgz=$(realpath "$2"); shift 2;;
        --netfilter-tgz) netfilter=$(realpath "$2"); shift 2;;
        --seed-dir) seed=$(realpath "$2"); shift 2;;
        *) usage;;
    esac
done
if $full; then [[ -z $base && -s $docker_tgz && -s $netfilter ]] || usage; fi
if [[ -n $seed ]]; then $full && [[ -s $seed/site-seed.json ]] || usage; fi
mkdir -p "$out"
kind=code
if [[ -n $base ]]; then kind=delta; fi
name="swr-v4-$version-linux-arm64"
code="$name-$kind.tgz"
bundle="$name-install"
[[ ! -e $out/$code && ! -e $out/$code.sha256 && ! -e $out/$code.manifest.json ]] || { echo '该代码包已存在。' >&2; exit 1; }
# 交付追溯（DESIGN §13.3）：只允许从已提交的工作区制包，提交号写入二进制与包内 COMMIT 文件。
commit=$(git rev-parse HEAD 2>/dev/null) || { echo '制包需要在 git 工作区中执行。' >&2; exit 1; }
if [[ -n $(git status --porcelain) ]]; then
    [[ ${SWR_PACKAGE_ALLOW_DIRTY:-} == 1 ]] || { echo '工作区存在未提交的改动，请先提交后再制包（紧急情况可设置 SWR_PACKAGE_ALLOW_DIRTY=1）。' >&2; exit 1; }
    commit="$commit-dirty"
fi
if $full; then [[ ! -e $out/$bundle.tgz && ! -e $out/$name-images.tar ]] || { echo '首装包已存在。' >&2; exit 1; }; fi
work=$(mktemp -d "$out/.build-XXXXXXXX")
cid=''
cleanup() { if [[ -n $cid ]]; then docker rm -v "$cid" >/dev/null; fi; rm -rf "$work"; }
trap cleanup EXIT
release="$work/context/release"
mkdir -p "$release"/{bin,scripts,web/dist} "$work/frontend"
export CGO_ENABLED=0
# Both transports must install the same binaries and yield one manifest identity for the next upgrade.
commit_epoch=$(git show -s --format=%ct "${commit%-dirty}")
build_time=$(date -u -d "@$commit_epoch" +%Y-%m-%dT%H:%M:%SZ)
ldflags="-s -w -X swr.local/swr-builder/internal/version.Release=$version -X swr.local/swr-builder/internal/version.BuildTime=$build_time -X swr.local/swr-builder/internal/version.Commit=$commit"
for cmd in swr-builder swrctl; do
    GOOS=linux GOARCH=arm64 go build -buildvcs=false -mod=readonly -trimpath -ldflags="$ldflags" -o "$release/bin/$cmd" "./cmd/$cmd"
done
for s in common.sh update.sh rollback.sh reset.sh; do
    install -m 755 "deploy/offline/$s" "$release/scripts/$s"
done
printf '%s\n' "$commit" > "$release/COMMIT"
go build -buildvcs=false -mod=readonly -trimpath -ldflags="$ldflags" -o "$work/swrctl" ./cmd/swrctl
cp -r web/{index.html,package.json,package-lock.json,tsconfig.json,vite.config.ts,src,public} "$work/frontend/"
mkdir -p "$work/frontend/scripts" && cp web/scripts/viewport-unit-fallback.mjs "$work/frontend/scripts/"
(cd "$work/frontend" && npm ci --prefer-offline --no-audit --no-fund && npm run build -- --outDir "$release/web/dist")
[[ -d $sql ]] || { echo "缺少 SQL 目录 $sql" >&2; exit 1; }
while IFS= read -r -d '' f; do
    rel=${f#"$sql/"}
    if [[ $rel == README.md && -f $f && ! -L $f ]]; then continue; fi
    [[ -f $f && ! -L $f && $rel =~ ^[0-9]{8}_[0-9]{3}_[a-z0-9][a-z0-9_-]*/(ddl|dml)/[0-9]{3}_[a-z0-9][a-z0-9_-]*\.sql$ ]] || { echo "SQL 目录含无效文件 $rel" >&2; exit 1; }
    install -D -m 644 "$f" "$release/sql/$rel"
done < <(find "$sql" -mindepth 1 ! -type d -print0)
"$work/swrctl" pack --source "$release" --out "$work/$code" --version "$version" --arch arm64 \
    --contract linux-arm64-swr-v4-pg16-docker-v1 --base "$base"
tar -xOzf "$work/$code" manifest.json > "$work/$code.manifest.json"

if $full; then
    dir="$work/$bundle"
    mkdir -p "$dir"/{images,tools}
    ctx="$work/context"
    cid=$(docker create --pull=never --platform linux/arm64 "$cli" true)
    docker cp -L "$cid:/usr/local/bin/docker" "$ctx/docker"
    docker cp -L "$cid:/usr/local/libexec/docker/cli-plugins/docker-buildx" "$ctx/docker-buildx"
    docker rm -v "$cid" >/dev/null; cid=''
    cp deploy/offline/runtime.Dockerfile "$ctx/Dockerfile"
    cp "$work/$code.manifest.json" "$release/manifest.json"
    rt="swr-v4-app:$version-arm64"
    dbtag="swr-v4-postgres:16.15-arm64"
    docker buildx build --platform linux/arm64 --network none --provenance=false --load --pull=false \
        --build-arg "PG_IMAGE=$pg" --build-arg "RELEASE_ID=$version" -t "$rt" "$ctx"
    docker tag "$pg" "$dbtag"
    docker image save -o "$dir/images/platform-arm64.tar" "$rt" "$dbtag"
    python3 - "$dir" "$rt" "$dbtag" <<'PY'
import hashlib, json, pathlib, subprocess, sys, tarfile
root = pathlib.Path(sys.argv[1])
with tarfile.open(root / 'images/platform-arm64.tar') as archive, (root / 'images.lock').open('w') as output:
    manifest = json.load(archive.extractfile('manifest.json'))
    for kind, tag in zip(('runtime', 'postgres'), sys.argv[2:]):
        entry = next(m for m in manifest if tag in (m['RepoTags'] or []))
        config = archive.extractfile(entry['Config']).read()
        assert json.loads(config)['architecture'] == 'arm64'
        image = subprocess.check_output(['docker','image','inspect','--format','{{.Id}}',tag],text=True).strip()
        print(kind, tag, image, 'sha256:'+hashlib.sha256(config).hexdigest(), file=output)
PY
    cp deploy/offline/{install,common,update,rollback,reset}.sh "$dir/"
    cp docs/ARM64离线部署.md "$dir/安装与更新.md"
    cp docs/ARM64现场制作差量包.md "$dir/"
    cp "$release/bin/swrctl" "$dir/tools/"
    cp "$docker_tgz" "$dir/tools/docker-arm64.tgz"
    cp "$netfilter" "$dir/tools/netfilter.tgz"
    cp "$work/$code" "$dir/code.tgz"
    if [[ -n $seed ]]; then
        # The site seed is site data: the manifest and the cluster snapshots it names, readable by root only.
        files=$(python3 -I - "$seed/site-seed.json" <<'PY'
import json, re, sys
bundle = json.load(open(sys.argv[1], encoding='utf-8'))
assert bundle.get('format') == 'swr-site-seed-v1', '铺底包格式须为 swr-site-seed-v1'
names = ['site-seed.json']
for env in bundle['environments']:
    baseline = env.get('baseline') or {}
    if baseline.get('file'):
        assert re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9._-]{0,127}\.json', baseline['file']), baseline['file']
        names.append(baseline['file'])
print('\n'.join(names))
PY
)
        install -d -m 700 "$dir/seed"
        while IFS= read -r f; do install -m 600 "$seed/$f" "$dir/seed/$f"; done <<< "$files"
    fi
    printf '%s\n' "$version" > "$dir/release-id"
    (cd "$dir" && find . -type f ! -name SHA256SUMS -print0 | sort -z | xargs -0 sha256sum > SHA256SUMS)
    (umask 077 && tar -cf - -C "$work" "$bundle" | gzip -1 > "$work/$bundle.tgz")
    (cd "$work" && sha256sum "$bundle.tgz" > "$bundle.tgz.sha256")
    mv "$dir/images/platform-arm64.tar" "$work/$name-images.tar"
    (cd "$work" && sha256sum "$name-images.tar" > "$name-images.tar.sha256")
    mv "$work/$bundle.tgz" "$work/$bundle.tgz.sha256" "$work/$name-images.tar" "$work/$name-images.tar.sha256" "$out/"
fi
(cd "$work" && sha256sum "$code" > "$code.sha256")
mv "$work/$code" "$work/$code.sha256" "$work/$code.manifest.json" "$out/"
printf '产物目录 %s\n' "$out"

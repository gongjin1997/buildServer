#!/usr/bin/env bash
# 制包机运行：把已制好的代码包、重置脚本和（可选）现场铺底包组装成重置包。现场在已安装的实例上运行包内
# reset.sh，清空旧数据后以该版本重新初始化，平台启动时按铺底包铺好环境。铺底包是现场数据，重置包权限为 0600。
set -Eeuo pipefail
export LC_ALL=C
repo=$(cd -- "$(dirname -- "$0")/.." && pwd -P)
cd "$repo"
usage() { echo '用法：package-reset-arm64.sh 发布号 [--out 目录] [--seed-dir 铺底包目录]' >&2; exit 2; }
[[ $# -ge 1 ]] || usage
version=$1; shift
[[ $version =~ ^[a-z0-9][a-z0-9._-]{0,95}$ ]] || usage
out="$repo/artifacts/arm64" seed=''
while (($#)); do
    case $1 in
        --out) [[ $# -ge 2 ]] || usage; out=$(realpath -m "$2"); shift 2;;
        --seed-dir) [[ $# -ge 2 ]] || usage; seed=$(realpath "$2"); shift 2;;
        *) usage;;
    esac
done
name="swr-v4-$version-linux-arm64"
code="$name-code.tgz"
bundle="$name-reset"
[[ -s $out/$code && -s $out/$code.sha256 ]] || { echo "缺少代码包 $out/$code，请先运行 scripts/package-arm64.sh $version" >&2; exit 1; }
(cd "$out" && sha256sum --quiet -c "$code.sha256")
packaged=$(tar -xOzf "$out/$code" manifest.json | python3 -I -c 'import json, sys; print(json.load(sys.stdin)["version"])')
[[ $packaged == "$version" ]] || { echo "代码包的发布号为 $packaged，与 $version 不一致" >&2; exit 1; }
[[ ! -e $out/$bundle.tgz && ! -e $out/$bundle.tgz.sha256 ]] || { echo '该重置包已存在。' >&2; exit 1; }
umask 077
work=$(mktemp -d "$out/.reset-XXXXXXXX")
trap 'rm -rf "$work"' EXIT
dir="$work/$bundle"
mkdir -p "$dir"
cp "$out/$code" "$dir/code.tgz"
for s in reset.sh common.sh; do install -m 755 "deploy/offline/$s" "$dir/$s"; done
printf '%s\n' "$version" > "$dir/release-id"
cp docs/ARM64离线部署.md "$dir/安装与更新.md"
if [[ -n $seed ]]; then
    # Only the manifest and the cluster snapshots it names go into the bundle.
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
(cd "$dir" && find . -type f ! -name SHA256SUMS -print0 | sort -z | xargs -0 sha256sum > SHA256SUMS)
tar -cf - -C "$work" "$bundle" | gzip -1 > "$work/$bundle.tgz"
(cd "$work" && sha256sum "$bundle.tgz" > "$bundle.tgz.sha256")
mv "$work/$bundle.tgz" "$work/$bundle.tgz.sha256" "$out/"
printf '重置包 %s\n' "$out/$bundle.tgz"

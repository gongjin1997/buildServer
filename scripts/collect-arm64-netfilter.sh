#!/usr/bin/env bash
# 在含 Debian ARM64 iptables 的制包机收集私有 nft 工具，现场无需安装这些 deb。
set -euo pipefail
[[ $(uname -m) == aarch64 && $# == 1 ]] || { echo '用法：在 Debian ARM64 运行 collect-arm64-netfilter.sh OUT.tgz' >&2; exit 2; }
out=$(realpath -m "$1")
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
ext=/usr/lib/aarch64-linux-gnu/xtables
mkdir -p "$work"/{bin,lib,xtables,licenses}
cp -L /usr/sbin/xtables-nft-multi "$work/"
cp -L /lib/ld-linux-aarch64.so.1 "$work/loader"
cp -L "$ext"/*.so "$work/xtables/"
ldd /usr/sbin/xtables-nft-multi "$ext"/*.so | awk '/=> \// {print $3}' | sort -u > "$work/libraries"
while read -r lib; do cp -L "$lib" "$work/lib/"; done < "$work/libraries"
for pkg in iptables libc6 libip4tc2 libip6tc2 libxtables12 libnftnl11 libmnl0 libnetfilter-conntrack3 libnfnetlink0; do
    f="/usr/share/doc/$pkg/copyright"
    if [[ -f $f ]]; then cp -L "$f" "$work/licenses/$pkg"; fi
done
rm "$work/libraries"
cat > "$work/bin/xtables" <<'WRAPPER'
#!/bin/sh
here=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
export XTABLES_LIBDIR="$here/xtables"
exec "$here/loader" --library-path "$here/lib" "$here/xtables-nft-multi" "$(basename "$0")" "$@"
WRAPPER
chmod 755 "$work/bin/xtables"
for name in iptables ip6tables iptables-save iptables-restore ip6tables-save ip6tables-restore; do ln -s xtables "$work/bin/$name"; done
"$work/bin/iptables" --version >&2
tar -czf "$out" -C "$work" .

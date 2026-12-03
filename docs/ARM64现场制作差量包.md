# 在离线 ARM64 现场制作差量更新

适用于只有 DDL/DML、已编译好的 Linux ARM64 后端程序或已构建好的前端静态目录的变更。首装包自带的 `swrctl` 可以直接在离线服务器制作差量包。针对 Go、Vue 或 TypeScript 源文件的修改，先在开发环境使用项目的 `scripts/package-arm64.sh` 进行编译和制包。

同一发布号的代码包与差量包应安装出相同的文件清单。构建脚本使用 Git 提交时间写入二进制。在不同工具链间交付时，从同一份已校验的目标代码包取文件，使用现场已安装的 `manifest.json` 作为 `--base`。历史上同一发布号的两种安装来源可能具有不同的基线指纹。

以下命令在同一个 root shell 中执行。工作目录只包含候选代码和静态文件。基线取自已经运行的发布目录。

```bash
sudo -i
set -eu
umask 077
root=/data/swr-build
base=$(readlink -f "$root/current")
work=$(mktemp -d)
release=4.0.0-dev.1-20261201.1    # 每次使用新的、递增的发布号
out="$PWD/swr-v4-$release-linux-arm64-delta.tgz"

"$root/tools/swrctl" verify --source "$base" >/dev/null
cp -a "$base/." "$work/"
```

**只执行本次需要的变更。** 若只有 SQL，直接进入下一段，将经审核的 SQL 文件复制到新的迁移组。历史组随基线复制保留。

```bash
group="$work/sql/20261201_001_dictionary"
install -D -m 644 /media/patch/001_create_dictionary.sql "$group/ddl/001_create_dictionary.sql"
install -D -m 644 /media/patch/001_seed_dictionary.sql "$group/dml/001_seed_dictionary.sql"
```

后端更新时，把目标架构的可执行文件替换到临时目录。前端更新时，替换整个临时静态目录，确保新清单准确记录删除的旧文件。

```bash
# 有后端变更时执行
install -m 755 /media/patch/swr-builder "$work/bin/swr-builder"

# 有前端变更时执行，/media/patch/dist 应包含完整的 index.html 和 assets/
rm -rf -- "$work/web/dist"
mkdir "$work/web/dist"
cp -a /media/patch/dist/. "$work/web/dist/"
```

生成差量、计算校验和并预检。制成的包可带到运行相同基线的其他服务器。

```bash
"$root/tools/swrctl" pack --source "$work" --out "$out" --version "$release" \
  --arch arm64 --contract linux-arm64-swr-v4-pg16-docker-v1 --base "$base/manifest.json"
(cd "$(dirname "$out")" && sha256sum "$(basename "$out")" > "$(basename "$out").sha256")
"$root/update.sh" --check "$out"
rm -rf -- "$work"
```

进入维护窗口后运行 `sudo /data/swr-build/update.sh /路径/代码包.tgz`。目标程序在 `patch_scripts` 记录迁移组、文件名、内容摘要和执行时长。SQL 文件内的业务操作须符合 PostgreSQL 事务要求。SQL 执行顺序、回退点和首装命令见随首装包提供的安装与更新手册。

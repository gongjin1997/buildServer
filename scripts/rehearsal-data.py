#!/usr/bin/env python3
"""旧库演练数据操作；仅允许本工程专用 Docker 数据库，不覆盖交付库。"""
from __future__ import annotations

import argparse
import base64
import hashlib
import hmac
import json
import os
from pathlib import Path
import re
import secrets
import subprocess
import sys
from urllib.parse import urlsplit

import psycopg
from psycopg import sql
from psycopg.rows import dict_row
import yaml
from cryptography.fernet import Fernet

PROJECT = Path(__file__).resolve().parents[1]
ROOT = PROJECT / ".tools/rehearsal"
EVIDENCE = ROOT / "evidence"
CONTAINER = "swr-v4-rehearsal-db"
NAMES = {"legacy": "swr_legacy_rehearsal", "v4": "swr_v4_rehearsal"}
NOTICE = "演练占位：原应用主密钥未包含在 pgdata 备份中，请勿用于真实环境。"
TOKEN = "REHEARSAL_ONLY_NOT_A_PRODUCTION_SECRET"


def write_private(path: Path, value: str | bytes) -> None:
    path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "wb") as f:
        f.write(value.encode() if isinstance(value, str) else value)
    path.chmod(0o600)


def report(name: str, data) -> None:
    write_private(EVIDENCE / name, json.dumps(data, ensure_ascii=False, indent=2) + "\n")


def credentials():
    info = json.loads(subprocess.check_output(["docker", "inspect", CONTAINER]))[0]
    if info["Config"]["Labels"].get("swr.purpose") != "legacy-rehearsal":
        raise RuntimeError("目标容器没有演练标记")
    net = info["NetworkSettings"]["Networks"].get("swr-v4-rehearsal")
    if not net or not info["State"]["Running"]:
        raise RuntimeError("请先启动独立演练数据库")
    values = json.loads((ROOT / "secrets.json").read_text())
    for key, name in NAMES.items():
        u = urlsplit(values["host_" + key + "_dsn"])
        if u.hostname != net["IPAddress"] or u.path != "/" + name:
            raise RuntimeError("连接串与专用演练容器不一致，拒绝操作")
    return values


def connect(kind):
    return psycopg.connect(credentials()["host_" + kind + "_dsn"], row_factory=dict_row)


def rows(conn, table):
    return conn.execute(sql.SQL("SELECT COALESCE(json_agg(t), '[]'::json) AS data FROM {} t")
                        .format(sql.Identifier(table))).fetchone()["data"]


def fingerprint(data):
    return hashlib.sha256(json.dumps(sorted(json.dumps(r, sort_keys=True, ensure_ascii=False)
                                           for r in data), ensure_ascii=False).encode()).hexdigest()


def update(conn, table, identity, values):
    keys = list(values)
    conn.execute(sql.SQL("UPDATE {} SET {} WHERE id=%s").format(
        sql.Identifier(table), sql.SQL(",").join(sql.SQL("{}=%s").format(sql.Identifier(k)) for k in keys)),
        [values[k] for k in keys] + [identity])


def restore():
    config = credentials()
    admin = config["host_legacy_dsn"].replace("/swr_legacy_rehearsal?", "/postgres?")
    with psycopg.connect(admin, autocommit=True) as conn:
        for name in NAMES.values():
            if conn.execute("SELECT 1 FROM pg_database WHERE datname=%s", (name,)).fetchone():
                raise RuntimeError("演练目标已存在，拒绝覆盖：" + name)
        for name in NAMES.values():
            conn.execute(sql.SQL("CREATE DATABASE {} TEMPLATE template0").format(sql.Identifier(name)))
    with (EVIDENCE / "legacy-original.dump").open("rb") as source:
        p = subprocess.run(["docker", "exec", "-i", CONTAINER, "pg_restore", "-U", "rehearsal",
                            "-d", NAMES["legacy"], "--exit-on-error", "--single-transaction", "--no-owner",
                            "--no-privileges"], stdin=source, capture_output=True)
    write_private(EVIDENCE / "logical-restore.log", p.stdout + p.stderr)
    if p.returncode:
        raise RuntimeError("逻辑恢复失败，请检查私有日志")
    original = json.loads((EVIDENCE / "legacy-original.json").read_text())
    checks = {}
    with connect("legacy") as conn:
        for table, expected in original.items():
            actual = rows(conn, table)
            checks[table] = {"count": len(actual), "matches_source": fingerprint(expected) == fingerprint(actual)}
    report("logical-restore-check.json", checks)
    if not all(x["matches_source"] for x in checks.values()):
        raise RuntimeError("逻辑恢复逐行核对不一致")
    print("恢复完成；原始 34 张表逐行核对一致。")


def upgrade(legacy_code: Path):
    sys.dont_write_bytecode = True
    sys.path.insert(0, str(legacy_code.resolve()))
    from swr_builder.store.db import Database
    from swr_builder.store.migrations import apply_migrations
    source = Database(credentials()["host_legacy_dsn"], migrate=False, pool_size=2)
    try:
        applied = apply_migrations(source)
    finally:
        source.close()
    with connect("legacy") as conn:
        report("legacy-upgrade.json", {
            "applied_versions": applied,
            "config_scopes": conn.execute("SELECT scope_type,count(*) FROM config_sets GROUP BY scope_type ORDER BY scope_type").fetchall(),
            "converted_resources": conn.execute("SELECT type,count(*) FROM resources GROUP BY type ORDER BY type").fetchall(),
        })
    print("已用旧版原生迁移升级到 schema 9；保留命名空间作用域和入口资源转换。")


def import_v4():
    config = credentials()
    # import-v2 的最终目录切换要求目标不存在；仅移除空目录。
    data_dir = ROOT / "data"
    if data_dir.exists():
        if any(data_dir.iterdir()):
            raise RuntimeError("演练文件目录不为空，拒绝覆盖")
        data_dir.rmdir()
    source = {"database": {"driver": "postgres", "url": config["host_legacy_dsn"]},
              "data_dir": str(ROOT / "legacy-files")}
    target = {"database": {"driver": "postgres", "url": config["host_v4_dsn"]},
              "data_dir": str(ROOT / "data")}
    for name, value in [("source.yaml", source), ("target.yaml", target)]:
        write_private(ROOT / name, yaml.safe_dump(value))
    env = {k: v for k, v in os.environ.items() if not k.startswith(("BUILDER_", "SWR_SOURCE_"))}
    command = [str(PROJECT / "bin/swr-builder"), "db", "import-v2", "-c", str(ROOT / "target.yaml"),
               "--source-config", str(ROOT / "source.yaml")]
    for suffix, args in [("plan", ["--plan"]), ("import", [])]:
        p = subprocess.run(command + args, env=env, capture_output=True)
        write_private(EVIDENCE / ("v4-" + suffix + ".log"), p.stderr)
        if p.returncode:
            raise RuntimeError("v4 " + suffix + " 失败；请检查私有日志")
        report("v4-" + suffix + ".json", json.loads(p.stdout))
    with connect("legacy") as source, connect("v4") as target:
        names = source.execute("SELECT table_name FROM information_schema.tables WHERE table_schema='public' AND table_type='BASE TABLE'").fetchall()
        checks = {}
        for entry in names:
            table = entry["table_name"]
            if table == "schema_migrations":
                continue
            before, after = rows(source, table), rows(target, table)
            source_keys = set(before[0]) if before else set()
            projected = [{k: r[k] for k in source_keys} for r in after]
            checks[table] = {"source": len(before), "target": len(after),
                             "source_columns_unchanged": fingerprint(before) == fingerprint(projected)}
        report("v4-import-check.json", checks)
        if not all(v["source_columns_unchanged"] for v in checks.values()):
            raise RuntimeError("v4 导入未通过原列逐行核对")
    print("v4 导入完成；所有原始业务列逐行一致，新增 v4 环境字段。")


def prepare():
    if (EVIDENCE / "prepared.json").exists():
        raise RuntimeError("已经准备过演练数据，拒绝覆盖后续演练修改")
    config = credentials()
    key_path = ROOT / "data/secret.key"
    if key_path.exists():
        key = base64.urlsafe_b64decode(key_path.read_text().strip() + "==")
    else:
        key = secrets.token_bytes(32)
        write_private(key_path, base64.urlsafe_b64encode(key).decode().rstrip("="))
    box = Fernet(base64.urlsafe_b64encode(hmac.new(key, b"swr-builder/fernet", hashlib.sha256).digest()))
    encrypt = lambda s: "enc:v2:" + box.encrypt(s.encode()).decode()
    changes = {"secret_entries": 0, "certificates": 0, "cleared_sessions": 0,
               "plaintext_credentials": 0, "environment_mappings": [], "historical_statuses_preserved": True}
    sensitive = re.compile(r"(?i)(password|passwd|pwd|secret|token|private.?key|access.?key)")

    def scrub(value):
        if isinstance(value, dict):
            return {k: scrub(v) for k, v in value.items()}
        if isinstance(value, list):
            return [scrub(v) for v in value]
        if isinstance(value, str) and value.startswith(("enc:v1:", "enc:v2:")):
            changes["secret_entries"] += 1
            return encrypt(TOKEN)
        return value

    with connect("v4") as conn:
        # import-v2 migrates straight to the program's SchemaVersion, so any schema from 10 on is a valid target.
        if (conn.execute("SELECT max(version) AS v FROM schema_migrations").fetchone()["v"] or 0) < 10:
            raise RuntimeError("目标须为 import-v2 迁移后的库（schema 10 及以上）")
        if conn.execute("SELECT count(*) AS n FROM environments").fetchone()["n"]:
            raise RuntimeError("当前准备脚本只接受该 schema 7 备份迁移后的空环境表")
        # 原会话和 API token 属于老环境，不可用于演练登录。
        changes["cleared_sessions"] = conn.execute("DELETE FROM sessions").rowcount
        conn.execute("DELETE FROM api_tokens")
        for user in rows(conn, "users"):
            password = config["admin_password"] if user["username"] == "admin" else secrets.token_urlsafe(40)
            salt = secrets.token_bytes(16)
            digest = hashlib.pbkdf2_hmac("sha256", password.encode(), salt, 200000)
            b64 = lambda v: base64.urlsafe_b64encode(v).decode().rstrip("=")
            password_hash = "pbkdf2_sha256$200000$" + b64(salt) + "$" + b64(digest)
            update(conn, "users", user["id"], {"password_hash": password_hash,
                   "enabled": user["username"] == "admin", "must_change_password": False,
                   "display_name": "管理员（旧库演练）" if user["username"] == "admin" else user["display_name"]})
        # 设置只在演练副本中替换；所有旧凭据留在私有原始备份。
        settings = {"general.site_name": "SWR v4 · 旧库演练", "general.deploy_enabled": "true",
                    "registry.address": "127.0.0.1:9", "registry.server": "127.0.0.1:9",
                    "registry.host": "127.0.0.1:9", "registry.username": "rehearsal",
                    "registry.password": encrypt(TOKEN)}
        for name, value in settings.items():
            conn.execute("INSERT INTO settings(key,value,updated_at) VALUES (%s,%s,CURRENT_TIMESTAMP) "
                         "ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value,updated_at=EXCLUDED.updated_at", (name, json.dumps(value)))
        for cluster in rows(conn, "clusters"):
            update(conn, "clusters", cluster["id"], {"server": "https://127.0.0.1:9", "auth_type": "sa_token",
                   "credential_encrypted": encrypt(json.dumps({"token": TOKEN})), "status": "unverified",
                   "cce_cluster_id": "", "credential_expires_at": None})
        cert_sizes = {}
        for cert in rows(conn, "certificate_versions"):
            content = NOTICE + "\n原文件未恢复；此内容仅为明确的演练占位。\n"
            cert_sizes[cert["id"]] = len(content.encode())
            update(conn, "certificate_versions", cert["id"], {"ciphertext": encrypt(base64.b64encode(content.encode()).decode()),
                   "size": cert_sizes[cert["id"]], "sha256": hashlib.sha256(content.encode()).hexdigest(),
                   "metadata": json.dumps({"rehearsal_placeholder": True, "original_filename": cert["filename"], "notice": NOTICE}, ensure_ascii=False),
                   "filename": cert["filename"] + ".rehearsal.txt", "not_after": None, "note": NOTICE})
            changes["certificates"] += 1
        for cert in rows(conn, "certificates"):
            update(conn, "certificates", cert["id"], {"description": NOTICE + " " + cert["description"]})
        for version in rows(conn, "config_set_versions"):
            entries = scrub(json.loads(version["entries"]))
            for entry in entries:
                if "ciphertext" in entry:
                    entry["size"] = len(TOKEN)
                    entry["description"] = NOTICE + " " + entry.get("description", "")
                if entry.get("certificate_version_id") in cert_sizes:
                    entry["size"] = cert_sizes[entry["certificate_version_id"]]
                    entry["description"] = NOTICE + " " + entry.get("description", "")
                if "value" in entry and sensitive.search(entry.get("key", "")):
                    entry["value"] = TOKEN
                    entry["description"] = NOTICE + " " + entry.get("description", "")
                    changes["plaintext_credentials"] += 1
            content = json.dumps(entries, ensure_ascii=False, separators=(",", ":"), sort_keys=True)
            update(conn, "config_set_versions", version["id"], {"entries": content,
                   "checksum": hashlib.sha256(content.encode()).hexdigest(), "note": NOTICE})
        # 加密资源、历史 JSON 的密文也替换，避免留有无法解密的旧密钥引用。
        for table, fields in {"resource_versions": ["attributes"], "service_secrets": ["ciphertext"],
                              "audit_logs": ["detail"]}.items():
            for record in rows(conn, table):
                values = {}
                for field in fields:
                    if field not in record or not isinstance(record[field], str):
                        continue
                    old = record[field]
                    try:
                        value = json.loads(old)
                        replacement = json.dumps(scrub(value), ensure_ascii=False)
                    except (ValueError, TypeError):
                        replacement = scrub(old)
                    if replacement != old:
                        values[field] = replacement
                if values:
                    update(conn, table, record["id"], values)
        # schema 7 只有 namespace.tier；明确以“集群 + 原级别”分组生成演练环境。
        groups = conn.execute("SELECT cluster_id,tier,array_agg(id ORDER BY id) AS ids FROM namespaces "
                              "WHERE deleted_at IS NULL GROUP BY cluster_id,tier ORDER BY cluster_id,tier").fetchall()
        labels = {"dev": "开发", "test": "测试", "staging": "预发布", "prod": "生产"}
        for group in groups:
            name = "旧库演练 · " + labels[group["tier"]] + " · 集群 " + str(group["cluster_id"])
            code = "LEGACY-" + str(group["cluster_id"]) + "-" + group["tier"].upper()
            row = conn.execute("INSERT INTO environments(code,name,tier,description,config_policy,created_at,updated_at) "
                               "VALUES(%s,%s,%s,%s,'review-required',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP) RETURNING id",
                               (code, name, group["tier"], "由旧库命名空间级别分组，仅用于演练；并非备份中原有环境实体。")).fetchone()
            conn.execute("UPDATE namespaces SET environment_id=%s WHERE id=ANY(%s)", (row["id"], group["ids"]))
            changes["environment_mappings"].append({"environment_id": row["id"], "code": code, "namespace_ids": group["ids"]})
    # 日志显示恢复事实，绝不伪造历史执行输出。
    with connect("v4") as conn:
        jobs = rows(conn, "jobs")
    for job in jobs:
        write_private(ROOT / "data/jobs" / str(job["id"]) / "build.log",
                      "[演练恢复说明，不是原始构建日志]\n此记录来自旧 PostgreSQL 备份。\n"
                      "备份不包含上传文件、构建上下文或原始日志；数据库里的构建状态和镜像摘要原样保留。\n")
    changes["missing_job_artifact_records"] = len(jobs)
    report("prepared.json", changes)
    print("演练副本已准备；凭据已替换，原历史状态保留。")


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("stage", choices=["restore", "upgrade", "import", "prepare"])
    p.add_argument("--legacy-code", type=Path, default=PROJECT.parent / "swr-image-builder-v2")
    args = p.parse_args()
    if args.stage == "restore": restore()
    elif args.stage == "upgrade": upgrade(args.legacy_code)
    elif args.stage == "import": import_v4()
    elif args.stage == "prepare": prepare()


if __name__ == "__main__":
    main()

#!/usr/bin/env python3
"""启停旧库演练实例；HTTP 转发不向隔离容器提供外网路由。"""
import argparse
import asyncio
import json
import os
from pathlib import Path
import signal
import subprocess
import sys
import tarfile
import time
from datetime import datetime
from urllib.request import urlopen

PROJECT = Path(__file__).resolve().parents[1]
ROOT = PROJECT / ".tools/rehearsal"
DB = "swr-v4-rehearsal-db"
APP = "swr-v4-rehearsal-app"
PORT = 12831
PID = ROOT / "proxy.pid"


def inspect(name):
    item = json.loads(subprocess.check_output(["docker", "inspect", name]))[0]
    if item["Config"]["Labels"].get("swr.purpose") != "legacy-rehearsal":
        raise RuntimeError("拒绝操作没有演练标记的容器")
    if set(item["NetworkSettings"]["Networks"]) != {"swr-v4-rehearsal"}:
        raise RuntimeError("演练容器网络不再独立")
    network = json.loads(subprocess.check_output(["docker", "network", "inspect", "swr-v4-rehearsal"]))[0]
    if not network["Internal"]:
        raise RuntimeError("演练网络必须禁止外部路由")
    return item


def proxy_pid():
    try:
        pid = int(PID.read_text().strip())
        command = Path(f"/proc/{pid}/cmdline").read_bytes().split(b"\0")
        if str(Path(__file__).resolve()).encode() in command and b"proxy" in command:
            return pid
    except (OSError, ValueError):
        pass
    return None


def healthy(address):
    try:
        with urlopen(address + "/healthz", timeout=2) as r:
            return r.status == 200
    except Exception:
        return False


async def proxy():
    app = inspect(APP)
    target = app["NetworkSettings"]["Networks"]["swr-v4-rehearsal"]["IPAddress"]
    if not app["State"]["Running"] or not target:
        raise RuntimeError("演练服务未启动")
    slots = asyncio.Semaphore(128)

    async def connection(reader, writer):
        upstream = None
        try:
            async with slots:
                remote, upstream = await asyncio.wait_for(asyncio.open_connection(target, PORT), 5)

                async def pump(source, dest):
                    while True:
                        data = await asyncio.wait_for(source.read(65536), 300)
                        if not data:
                            if dest.can_write_eof():
                                dest.write_eof()
                            return
                        dest.write(data)
                        await dest.drain()

                tasks = [asyncio.create_task(pump(reader, upstream)), asyncio.create_task(pump(remote, writer))]
                try:
                    await asyncio.gather(*tasks)
                finally:
                    for task in tasks:
                        task.cancel()
                    await asyncio.gather(*tasks, return_exceptions=True)
        except (OSError, asyncio.TimeoutError, ConnectionError):
            pass
        finally:
            writer.close()
            if upstream:
                upstream.close()

    server = await asyncio.start_server(connection, "0.0.0.0", PORT)
    stopped = asyncio.Event()
    loop = asyncio.get_running_loop()
    for sig in [signal.SIGTERM, signal.SIGINT]:
        loop.add_signal_handler(sig, stopped.set)
    async with server:
        await stopped.wait()


def start():
    for name in [DB, APP]:
        if not inspect(name)["State"]["Running"]:
            subprocess.run(["docker", "start", name], check=True, stdout=subprocess.DEVNULL)
        if name == DB:
            for _ in range(30):
                r = subprocess.run(["docker", "exec", DB, "pg_isready", "-U", "rehearsal"], capture_output=True)
                if not r.returncode:
                    break
                time.sleep(1)
            else:
                raise RuntimeError("演练数据库启动超时")
    if not proxy_pid():
        fd = os.open(ROOT / "proxy.log", os.O_WRONLY | os.O_CREAT | os.O_APPEND, 0o600)
        with os.fdopen(fd, "ab") as log:
            proc = subprocess.Popen([sys.executable, str(Path(__file__).resolve()), "proxy"],
                                    stdout=log, stderr=log, stdin=subprocess.DEVNULL,
                                    start_new_session=True, cwd=PROJECT)
        PID.write_text(str(proc.pid) + "\n")
        PID.chmod(0o600)
    for _ in range(30):
        if healthy(f"http://127.0.0.1:{PORT}"):
            print("旧库演练实例已启动，局域网 HTTP 端口 12831。")
            return
        time.sleep(1)
    raise RuntimeError("演练服务健康检查失败；请查看私有 proxy.log 和容器日志")


def stop():
    pid = proxy_pid()
    if pid:
        os.kill(pid, signal.SIGTERM)
    PID.unlink(missing_ok=True)
    for name in [APP, DB]:
        if inspect(name)["State"]["Running"]:
            subprocess.run(["docker", "stop", "--time", "20", name], check=True, stdout=subprocess.DEVNULL)
    print("仅停止旧库演练实例；v3/v4 交付实例未操作。")


def backup():
    inspect(DB)
    running = inspect(APP)["State"]["Running"]
    # 停止写入后一起备份数据库和加密主密钥/文件，避免两个时间点不一致。
    if running:
        subprocess.run(["docker", "stop", "--time", "20", APP], check=True, stdout=subprocess.DEVNULL)
    dest = ROOT / "backups" / datetime.now().strftime("%Y%m%d-%H%M%S")
    try:
        dest.mkdir(mode=0o700, parents=True)
        with (dest / "database.dump").open("xb") as f:
            os.fchmod(f.fileno(), 0o600)
            result = subprocess.run(["docker", "exec", DB, "pg_dump", "-U", "rehearsal", "-d", "swr_v4_rehearsal",
                                     "-Fc", "--no-owner", "--no-privileges"], stdout=f, stderr=subprocess.PIPE)
        if result.returncode:
            raise RuntimeError("演练库备份失败")
        with tarfile.open(dest / "data.tar.gz", "w:gz") as t:
            t.add(ROOT / "data", arcname="data")
        (dest / "data.tar.gz").chmod(0o600)
    finally:
        if running:
            start()
    print("演练库与对应密钥/文件已备份：", dest)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["start", "stop", "status", "backup", "proxy"])
    action = parser.parse_args().action
    if action == "proxy": asyncio.run(proxy())
    elif action == "start": start()
    elif action == "stop": stop()
    elif action == "backup": backup()
    else:
        print(json.dumps({"containers": {n: inspect(n)["State"]["Status"] for n in [DB, APP]},
                          "proxy_running": bool(proxy_pid()), "http_healthy": healthy(f"http://127.0.0.1:{PORT}"),
                          "port": PORT}, ensure_ascii=False, indent=2))


if __name__ == "__main__":
    main()

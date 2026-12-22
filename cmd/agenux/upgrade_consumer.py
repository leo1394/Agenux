"""Read-only upgrade checks. Run as the Consumer account, never as root."""
import hashlib
import http.client
import ipaddress
import json
import os
import sqlite3
import subprocess
import sys
from pathlib import Path


def require(ok):
    if not ok:
        raise RuntimeError("Consumer check failed")


def sockets(flags):
    return subprocess.check_output(["/usr/bin/ss", "-H" + flags + "np"], timeout=8).decode().splitlines()


def owns(line, pid):
    return "pid=" + str(pid) + "," in line


def inspect(pid, binary, idle, instance="", include_gateway=True):
    require(os.geteuid() != 0)
    proc = Path("/proc") / pid
    require(os.path.samefile(proc / "exe", binary))
    args = (proc / "cmdline").read_bytes().rstrip(b"\0").decode().split("\0")
    require(args[1] == "consumer" and args[2] in ("start", "serve", "router"))
    mode = args[2]
    require(len(args) == 5 and args[3] == "--config" and Path(args[4]).is_absolute())
    path = Path(args[4])
    fingerprint = hashlib.sha256(json.dumps(args).encode())

    def read(file):
        raw = file.read_bytes()
        if include_gateway or file == path:
            fingerprint.update(hashlib.sha256(raw).digest())
        return {k.lower(): v for k, v in json.loads(raw).items()}

    config = read(path)
    if instance:
        require(mode == "start" and path == Path("/var/lib/agenux-host") / ("https." + instance) / "resource.json")
        require(config["runtime"]["Instance"] == instance)
    gateway = read(path.with_name("gateway.json")) if mode == "start" else config
    workers = []
    if mode == "start":
        for task in (proc / "task").iterdir():
            for child in (task / "children").read_text().split():
                p = Path("/proc") / child
                if (p / "cmdline").read_bytes().split(b"\0")[1:3] == [b"consumer", b"pool-worker"]:
                    require(os.path.samefile(p / "exe", binary))
                    workers.append(child)
        require(len(workers) == config.get("replicas", 1) and 1 <= len(workers) <= 64)
    routed = mode == "serve" and config.get("route") is not None
    listeners = sockets("lx")
    for worker in workers or ([pid] if routed else []):
        require(any(owns(line, worker) for line in listeners))
    if mode != "router":
        root = Path(config.get("statedir") or path.parent / "consumer-state")
        require(root.is_absolute())
        for index in range(1, len(workers) + 1 if workers else 2):
            db = Path(str(root) + ("-" + str(index) if index > 1 else "")) / "consumer.sqlite"
            st = db.stat()
            fingerprint.update(f"{st.st_dev}:{st.st_ino};".encode())
            if idle:
                c = sqlite3.connect(db.as_uri() + "?mode=ro", uri=True, timeout=2)
                try:
                    require(c.execute("SELECT 1 FROM tasks LIMIT 1").fetchone() is None)
                finally:
                    c.close()
    if not routed:
        host, port = (gateway.get("listen") or "127.0.0.1:19462").rsplit(":", 1)
        if idle:
            # A Router keeps outbound Console HTTPS connections alive between
            # reports. Only established clients on the listener block a drain.
            require(not any(owns(line, pid) and line.startswith("ESTAB") and
                            line.split()[3].endswith(":" + port) for line in sockets("t")))
        require(any(owns(line, pid) and line.split()[3].endswith(":" + port) for line in sockets("lt")))
        if not gateway.get("certfile"):
            address = ipaddress.ip_address(host.strip("[]"))
            require(address.is_loopback)
            conn = http.client.HTTPConnection(str(address), int(port), timeout=3)
            try:
                conn.request("GET", "/v1/capabilities", headers={"Connection": "close"})
                require(conn.getresponse().status == 401)
            finally:
                conn.close()
    return fingerprint.hexdigest()


if __name__ == "__main__":
    print(inspect(sys.argv[1], sys.argv[2], sys.argv[3] == "idle", *sys.argv[4:]))

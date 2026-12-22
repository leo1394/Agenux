"""Linux production upgrade. Embedded in the CLI, run isolated under the SSH installer lock."""
import fcntl
import hashlib
import json
import os
import pwd
import re
import signal
import stat
import subprocess
import sys
import tarfile
import tempfile
import time
from pathlib import Path

management = Path("/var/lib/agenux-deployment")
units = Path("/etc/systemd/system")
sshd = Path("/etc/ssh/sshd_config")
discovery = sshd.parent / "sshd_config.d/70-agenux-discovery.conf"
programs = ("agenux", "agenux-exec", "agenux-install", "agenux-state-check")


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def run(*args, env=None):
    result = subprocess.run(args, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                            stderr=subprocess.PIPE, timeout=190, env=env)
    require(result.returncode == 0, "Command failed: " + " ".join(map(str, args[:2])))
    return result.stdout


def trusted(path):
    require(path.is_absolute() and path.resolve(strict=True) == path, f"Indirect path: {path}")
    for part in (path, *path.parents):
        st = part.lstat()
        require(st.st_uid == 0 and not st.st_mode & 0o022, f"Untrusted path: {part}")
    return path


def digest(data):
    return hashlib.sha256(data).hexdigest()


def encode(value):
    return json.dumps(value, separators=(",", ":")).encode()


def atomic(path, data, mode=0o600):
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as f:
        f.write(data)
        f.flush()
        os.fchmod(f.fileno(), mode)
        os.fsync(f.fileno())
    os.replace(f.name, path)
    sync(path.parent)


def sync(directory):
    fd = os.open(directory, os.O_DIRECTORY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def fetch(url, path, env):
    run("/usr/bin/curl", "-q", "-fsSL", "--proto", "=https", "--proto-redir", "=https",
        "--connect-timeout", "15", "--max-time", "180", "--max-filesize", "134217728",
        "-o", path, url, env=env)


def lock_host(root):
    # Held until the isolated installer exits. Also serialize first registration
    # with an upgrade when there is no SSH daemon on the machine.
    fd = os.open(trusted(root), os.O_DIRECTORY | os.O_NOFOLLOW)
    fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
    return fd


def stage_release(root, version, arch):
    download_env = os.environ.copy()
    os.environ.pop("https_proxy", None)
    asset = f"agenux_{version}_linux_{arch}.tar.gz"
    url = f"https://github.com/leo1394/agenux/releases/download/v{version}/"
    target = root / version
    with tempfile.TemporaryDirectory(dir=root) as tmp:
        archive = Path(tmp) / asset
        sums = Path(tmp) / "SHA256SUMS"
        fetch(url + "SHA256SUMS", sums, download_env)
        matches = [line.split()[0] for line in sums.read_text().splitlines()
                   if len(line.split()) == 2 and line.split()[1] == asset]
        require(len(matches) == 1 and re.fullmatch("[a-f0-9]{64}", matches[0]), "Invalid release checksums")
        fetch(url + asset, archive, download_env)
        require(digest(archive.read_bytes()) == matches[0], "Release checksum mismatch")
        stage = Path(tmp) / "release"
        stage.mkdir()
        files = ["LICENSE", "NOTICE", "libexec/agenux/bridge.ts", "libexec/agenux/requirements.txt"]
        files += ["bin/" + name for name in programs]
        with tarfile.open(archive, "r:gz") as package:
            for name in files:
                member = package.getmember(name)
                require(member.isfile() and 0 < member.size <= 128 << 20, "Invalid payload: " + name)
                data = package.extractfile(member).read()
                if target.exists():
                    require(trusted(target / name).read_bytes() == data, "Existing release differs: " + name)
                    continue
                dest = stage / name
                dest.parent.mkdir(parents=True, exist_ok=True)
                atomic(dest, data, 0o755 if name.startswith("bin/") else 0o644)
        if not target.exists():
            for directory in (stage, stage / "bin", stage / "libexec", stage / "libexec/agenux"):
                directory.chmod(0o755)
            stage.rename(target)
            sync(root)
    require(run(target / "bin/agenux", "version").startswith(f"agenux version {version} ".encode()),
            "Incorrect release version")
    return target


def registrations():
    result = {}
    trusted(management)
    paths = [management / "production.json"]
    nested = management / "instances"
    if nested.exists():
        paths.extend(trusted(nested).glob("*/production.json"))
    for path in paths:
        if not path.exists():
            continue
        name = "default" if path.parent == management else path.parent.name
        require(re.fullmatch("[a-z][a-z0-9-]{0,31}", name) and name not in result, "Invalid instance")
        result[name] = trusted(path)
    require(result, "No production registrations found, refusing to change current")
    return result


def rebind(name, binding, old, new):
    record = json.loads(binding)
    source = trusted(Path(record["Config"]))
    before = source.read_bytes()
    require(record["Version"] == 1 and record["Instance"] == name and
            record["ConfigSHA256"] == digest(before), "Invalid production binding: " + name)
    config = json.loads(before)
    require(config["Core"]["InstanceName"] == name and config["Scope"] == "production", "Wrong scope")
    admission = json.loads(trusted(source.parent / "admission.json").read_bytes())
    require(admission["Instance"] == name and admission["ConfigSHA256"] == digest(before) and
            admission["BinarySHA256"] == digest((old / "bin/agenux").read_bytes()), "Admission mismatch")
    for key, program in (("Binary", "agenux"), ("BrokerBinary", "agenux-exec")):
        prior, next_path = old / "bin" / program, new / "bin" / program
        require(config[key] == str(prior) and config["Pins"][str(prior)] == digest(trusted(prior).read_bytes()),
                "Active executable pin mismatch: " + name)
        del config["Pins"][str(prior)]
        config[key] = str(next_path)
        config["Pins"][str(next_path)] = digest(trusted(next_path).read_bytes())
    directory = Path(tempfile.mkdtemp(dir=management, prefix="upgrade-" + name + "-"))
    dest = directory / "config.json"
    bridge = old / "libexec/agenux/bridge.ts"
    if config["Core"].get("AgentType") == "pi" and str(bridge) in config["Pins"]:
        policy = trusted(Path(config["Policy"]))
        raw = policy.read_bytes()
        require(config["Pins"][str(policy)] == digest(raw) and
                config["Pins"][str(bridge)] == digest(trusted(bridge).read_bytes()), "Pi policy pin mismatch")
        next_bridge = trusted(new / "libexec/agenux/bridge.ts")
        updated = directory / "policy.json"
        require(os.fsencode(bridge) in raw, "Missing pinned Pi bridge")
        atomic(updated, raw.replace(os.fsencode(bridge), os.fsencode(next_bridge)))
        del config["Pins"][str(bridge)], config["Pins"][str(policy)]
        config["Policy"] = str(updated)
        for path in (updated, next_bridge):
            config["Pins"][str(path)] = digest(path.read_bytes())
    atomic(dest, encode(config))
    binary = new / "bin/agenux"
    check = json.loads(run(binary, "deployment", "preflight", "--config", dest))
    require(check["instance"] == name and check["servicesChanged"] is False, "Preflight failed")
    next_binding = run(binary, "deployment", "management-binding", "--config", dest).strip()
    atomic(directory / "admission.json", encode(dict(Version=1, Instance=name,
           ConfigSHA256=digest(dest.read_bytes()), BinarySHA256=digest(binary.read_bytes()))))
    return config, source, dest, next_binding


def replace_once(data, old, new):
    pattern = str(old).encode()
    require(data.count(pattern) == 1, "Unexpected deployment reference: " + str(old))
    return data.replace(pattern, str(new).encode())


def plan(old, new):
    before, after, services, sockets = {}, {}, [], []
    def read(path):
        require(trusted(path).is_file(), f"Missing file: {path}")
        before[path] = path.read_bytes()
        return before[path]
    prior, binary = old / "bin/agenux", new / "bin/agenux"
    ssh = None
    for name, binding in registrations().items():
        label = "agenux" if name == "default" else "agenux-" + name
        config, source, dest, after[binding] = rebind(name, read(binding), old, new)
        unit = units / (label + ".service")
        after[unit] = replace_once(replace_once(read(unit), prior, binary), source, dest)
        services.append(unit.name)
        if config.get("RuntimeOnly"):
            print(name, "HTTPS runtime preflight OK", flush=True)
            continue
        if ssh is None:
            ssh = read(sshd)
        sockets.append((config["PublicSocket"], config["Allowed"][0]))
        key = "Subsystem " + label + " "
        ssh = replace_once(ssh, key + str(prior) + " service-stdio", key + str(binary) + " service-stdio")
        print(name, "preflight OK", flush=True)
    if ssh is not None:
        after[sshd] = ssh
    disc = units / "agenux-discovery.service"
    if sockets and (disc.exists() or discovery.exists()):
        after[disc] = replace_once(read(disc), prior, binary)
        after[discovery] = replace_once(read(discovery), prior, binary)
        services.append(disc.name)
    return before, after, services, sockets


def ctl(*args):
    return run("systemctl", *args).decode().strip()


def idle(sockets):
    if not sockets:
        return
    active = run("ss", "-Hx", "state", "established").split()
    for path, _ in sockets:
        require(path.encode() not in active, "Active A2X connections, drain before upgrading")


def as_owner(uid, *args):
    require(uid > 0, "Expected an unprivileged Consumer")
    account = pwd.getpwuid(uid)
    return run("runuser", "-u", account.pw_name, "--", "/usr/bin/env", "-i",
               "PATH=/usr/bin:/bin", "LC_ALL=C", f"XDG_RUNTIME_DIR=/run/user/{uid}", *args)


def consumer_ctl(service, *args):
    unit, uid, user = service
    if user:
        return as_owner(uid, "/usr/bin/systemctl", "--user", *args, unit).decode().strip()
    return ctl(*args, unit)


def consumer_unit(group, uid):
    parts = group.split("/")
    unit = parts[-1]
    require(uid > 0 and re.fullmatch(r"[a-zA-Z0-9_][a-zA-Z0-9_.@-]*\.service", unit),
            "Run each Consumer in a dedicated non-root systemd service")
    user = f"user@{uid}.service" in parts
    require(user or not any(p.startswith("user@") for p in parts), "Unexpected Consumer manager")
    return unit, uid, user


def consumer_process(pid, release):
    proc = Path("/proc") / pid
    require(os.path.samefile(proc / "exe", release / "bin/agenux"), f"Wrong Consumer binary (PID {pid})")
    args = (proc / "cmdline").read_bytes().split(b"\0")
    shared = release.parent.parent.parent / "bin/agenux"
    current = release.parent / "current/bin/agenux"
    require(args[0] in (os.fsencode(shared), os.fsencode(current)) and
            args[1:3] in ([b"consumer", b"start"], [b"consumer", b"serve"], [b"consumer", b"router"]),
            f"Use {shared} consumer start, serve or router in systemd (PID {pid})")
    groups = (proc / "cgroup").read_text().splitlines()
    group = next((line.split(":", 2)[2] for line in groups if ":name=systemd:" in line), None)
    if not group:
        group = next((line[3:] for line in groups if line.startswith("0::")), "")
    return consumer_unit(group, proc.stat().st_uid)


def consumers(release):
    result = {}
    for proc in Path("/proc").glob("[0-9]*"):
        try:
            if (proc / "comm").read_text(errors="replace").strip() not in ("agenux", "agenux-resource"):
                continue
            args = (proc / "cmdline").read_bytes().split(b"\0")
        except (FileNotFoundError, ProcessLookupError):
            continue
        if len(args) < 3 or args[1] != b"consumer" or args[2] not in (b"start", b"serve", b"router"):
            continue
        require(os.readlink(proc / "exe") == str(release / "bin/agenux"),
                f"Independent or stale HTTPS Consumer (PID {proc.name}): migrate to the shared binary first")
        service = consumer_process(proc.name, release)
        require(service not in result, "Multiple Consumer parents in one unit")
        result[service] = (args[2] != b"serve", proc.name)
    return {service: value[1] for service, value in sorted(result.items(), key=lambda item: item[1])}


def check_consumer(service, pid, release, idle, instance=""):
    unit, uid, user = service
    require(pid.isdecimal() and pid != "0" and consumer_process(pid, release) == service,
            f"Unexpected Consumer process: {unit}")
    require(consumer_ctl(service, "show", "-p", "MainPID", "--value") == pid,
            f"Consumer must be the main process: {unit}")
    if not user:
        owner = consumer_ctl(service, "show", "-p", "User", "--value")
        require(owner in (str(uid), pwd.getpwuid(uid).pw_name), f"Consumer owner changed: {unit}")
    command = consumer_ctl(service, "show", "-p", "ExecStart", "--value")
    require(any(command.startswith("{ path=" + str(path) + " ;") for path in
                (release.parent.parent.parent / "bin/agenux", release.parent / "current/bin/agenux")),
            f"Expected shared ExecStart for {unit}")
    try:
        result = as_owner(uid, "/usr/bin/python3", "-I", "-S", "-c", consumer_probe,
                          pid, release / "bin/agenux", "idle" if idle else "ready", instance).strip()
    except RuntimeError as error:
        raise RuntimeError(f"Check {unit} health, configuration and pending connections/tasks") from error
    require(re.fullmatch(b"[a-f0-9]{64}", result), f"Invalid Consumer check: {unit}")
    return result.decode()


def inspect_consumers(release):
    return {service: check_consumer(service, pid, release, True)
            for service, pid in consumers(release).items()}


def start_consumers(release, expected):
    # Start workers before exposing a separately deployed Router.
    failed = []
    for service in expected:
        try:
            consumer_ctl(service, "start")
        except Exception:
            failed.append(service[0])
    require(not failed, "Failed to start Consumers: " + ", ".join(failed))
    for attempt in range(30):
        try:
            for service, fingerprint in expected.items():
                pid = consumer_ctl(service, "show", "-p", "MainPID", "--value")
                require(check_consumer(service, pid, release, False) == fingerprint,
                        "Consumer configuration or state changed: " + service[0])
            return
        except (RuntimeError, OSError):
            if attempt == 29:
                raise
            time.sleep(1)


probe = r"""
import json,socket,sys
with socket.socket(socket.AF_UNIX) as s:
    s.settimeout(3)
    s.connect(sys.argv[1])
    s.sendall(b'{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"version":1,"tools":[]}}\n')
    if 'result' not in json.loads(s.makefile('rb').readline(65536)):
        sys.exit(1)
"""


def verify(release, services, sockets):
    for unit in services:
        ctl("is-active", "--quiet", unit)
        pid = ctl("show", "-p", "MainPID", "--value", unit)
        require(os.path.samefile("/proc/" + pid + "/exe", release / "bin/agenux"), "Wrong service binary: " + unit)
        if unit != "agenux-discovery.service":
            name = "default" if unit == "agenux.service" else unit[7:-8]
            base = management if name == "default" else management / "instances" / name
            source = trusted(Path(json.loads(trusted(base / "production.json").read_bytes())["Config"]))
            config = json.loads(source.read_bytes())
            if config.get("RuntimeOnly"):
                require(trusted(source.parent / "ready").read_bytes() == b"ready\n", "Runtime not ready")
                run(release / "bin/agenux", "deployment-helper", "binding", name, config["Core"]["InstanceID"])
    for path, account in sockets:
        require(account["UID"] > 0 and pwd.getpwnam(account["Name"]).pw_uid == account["UID"], "Login changed")
        run("runuser", "-u", account["Name"], "--", "/usr/bin/python3", "-I", "-S", "-c", probe, path)
    if "agenux-discovery.service" in services:
        run("runuser", "-u", sockets[0][1]["Name"], "--", release / "bin/agenux", "discover")


def restart(release, services, sockets, ssh_unit):
    if ssh_unit:
        run("/usr/sbin/sshd", "-t")
    ctl("daemon-reload")
    ctl("restart", *services)
    for attempt in range(30):
        time.sleep(1)
        try:
            verify(release, services, sockets)
            break
        except (RuntimeError, OSError):
            if attempt == 29:
                raise
    if ssh_unit:
        ctl("reload", ssh_unit)


def switch(release):
    with tempfile.TemporaryDirectory(dir=release.parent) as tmp:
        link = Path(tmp) / "current"
        link.symlink_to(release)
        os.replace(link, release.parent / "current")
        sync(release.parent)


def apply(old, new, before, after, services, sockets, backup):
    require(before.keys() == after.keys(), "Incomplete transaction")
    for unit in services:
        require(ctl("show", "-p", "FragmentPath", "--value", unit) == str(units / unit), "Unexpected systemd unit")
    ssh_unit = None
    if sockets:
        ssh_unit = "ssh.service"
        if ctl("show", "-p", "LoadState", "--value", ssh_unit) == "not-found":
            ssh_unit = "sshd.service"
        ctl("is-active", "--quiet", ssh_unit)
        run("/usr/sbin/sshd", "-t")
        atomic(backup / "sshd.next", after[sshd])
        run("/usr/sbin/sshd", "-t", "-f", backup / "sshd.next")
    verify(old, services, sockets)
    manifest = {}
    for index, (path, data) in enumerate(before.items()):
        st = trusted(path).stat()
        require(st.st_gid == 0 and st.st_nlink == 1, f"Unexpected file ownership or links: {path}")
        atomic(backup / str(index), data)
        manifest[str(path)] = dict(index=index, mode=stat.S_IMODE(st.st_mode),
                                   before=digest(data), after=digest(after[path]))
    https = inspect_consumers(old)
    for unit, uid, user in https:
        print(f"HTTPS {unit} (uid {uid}) preflight OK", flush=True)
    atomic(backup / "manifest.json", encode(dict(old=str(old), new=str(new), files=manifest,
           consumers=[dict(unit=k[0], uid=k[1], user=k[2], fingerprint=v) for k, v in https.items()])))
    require((old.parent / "current").resolve(strict=True) == old, "Active installation changed")
    idle(sockets)
    changed = []
    stopped = {}
    try:
        require(inspect_consumers(old) == https, "Consumer inventory changed")
        for service in reversed(https):
            stopped[service] = https[service]
            consumer_ctl(service, "stop")
        require(not consumers(old), "A Consumer started during upgrade")
        for path, data in after.items():
            require(path.read_bytes() == before[path], f"Changed during upgrade: {path}")
            changed.append(path)
            atomic(path, data, manifest[str(path)]["mode"])
        idle(sockets)
        restart(new, services, sockets, ssh_unit)
        switch(new)
        start_consumers(new, https)
        require(consumers(new).keys() == https.keys(), "Unexpected Consumer inventory")
        verify(new, services, sockets)
    except BaseException:
        for sig in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP):
            signal.signal(sig, signal.SIG_IGN)
        if changed or stopped:
            print("Restoring previous deployment from", backup, flush=True)
            failures = []
            for service in stopped:
                try:
                    consumer_ctl(service, "stop")
                except Exception:
                    failures.append(service[0])
            for path in reversed(changed):
                require(path.read_bytes() in (before[path], after[path]), f"Independent change: {path}")
                atomic(path, before[path], manifest[str(path)]["mode"])
            if changed:
                switch(old)
            try:
                if changed:
                    restart(old, services, sockets, ssh_unit)
            finally:
                start_consumers(old, {s: https[s] for s in https if s in stopped})
            require(not failures, "Check Consumer rollback: " + ", ".join(failures))
            print("Rollback verified", flush=True)
        raise


def main(old, version, arch):
    require(os.geteuid() == 0 and sys.flags.isolated, "Isolated root process required")
    os.umask(0o077)
    trusted(old)
    root = old.parent
    lock_host(root)
    require((root / "current").is_symlink() and (root / "current").resolve() == old, "Active installation changed")
    require(re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", version) and arch in ("amd64", "arm64"), "Invalid release")
    for name in programs:
        link = root.parent.parent / "bin" / name
        require(Path(os.readlink(link)) == root / "current/bin" / name, f"Unexpected executable link: {link}")
    registrations()
    print("Verifying managed Agenux", version, flush=True)
    new = stage_release(root, version, arch)
    changes = plan(old, new)
    backup = Path(tempfile.mkdtemp(dir=management, prefix="backup-"))
    print("Backup:", backup, flush=True)
    def interrupt(*args):
        raise InterruptedError("Upgrade interrupted")
    for sig in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP):
        signal.signal(sig, interrupt)
    apply(old, new, *changes, backup)
    print("Successfully upgraded managed Agenux to", version, flush=True)


if __name__ == "__main__":
    try:
        main(Path(sys.argv[1]), sys.argv[2], sys.argv[3])
    except Exception as error:
        sys.exit("Agenux upgrade failed: " + str(error))

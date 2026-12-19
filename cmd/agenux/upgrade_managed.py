"""Linux production upgrade. Embedded in the CLI, run isolated under the SSH installer lock."""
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


def run(*args):
    result = subprocess.run(args, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                            stderr=subprocess.PIPE, timeout=190)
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


def fetch(url, path):
    run("/usr/bin/curl", "-q", "-fsSL", "--proto", "=https", "--proto-redir", "=https",
        "--connect-timeout", "15", "--max-time", "180", "--max-filesize", "134217728",
        "-o", path, url)


def stage_release(root, version, arch):
    asset = f"agenux_{version}_linux_{arch}.tar.gz"
    url = f"https://github.com/leo1394/agenux/releases/download/v{version}/"
    target = root / version
    with tempfile.TemporaryDirectory(dir=root) as tmp:
        archive = Path(tmp) / asset
        sums = Path(tmp) / "SHA256SUMS"
        fetch(url + "SHA256SUMS", sums)
        matches = [line.split()[0] for line in sums.read_text().splitlines()
                   if len(line.split()) == 2 and line.split()[1] == asset]
        require(len(matches) == 1 and re.fullmatch("[a-f0-9]{64}", matches[0]), "Invalid release checksums")
        fetch(url + asset, archive)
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
        config[key] = str(next_path)
        config["Pins"][str(next_path)] = digest(trusted(next_path).read_bytes())
    directory = Path(tempfile.mkdtemp(dir=management, prefix="upgrade-" + name + "-"))
    dest = directory / "config.json"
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
    ssh = read(sshd)
    for name, binding in registrations().items():
        label = "agenux" if name == "default" else "agenux-" + name
        config, source, dest, after[binding] = rebind(name, read(binding), old, new)
        unit = units / (label + ".service")
        after[unit] = replace_once(replace_once(read(unit), prior, binary), source, dest)
        services.append(unit.name)
        sockets.append((config["PublicSocket"], config["Allowed"][0]))
        key = "Subsystem " + label + " "
        ssh = replace_once(ssh, key + str(prior) + " service-stdio", key + str(binary) + " service-stdio")
        print(name, "preflight OK", flush=True)
    after[sshd] = ssh
    disc = units / "agenux-discovery.service"
    if disc.exists() or discovery.exists():
        after[disc] = replace_once(read(disc), prior, binary)
        after[discovery] = replace_once(read(discovery), prior, binary)
        services.append(disc.name)
    return before, after, services, sockets


def ctl(*args):
    return run("systemctl", *args).decode().strip()


def idle(sockets):
    active = run("ss", "-Hx", "state", "established").split()
    for path, _ in sockets:
        require(path.encode() not in active, "Active A2X connections, drain before upgrading")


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
    for path, account in sockets:
        require(account["UID"] > 0 and pwd.getpwnam(account["Name"]).pw_uid == account["UID"], "Login changed")
        run("runuser", "-u", account["Name"], "--", "/usr/bin/python3", "-I", "-S", "-c", probe, path)
    if "agenux-discovery.service" in services:
        run("runuser", "-u", sockets[0][1]["Name"], "--", release / "bin/agenux", "discover")


def restart(release, services, sockets, ssh_unit):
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
    atomic(backup / "manifest.json", encode(dict(old=str(old), new=str(new), files=manifest)))
    require((old.parent / "current").resolve(strict=True) == old, "Active installation changed")
    idle(sockets)
    changed = []
    try:
        for path, data in after.items():
            require(path.read_bytes() == before[path], f"Changed during upgrade: {path}")
            changed.append(path)
            atomic(path, data, manifest[str(path)]["mode"])
        idle(sockets)
        restart(new, services, sockets, ssh_unit)
        switch(new)
        verify(new, services, sockets)
    except BaseException:
        for sig in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP):
            signal.signal(sig, signal.SIG_IGN)
        if changed:
            print("Restoring previous deployment from", backup, flush=True)
            for path in reversed(changed):
                require(path.read_bytes() in (before[path], after[path]), f"Independent change: {path}")
                atomic(path, before[path], manifest[str(path)]["mode"])
            switch(old)
            restart(old, services, sockets, ssh_unit)
            print("Rollback verified", flush=True)
        raise


def main(old, version, arch):
    require(os.geteuid() == 0 and sys.flags.isolated, "Isolated root process required")
    os.umask(0o077)
    trusted(old)
    root = old.parent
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

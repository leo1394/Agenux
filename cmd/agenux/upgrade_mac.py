"""Managed macOS A2X upgrades. No Homebrew paths or user config are read as root."""
import fcntl
import hashlib
import io
import json
import os
import plistlib
import re
import signal
import stat
import subprocess
import sys
import tarfile
import tempfile
import time
from pathlib import Path

base = Path("/Library/Agenux")
management = Path("/Library/Application Support/AgenuxSubsystem")
units = Path("/Library/LaunchDaemons")
ssh = Path("/private/etc/ssh/sshd_config")
discovery = "dev.agenux.discovery"
subsystem = "dev.agenux.subsystem"
env = dict(PATH="/usr/bin:/bin:/usr/sbin:/sbin", HOME="/var/root", LC_ALL="C")


def require(ok, message):
    if not ok:
        raise RuntimeError(message)


def sha(data):
    return hashlib.sha256(data).hexdigest()


def run(*args):
    result = subprocess.run(args, stdin=subprocess.DEVNULL, capture_output=True, timeout=45, env=env)
    if result.returncode and args[1:2] == ("deployment",):
        detail = result.stderr.decode(errors="replace").strip().splitlines()
        reason = "".join(c for c in detail[0][:320] if c.isprintable()) if detail else "no diagnostic"
        raise RuntimeError(f"deployment {args[2]} exited {result.returncode}: {reason}")
    require(not result.returncode, "Failed: " + " ".join(map(str, args[:2])))
    return result.stdout


def trusted(path):
    require(path.is_absolute() and path.resolve(strict=True) == path, f"Indirect path: {path}")
    for part in (path, *path.parents):
        st = part.lstat()
        require(not st.st_uid and not st.st_mode & 0o022, f"Unsafe path: {part}")
    return path


def read(path):
    st = trusted(path).stat()
    require(stat.S_ISREG(st.st_mode) and st.st_nlink == 1, f"Invalid file: {path}")
    return path.read_bytes()


def put(path, data, mode=0o600, gid=0):
    trusted(path.parent)
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as f:
        os.fchown(f.fileno(), 0, gid)
        os.fchmod(f.fileno(), mode)
        f.write(data)
        f.flush()
        os.fsync(f.fileno())
    os.replace(f.name, path)


def version(text):
    require(re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", text), "Invalid release version")
    return tuple(map(int, text.split(".")))


def installed_version(text, label):
    # Runner replay builds retain the stable base version in their release directory.
    match = re.fullmatch(r"([0-9]+\.[0-9]+\.[0-9]+)(?:-replay\.[0-9a-f]{8})?", text)
    require(match, f"Invalid installed release for {label}: {text!r}")
    return version(match[1])


def authenticate(blob, target):
    url = "https://api.github.com/repos/leo1394/Agenux/releases/tags/v" + target
    raw = run("/usr/bin/curl", "-q", "-fsS", "--proto", "=https", "--connect-timeout", "10",
              "--max-time", "30", "--max-filesize", "4194304", url)
    release = json.loads(raw)
    require(release["tag_name"] == "v" + target and not release["draft"] and
            not release["prerelease"], "Expected a published stable release")
    arch = os.uname().machine
    pattern = r"agenux-" + re.escape(target) + r"\." + ("arm64_" if arch == "arm64" else "") + r"[a-z]+\.bottle\.tar\.gz"
    require(any(re.fullmatch(pattern, a["name"]) and a["state"] == "uploaded" and
                a.get("digest") == "sha256:" + sha(blob) for a in release["assets"]),
            "Official macOS bottle checksum mismatch")


def install(target):
    blob = sys.stdin.buffer.read((128 << 20) + 1)
    require(0 < len(blob) <= 128 << 20, "Invalid package size")
    authenticate(blob, target.name)
    with tempfile.TemporaryDirectory(dir=trusted(target.parent)) as tmp:
        stage = Path(tmp) / "release"
        files = ["bin/agenux", "bin/agenux-exec", "bin/agenux-state-check", "bin/agenux-install",
                 "libexec/agenux/bridge.ts", "libexec/agenux/requirements.txt"]
        with tarfile.open(fileobj=io.BytesIO(blob), mode="r:gz") as package:
            for name in files:
                member = package.getmember(f"agenux/{target.name}/{name}")
                require(member.isfile() and 0 < member.size <= 128 << 20, "Invalid member " + name)
                data = package.extractfile(member).read()
                if target.exists():
                    require(read(target / name) == data, "Existing system release differs: " + name)
                else:
                    (stage / name).parent.mkdir(parents=True, exist_ok=True)
                    put(stage / name, data, 0o755 if name.startswith("bin/") else 0o644)
        if not target.exists():
            for path in (stage, stage / "bin", stage / "libexec", stage / "libexec/agenux"):
                path.chmod(0o755)
            stage.rename(target)
    require(run(target / "bin/agenux", "version").startswith(f"agenux version {target.name} ".encode()),
            "System release version mismatch")


def unit(label):
    return units / (label + ".plist")


def instance(label):
    if label == subsystem:
        return "default"
    name = label[len(subsystem) + 1:]
    require(label == subsystem + "." + name and name not in ("default", "discover") and
            re.fullmatch("[a-z][a-z0-9-]{0,31}", name), "Invalid instance label " + label)
    return name


def binding(name):
    directory = management if name == "default" else management / "instances" / name
    return directory / "production.json"


def inventory(target):
    target_version = version(target.name)
    labels = sorted(p.stem for p in units.glob(subsystem + ".*plist") if p.suffix == ".plist")
    if unit(discovery).exists():
        labels.append(discovery)
    require(labels, "No managed launchd services found")
    programs = {}
    for label in labels:
        if label != discovery:
            instance(label)
        doc = plistlib.loads(read(unit(label)))
        require(doc["Label"] == label, "Label mismatch for " + label)
        exe = Path(doc["ProgramArguments"][0])
        root = exe.parent.parent
        require(root.parent == base / "Releases" and exe == root / "bin/agenux",
                "Unsupported installation: " + label)
        require(installed_version(root.name, label) <= target_version,
                f"Refusing downgrade for {label}: {root.name} to {target.name}")
        trusted(exe)
        programs[label] = exe
    return programs


def registrations(programs):
    found = {instance(label) for label in programs if label != discovery}
    expected = set()
    if binding("default").exists():
        expected.add("default")
    nested = management / "instances"
    if nested.exists():
        for folder in trusted(nested).iterdir():
            if folder.is_dir() and (trusted(folder) / "production.json").exists():
                require(folder.name != "default", "Duplicate default registration")
                expected.add(folder.name)
    require(found == expected, "launchd units and production registrations disagree")


def job(label):
    r = subprocess.run(["/bin/launchctl", "print", "system/" + label], capture_output=True, env=env, timeout=10)
    if r.returncode == 113:
        return None
    require(r.returncode == 0, "Cannot inspect " + label)
    return r.stdout.decode()


def health(programs):
    pids = {}
    for label, binary in programs.items():
        data = job(label)
        if data is None:
            continue
        pid = re.search(r"^\s*pid = (\d+)$", data, re.M)
        require(pid and re.search(r"^\s*state = running$", data, re.M) and
                "program = " + str(binary) + "\n" in data, "Unhealthy service: " + label)
        pids[label] = int(pid[1])
    return pids


def idle(programs, pids):
    sockets = {str(base / "Run" / instance(label) / "public.sock") for label in pids if label != discovery}
    listing = run("/usr/sbin/netstat", "-an", "-f", "unix").decode(errors="replace").splitlines()
    for path in sockets:
        rows = [r.split() for r in listing if r.strip().endswith(" " + path)]
        require(len(rows) == 1 and len(rows[0]) >= 9 and rows[0][5] == "0",
                "Active or missing A2X socket: " + path)
    children = {pid: [] for label, pid in pids.items() if label != discovery}
    rows = []
    for row in run("/bin/ps", "-axo", "pid=,ppid=,comm=").decode(errors="replace").splitlines():
        parts = row.split(None, 2)
        if len(parts) < 3:
            continue
        pid, parent, cmd = int(parts[0]), int(parts[1]), parts[2]
        rows.append((pid, parent, cmd))
        if parent in children:
            children[parent].append((pid, cmd))
    tree = set(pids.values())
    for label, pid in pids.items():
        if pid in children:
            exe = str(programs[label])
            require(sorted(cmd for _, cmd in children[pid]) == [exe, exe + "-exec"],
                    "Unexpected workers for " + label + ", drain A2X before upgrading")
            tree.update(p for p, _ in children[pid])
    for pid, parent, cmd in rows:
        require(pid in tree or parent not in tree, "Active A2X task or session, drain before upgrading")
    for row in run("/bin/ps", "-axo", "command=").splitlines():
        require(not re.match(rb"^\s*(?:\S*/)?agenux\s+service-stdio\b", row),
                "Active A2X connection, drain before upgrading")


def service(label, on):
    for attempt in range(60):
        if (job(label) is not None) == on:
            return
        if attempt % 5 == 0:
            args = ["bootstrap", "system", unit(label)] if on else ["bootout", "system/" + label]
            subprocess.run(["/bin/launchctl", *args], capture_output=True, timeout=30, env=env)
        time.sleep(.35)
    raise RuntimeError("launchd transition failed: " + label)


def migrate_report(policy, previous, binary):
    if os.fsencode(previous) not in policy:
        return policy
    doc = json.loads(policy)
    for profile in doc.get("profiles", []):
        for task in profile.get("tasks", []):
            if task.get("executable") == str(previous):
                require(task.get("name") == "opencode-report" and
                        task.get("args", [])[:2] == ["acp-task", "--executable"],
                        "Unexpected fixed task using the previous Agenux executable")
                task["executable"] = str(binary)
    updated = json.dumps(doc).encode()
    require(os.fsencode(previous) not in updated, "Unmigrated Agenux executable in policy")
    return updated


def stage(label, previous, target, edits, probes):
    name = instance(label)
    record = json.loads(read(binding(name)))
    source = Path(record["Config"])
    require(source.parent.parent == base / "Deployment" and source.name == "config.json", "Deployment directory")
    raw = read(source)
    require(record["Version"] == 1 and record["Instance"] == name and record["ConfigSHA256"] == sha(raw),
            "Production binding mismatch: " + name)
    cfg = json.loads(raw)
    socket = base / "Run" / name / "public.sock"
    require(cfg["Scope"] == "production" and cfg["Core"]["InstanceName"] == name and
            cfg["PublicSocket"] == str(socket) and cfg["Allowed"], "Instance mismatch: " + name)
    probes[name] = [(account["Name"], str(socket)) for account in cfg["Allowed"]]
    admission = json.loads(read(source.parent / "admission.json"))
    require(admission["Instance"] == name and admission["ConfigSHA256"] == sha(raw) and
            admission["BinarySHA256"] == sha(read(previous)), "Admission mismatch: " + name)
    prior = plistlib.loads(read(unit(label)))
    require(prior["ProgramArguments"] == [str(previous), "supervise", "--config", str(source)],
            "Unexpected service arguments: " + label)
    old = previous.parent.parent
    if old == target:
        return
    dest = Path(tempfile.mkdtemp(prefix=target.name + "-" + name + "-", dir=trusted(base / "Deployment")))
    pins = cfg["Pins"]

    def repin(a, b):
        require(pins.pop(str(a)) == sha(read(a)), "Changed pin: " + str(a))
        pins[str(b)] = sha(read(b))

    for key, item in (("Binary", "bin/agenux"), ("BrokerBinary", "bin/agenux-exec")):
        require(cfg[key] == str(old / item), "Unexpected program: " + name)
        repin(old / item, target / item)
        cfg[key] = str(target / item)
    policy = Path(cfg["Policy"])
    pol = migrate_report(read(policy), previous, target / "bin/agenux")
    bridge = "libexec/agenux/bridge.ts"
    if str(old / bridge) in pins:
        require(os.fsencode(old / bridge) in pol, "Missing pinned bridge")
        pol = pol.replace(os.fsencode(old / bridge), os.fsencode(target / bridge))
        repin(old / bridge, target / bridge)
    put(dest / "policy.json", pol)
    repin(policy, dest / "policy.json")
    cfg["Policy"] = str(dest / "policy.json")
    candidate = dest / "config.json"
    put(candidate, json.dumps(cfg).encode())
    binary = target / "bin/agenux"

    def deploy(action):
        try:
            return run(binary, "deployment", action, "--config", candidate)
        except subprocess.TimeoutExpired as error:
            raise RuntimeError(f"{name}: deployment {action} timed out after {error.timeout}s") from error
        except (OSError, RuntimeError) as error:
            raise RuntimeError(f"{name}: {error} (candidate: {candidate})") from error

    result = json.loads(deploy("preflight"))
    require(result["instance"] == name and result["servicesChanged"] is False, "Preflight: " + name)
    edits[binding(name)] = deploy("management-binding")
    prior["ProgramArguments"] = [str(binary), "supervise", "--config", str(candidate)]
    prior["StandardErrorPath"] = str(dest / "supervisor.log")
    rendered = deploy("unit")
    require(plistlib.loads(rendered) == prior, "Unexpected launchd settings change: " + name)
    edits[unit(label)] = rendered
    put(dest / "admission.json", json.dumps(dict(Version=1, Instance=name, ConfigSHA256=sha(read(candidate)),
                                             BinarySHA256=pins[str(binary)])).encode())
    print(name, "preflight OK")


def routes(programs, target, edits, backup):
    binary = target / "bin/agenux"
    data = read(ssh)
    for label, previous in programs.items():
        if label == discovery:
            doc = plistlib.loads(read(unit(label)))
            require(doc["ProgramArguments"] == [str(previous), "discovery-serve"], "Discovery executable")
            doc["ProgramArguments"][0] = str(binary)
            edits[unit(label)] = plistlib.dumps(doc)
            key, args = "agenux-discover", "discover"
        else:
            name = instance(label)
            key = "agenux" if name == "default" else "agenux-" + name
            args = "service-stdio --socket " + str(base / "Run" / name / "public.sock")
        options = [str(previous)]
        release = previous.parent.parent
        if "-replay." in release.name:
            stable = release.with_name(release.name.split("-replay.")[0]) / "bin/agenux"
            if stable in programs.values():
                options.append(str(stable))
        if label == discovery:
            options.append("/usr/local/libexec/agenux-discovery")
        lines = data.splitlines(keepends=True)
        matches = [i for i, line in enumerate(lines) if line.split()[:2] == [b"Subsystem", key.encode()]]
        require(len(matches) == 1, "Missing or duplicate SSH route: " + key)
        i = matches[0]
        fields = lines[i].split()
        require(len(fields) >= 4 and fields[2].decode() in options and fields[3:] == args.encode().split(),
                "Unexpected SSH route: " + key)
        lines[i] = lines[i].replace(fields[2], os.fsencode(binary), 1)
        data = b"".join(lines)
    edits[ssh] = data
    put(backup / "sshd-test", data)
    run("/usr/sbin/sshd", "-t", "-f", backup / "sshd-test")


handshake = """import json,socket,sys
with socket.socket(socket.AF_UNIX) as s:
    s.settimeout(4)
    s.connect(sys.argv[1])
    s.sendall(b'{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"version":1,"tools":[]}}\\n')
    if 'result' not in json.loads(s.makefile('rb').readline(65536)):sys.exit(2)
"""


def probe(programs, active, probes):
    def as_user(who, *args):
        return subprocess.run(["/usr/bin/sudo", "-n", "-H", "-u", who, "--", *args],
                              stdin=subprocess.DEVNULL, capture_output=True, timeout=10, env=env)

    for label in active:
        if label == discovery:
            continue
        name = instance(label)
        for who, path in probes[name]:
            for _ in range(24):
                if not as_user(who, "/usr/bin/python3", "-I", "-S", "-c", handshake, path).returncode:
                    break
                time.sleep(.5)
            else:
                raise RuntimeError("A2X handshake failed: " + name)
            if discovery in active:
                for _ in range(16):
                    r = as_user(who, programs[discovery], "discover")
                    if not r.returncode and any(x["name"] == name and x["status"] == "running"
                                                for x in json.loads(r.stdout)["instances"]):
                        break
                    time.sleep(.5)
                else:
                    raise RuntimeError("Discovery failed: " + name)
    pids = health(programs)
    require(set(pids) == set(active), "Unexpected change in loaded services")
    return pids


def switch(backup, programs, active, target, probes, originals, edits):
    paths = list(edits)
    meta = {}
    for i, path in enumerate(paths):
        st = trusted(path).stat()
        meta[path] = (stat.S_IMODE(st.st_mode), st.st_gid)
        put(backup / str(i), originals[path])
    put(backup / "files.json", json.dumps([dict(path=str(p), mode=meta[p][0], gid=meta[p][1],
        sha256=sha(originals[p])) for p in paths]).encode())
    require(probe(programs, active, probes) == active, "Service restarted during preflight")
    require(all(read(p) == data for p, data in originals.items()), "Configuration changed during preflight")
    idle(programs, active)
    updated = {label: target / "bin/agenux" for label in programs}
    changed = []
    for sig in (signal.SIGHUP, signal.SIGINT, signal.SIGTERM):
        signal.signal(sig, signal.SIG_IGN)
    try:
        for label in reversed(active):
            service(label, False)
        for path in paths:
            require(read(path) == originals[path], "Configuration changed: " + str(path))
            changed.append(path)
            put(path, edits[path], *meta[path])
        run("/usr/sbin/sshd", "-t")
        for label in active:
            service(label, True)
        pids = probe(updated, active, probes)
        time.sleep(2)
        require(pids == health(updated), "Unstable launchd service")
    except BaseException:
        print("Restoring previous launchd configuration")
        if changed:
            for label in reversed(active):
                service(label, False)
            for path in reversed(changed):
                put(path, originals[path], *meta[path])
        for label in active:
            service(label, True)
        probe(programs, active, probes)
        print("Original services restored")
        raise


def main(mode, number):
    version(number)
    require(sys.flags.isolated and sys.platform == "darwin", "Requires macOS and isolated Python")
    target = base / "Releases" / number
    os.umask(0o077)
    if mode == "apply":
        require(os.geteuid() == 0, "Administrator privileges required")
        trusted(base)
        lock = os.open(base / "upgrade.lock", os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o600)
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
    programs = inventory(target)
    active = health(programs)
    if all(p == target / "bin/agenux" for p in programs.values()):
        print("A2X and Discovery already match Homebrew", number)
        return
    idle(programs, active)
    if mode == "check":
        sys.exit(3)
    require(mode == "apply", "Invalid operation")
    registrations(programs)
    install(target)
    backup = Path(tempfile.mkdtemp(prefix="backup-" + number + "-", dir=base))
    print("Private backup:", backup)
    originals = {ssh: read(ssh)}
    edits, probes = {}, {}
    for label, exe in programs.items():
        originals[unit(label)] = read(unit(label))
        if label != discovery:
            path = binding(instance(label))
            originals[path] = read(path)
            stage(label, exe, target, edits, probes)
    routes(programs, target, edits, backup)
    switch(backup, programs, active, target, probes, originals, edits)
    print("Verified macOS A2X and Discovery", number)


if __name__ == "__main__":
    try:
        main(*sys.argv[1:])
    except Exception as error:
        sys.exit("Agenux macOS upgrade failed: " + str(error))

"""Embedded after upgrade_managed.py. Only the active system binary may provision a host."""
import argparse
import contextlib
import grp
import shutil
import uuid

settings = Path("/etc/agenux")
hosts = Path("/var/lib/agenux-host")
endpoints = Path("/etc/agenux-endpoints")
shared = Path("/usr/local/bin/agenux")
disc_unit = "agenux-discovery.service"


def checked_name(name):
    require(re.fullmatch("[a-z][a-z0-9-]{0,31}", name) and not name.startswith("go-accept-")
            and name not in ("discover", "discovery"), "Invalid or reserved instance name")
    return name


def unit_for(name):
    return "agenux.service" if name == "default" else f"agenux-{name}.service"


def directory(path, mode=0o755):
    if not os.path.lexists(path):
        trusted(path.parent)
        path.mkdir()
        path.chmod(mode)
    require(trusted(path).is_dir(), f"Expected directory: {path}")
    return path


def unused(path):
    require(not os.path.lexists(path), f"Already exists, refusing to replace {path}")


def create(tx, path, data, mode=0o600):
    trusted(path.parent)
    unused(path)
    with path.open("xb") as f:
        tx.callback(path.unlink)
        f.write(data)
        f.flush()
        os.fchmod(f.fileno(), mode)
        os.fsync(f.fileno())
    sync(path.parent)


def new_tree(tx, path, mode=0o755):
    unused(path)
    directory(path, mode)
    tx.callback(lambda: shutil.rmtree(path) if path.exists() else None)
    return path


def account(tx, name, role, home, group=None):
    user = "agx-" + digest(name.encode())[:12] + "-" + role
    args = ["useradd", "--system", "--user-group", "--no-create-home", "--no-log-init",
            "--shell", "/usr/sbin/nologin", "--home-dir", home]
    if group:
        args.extend(["--groups", group])
    run(*args, user)
    tx.callback(run, "userdel", user)
    row = pwd.getpwnam(user)
    require(row.pw_uid and row.pw_gid and row.pw_dir == str(home), "Invalid new account")
    return row


def owned(path, owner, mode=0o700):
    path.chmod(mode)
    os.chown(path, owner.pw_uid, owner.pw_gid)


def require_programs(*names):
    for name in names:
        require(shutil.which(name), "Missing prerequisite: " + name)


def init_host(tx):
    directory(settings)
    path = settings / "gateway.json"
    if not os.path.lexists(path):
        template = dict(Origin="https://ai.example.com", Listen="127.0.0.1:19462",
                        IntrospectionSocket="/run/agenux-console/introspect.sock", Secret="")
        create(tx, path, (json.dumps(template, indent=2) + "\n").encode())
    print("System installation OK. For HTTPS, configure", path)
    print("Example: sudo agenux instance create codex-main --agent codex")


def free_unit(unit):
    unused(units / unit)
    require(ctl("show", "-p", "LoadState", "--value", unit) == "not-found"
            and not ctl("show", "-p", "DropInPaths", "--value", unit), "Conflicting unit: " + unit)


def enable(tx, unit):
    ctl("daemon-reload")
    require(ctl("show", "-p", "FragmentPath", "--value", unit) == str(units / unit)
            and not ctl("show", "-p", "DropInPaths", "--value", unit), "Unexpected service overrides")
    tx.callback(ctl, "disable", "--now", unit)
    try:
        ctl("enable", "--now", unit)
    except RuntimeError as error:
        raise RuntimeError(f"Failed to start {unit}, check journalctl -u {unit}") from error


def wait_ready(check, label):
    for attempt in range(60):
        try:
            return check()
        except (RuntimeError, OSError) as error:
            if attempt == 59:
                raise RuntimeError(f"{label} failed acceptance: {error}. Check journalctl -u {label}") from error
            time.sleep(0.5)


def login_plan(login):
    require(login and login != "root", "Specify --user with a non-root sudo or agenux-access login")
    user = pwd.getpwnam(login)
    groups = {grp.getgrgid(gid).gr_name for gid in os.getgrouplist(login, user.pw_gid)}
    require(user.pw_uid and groups.intersection(("sudo", "agenux-access")), "Login lacks system access")
    st = os.stat(user.pw_dir)
    return user, [dict(Name=login, UID=user.pw_uid,
                       Identity=f"{user.pw_uid}:{user.pw_dir}:{st.st_dev}:{st.st_ino}")]


def install_agent(args, root):
    pi = args.agent == "pi"
    require(pi or args.pi_entry is None, "--pi-entry requires Pi")
    exe = args.executable
    if not exe and pi:
        exe = Path("/usr/local/bin/bun")
        require(exe.exists(), "Install a trusted Bun binary or specify --executable /absolute/path/to/bun")
    if not exe:
        exe = root / "codex"
        subprocess.run([binary, "runtime", "install", "--agent", "codex", "--dest", exe], check=True, umask=0o022)
    require(trusted(exe).is_file() and exe.stat().st_mode & 1, f"Not a trusted executable: {exe}")
    files = [exe]
    if pi:
        bridge = trusted(release / "libexec/agenux/bridge.ts")
        entry = args.pi_entry
        if not entry:
            subprocess.run([binary, "deployment-helper", "install-pi", exe, bridge, root / "pi"], check=True, umask=0o022)
            entry = root / "pi/node_modules/@earendil-works/pi-coding-agent/dist/bundle/cli.js"
        files.extend([trusted(entry), bridge])
    return files


def create_instance(tx, args):
    name = checked_name(args.name)
    a2x = not args.https_only
    unit = unit_for(name)
    free_unit(unit)
    base = management if name == "default" else management / "instances" / name
    for path in (base / "production.json", base / "config.json", endpoints / (name + ".json"), hosts / name):
        unused(path)
    if a2x:
        require_programs("setfacl", "sshd")
        require(sys.stdin.isatty() and sys.stdout.isatty(), "A2X enrollment requires a private terminal")
        login, allowed = login_plan(args.user or invoking_user)
        if ctl("show", "-p", "ActiveState", "--value", "ssh.socket") == "active" and \
                ctl("show", "-p", "ActiveState", "--value", "ssh.service") == "inactive":
            ctl("start", "ssh.service")
        ssh_service()
        run("/usr/sbin/sshd", "-t")
    else:
        allowed = []
    directory(hosts)
    root = new_tree(tx, hosts / name)
    files = install_agent(args, root)
    if management.exists():
        directory(management)
    else:
        new_tree(tx, management, 0o700)
    if name != "default":
        directory(management / "instances", 0o700)
        new_tree(tx, base, 0o700)
    conf = new_tree(tx, base / "initial", 0o700)
    sockets = new_tree(tx, directory(Path("/run/agenux")) / name)
    control = directory(root / "control", 0o700)
    home = directory(root / "execution", 0o700)
    channel = directory(root / "tools")
    data = directory(root / "data")
    ctl_user = account(tx, name, "ctl", control)
    worker = account(tx, name, "exec", home)
    owned(home, worker)
    if args.executable or args.pi_entry:
        command = [str(p) for p in files[:2]] if args.agent == "pi" else [str(files[0])]
        try:
            version = as_owner(worker.pw_uid, *command, "--version").decode().strip()
        except RuntimeError as error:
            raise RuntimeError(f"Cannot run {args.agent} --version as {worker.pw_name}, check paths and permissions") from error
        prefix = r"codex-cli " if args.agent == "codex" else ""
        require(re.fullmatch(prefix + r"[0-9]+\.[0-9]+\.[0-9]+", version), "Agent version check failed")
    principal = str(uuid.uuid4())
    person = login if a2x else worker
    principals = [dict(uid=person.pw_uid, username=person.pw_name, id=principal)]
    mapping = control / "principals.json"
    atomic(mapping, encode(dict(legacyPrincipalId=principal, principals=principals)))
    owned(mapping, ctl_user, 0o600)
    owned(control, ctl_user)
    owned(channel, ctl_user, 0o711)
    env = ["HOME=" + str(home), "PATH=/usr/bin:/bin", "LANG=C.UTF-8", "TERM=xterm-256color"]
    native = dict(Type=args.agent, Executable=str(files[0]), DataRoot=str(data), Environment=env)
    if args.agent == "pi":
        native.update(PiEntry=str(files[1]), Bridge=str(files[2]))
        env.append("PI_CODING_AGENT_DIR=" + str(data / principal / ".pi-config"))
    else:
        env.append("CODEX_HOME=" + str(data / principal / ".codex"))
    profile = dict(principal=principal, uid=worker.pw_uid, gid=worker.pw_gid,
                   username=worker.pw_name, home=str(home), native=native)
    policy = conf / "policy.json"
    atomic(policy, encode(dict(version=1, controlUid=ctl_user.pw_uid, controlGid=ctl_user.pw_gid,
                               channelRoot=str(channel), profiles=[profile])))
    broker = binary.parent / "agenux-exec"
    pins = {str(p): digest(trusted(p).read_bytes()) for p in [binary, broker, policy, *files]}
    core = dict(Home=str(control), InstanceID=str(uuid.uuid4()), InstanceName=name,
                AgentType=args.agent, A2XSlotMode="exclusive")
    config = conf / "config.json"
    public = str(sockets / "public.sock")
    atomic(config, encode(dict(Version=2, Scope="production", Principals=principals, Pins=pins,
                               Core=core, Binary=str(binary), BrokerBinary=str(broker), Policy=str(policy),
                               BrokerSocket=str(sockets / "broker.sock"), PublicSocket=public,
                               Allowed=allowed, RuntimeOnly=not a2x)))
    subprocess.run([binary, "deployment", "preflight", "--config", config], check=True, stdout=subprocess.DEVNULL)
    systemd = run(binary, "deployment", "unit", "--config", config)
    systemd = systemd.replace(b"[Service]\n", f"[Service]\nRuntimeDirectory=agenux/{name}\nRuntimeDirectoryMode=0755\nRuntimeDirectoryPreserve=yes\n".encode())
    create(tx, units / unit, systemd, 0o644)
    create(tx, base / "production.json", run(binary, "deployment", "management-binding", "--config", config))
    if a2x:
        ctl("daemon-reload")
        subprocess.run([binary, "--instance", name, "mfa", "enroll"], check=True)
        require((control / "mfa.key").is_file(), "MFA enrollment canceled")
    atomic(conf / "admission.json", encode(dict(Version=1, Instance=name,
           ConfigSHA256=digest(config.read_bytes()), BinarySHA256=pins[str(binary)])))
    enable(tx, unit)
    routes = [(public, allowed[0])] if a2x else []
    wait_ready(lambda: verify(release, [unit], routes), unit)
    wait_ready(lambda: run(binary, "deployment-helper", "binding", name, core["InstanceID"]), unit)
    if a2x:
        directory(endpoints)
        create(tx, endpoints / (name + ".json"),
               encode(dict(version=2, instance=name, socket=public, serviceUid=0)), 0o644)
        expose_ssh(tx, name, config, allowed[0])
    print(name, "A2X handshake and discovery OK" if a2x else "runtime ready, SSH disabled")


def ssh_service():
    unit = "ssh.service"
    if ctl("show", "-p", "LoadState", "--value", unit) == "not-found":
        unit = "sshd.service"
    ctl("is-active", "--quiet", unit)
    return unit


def check_discovery(name, account):
    rows = json.loads(as_owner(account["UID"], binary, "discover"))["instances"]
    require(any(row["name"] == name and row["status"] == "running" for row in rows),
            f"Missing {name} in discovery")


def expose_ssh(tx, name, config, login):
    service = ssh_service()
    original = trusted(sshd).read_bytes()
    st = sshd.stat()
    require(st.st_gid == 0 and st.st_nlink == 1, "Unexpected sshd configuration ownership")
    mode = stat.S_IMODE(st.st_mode)
    label = unit_for(name)[:-8]
    effective = run("/usr/sbin/sshd", "-T").decode().splitlines()
    require(not any(line.split()[:2] == ["subsystem", label] for line in effective), "Subsystem already exists")
    updated = subprocess.run([binary, "deployment-helper", "ssh-config", config],
                             input=original, stdout=subprocess.PIPE, check=True).stdout
    tx.callback(ctl, "reload", service)
    if not discovery.exists() and not (units / disc_unit).exists():
        free_unit(disc_unit)
        directory(directory(directory(Path("/usr/local/var")) / "run") / "agenux-discovery")
        directory(discovery.parent)
        create(tx, units / disc_unit, f"""[Unit]
Description=Agenux SSH instance discovery
[Service]
ExecStart={binary} discovery-serve
Restart=on-failure
UMask=0077
[Install]
WantedBy=multi-user.target
""".encode(), 0o644)
        create(tx, discovery, f"Subsystem agenux-discover {binary} discover\n".encode(), 0o644)
        enable(tx, disc_unit)
    else:
        trusted(discovery)
        trusted(units / disc_unit)
    wait_ready(lambda: check_discovery(name, login), disc_unit)
    with tempfile.NamedTemporaryFile(dir=sshd.parent) as f:
        f.write(updated)
        f.flush()
        run("/usr/sbin/sshd", "-t", "-f", f.name)
        lines = run("/usr/sbin/sshd", "-T", "-f", f.name).decode().splitlines()
        for key in ("agenux-discover", label):
            require(any(row.split()[:3] == ["subsystem", key, str(binary)] for row in lines),
                    f"sshd does not include {key}, check sshd_config.d")
    require(sshd.read_bytes() == original, "SSH configuration changed")
    def restore():
        require(sshd.read_bytes() in (original, updated), "Independent SSH change, check sshd_config")
        atomic(sshd, original, mode)
    tx.callback(restore)
    atomic(sshd, updated, mode)
    ctl("reload", service)


def registered(name, binding):
    record = json.loads(trusted(binding).read_bytes())
    path = trusted(Path(record["Config"]))
    data = path.read_bytes()
    require(record["Version"] == 1 and record["Instance"] == name and record["ConfigSHA256"] == digest(data),
            "Invalid registration: " + name)
    config = json.loads(data)
    require(config["Core"]["InstanceName"] == name and config["Binary"] == str(binary),
            "Unexpected instance or release: " + name)
    admission = json.loads(trusted(path.parent / "admission.json").read_bytes())
    require(admission["Instance"] == name and admission["ConfigSHA256"] == digest(data)
            and admission["BinarySHA256"] == digest(binary.read_bytes()), "Invalid admission: " + name)
    run(binary, "deployment", "preflight", "--config", path)
    return config


def private_json(path):
    st = trusted(path).stat()
    require(stat.S_ISREG(st.st_mode) and stat.S_IMODE(st.st_mode) == 0o600 and st.st_nlink == 1
            and st.st_size <= 65536, f"Expected root-owned mode 0600 file: {path}")
    value = json.loads(path.read_bytes())
    require(isinstance(value, dict) and value, f"Expected JSON object: {path}")
    return value


def https_unit(name):
    return f"agenux-consumer@{name}.service"


# Probe authentication as the service account. Never put a secret in argv,
# diagnostics or an environment variable, and never follow redirects.
console_probe = r"""
import base64, http.client, json, socket, sys, urllib.parse
with open(sys.argv[1], "rb") as source:
    cfg = json.load(source)
if cfg.get("IntrospectionSocket"):
    conn = http.client.HTTPConnection("localhost", timeout=4)
    conn.sock = socket.socket(socket.AF_UNIX)
    conn.sock.settimeout(4)
    conn.sock.connect(cfg["IntrospectionSocket"])
    path = "/oauth/introspect"
else:
    url = urllib.parse.urlsplit(cfg["IntrospectionURL"])
    if url.scheme != "https" or url.username or url.query or url.fragment or not url.path.endswith("/oauth/introspect"):
        sys.exit(1)
    conn = http.client.HTTPSConnection(url.hostname, url.port, timeout=4)
    path = url.path
auth = ((cfg.get("Audience") or "agenux") + ":" + cfg["Secret"]).encode()
conn.request("POST", path, body="token=agenux-deployment-probe", headers={
    "Authorization": "Basic " + base64.b64encode(auth).decode(),
    "Content-Type": "application/x-www-form-urlencoded"})
response = conn.getresponse()
if response.status != 200 or json.loads(response.read(4096)).get("active") is not False:
    sys.exit(1)
"""


def check_console(name, uid):
    try:
        as_owner(uid, "/usr/bin/python3", "-I", "-S", "-c", console_probe,
                 hosts / ("https." + name) / "gateway.json")
    except RuntimeError as error:
        raise RuntimeError(f"Console introspection failed for {name}, verify endpoint, group, Audience and Secret") from error


def check_https(name, uid):
    service = (https_unit(name), uid, False)
    pid = consumer_ctl(service, "show", "-p", "MainPID", "--value")
    check_consumer(service, pid, release, False, name)


sandbox_test = ("/usr/bin/bwrap", "--unshare-all", "--die-with-parent", "--new-session",
                "--clearenv", "--cap-drop", "ALL", "--ro-bind", str(shared), "/worker",
                "--tmpfs", "/tmp", "--proc", "/proc", "--dev", "/dev", "--", "/worker", "version")


def check_sandbox(uid):
    try:
        as_owner(uid, *sandbox_test)
    except RuntimeError as error:
        raise RuntimeError("Worker sandbox failed. Check bubblewrap, user namespaces and AppArmor policy") from error


def enable_https(tx, args):
    name = checked_name(args.instance)
    require_programs("bwrap")
    records = registrations()
    require(name in records, "Create the instance first")
    config = registered(name, records[name])
    run(binary, "deployment-helper", "binding", name, config["Core"]["InstanceID"])
    unit = https_unit(name)
    free_unit(unit)
    gateway = private_json(args.gateway)
    require(len(gateway.get("Secret", "")) >= 32 and gateway.get("Origin", "").startswith("https://"),
            "Set Origin and the Console secret in gateway.json")
    require(re.fullmatch(r"127\.0\.0\.1:[0-9]{1,5}", gateway.get("Listen", "127.0.0.1:19462")),
            "Use a loopback listener behind your TLS proxy")
    require(1 <= args.replicas <= 64 and 1 <= args.max_concurrent <= 256, "Invalid pool size")
    sock = gateway.get("IntrospectionSocket")
    require(bool(sock) != bool(gateway.get("IntrospectionURL")), "Configure one Console introspection endpoint")
    if args.socket_group:
        require(re.fullmatch(r"[a-z_][a-z0-9_-]*", args.socket_group), "Expected a single group")
        group = grp.getgrnam(args.socket_group)
        require(group.gr_name not in ("sudo", "adm", "disk", "docker", "lxd", "incus-admin", "agenux-access")
                and not group.gr_name.startswith("agx-"), "Use a dedicated unprivileged socket group")
        require(sock and group.gr_gid and os.stat(sock).st_gid == group.gr_gid and
                stat.S_ISSOCK(os.stat(sock).st_mode), "Use the dedicated Console socket group")
    registration = records[name].parent / "https-consumer-v1.json"
    unused(registration)
    agent = config["Core"]["AgentType"]
    runtime = dict(Instance=name)
    if args.model is not None:
        require(args.model.strip() and not args.model.startswith("-") and not re.search(r"[\r\n]", args.model),
                "Invalid model")
        runtime["Model"] = args.model
    if agent == "pi":
        require(args.model, "Pi HTTPS requires --model PROVIDER_MODEL_ID")
        require(not args.auth_file, "--auth-file is for Codex only")
    else:
        require(agent == "codex", "Expected a Pi or Codex runtime")
    root = new_tree(tx, directory(hosts) / ("https." + name), 0o700)
    owner = account(tx, name, "https", root, args.socket_group)
    if agent == "codex":
        auth = root / "auth.json"
        atomic(auth, encode(private_json(args.auth_file or settings / "auth.json")))
        owned(auth, owner, 0o600)
        runtime.update(CodexAuthFile=str(auth))
    resource = root / "resource.json"
    atomic(resource, encode(dict(Runtime=runtime, Tags=args.tags, Replicas=args.replicas,
                                 MaxConcurrent=args.max_concurrent)))
    atomic(root / "gateway.json", encode(gateway))
    for path in (resource, root / "gateway.json"):
        owned(path, owner, 0o600)
    owned(root, owner)
    check_console(name, owner.pw_uid)
    check_sandbox(owner.pw_uid)
    create(tx, units / unit, f"""[Unit]
Description=Agenux HTTPS Consumer for {name}
After=network.target {unit_for(name)}
Wants={unit_for(name)}
[Service]
User={owner.pw_name}
WorkingDirectory={root}
ExecStartPre={" ".join(sandbox_test)}
ExecStart={shared} consumer start --config {resource}
Restart=on-failure
RestartSec=3
UMask=0077
NoNewPrivileges=yes
[Install]
WantedBy=multi-user.target
""".encode(), 0o644)
    enable(tx, unit)
    wait_ready(lambda: check_https(name, owner.pw_uid), unit)
    create(tx, registration, encode(dict(Version=1, InstanceID=config["Core"]["InstanceID"],
                                         Unit=unit, UID=owner.pw_uid, Config=str(resource))))
    print(unit, "worker, database, router and local HTTP checks OK")


def doctor(start):
    services, sockets, pools, logins = [], [], {}, []
    for name, binding in registrations().items():
        config = registered(name, binding)
        unit = unit_for(name)
        require(ctl("show", "-p", "FragmentPath", "--value", unit) == str(units / unit), "Unexpected unit")
        services.append(unit)
        if not config.get("RuntimeOnly"):
            sockets.append((config["PublicSocket"], config["Allowed"][0]))
            logins.append((name, config["Allowed"][0]))
        registration = binding.parent / "https-consumer-v1.json"
        if os.path.lexists(registration):
            record = private_json(registration)
            uid = record["UID"]
            resource = hosts / ("https." + name) / "resource.json"
            require(uid > 0 and record == dict(Version=1, InstanceID=config["Core"]["InstanceID"],
                    Unit=https_unit(name), UID=uid, Config=str(resource)), "Invalid Consumer registration: " + name)
            trusted(units / https_unit(name))
            pools[https_unit(name)] = uid
    if sockets:
        run("/usr/sbin/sshd", "-t")
        ssh_service()
        lines = [row.split() for row in run("/usr/sbin/sshd", "-T").decode().splitlines()]
        for (name, _), (path, _) in zip(logins, sockets):
            require(["subsystem", unit_for(name)[:-8], str(binary), "service-stdio", "--socket", path] in lines,
                    "Unexpected SSH subsystem: " + name)
        if (units / disc_unit).exists():
            require(["subsystem", "agenux-discover", str(binary), "discover"] in lines, "Missing SSH discovery")
            services.append(disc_unit)
    if start:
        ctl("daemon-reload")
        ctl("enable", "--now", *services)
        wait_ready(lambda: verify(release, services, sockets), "system instances")
        if pools:
            ctl("enable", "--now", *pools)
    def acceptance():
        verify(release, services, sockets)
        inventory = consumers(release)
        for unit, uid in pools.items():
            require((unit, uid, False) in inventory, "Missing Consumer or changed account: " + unit)
        for service, pid in inventory.items():
            unit, uid, user = service
            name = unit.split("@")[1][:-8] if not user and unit in pools else ""
            check_consumer(service, pid, release, False, name)
        return inventory
    inventory = wait_ready(acceptance, "system services") if start else acceptance()
    if disc_unit in services:
        for name, login in logins:
            check_discovery(name, login)
    for unit, uid, user in inventory:
        if not user and unit in pools:
            name = unit.split("@")[1][:-8]
            check_console(name, uid)
            check_sandbox(uid)
    for unit in services + [s[0] for s in inventory]:
        print(unit, "OK")


def arguments(argv):
    parser = argparse.ArgumentParser(prog="agenux", allow_abbrev=False)
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("init")
    commands.add_parser("doctor")
    service = commands.add_parser("service")
    service.add_argument("action", choices=["start"])
    service.add_argument("--all", action="store_true", required=True)
    instance = commands.add_parser("instance", allow_abbrev=False)
    instance.add_argument("action", choices=["create"])
    instance.add_argument("name")
    instance.add_argument("--agent", choices=["pi", "codex"], required=True)
    login = instance.add_mutually_exclusive_group()
    login.add_argument("--https-only", action="store_true")
    login.add_argument("--user")
    instance.add_argument("--executable", type=Path)
    instance.add_argument("--pi-entry", type=Path)
    https = commands.add_parser("https", allow_abbrev=False)
    https.add_argument("action", choices=["enable"])
    https.add_argument("--instance", required=True)
    https.add_argument("--gateway", type=Path, default=settings / "gateway.json")
    https.add_argument("--auth-file", type=Path)
    https.add_argument("--model")
    https.add_argument("--socket-group")
    https.add_argument("--replicas", type=int, default=1)
    https.add_argument("--max-concurrent", type=int, default=2)
    https.add_argument("--tags", default="coding,tools")
    return parser.parse_args(argv)


def deploy(args):
    require(os.geteuid() == 0 and sys.flags.isolated, "Isolated root process required")
    os.umask(0o077)
    lock_host(release.parent)
    require(trusted(binary) == shared.resolve(strict=True) == (release.parent / "current/bin/agenux").resolve(strict=True),
            "Use the active shared system installation")
    trusted(units)
    for name in programs:
        link = shared.parent / name
        require(Path(os.readlink(link)) == release.parent / "current/bin" / name
                and os.access(trusted(binary.parent / name), os.X_OK), f"Unexpected system program: {link}")
    require_programs("systemctl", "runuser", "ss", "useradd", "userdel")
    ctl("show", "-p", "Version", "--value")
    if args.command in ("service", "doctor"):
        require(management.exists(), "No system registration found. Run agenux instance create first")
        return doctor(args.command == "service")
    def interrupt(*args):
        raise InterruptedError("Deployment interrupted")
    for sig in (signal.SIGTERM, signal.SIGHUP):
        signal.signal(sig, interrupt)
    with contextlib.ExitStack() as tx:
        if args.command == "init":
            init_host(tx)
        else:
            tx.callback(ctl, "daemon-reload")
            if args.command == "instance":
                create_instance(tx, args)
            else:
                enable_https(tx, args)
        tx.pop_all()


if __name__ == "deployment":
    binary, invoking_user = Path(sys.argv[1]), sys.argv[2]
    release = binary.parent.parent
    try:
        deploy(arguments(sys.argv[3:]))
    except (Exception, KeyboardInterrupt) as error:
        sys.exit("Agenux deployment failed: " + str(error))

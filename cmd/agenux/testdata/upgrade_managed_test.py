"""Exercise the embedded transaction with fake systemd, SSH and production roots."""
from pathlib import Path
import json
import os
import sys
import tempfile
import unittest

code = compile(sys.stdin.read(), "upgrade_managed.py", "exec")


class Managed(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = root = Path(self.tmp.name).resolve()
        self.m = m = {"__name__": "fixture"}
        exec(code, m)
        m.update(management=root / "management", units=root / "units", sshd=root / "sshd",
                 discovery=root / "drop", trusted=lambda p: p, run=self.run_command,
                 ctl=self.ctl, verify=lambda *a: None, restart=self.restart,
                 consumers=lambda release: {}, consumer_ctl=self.consumer_ctl,
                 check_consumer=self.check_consumer)
        self.running = {}
        self.calls = []
        self.block = self.broken = None
        m["time"] = type("Clock", (), {"sleep": staticmethod(lambda delay: None)})
        self.restarts = []
        self.busy = self.fail = False
        self.old, self.new = root / "1.0.0", root / "1.0.1"
        (root / "current").symlink_to(self.old)
        for d in (self.old, self.new):
            (d / "bin").mkdir(parents=True)
            for binary in m["programs"]:
                (d / "bin" / binary).write_text(binary + d.name)
        m["units"].mkdir()
        self.bindings = []
        self.ssh = ""
        for name in ("default", "other"):
            directory = m["management"] if name == "default" else m["management"] / "instances" / name
            directory.mkdir(parents=True)
            binary = str(self.old / "bin/agenux")
            broker = str(self.old / "bin/agenux-exec")
            config = dict(Binary=binary, BrokerBinary=broker, Scope="production",
                          Pins={f: m["digest"](Path(f).read_bytes()) for f in (binary, broker)},
                          Core=dict(InstanceName=name, A2XSlotMode="exclusive", A2XMaxSlots=7),
                          Allowed=[dict(Name="demo", UID=123)], PublicSocket="/run/" + name)
            src = directory / "config.json"
            src.write_bytes(m["encode"](config))
            binding = directory / "production.json"
            binding.write_bytes(self.binding(src))
            self.bindings.append(binding)
            (directory / "admission.json").write_bytes(m["encode"](dict(Instance=name,
                ConfigSHA256=m["digest"](src.read_bytes()), BinarySHA256=config["Pins"][binary])))
            label = "agenux" if name == "default" else "agenux-" + name
            (m["units"] / (label + ".service")).write_text(binary + " supervise --config " + str(src))
            self.ssh += f"Subsystem {label} {binary} service-stdio --socket /run/{name}\n"
        m["sshd"].write_text(self.ssh)
        (m["units"] / "agenux-discovery.service").write_text(binary)
        m["discovery"].write_text(binary + " discover")
        self.backup = root / "backup"
        self.backup.mkdir()
        # Fixture files belong to the test runner, never require root.
        real = Path.stat
        from unittest.mock import patch
        def metadata(p, *args, **kw):
            st = real(p, *args, **kw)
            return os.stat_result((*st[:5], 0, *st[6:]))
        mock = patch.object(Path, "stat", metadata)
        mock.start()
        self.addCleanup(mock.stop)

    def binding(self, src):
        return self.m["encode"](dict(Version=1, Config=str(src),
            Instance=json.loads(src.read_bytes())["Core"]["InstanceName"],
            ConfigSHA256=self.m["digest"](src.read_bytes())))

    def run_command(self, *args):
        if args[0] == "ss":
            return b"local /run/other peer" if self.busy else b""
        if args[0] == "/usr/sbin/sshd":
            return b""
        if args[2] == "preflight":
            return self.m["encode"](dict(instance=json.loads(args[-1].read_bytes())["Core"]["InstanceName"],
                                         servicesChanged=False))
        return self.binding(args[-1])

    def ctl(self, *args):
        return str(self.m["units"] / args[-1])

    def restart(self, release, *args):
        self.restarts.append(release)
        if self.fail and release == self.new:
            raise RuntimeError("startup failed")

    def upgrade(self):
        plan = self.m["plan"](self.old, self.new)
        self.m["apply"](self.old, self.new, *plan, self.backup)

    def pool(self):
        self.worker = ("private.service", 4242, False)
        self.router = ("router.service", 1234, True)
        self.running = {self.worker: "101", self.router: "102"}
        self.pid = 102
        self.m["consumers"] = lambda release: dict(self.running)

    def consumer_ctl(self, service, *args):
        release = (self.root / "current").resolve()
        if args[0] == "show":
            return self.running[service]
        self.calls.append((args[0], service, release))
        if args[0] == "stop":
            self.running.pop(service, None)
        else:
            self.pid += 1
            self.running[service] = str(self.pid)

    def check_consumer(self, service, pid, release, idle):
        self.assertEqual(self.running[service], pid)
        self.assertEqual((self.root / "current").resolve(), release)
        if idle and service == self.block:
            raise RuntimeError("pending task")
        if release == self.new and service == self.broken:
            return "changed"
        return service[0]

    def test_unified(self):
        self.pool()
        self.upgrade()
        self.assertEqual(self.calls, [("stop", self.router, self.old), ("stop", self.worker, self.old),
                                      ("start", self.worker, self.new), ("start", self.router, self.new)])
        self.assertEqual(len(json.loads((self.backup / "manifest.json").read_bytes())["consumers"]), 2)

    def test_consumer_failure_restores_a2x_and_consumers(self):
        self.pool()
        self.broken = self.router
        with self.assertRaisesRegex(RuntimeError, "configuration or state changed"):
            self.upgrade()
        self.assertEqual(self.restarts, [self.new, self.old])
        self.assertEqual(self.calls[-2:], [("start", self.worker, self.old), ("start", self.router, self.old)])
        self.assertEqual(self.m["sshd"].read_text(), self.ssh)
        self.assertEqual((self.root / "current").resolve(), self.old)

    def test_a2x_failure_restores_consumers(self):
        self.pool()
        self.fail = True
        with self.assertRaisesRegex(RuntimeError, "startup failed"):
            self.upgrade()
        self.assertEqual(self.calls[-2:], [("start", self.worker, self.old), ("start", self.router, self.old)])

    def test_busy_consumer(self):
        self.pool()
        self.block = self.worker
        with self.assertRaisesRegex(RuntimeError, "pending task"):
            self.upgrade()
        self.assertEqual(self.calls, [])
        self.assertEqual(self.restarts, [])

    def test_manager_scope(self):
        unit = self.m["consumer_unit"]
        self.assertEqual(unit("/system.slice/other.service", 123), ("other.service", 123, False))
        self.assertEqual(unit("/user.slice/user@123.service/app.slice/web.service", 123),
                         ("web.service", 123, True))
        for path, uid in [("/user@999.service/web.service", 123), ("/bad.scope", 123),
                          ("/--now.service", 123), ("/web.service", 0)]:
            with self.assertRaises(RuntimeError):
                unit(path, uid)

    def test_download_proxy(self):
        from unittest.mock import patch
        proxy = "http://127.0.0.1:7890"
        calls = []
        def download(*args, env):
            self.assertEqual(args[:2], ("/usr/bin/curl", "-q"))
            self.assertEqual(env["https_proxy"], proxy)
            self.assertNotIn("https_proxy", os.environ)
            calls.append(args[-1].split("/")[-1])
            if len(calls) == 1:
                args[-2].write_text("0" * 64 + "  agenux_1.0.1_linux_amd64.tar.gz\n")
            else:
                args[-2].write_bytes(b"invalid")
        self.m["run"] = download
        with patch.dict(os.environ, https_proxy=proxy):
            with self.assertRaisesRegex(RuntimeError, "checksum mismatch"):
                self.m["stage_release"](self.root, "1.0.1", "amd64")
            self.assertNotIn("https_proxy", os.environ)
        self.assertEqual(calls, ["SHA256SUMS", "agenux_1.0.1_linux_amd64.tar.gz"])

    def runtime_only(self, binding):
        src = Path(json.loads(binding.read_bytes())["Config"])
        cfg = json.loads(src.read_bytes())
        cfg.update(RuntimeOnly=True, Allowed=[])
        src.write_bytes(self.m["encode"](cfg))
        binding.write_bytes(self.binding(src))
        admission = src.parent / "admission.json"
        meta = json.loads(admission.read_bytes())
        meta["ConfigSHA256"] = self.m["digest"](src.read_bytes())
        admission.write_bytes(self.m["encode"](meta))

    def test_pi_bridge_rebind_preserves_source_policy(self):
        for release in (self.old, self.new):
            bridge = release / "libexec/agenux/bridge.ts"
            bridge.parent.mkdir(parents=True)
            bridge.write_text(release.name)
        prior = self.old / "libexec/agenux/bridge.ts"
        policy = self.root / "policy.json"
        policy.write_text(json.dumps({"profiles": [{"native": {"Bridge": str(prior)}}]}))
        original = policy.read_bytes()
        binding = self.bindings[0]
        src = Path(json.loads(binding.read_bytes())["Config"])
        config = json.loads(src.read_bytes())
        config["Core"]["AgentType"] = "pi"
        config["Policy"] = str(policy)
        for path in (policy, prior):
            config["Pins"][str(path)] = self.m["digest"](path.read_bytes())
        src.write_bytes(self.m["encode"](config))
        self.runtime_only(binding)
        self.upgrade()
        active = json.loads(Path(json.loads(binding.read_bytes())["Config"]).read_bytes())
        updated = Path(active["Policy"])
        self.assertNotEqual(policy, updated)
        self.assertEqual(policy.read_bytes(), original)
        self.assertEqual(active["Pins"][str(updated)], self.m["digest"](updated.read_bytes()))
        self.assertIn(str(bridge), updated.read_text())
        self.assertNotIn(str(prior), active["Pins"])

    def test_https_only_without_openssh(self):
        for binding in self.bindings:
            self.runtime_only(binding)
        self.m["sshd"].unlink()
        self.m["discovery"].unlink()
        (self.m["units"] / "agenux-discovery.service").unlink()
        def no_ssh(*args):
            self.assertNotIn(args[0], ("ss", "/usr/sbin/sshd"))
            return self.run_command(*args)
        self.m["run"] = no_ssh
        self.pool()
        self.upgrade()
        self.assertEqual(self.restarts, [self.new])
        self.assertFalse(self.m["sshd"].exists())
        self.assertEqual(len(self.running), 2)

    def test_mixed_registration(self):
        self.runtime_only(self.bindings[0])
        self.m["sshd"].write_text(self.ssh.splitlines()[1] + "\\n")
        before, after, services, sockets = self.m["plan"](self.old, self.new)
        self.assertEqual(len(sockets), 1)
        self.assertEqual(sockets[0][0], "/run/other")
        self.assertEqual(len(services), 3)
        self.assertNotIn(b"Subsystem agenux ", after[self.m["sshd"]])

    def test_success(self):
        self.upgrade()
        self.assertEqual((self.root / "current").resolve(), self.new)
        for b in self.bindings:
            dest = Path(json.loads(b.read_bytes())["Config"])
            self.assertEqual(b.read_bytes(), self.binding(dest))
            cfg = json.loads(dest.read_bytes())
            self.assertEqual(cfg["Core"]["A2XMaxSlots"], 7)
            self.assertEqual(cfg["Binary"], str(self.new / "bin/agenux"))
            self.assertEqual(cfg["Pins"][cfg["Binary"]], self.m["digest"](Path(cfg["Binary"]).read_bytes()))
        self.assertNotIn(str(self.old), self.m["sshd"].read_text())

    def test_rollback(self):
        self.fail = True
        with self.assertRaisesRegex(RuntimeError, "startup failed"):
            self.upgrade()
        self.assertEqual(self.restarts, [self.new, self.old])
        self.assertEqual((self.root / "current").resolve(), self.old)
        self.assertEqual(self.m["sshd"].read_text(), self.ssh)
        for b in self.bindings:
            self.assertEqual(b.read_bytes(), self.binding(b.parent / "config.json"))

    def test_busy(self):
        self.busy = True
        with self.assertRaisesRegex(RuntimeError, "Active A2X"):
            self.upgrade()
        self.assertEqual(self.restarts, [])
        self.assertEqual(self.m["sshd"].read_text(), self.ssh)

    def test_tampered(self):
        (self.old / "bin/agenux-exec").write_text("changed")
        with self.assertRaisesRegex(RuntimeError, "pin mismatch"):
            self.upgrade()
        self.assertEqual(self.restarts, [])


unittest.main()

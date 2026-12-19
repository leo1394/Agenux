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
                 ctl=self.ctl, verify=lambda *a: None, restart=self.restart)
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

"""Run against the embedded deployment code with no host changes or root privileges."""
import contextlib
import json
import os
from pathlib import Path
import sys
import tempfile
import unittest
from types import SimpleNamespace

code = compile(sys.stdin.read(), "deploy.py", "exec")


class Deployment(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        root = Path(self.tmp.name).resolve()
        self.m = m = {"__name__": "fixture"}
        exec(code, m)
        m.update(settings=root / "settings", hosts=root / "hosts", units=root / "units",
                 trusted=lambda p: p, binary=root / "agenux", release=root,
                 require_programs=lambda *args: None)
        m["units"].mkdir()
        self.tx = contextlib.ExitStack()
        self.addCleanup(self.tx.close)

    def test_init_preserves_operator_config(self):
        self.m["init_host"](self.tx)
        gateway = self.m["settings"] / "gateway.json"
        self.assertEqual(gateway.stat().st_mode & 0o777, 0o600)
        self.assertFalse(json.loads(gateway.read_text())["Secret"])
        gateway.write_text("operator")
        self.m["init_host"](self.tx)
        self.assertEqual(gateway.read_text(), "operator")

    def test_reserved_names_and_collisions(self):
        for name in ("discover", "discovery", "go-accept-other", "../other", "a\n", "a" * 33):
            with self.assertRaises(RuntimeError):
                self.m["checked_name"](name)
        path = self.m["units"] / "agenux.service"
        path.symlink_to("missing")
        with self.assertRaises(RuntimeError):
            self.m["free_unit"](path.name)
        self.assertTrue(path.is_symlink())

    def test_ssh_and_runtime_flags(self):
        parse = self.m["arguments"]
        argv = ["instance", "create", "solo", "--agent", "codex"]
        self.assertFalse(parse(argv).https_only)
        self.assertTrue(parse(argv + ["--https-only"]).https_only)
        for extra in (["--user", "login", "--https-only"], ["--https"]):
            with self.assertRaises(SystemExit):
                parse(argv + extra)

    def test_consumer_rollback_and_isolation(self):
        m = self.m
        account = SimpleNamespace(pw_uid=os.getuid(), pw_gid=os.getgid(), pw_name="test")
        m.update(account=lambda *a: account, free_unit=lambda *a: None, owned=lambda *a: None,
                 registrations=lambda: {"app": m["units"] / "production.json"}, run=lambda *a: b"",
                 registered=lambda *a: dict(Core=dict(AgentType="codex", InstanceID="id")),
                 private_json=lambda p: dict(Origin="https://example.org", Secret="x"*32,
                                            IntrospectionSocket="/run/console.sock"),
                 check_console=lambda *a: None, check_sandbox=lambda uid: None)
        args = m["arguments"](["https", "enable", "--instance", "app", "--replicas", "2"])
        codex = m["registered"]
        m["registered"] = lambda *args: dict(Core=dict(AgentType="pi", InstanceID="id"))
        with self.assertRaisesRegex(RuntimeError, "requires --model"):
            m["enable_https"](self.tx, args)
        self.assertFalse(m["hosts"].exists())
        m["registered"] = codex
        root = m["hosts"] / "https.app"
        unit = m["units"] / m["https_unit"]("app")

        def fail(*args):
            self.assertIn("User=test", unit.read_text())
            self.assertIn("/usr/local/bin/agenux consumer start --config", unit.read_text())
            self.assertNotIn("x"*32, unit.read_text())
            self.assertEqual((root / "gateway.json").stat().st_mode & 0o777, 0o600)
            resource = json.loads((root / "resource.json").read_text())
            self.assertEqual(resource["Runtime"], dict(Instance="app", CodexAuthFile=str(root / "auth.json")))
            self.assertEqual(resource["Replicas"], 2)
            raise RuntimeError("injected")

        m["enable"] = fail
        with self.assertRaisesRegex(RuntimeError, "injected"), contextlib.ExitStack() as tx:
            m["enable_https"](tx, args)
        self.assertFalse(unit.exists())
        self.assertFalse(root.exists())


unittest.main()

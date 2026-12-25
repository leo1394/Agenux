import json
import os
import plistlib
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

m = {"__name__": "mac_upgrade"}
exec(compile(sys.stdin.read(), "upgrade_mac.py", "exec"), m)


class Transaction(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.base = Path(tmp.name)
        self.old = self.base / "Releases/1.0.5"
        self.new = self.base / "Releases/1.0.6"
        self.labels = ["dev.agenux.subsystem", "dev.agenux.subsystem.second", "dev.agenux.discovery"]
        self.programs = dict.fromkeys(self.labels, self.old / "bin/agenux")
        self.active = {self.labels[0]: 100, self.labels[2]: 200}
        self.live = set(self.active)
        self.paths = []
        self.settings = patch.dict(m, base=self.base, units=self.base, management=self.base / "mg",
                                   ssh=self.base / "sshd", trusted=lambda p: p, read=Path.read_bytes,
                                   put=lambda p, data, *args: p.write_bytes(data))
        self.settings.start()
        self.addCleanup(self.settings.stop)
        for label in self.labels:
            unit = m["unit"](label)
            unit.write_bytes(plistlib.dumps(dict(Label=label, ProgramArguments=[str(self.programs[label])])))
            self.paths.append(unit)

    def test_inventory(self):
        self.assertEqual(m["inventory"](self.new), self.programs)
        with self.assertRaises(RuntimeError):
            m["inventory"](self.base / "Releases/1.0.4")
        with self.assertRaises(RuntimeError):
            m["registrations"](self.programs)
        for name in ("default", "second"):
            path = m["binding"](name)
            path.parent.mkdir(parents=True)
            path.touch()
        m["registrations"](self.programs)
        m["unit"]("dev.agenux.subsystem.default").write_bytes(b"")
        with self.assertRaises(RuntimeError):
            m["inventory"](self.new)

    def test_runner_replay_upgrade(self):
        for label in self.labels:
            number = "1.0.9-replay.60907e9f" if label == self.labels[0] else "1.0.9"
            exe = self.base / "Releases" / number / "bin/agenux"
            self.programs[label] = exe
            m["unit"](label).write_bytes(plistlib.dumps(dict(Label=label, ProgramArguments=[str(exe)])))
        target = self.base / "Releases/1.0.11"
        self.assertEqual(m["inventory"](target), self.programs)
        with self.assertRaisesRegex(RuntimeError, "downgrade"):
            m["inventory"](self.base / "Releases/1.0.8")
        with self.assertRaisesRegex(RuntimeError, "Invalid release version"):
            m["main"]("check", "1.0.11-replay.60907e9f")
        with patch.dict(m, health=lambda programs: self.active), patch.object(sys, "platform", "darwin"):
            with patch.dict(m, idle=lambda programs, active: m["require"](False, "Active A2X connection")):
                with self.assertRaisesRegex(RuntimeError, "Active A2X connection"):
                    m["main"]("check", "1.0.11")
            with patch.dict(m, idle=lambda programs, active: None), self.assertRaises(SystemExit) as result:
                m["main"]("check", "1.0.11")
            self.assertEqual(result.exception.code, 3)

    def test_replay_with_stable_ssh_route(self):
        label = self.labels[0]
        target = self.base / "Releases/1.0.11"
        replay = self.base / "Releases/1.0.9-replay.60907e9f/bin/agenux"
        stable = self.base / "Releases/1.0.9/bin/agenux"
        programs = {label: replay, self.labels[1]: stable}
        ssh = m["ssh"]
        route = f"Subsystem agenux {stable} service-stdio --socket {self.base}/Run/default/public.sock\n"
        other = f"Subsystem agenux-second {stable} service-stdio --socket {self.base}/Run/second/public.sock\n"
        ssh.write_text(route + other)
        edits = {}
        with patch.dict(m, run=lambda *args: None):
            m["routes"](programs, target, edits, self.base)
            self.assertEqual(edits[ssh].decode(), (route + other).replace(str(stable), str(target / "bin/agenux")))
            for unexpected in ("1.0.8", "1.0.9-replay.12345678"):
                ssh.write_text(route.replace("1.0.9", unexpected) + other)
                with self.assertRaisesRegex(RuntimeError, "Unexpected SSH route"):
                    m["routes"](programs, target, {}, self.base)

    def test_invalid_installed_release(self):
        label = self.labels[0]
        for number in ("1.0.9-replay.bad", "1.0.9-custom.60907e9f", "1.0.9-replay.60907e9f.extra"):
            exe = self.base / "Releases" / number / "bin/agenux"
            m["unit"](label).write_bytes(plistlib.dumps(dict(Label=label, ProgramArguments=[str(exe)])))
            with self.assertRaisesRegex(RuntimeError, "Invalid installed release.*" + label) as result:
                m["inventory"](self.new)
            self.assertIn(number, str(result.exception))

    def test_noop(self):
        with patch.dict(m, health=lambda programs: self.active), patch.object(sys, "platform", "darwin"):
            m["main"]("check", "1.0.5")

    def test_bottle(self):
        data = b"verified"
        release = dict(tag_name="v1.0.6", draft=False, prerelease=False, assets=[
            dict(name="agenux-1.0.6.arm64_tahoe.bottle.tar.gz", state="uploaded", digest="sha256:" + m["sha"](data))])
        with patch.dict(m, run=lambda *args: json.dumps(release)), patch.object(os, "uname") as host:
            host.return_value.machine = "arm64"
            m["authenticate"](data, "1.0.6")
            with self.assertRaises(RuntimeError):
                m["authenticate"](b"modified", "1.0.6")
            release["prerelease"] = True
            with self.assertRaises(RuntimeError):
                m["authenticate"](data, "1.0.6")

    def test_busy(self):
        path = self.base / "Run/default/public.sock"
        listing = f"addr stream 0 0 abcd 0 0 0 {path}\naddr stream 0 0 0 abcd 0 0 {path}\n"
        with patch.dict(m, run=lambda *args: listing.encode()), self.assertRaisesRegex(RuntimeError, "socket"):
            m["idle"](self.programs, self.active)

    def test_report_upgrade(self):
        previous = self.old / "bin/agenux"
        target = self.new / "bin/agenux"
        task = dict(name="opencode-report", executable=str(previous), args=["acp-task", "--executable", "/opencode"])
        policy = dict(profiles=[dict(tasks=[task])])
        updated = m["migrate_report"](json.dumps(policy).encode(), previous, target)
        self.assertEqual(json.loads(updated)["profiles"][0]["tasks"][0], dict(task, executable=str(target)))
        task["name"] = "other"
        with self.assertRaisesRegex(RuntimeError, "Unexpected fixed task"):
            m["migrate_report"](json.dumps(policy).encode(), previous, target)

    def test_deployment_failure_detail(self):
        with patch.object(m["subprocess"], "run") as run:
            run.return_value.returncode = 1
            run.return_value.stderr = b"missing production runtime pin\nignored"
            with self.assertRaisesRegex(RuntimeError, "deployment preflight exited 1: missing production runtime pin$"):
                m["run"]("/agenux", "deployment", "preflight", "--config", "/config.json")

    def test_stage(self):
        def file(path, data):
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(data)
            return str(path)
        paths = {}
        for root in (self.old, self.new):
            for f in ("bin/agenux", "bin/agenux-exec", "libexec/agenux/bridge.ts"):
                file(root / f, root.name.encode())
        directory = self.base / "Deployment/old"
        bridge = "libexec/agenux/bridge.ts"
        paths["Binary"] = str(self.old / "bin/agenux")
        paths["BrokerBinary"] = str(self.old / "bin/agenux-exec")
        paths["Policy"] = file(directory / "policy.json", json.dumps(dict(bridge=str(self.old / bridge), uid=42)).encode())
        pins = {p: m["sha"](Path(p).read_bytes()) for p in [*paths.values(), str(self.old / bridge)]}
        cfg = dict(**paths, Scope="production", Pins=pins, Core=dict(InstanceName="default", Home="/state"),
                   Allowed=[dict(Name="test")], PublicSocket=str(self.base / "Run/default/public.sock"))
        raw = json.dumps(cfg).encode()
        source = file(directory / "config.json", raw)
        record = dict(Instance="default", Config=source, ConfigSHA256=m["sha"](raw), Version=1)
        file(m["binding"]("default"), json.dumps(record).encode())
        file(directory / "admission.json", json.dumps(dict(**record, BinarySHA256=pins[paths["Binary"]])).encode())
        def render(binary, path):
            return plistlib.dumps(dict(ProgramArguments=[str(binary), "supervise", "--config", str(path)],
                                        StandardErrorPath=str(Path(path).parent / "supervisor.log")))
        label = self.labels[0]
        file(m["unit"](label), render(paths["Binary"], source))
        def deploy(binary, _, action, flag, path):
            if action == "preflight":
                return b'{"instance":"default","servicesChanged":false}'
            if action == "unit":
                return render(binary, path)
            return str(path).encode()
        edits = {}
        with patch.object(m["subprocess"], "run") as command:
            command.return_value.returncode = 1
            command.return_value.stderr = b"missing production runtime pin"
            with self.assertRaisesRegex(RuntimeError, "default: deployment preflight exited 1: missing production runtime pin"):
                m["stage"](label, self.programs[label], self.new, edits, {})
            self.assertFalse(edits)
        with patch.dict(m, run=deploy):
            m["stage"](label, self.programs[label], self.new, edits, {})
            updated = json.loads(Path(edits[m["binding"]("default")].decode()).read_bytes())
            for key in ("Core", "Allowed", "PublicSocket"):
                self.assertEqual(updated[key], cfg[key])
            self.assertEqual(json.loads(Path(updated["Policy"]).read_bytes()), dict(uid=42, bridge=str(self.new / bridge)))
            self.assertEqual(Path(source).read_bytes(), raw)
            Path(paths["Policy"]).write_bytes(b"tampered")
            with self.assertRaises(RuntimeError):
                m["stage"](label, self.programs[label], self.new, {}, {})

    def test_switch_and_rollback(self):
        for failure in ("stop", "write", "start", "verify", None):
            with self.subTest(failure=failure):
                failed = []
                def fault(step):
                    if step == failure and not failed:
                        failed.append(step)
                        raise RuntimeError(step)
                def service(label, on):
                    self.assertIn(label, self.active)
                    (self.live.add if on else self.live.discard)(label)
                    fault("start" if on else "stop")
                def probe(programs, active, _):
                    self.assertEqual(self.live, set(active))
                    if programs != self.programs:
                        fault("verify")
                    return active
                def put(path, data, *args):
                    path.write_bytes(data)
                    if data == b"new":
                        fault("write")
                original = {p: p.read_bytes() for p in self.paths}
                edits = dict.fromkeys(self.paths, b"new")
                with patch.dict(m, service=service, probe=probe, idle=lambda *args: None, run=lambda *args: None,
                                put=put, health=lambda p: self.active), patch("signal.signal"), patch("time.sleep"):
                    args = (self.base, self.programs, self.active, self.new, {}, original, edits)
                    if failure:
                        with self.assertRaisesRegex(RuntimeError, failure):
                            m["switch"](*args)
                    else:
                        m["switch"](*args)
                self.assertEqual(self.live, set(self.active))
                self.assertEqual({p: p.read_bytes() for p in self.paths}, original if failure else edits)


unittest.main()

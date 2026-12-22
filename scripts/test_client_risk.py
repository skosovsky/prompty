"""Offline tests for the release owner's bounded Ollama risk decision."""
import contextlib
from datetime import date
import hashlib
import io
import json
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import check


class ClientRiskTest(unittest.TestCase):
    def setUp(self):
        # Arrange a synthetic scanner transcript, never a production override.
        self.day = date(2026, 12, 20)
        self.report = "".join(f"Vulnerability #{i}: {key}\n" for i, key in
                              enumerate(check.CLIENT_RISKS, 1))
        self.scope = Path(check.__file__).resolve().parents[1] / "adapter/ollama"
        self.db = "https://vuln.go.dev"
        digest = hashlib.sha256(self.report.encode()).hexdigest()
        self.patch("CLIENT_REPORT", digest)
        self.profile = self.patch("client_profile", return_value=check.CLIENT_PROFILE)

    def patch(self, *args, **kwargs):
        change = patch.object(check, *args, **kwargs)
        self.addCleanup(change.stop)
        return change.start()

    def decision(self, text=None, code=3, error="", day=None, db=None, directory=None):
        result = subprocess.CompletedProcess(["govulncheck"], code,
                                             self.report if text is None else text, error)
        return check.client_decision(result, db or self.db, directory or self.scope, day or self.day)

    def test_exact_report(self):
        with contextlib.redirect_stdout(io.StringIO()) as log:
            accepted = self.decision()
        self.assertTrue(accepted)
        self.assertEqual(8, len(check.CLIENT_RISKS))
        for key, reason in check.CLIENT_RISKS.items():
            self.assertTrue(reason.strip())
            self.assertIn(key, log.getvalue())
            self.assertIn(reason, log.getvalue())
        self.assertIn("2027-01-19", log.getvalue())

    def test_changed_conditions(self):
        for case in [
            dict(day=date(2026, 12, 19)), dict(day=date(2027, 1, 19)),
            dict(day=date(2027, 1, 20)), dict(directory=self.scope.parent),
            dict(directory=Path("/other/adapter/ollama")), dict(db="file:///db"),
            dict(code=1), dict(code=2), dict(code=-1), dict(error="unknown"),
            dict(text=""), dict(text=self.report[:-1]), dict(text=self.report * 2),
            dict(text=self.report + "Vulnerability #9: GO-2099-9999\n"),
            dict(text=self.report.replace("GO-2025-4251", "GO-2099-9999")),
            dict(text=self.report + "server"), dict(text=self.report + "new DB"),
        ]:
            with self.subTest(case=case):
                self.assertFalse(self.decision(**case))

    def test_changed_graph(self):
        self.profile.return_value = "different"
        self.assertFalse(self.decision())

    def test_no_global_permission(self):
        with patch.object(check, "CLIENT_RISKS", {}):
            self.assertFalse(self.decision())

    def test_expiry_at_end_of_matrix(self):
        with patch.object(check, "vuln", return_value=True):
            with patch.object(check, "utc_day", return_value=date(2027, 1, 19)):
                self.assertNotEqual(0, check.main("vuln", ["."]))


class ClientProfileTest(unittest.TestCase):
    def test_build_inputs(self):
        # Arrange a small graph with a local core and an official SDK.
        with tempfile.TemporaryDirectory() as tmp:
            src = Path(tmp) / "client.go"
            src.write_text("package client")
            sdk = {"Path": "github.com/ollama/ollama", "Version": "v0.40.25", "Sum": "sdk-sum"}
            core = {"Path": "github.com/skosovsky/prompty", "Version": "v0.17.3",
                    "Replace": {"Path": "../.."}}
            graph = [{"ImportPath": sdk["Path"] + "/api", "Dir": tmp, "Module": sdk,
                      "GoFiles": ["client.go"]},
                     {"ImportPath": core["Path"], "Module": core}]

            def fingerprint(platform="darwin"):
                packages = "\n".join(map(json.dumps, graph))
                with patch.object(check, "run", side_effect=[platform, packages]):
                    return check.client_profile()

            # Act and assert. Only the agreed core transition preserves scope.
            profile = fingerprint()
            del core["Replace"]
            for rejected in ("v0.18.0", "v0.18.2"):
                core.update(Version=rejected, Sum="core-archive")
                with self.assertRaisesRegex(ValueError, "unreviewed core version"):
                    fingerprint()
            core.update(Version="v0.18.1", Sum="core-archive")
            self.assertEqual(profile, fingerprint())
            self.assertNotEqual(profile, fingerprint("linux"))
            src.write_text("package changed")
            self.assertNotEqual(profile, fingerprint())
            src.write_text("package client")
            sdk["Version"] = "v0.40.26"
            self.assertNotEqual(profile, fingerprint())
            sdk["Version"] = "v0.40.25"
            sdk["Replace"] = {"Path": "../copy"}
            with self.assertRaises(ValueError):
                fingerprint()
            del sdk["Replace"]
            graph.append({"ImportPath": sdk["Path"] + "/server", "Module": sdk})
            self.assertNotEqual(profile, fingerprint())


class ScannerOutputTest(unittest.TestCase):
    def test_clean_exit_requires_clean_output(self):
        # Arrange.
        header = ("Go: go1.27.5\nScanner: govulncheck@v1.11.0\nDB: https://vuln.go.dev\n"
                  "DB updated: 2026-12-16 21:59:06 +0000 UTC\n\n")
        clean = "No vulnerabilities found.\n"
        empty = header.split("DB updated:")[0] + "DB updated:\n\n"
        for client in (False, True):
            for meta, output, stderr in [(header, clean + "EXTRA WARNING\n", ""),
                                         (header, clean, "warning"), (header, "", ""),
                                         (empty, clean, ""), (header, clean, "")]:
                with self.subTest(client=client, output=output, stderr=stderr, meta=meta):
                    directory = Path.cwd() if client else Path.cwd() / "adapter/ollama"

                    def scanner(args, **kwargs):
                        version = "-version" in args
                        prefix = meta if version or "-show" in args else ""
                        return subprocess.CompletedProcess(args, 0, prefix + ("" if version else output), stderr)

                    # Act and assert.
                    with patch.object(check, "CLIENT_DIR", directory), patch.object(
                            check.subprocess, "run", side_effect=scanner):
                        with contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
                            status = check.main("vuln", ["."])
                    self.assertEqual(status == 0, meta == header and output == clean and not stderr)

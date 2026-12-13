"""Run: python3 -B -m unittest discover -s deploy/compose -p 'test_*.py'."""

import argparse
import base64
import contextlib
import importlib.util
import io
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import tarfile
import unittest
from unittest.mock import patch


HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("configure_logging_readonly", HERE / "configure-logging-readonly.py")
helper = importlib.util.module_from_spec(spec)
spec.loader.exec_module(helper)


class ProvisioningTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.directory = Path(self.temporary.name)
        self.args = argparse.Namespace(kubeconfig="admin.yaml", context="admin", cluster_id=1,
                                      namespace="logs", service="loki", port=3100, api_server=None)
        self.applied = []
        self.observer_requests = []
        self.objects = {}
        self.fail_ready = False
        self.token = "dedicated-observer-token"

    def kubectl(self, config, context, args, document=None):
        if args[:2] == ["config", "view"]:
            return json.dumps({"clusters": [{"cluster": {
                "server": "https://kubernetes.example:6443",
                "certificate-authority-data": base64.b64encode(b"test CA").decode(),
            }}], "users": [{"user": {"client-key-data": "DO-NOT-COPY-ADMIN-KEY"}}]})
        if document:
            self.applied.append(document)
            self.objects[document["kind"]] = document
            return "applied"
        if "--ignore-not-found=true" in args:
            kind = args[args.index("get") + 1]
            return json.dumps(self.objects[kind]) if kind in self.objects else ""
        if "secret" in args:
            return json.dumps({"data": {"token": base64.b64encode(self.token.encode()).decode()}})
        if "service" in args:
            return json.dumps({"spec": {"ports": [{"port": 3100}]}})
        if config != "admin.yaml":
            self.observer_requests.append(args)
            saved = json.loads(Path(config).read_text())
            self.assertEqual(saved["users"][0]["user"], {"token": self.token})
        if "namespace" in args:
            return json.dumps({"metadata": {"uid": "cluster-uid"}})
        if args[-1].endswith("/ready"):
            if self.fail_ready:
                raise ValueError("Loki readiness failed")
            return "ready"
        if args[-1].endswith("/labels"):
            return json.dumps({"status": "success", "data": ["namespace", "pod"]})
        self.fail("unexpected kubectl call: " + repr(args))

    def configure(self):
        output = io.StringIO()
        with patch.object(helper, "kubectl", self.kubectl), contextlib.redirect_stdout(output):
            helper.configure(self.args, self.directory)
        self.assertNotIn(self.token, output.getvalue())
        return json.loads((self.directory / "executors.json").read_text())

    def test_provisions_scoped_identity_and_is_repeatable(self):
        first = self.configure()
        self.assertEqual(first, self.configure())
        entry = first["executors"][0]
        self.assertTrue(entry["kubeconfigPath"].startswith(helper.MOUNT + "/"))
        for file in self.directory.glob("*.json"):
            self.assertEqual(file.stat().st_mode & 0o777, 0o600)
            self.assertNotIn("DO-NOT-COPY-ADMIN-KEY", file.read_text())
        self.assertEqual(self.objects["ClusterRole"]["rules"], [{
            "apiGroups": [""], "resources": ["namespaces"], "resourceNames": ["kube-system"], "verbs": ["get"],
        }])
        role = self.objects["Role"]
        self.assertEqual(role["metadata"]["namespace"], "logs")
        self.assertEqual(role["rules"][0]["resources"], ["services/proxy"])
        self.assertEqual(role["rules"][0]["resourceNames"], ["loki:3100", "http:loki:3100"])
        self.assertEqual(len(self.observer_requests), 6)

    def test_preserves_other_clusters_and_rejects_rebinding(self):
        prior = {"clusterId": 99, "executorRef": "another-executor"}
        helper.private_json(self.directory / "executors.json", {"schemaVersion": helper.SCHEMA, "executors": [prior]})
        result = self.configure()
        self.assertEqual(result["executors"][0], prior)
        self.applied.clear()
        self.args.api_server = "https://different-cluster.example:6443"
        with self.assertRaisesRegex(ValueError, "different identity"):
            self.configure()
        self.assertEqual(self.applied, [])
        self.assertEqual(json.loads((self.directory / "executors.json").read_text()), result)

    def test_failed_probe_does_not_publish_registry_or_replace_previous_credential(self):
        result = self.configure()
        prior_entry = result["executors"][0]
        prior_file = self.directory / Path(prior_entry["kubeconfigPath"]).name
        old_content = prior_file.read_bytes()
        self.token = "rotated-observer-token"
        self.fail_ready = True
        with self.assertRaisesRegex(ValueError, "readiness"):
            self.configure()
        self.assertEqual(json.loads((self.directory / "executors.json").read_text()), result)
        self.assertEqual(prior_file.read_bytes(), old_content)

    def test_refuses_unowned_objects_before_mutations(self):
        self.objects["Role"] = {"metadata": {"labels": {}}}
        with self.assertRaisesRegex(ValueError, "not managed"):
            self.configure()
        self.assertEqual(self.applied, [])
        self.assertFalse((self.directory / "executors.json").exists())

    def test_credential_rotation_preserves_tempo_targets(self):
        registry = self.configure()
        targets = [{"namespace": "observability", "name": "tempo", "port": "3200"}]
        registry["executors"][0]["tempoServices"] = targets
        helper.private_json(self.directory / "executors.json", registry)
        self.token = "rotated-observer-token"
        result = self.configure()
        self.assertEqual(result["executors"][0]["tempoServices"], targets)
        self.assertNotEqual(result["executors"][0]["credentialVersion"], registry["executors"][0]["credentialVersion"])


class DeploymentTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.directory = Path(self.temporary.name)
        self.commands = self.directory / "docker-calls"
        docker = self.directory / "docker"
        docker.write_text('#!/bin/bash\nprintf "%s\\n" "$*" >> "$TEST_DOCKER_CALLS"\n'
                          'if [[ "$*" == *"capability-readonly check"* ]]; then exit "${TEST_CHECK_EXIT:-0}"; fi\n')
        docker.chmod(0o700)
        self.env = {**os.environ, "PATH": str(self.directory) + ":" + os.environ["PATH"],
                    "OPSHUB_CAPABILITY_READONLY_DIR": str(self.directory / "credentials"),
                    "OPSHUB_LOGGING_REQUIRED_CLUSTER_IDS": "",
                    "OPSHUB_CAPABILITY_READONLY_REQUIRED": "false", "TEST_DOCKER_CALLS": str(self.commands)}

    def check(self, *args):
        return subprocess.run(["bash", str(HERE / "check-capability-readonly.sh"), *args],
                              env=self.env, capture_output=True, text=True)

    def test_missing_required_configuration_stops_before_docker(self):
        self.assertEqual(self.check().returncode, 0)
        self.assertNotEqual(self.check("--require-loki").returncode, 0)
        self.env["OPSHUB_CAPABILITY_READONLY_REQUIRED"] = "true"
        self.assertNotEqual(self.check().returncode, 0)
        self.assertFalse(self.commands.exists())

    def test_checks_real_backend_mounts_and_propagates_failure(self):
        credentials = Path(self.env["OPSHUB_CAPABILITY_READONLY_DIR"])
        credentials.mkdir()
        (credentials / "executors.json").write_text("{}")
        self.env["TEST_CHECK_EXIT"] = "1"
        result = self.check("--require-loki", "--env-file", "/tmp/env with spaces", "-f", "/tmp/compose.yml")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("validation failed", result.stderr)
        command = self.commands.read_text()
        self.assertIn("run --rm --no-deps -T --entrypoint /app/opshub backend capability-readonly check --probe --require-loki", command)

    def test_required_clusters_force_logging_and_are_passed_to_backend(self):
        self.env["OPSHUB_LOGGING_REQUIRED_CLUSTER_IDS"] = "1,2"
        self.assertNotEqual(self.check().returncode, 0)
        self.assertFalse(self.commands.exists())
        credentials = Path(self.env["OPSHUB_CAPABILITY_READONLY_DIR"])
        credentials.mkdir()
        (credentials / "executors.json").write_text("{}")
        self.env["TEST_CHECK_EXIT"] = "1"
        self.assertNotEqual(self.check("-f", "/tmp/compose.yml").returncode, 0)
        self.assertIn("--probe --require-loki --cluster-ids 1,2", self.commands.read_text())
        for value in ("1,0", "1,", "1 two", "1;echo unsafe"):
            self.env["OPSHUB_LOGGING_REQUIRED_CLUSTER_IDS"] = value
            self.assertIn("comma-separated positive", self.check().stderr)

    def test_migration_requires_credentials_before_stopping_services_or_importing_database(self):
        # Exercise the actual installer in an isolated bundle; Docker never runs a real workload.
        bundle = self.directory / "bundle"
        bundle.mkdir()
        for name in ("install-migration-bundle.sh", "check-capability-readonly.sh", "docker-compose.yml"):
            shutil.copy(HERE / name, bundle / name)
        (bundle / "ensure-credential-keyring.sh").write_text("exit 0\n")
        (bundle / ".env").write_text("MYSQL_DATABASE=opshub\nMYSQL_ROOT_PASSWORD=test\nBACKEND_PORT=9876\n")
        (bundle / "migration.env").write_text("WITH_CAPABILITY_READONLY=1\nCAPABILITY_READONLY_LOKI_CLUSTER_IDS=1,2\nMYSQL_DUMP=./runtime.sql.gz\nIMAGE_ARCHIVE=images.tar\n")
        (bundle / "runtime.sql.gz").touch()
        result = subprocess.run(["bash", str(bundle / "install-migration-bundle.sh"), "--skip-image-load", "--skip-healthcheck"],
                                env=self.env, capture_output=True, text=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("executors.json", result.stderr)
        commands = self.commands.read_text()
        self.assertNotIn("down", commands)
        self.assertNotIn("up -d", commands)
        self.assertNotIn("mysql -", commands)
        # Existing development credentials must not hide a missing production
        # entry: the manifest coverage is forwarded, and its failure stops restore.
        credentials = Path(self.env["OPSHUB_CAPABILITY_READONLY_DIR"])
        credentials.mkdir()
        (credentials / "executors.json").write_text("{}")
        self.env["TEST_CHECK_EXIT"] = "1"
        self.env["OPSHUB_LOGGING_REQUIRED_CLUSTER_IDS"] = "3"
        result = subprocess.run(["bash", str(bundle / "install-migration-bundle.sh"), "--skip-image-load", "--skip-healthcheck"],
                                env=self.env, capture_output=True, text=True)
        self.assertNotEqual(result.returncode, 0)
        commands = self.commands.read_text()
        self.assertIn("--cluster-ids 3,1,2", commands)
        self.assertNotIn("down", commands)
        self.assertNotIn("up -d", commands)
        self.assertNotIn("mysql -", commands)

    def test_bundle_scripts_ship_tools_and_keep_credential_restore_requirement(self):
        root = self.directory / "source"
        compose = root / "deploy" / "compose"
        compose.mkdir(parents=True)
        for name in ("package-migration-bundle.sh", "package-offline-bundle.sh", "docker-compose.yml",
                     ".env.example", "README.md", "install-migration-bundle.sh", "install-offline.sh",
                     "ensure-credential-keyring.sh", "ensure-desktop-gateway.sh", "check-capability-readonly.sh",
                     "configure-logging-readonly.py", "configure-tempo-readonly.py",
                     "deploy.sh", "export-baseline.sh", "nginx.conf"):
            shutil.copy(HERE / name, compose / name)
        (root / ".env").write_text("MYSQL_DATABASE=opshub\nMYSQL_ROOT_PASSWORD=test\n")
        (compose / "prometheus").mkdir()
        (compose / "prometheus" / "prometheus.yml").write_text("scrape_configs: []\n")
        (compose / "sql").mkdir()
        (compose / "sql" / "bootstrap.sql").write_text("SELECT 1;\n")
        credentials = Path(self.env["OPSHUB_CAPABILITY_READONLY_DIR"])
        credentials.mkdir()
        (credentials / "executors.json").write_text('{"secret-marker":"MUST-NOT-BE-PACKAGED"}')
        (self.directory / "docker").write_text('''#!/bin/bash
set -eu
printf '%s\\n' "$*" >> "$TEST_DOCKER_CALLS"
if [[ "$*" == *opshub-guacd* || "$*" == *opshub-guacamole* || "$*" == *opshub-prometheus* ]]; then exit 1; fi
if [[ "$1" == inspect ]]; then
  if [[ "$*" == *Config.Image* ]]; then
    case "${@: -1}" in
      opshub-backend) echo opshub-api:latest ;;
      opshub-frontend) echo opshub-web:latest ;;
      opshub-mysql) echo mysql:8 ;;
      opshub-redis) echo redis:7 ;;
    esac
  else echo true; fi
elif [[ "$1" == exec && "$2" == opshub-backend && "$3" == sh ]]; then
  echo /run/secrets/opshub/capability-readonly/executors.json
elif [[ "$1" == exec && "$2" == opshub-backend && "$3" == cat ]]; then
  echo '{"schemaVersion":"capability-readonly-executors/v1","executors":[{"clusterId":1,"lokiServices":[{}]},{"clusterId":2,"lokiServices":[{}]},{"clusterId":3}]}'
elif [[ "$1" == exec && "$2" == opshub-mysql ]]; then
  echo 'SELECT 1;'
elif [[ "$1" == save ]]; then
  printf 'mock image archive' > "$3"
fi
''')
        for kind in ("offline", "migration"):
            archive = self.directory / (kind + ".tar.gz")
            args = ["bash", str(compose / ("package-" + kind + "-bundle.sh")), "--output", str(archive)]
            if kind == "offline":
                args += ["--without-desktop", "--without-monitoring"]
            result = subprocess.run(args, env=self.env, capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            with tarfile.open(archive) as bundle:
                names = bundle.getnames()
                for tool in ("check-capability-readonly.sh", "configure-logging-readonly.py", "configure-tempo-readonly.py"):
                    self.assertTrue(any(name.endswith("/deploy/compose/" + tool) for name in names))
                for member in bundle.getmembers():
                    if member.isfile():
                        content = bundle.extractfile(member).read()
                        self.assertNotIn(b"MUST-NOT-BE-PACKAGED", content)
                        if member.name.endswith("/migration.env"):
                            self.assertIn(b"WITH_CAPABILITY_READONLY=1", content)
                            self.assertIn(b"CAPABILITY_READONLY_LOKI_CLUSTER_IDS=1,2", content)


if __name__ == "__main__":
    unittest.main()

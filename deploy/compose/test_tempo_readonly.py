"""Run: python3 -B -m unittest discover -s deploy/compose -p 'test_*.py'."""

import argparse
import base64
import contextlib
import hashlib
import importlib.util
import io
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch


HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("configure_tempo_readonly", HERE / "configure-tempo-readonly.py")
helper = importlib.util.module_from_spec(spec)
spec.loader.exec_module(helper)


class TempoProvisioningTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.directory = Path(self.temporary.name)
        self.args = argparse.Namespace(kubeconfig="admin.yaml", context=None, cluster_id=7,
                                       namespace="observability", service="query-tempo", port=3210)
        ca = b"test cluster CA"
        self.entry = {
            "clusterId": 7, "clusterUid": "cluster-uid", "executorRef": "existing-observer",
            "credentialVersion": "existing-version", "context": "observer", "apiServer": "https://cluster.example",
            "caSha256": hashlib.sha256(ca).hexdigest(), "kubeconfigPath": helper.common.MOUNT + "/observer.json",
            "lokiServices": [{"namespace": "logs", "name": "loki", "port": "3100"}],
        }
        self.other = {"clusterId": 12, "executorRef": "untouched-other-cluster"}
        helper.common.private_json(self.directory / "executors.json", {"schemaVersion": helper.common.SCHEMA, "executors": [self.entry, self.other]})
        helper.common.private_json(self.directory / "observer.json", {
            "current-context": "observer", "contexts": [{"name": "observer", "context": {"cluster": "target", "user": "reader"}}],
            "clusters": [{"name": "target", "cluster": {"server": "https://cluster.example", "certificate-authority-data": base64.b64encode(ca).decode()}}],
            "users": [{"name": "reader", "user": {"token": "existing-observer-token"}}],
        })
        self.applied = []
        self.objects = {}
        self.probes = []
        self.admin_uid = "cluster-uid"
        self.fail_probe = False

    def kubectl(self, config, context, args, document=None):
        if args[:2] == ["config", "view"]:
            self.assertEqual(Path(config), self.directory / "observer.json")
            return Path(config).read_text()
        if document and document["kind"] == "TokenReview":
            self.assertEqual(document["spec"], {"token": "existing-observer-token"})
            return json.dumps({"status": {"authenticated": True, "user": {"username": "system:serviceaccount:logs:existing-reader"}}})
        if document:
            self.applied.append(document)
            self.objects[(document["metadata"]["namespace"], document["kind"])] = document
            return "applied"
        if "--ignore-not-found=true" in args:
            item = self.objects.get((args[1], args[3]))
            return json.dumps(item) if item else ""
        if "namespace" in args:
            return json.dumps({"metadata": {"uid": self.admin_uid if config == "admin.yaml" else "cluster-uid"}})
        if "service" in args:
            return json.dumps({"spec": {"ports": [{"port": self.args.port, "protocol": "TCP"}]}})
        if "--raw" in args:
            self.assertEqual(Path(config), self.directory / "observer.json")
            self.probes.append(args[-1])
            if self.fail_probe:
                raise ValueError("unavailable query endpoint")
            return "ready"
        self.fail("unexpected kubectl call")

    def configure(self):
        output = io.StringIO()
        with patch.object(helper.common, "kubectl", self.kubectl), contextlib.redirect_stdout(output):
            helper.configure(self.args, self.directory)
        self.assertNotIn("existing-observer-token", output.getvalue())
        return json.loads((self.directory / "executors.json").read_text())

    def test_reuses_identity_and_preserves_loki_and_other_clusters(self):
        credential = (self.directory / "observer.json").read_bytes()
        first = self.configure()
        self.assertEqual(first, self.configure())
        self.assertEqual(first["executors"][1], self.other)
        for key, value in self.entry.items():
            self.assertEqual(first["executors"][0][key], value)
        self.assertEqual(first["executors"][0]["tempoServices"], [{"namespace": "observability", "name": "query-tempo", "port": "3210"}])
        self.assertEqual((self.directory / "observer.json").read_bytes(), credential)
        role = self.objects[("observability", "Role")]
        self.assertEqual(role["rules"], [{"apiGroups": [""], "resources": ["services/proxy"], "resourceNames": ["query-tempo:3210"], "verbs": ["get"]}])
        self.assertEqual(self.objects[("observability", "RoleBinding")]["subjects"], [{"kind": "ServiceAccount", "name": "existing-reader", "namespace": "logs"}])
        self.assertEqual(len(self.probes), 4)
        self.assertEqual({x["kind"] for x in self.applied}, {"Role", "RoleBinding"})

    def test_another_configurable_service_preserves_existing_targets(self):
        self.configure()
        self.args.service = "another-tempo"
        self.args.port = 3201
        result = self.configure()
        self.assertEqual(len(result["executors"][0]["tempoServices"]), 2)
        self.assertEqual(self.objects[("observability", "Role")]["rules"][0]["resourceNames"], ["another-tempo:3201", "query-tempo:3210"])

    def test_wrong_cluster_or_foreign_rbac_stops_before_mutation(self):
        self.admin_uid = "another-cluster"
        with self.assertRaisesRegex(ValueError, "different cluster"):
            self.configure()
        self.assertEqual(self.applied, [])
        self.admin_uid = "cluster-uid"
        self.objects[("observability", "RoleBinding")] = {"metadata": {"labels": {}}}
        with self.assertRaisesRegex(ValueError, "not managed"):
            self.configure()
        self.assertEqual(self.applied, [])

    def test_failed_query_probe_does_not_publish_configuration(self):
        before = (self.directory / "executors.json").read_bytes()
        self.fail_probe = True
        with self.assertRaisesRegex(ValueError, "unavailable"):
            self.configure()
        self.assertEqual((self.directory / "executors.json").read_bytes(), before)


if __name__ == "__main__":
    unittest.main()

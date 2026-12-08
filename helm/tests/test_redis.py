"""Check that the built-in queue renders for both Valkey and Redis images."""

import unittest

import yaml

from test_app_storage import render


class RedisDeploymentTests(unittest.TestCase):
    def deployment(self, values=None):
        result = render(values)
        self.assertEqual(result.returncode, 0, result.stderr)
        return next(
            doc for doc in yaml.safe_load_all(result.stdout)
            if doc and doc["kind"] == "Deployment"
            and doc["metadata"]["name"] == "audit-weknora-redis"
        )

    def test_default_valkey_uses_the_existing_queue_config(self):
        deployment = self.deployment()
        pod = deployment["spec"]["template"]["spec"]
        container = pod["containers"][0]

        self.assertEqual(container["image"], "valkey/valkey:9.2.1-alpine")
        self.assertEqual(container["ports"][0]["containerPort"], 6379)
        self.assertEqual(container["env"][0]["valueFrom"]["secretKeyRef"], {
            "name": "fixture-secret",
            "key": "REDIS_PASSWORD",
        })
        self.assertEqual(pod["volumes"], [{
            "name": "redis-data",
            "persistentVolumeClaim": {"claimName": "audit-weknora-redis"},
        }])
        self.assertEqual(container["volumeMounts"], [{
            "name": "redis-data",
            "mountPath": "/data",
        }])

    def test_legacy_redis_override_uses_its_image_entrypoint_and_existing_claim(self):
        deployment = self.deployment({
            "redis": {
                "image": {"repository": "redis", "tag": "7-alpine"},
                "persistence": {"existingClaim": "existing-redis-data"},
            },
        })
        pod = deployment["spec"]["template"]["spec"]
        container = pod["containers"][0]

        self.assertEqual(container["image"], "redis:7-alpine")
        self.assertNotIn("command", container)
        self.assertEqual(container["args"], [
            "--requirepass", "$(REDIS_PASSWORD)", "--appendonly", "yes", "--dir", "/data",
        ])
        self.assertEqual(pod["volumes"][0]["persistentVolumeClaim"]["claimName"], "existing-redis-data")

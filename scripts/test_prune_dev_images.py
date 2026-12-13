import datetime as dt
import importlib.util
import pathlib
import unittest

spec = importlib.util.spec_from_file_location('prune_dev_images', pathlib.Path(__file__).with_name('prune-dev-images.py'))
prune = importlib.util.module_from_spec(spec)
spec.loader.exec_module(prune)
NOW = dt.datetime(2026, 12, 1, tzinfo=dt.timezone.utc)


def image(name, age=30, tags=None):
    return {'id': name, 'created': NOW - dt.timedelta(days=age),
            'tags': tags if tags is not None else ['opshub-api:' + name]}


class RetentionSafetyTests(unittest.TestCase):
    def select(self, images, referenced=()):
        return {item['id'] for item in prune.candidates(images, set(referenced), NOW, keep=1)}

    def test_running_or_stopped_container_image_is_protected(self):
        images = [image('in-use'), image('newest', age=10)]
        self.assertEqual(self.select(images, ['in-use']), set())

    def test_recent_and_last_version_are_retained(self):
        images = [image('old'), image('within-week', age=3), image('newest', age=1)]
        self.assertEqual(self.select(images), {'old'})

    def test_unknown_alias_prevents_removing_shared_image(self):
        images = [image('old', tags=['opshub-api:old', 'another-project:required']), image('newest', age=10)]
        self.assertEqual(self.select(images), set())

    def test_toolchains_untagged_and_floating_tags_are_protected(self):
        images = [image('toolchain', tags=['golang:1.26-bookworm']), image('untagged', tags=[]),
                  image('dev', tags=['opshub-api:dev']), image('newest', age=10)]
        self.assertEqual(self.select(images), set())

    def test_frontend_and_backend_release_families_are_independent(self):
        repo = prune.RELEASE_REPOSITORY
        images = [image('backend-old', tags=[repo + ':backend-old']),
                  image('frontend-only', tags=[repo + ':frontend-only']),
                  image('backend-new', age=10, tags=[repo + ':backend-new'])]
        self.assertEqual(self.select(images), {'backend-old'})

    def test_unknown_creation_time_is_never_deleted(self):
        invalid = image('invalid')
        invalid['created'] = None
        self.assertEqual(self.select([invalid, image('newest', age=10)]), set())

    def test_five_recent_versions_and_age_boundary_are_retained(self):
        images = [image('v' + str(index), age=30 + index) for index in range(6)]
        selected = prune.candidates(images, set(), NOW)
        self.assertEqual([item['id'] for item in selected], ['v5'])
        self.assertEqual(self.select([image('boundary', age=7), image('newest', age=1)]), set())

    def test_docker_timezone_and_malformed_timestamp(self):
        self.assertEqual(prune.parse_created('2026-12-01 08:00:00 +0800 CST'), NOW)
        self.assertIsNone(prune.parse_created('invalid'))
        self.assertIsNone(prune.parse_created('2026-12-01T00:00:00'))


if __name__ == '__main__':
    unittest.main()

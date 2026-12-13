#!/usr/bin/env python3
"""Preview or prune old dev releases while retaining containers and toolchains."""

import argparse
import collections
import datetime as dt
import json
import subprocess

UTC = dt.timezone.utc
RELEASE_REPOSITORY = 'registry.cn-guangzhou.aliyuncs.com/xingcangku/opscenter'
FLOATING_TAGS = {'dev', 'latest', 'stable', 'main', 'master'}


def family(tag):
    repository, _, version = tag.rpartition(':')
    if repository in {'opshub-api', 'opshub-web', 'opshub-api-build', 'opshub-web-build'}:
        return repository
    if repository == RELEASE_REPOSITORY:
        role = next((role for role in ('backend', 'frontend') if version.startswith(role + '-')), 'other')
        return repository + '/' + role
    return None


def parse_created(value):
    try:
        # Docker formats CreatedAt as "date time +offset timezone-name".
        parsed = dt.datetime.fromisoformat(' '.join(str(value).split()[:3]).replace('Z', '+00:00'))
        return parsed.astimezone(UTC) if parsed.tzinfo else None
    except ValueError:
        return None


def candidates(images, referenced, now, keep=5, minimum_age_days=7):
    grouped = collections.defaultdict(list)
    for image in images:
        if image['created'] is not None:
            for name in {family(tag) for tag in image['tags']} - {None}:
                grouped[name].append(image)
    recent = set()
    for group in grouped.values():
        ordered = sorted(group, key=lambda image: image['created'], reverse=True)
        recent.update(image['id'] for image in ordered[:keep])
    cutoff = now - dt.timedelta(days=minimum_age_days)
    result = []
    for image in images:
        if image['id'] in referenced or image['id'] in recent:
            continue
        if image['created'] is None or image['created'] >= cutoff:
            continue
        # Unknown repositories, shared aliases and untagged images are outside
        # this automatic policy. Dedicated runtime and toolchain images stay.
        if not image['tags'] or any(family(tag) is None for tag in image['tags']):
            continue
        if any(tag.rpartition(':')[2] in FLOATING_TAGS or
               tag.rpartition(':')[2].startswith(('runtime-', 'base-')) for tag in image['tags']):
            continue
        result.append(image)
    return sorted(result, key=lambda image: image['created'], reverse=True)


def docker(*arguments):
    return subprocess.check_output(['docker', *arguments], text=True, timeout=60).strip()


def read_images():
    images = {}
    for line in docker('image', 'ls', '--no-trunc', '--format', '{{json .}}').splitlines():
        row = json.loads(line)
        image = images.setdefault(row['ID'], {
            'id': row['ID'], 'tags': [], 'created': parse_created(row.get('CreatedAt')),
        })
        if row['Repository'] != '<none>' and row['Tag'] != '<none>':
            image['tags'].append(row['Repository'] + ':' + row['Tag'])
    return list(images.values())


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--apply', action='store_true', help='remove candidates; default is preview only')
    parser.add_argument('--keep', type=int, default=5, help='minimum number of recent images per family')
    parser.add_argument('--minimum-age-days', type=int, default=7)
    args = parser.parse_args()
    if args.keep < 1 or args.minimum_age_days < 1:
        parser.error('keep and minimum-age-days must both be positive')
    containers = docker('ps', '--all', '--quiet').split()
    referenced = set(docker('inspect', '--format', '{{.Image}}', *containers).split()) if containers else set()
    for role in ('backend', 'frontend'):
        referenced.update(docker('image', 'ls', '--no-trunc', '--quiet', '--filter',
                                 'label=org.opshub.runtime.kind=' + role + '-v1').split())
    selected = candidates(read_images(), referenced, dt.datetime.now(UTC), args.keep, args.minimum_age_days)
    print(json.dumps({'mode': 'apply' if args.apply else 'preview', 'candidates': len(selected),
                      'keep_per_family': args.keep, 'minimum_age_days': args.minimum_age_days}))
    if not args.apply:
        for image in selected:
            print(json.dumps({'id': image['id'], 'tags': image['tags']}))
        return
    removed, skipped = 0, 0
    for image in selected:
        # Recheck container use at removal time, including stopped containers
        # and descendants. Docker's own conflict checks remain enabled.
        if docker('ps', '--all', '--filter', 'ancestor=' + image['id'], '--quiet'):
            skipped += 1
            continue
        current = next((item for item in read_images() if item['id'] == image['id']), None)
        if current is None or set(current['tags']) != set(image['tags']):
            skipped += 1
            continue
        result = subprocess.run(['docker', 'image', 'rm', '--no-prune', *image['tags']],
                                text=True, capture_output=True, timeout=60)
        if result.returncode:
            skipped += 1
            print(json.dumps({'skipped': image['tags'], 'reason': result.stderr.strip()[:300]}))
        else:
            removed += 1
    print(json.dumps({'removed': removed, 'skipped': skipped}))


if __name__ == '__main__':
    main()

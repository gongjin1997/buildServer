#!/usr/bin/env python3
"""Prepare and explicitly import site-owned CCE/XAC baselines; never call CCE.

Source snapshots and generated bundles contain site configuration. Keep them out
of Git and use a protected directory. Authentication comes from a password file.
"""
import argparse
import hashlib
import http.cookiejar
import json
import os
from pathlib import Path
import sys
import urllib.error
import urllib.parse
import urllib.request


def read_json(path):
    return json.loads(Path(path).read_text(encoding='utf-8'))


def private_write(path, data):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    with path.open('w', encoding='utf-8') as handle:
        os.chmod(path, 0o600)
        json.dump(data, handle, ensure_ascii=False, indent=2)
        handle.write('\n')


def bundle(args):
    names = Path(args.names).read_text(encoding='utf-8') if args.names else ''
    aliases = read_json(args.aliases) if args.aliases else {}
    projects = read_json(args.projects) if args.projects else {}
    out = Path(args.out)
    out.mkdir(parents=True, exist_ok=True)
    out.chmod(0o700)
    items = []
    tiers = set()
    for source in sorted(Path(args.snapshots).glob('*.json')):
        raw = source.read_bytes()
        if len(raw) > 4 << 20:
            raise ValueError('快照超过 4 MiB：' + source.name)
        snapshot = json.loads(raw)
        if snapshot.get('format') != 'swr-cce-snapshot-v1':
            continue
        labels = snapshot.get('cluster', {}).get('tiers')
        if not isinstance(labels, list) or len(labels) != 1 or labels[0] not in ('dev', 'test', 'prod'):
            raise ValueError('快照须明确一个环境级别：' + source.name)
        tier = labels[0]
        if tier in tiers:
            raise ValueError('同一级别存在多份快照，请在独立目录中明确选择：' + tier)
        tiers.add(tier)
        payload = {'format': 'swr-cce-baseline-input-v1', 'snapshot': snapshot,
                   'display_names': names, 'repository_aliases': aliases, 'project_names': projects}
        name = tier + '.json'
        private_write(out / name, payload)
        items.append({'tier': tier, 'file': name, 'source_file': source.name,
                      'source_sha256': hashlib.sha256(raw).hexdigest(),
                      'bundle_sha256': hashlib.sha256((out/name).read_bytes()).hexdigest()})
    if not items:
        raise ValueError('目录中没有 CCE 快照')
    private_write(out / 'manifest.json', {'format': 'swr-cce-baseline-bundle-v1', 'items': items})
    print(json.dumps({'bundles': items, 'out': str(out)}, ensure_ascii=False, indent=2))


class API:
    def __init__(self, url):
        parsed = urllib.parse.urlsplit(url)
        if parsed.scheme not in ('http', 'https') or not parsed.hostname or parsed.username or parsed.password:
            raise ValueError('请填写不含登录凭据的 SWR 地址')
        self.base = url.rstrip('/')
        self.client = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))

    def call(self, method, path, body=None):
        request = urllib.request.Request(self.base + path, method=method,
            data=None if body is None else json.dumps(body).encode(),
            headers={'Content-Type': 'application/json', 'X-Requested-With': 'XMLHttpRequest'})
        try:
            with self.client.open(request, timeout=120) as response:
                return json.load(response)
        except urllib.error.HTTPError as err:
            try:
                detail = json.load(err)
                message = str(detail.get('code', 'HTTP_ERROR')) + ': ' + str(detail.get('detail', '请求失败'))
            except (ValueError, TypeError):
                message = '请求失败'
            raise RuntimeError(f'{method} {path}: HTTP {err.code} {message}') from None


def import_bundle(args):
    api = API(args.url)
    password_path = Path(args.password_file)
    if password_path.stat().st_mode & 0o077:
        raise ValueError('密码文件必须仅当前用户可读（chmod 600）')
    password = password_path.read_text().rstrip('\r\n')
    api.call('POST', '/api/auth/login', {'username': args.username, 'password': password})
    mapping = json.loads(args.environments)
    manifest = read_json(Path(args.bundle) / 'manifest.json')
    if manifest.get('format') != 'swr-cce-baseline-bundle-v1':
        raise ValueError('现场包 manifest 格式无效')
    results = []
    # Each preview is immediately followed by its confirmation, because another
    # environment import may create shared application records and invalidate it.
    for item in sorted(manifest['items'], key=lambda i: ('dev', 'test', 'prod').index(i['tier'])):
        tier = item['tier']
        eid = mapping.get(tier)
        if not isinstance(eid, int) or eid <= 0:
            raise ValueError('请明确环境 ID：' + tier)
        path = (Path(args.bundle) / item['file']).resolve()
        if path.parent != Path(args.bundle).resolve():
            raise ValueError('现场包文件路径越界')
        raw = path.read_bytes()
        if hashlib.sha256(raw).hexdigest() != item['bundle_sha256']:
            raise ValueError('现场包校验失败：' + item['file'])
        payload = json.loads(raw)
        if payload.get('format') != 'swr-cce-baseline-input-v1':
            raise ValueError('现场包输入格式无效')
        env = api.call('GET', f'/api/environments/{eid}')
        if env.get('tier') != tier:
            raise ValueError('目标环境级别不匹配：' + tier)
        body = {k: payload[k] for k in ('snapshot', 'display_names', 'repository_aliases', 'project_names') if k in payload}
        base = f'/api/environments/{eid}/cce-baseline'
        preview = api.call('POST', base + '/preview', body)
        result = {'tier': tier, 'environment_id': eid, 'source_file': item['source_file'],
                  'plan_counts': preview['plan']['counts'], 'actions': preview['counts'],
                  'warnings': preview['plan']['warnings'], 'already_applied': preview['already_applied']}
        if args.apply and not preview['already_applied']:
            body['preview_token'] = preview['preview_token']
            applied = api.call('POST', base + '/apply', body)
            result['baseline_id'] = applied['id']
        if args.apply:
            saved = api.call('GET', base)
            if not saved.get('baseline'):
                raise RuntimeError('保存后没有读取到基线')
            result['persisted'] = True
        results.append(result)
        print(json.dumps({k:v for k,v in result.items() if k != 'warnings'}, ensure_ascii=False), flush=True)
    if args.result:
        private_write(args.result, results)


def main():
    parser = argparse.ArgumentParser(description='CCE 快照到 SWR/XAC 铺底现场包；默认只预览，--apply 才写入平台')
    commands = parser.add_subparsers(dest='command', required=True)
    prepare = commands.add_parser('bundle')
    prepare.add_argument('--snapshots', required=True)
    prepare.add_argument('--names')
    prepare.add_argument('--aliases')
    prepare.add_argument('--projects')
    prepare.add_argument('--out', required=True)
    prepare.set_defaults(run=bundle)
    load = commands.add_parser('import')
    load.add_argument('--url', required=True)
    load.add_argument('--bundle', required=True)
    load.add_argument('--username', default='admin')
    load.add_argument('--password-file', required=True)
    load.add_argument('--environments', required=True, help='环境映射 JSON，例如 {"dev":1,"test":2,"prod":3}')
    load.add_argument('--apply', action='store_true')
    load.add_argument('--result')
    load.set_defaults(run=import_bundle)
    args = parser.parse_args()
    try:
        args.run(args)
    except (OSError, ValueError, KeyError, RuntimeError) as err:
        print(str(err), file=sys.stderr)
        return 1
    return 0


if __name__ == '__main__':
    sys.exit(main())

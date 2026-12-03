#!/usr/bin/env python3
"""Build a site seed bundle from CCE snapshots and the configuration exports of the earlier platform.

The bundle (swr-site-seed-v1) describes the environments of one site. A platform that
finds it in its seed directory applies it once per environment. Only keys that are really
used are included: the properties of the shared configuration package
(production-deploy-config) that the site's workloads mount, and the inputs of the standard CCE
templates, which services created on the platform render with. Values come from the
workloads; the exports supply the template inputs, descriptions, groups and instance names.
Keys of other products in the exports (AP and the like) are left out.

Inputs and the bundle hold site configuration. Keep them out of Git, in a directory
only the operator can read. Sensitive values are never written: snapshots already hide
them, and a key whose name looks like a credential is emitted without a value.
"""
import argparse
import collections
import hashlib
import json
import os
import re
import sys
import zipfile
from pathlib import Path
from xml.etree import ElementTree

FORMAT = 'swr-site-seed-v1'
SHARED_PACKAGE = 'production-deploy-config'
SHARED_FILES = ('application-global.properties', 'application-iac.properties')
# Inputs of the standard CCE templates (pkg/{image,global,secret}/k8s/values.mustache and the deploy clients' @Config fields).
# Services created on the platform render with these templates, so an environment needs these values as the site configured them.
TEMPLATE_INPUTS = ('TLS_ENABLE', 'config.tenantid', 'configcenter.url', 'configcenter.region', 'docker.env', 'docker.version',
              'hwenvironment', 'slice_id', 'schema.suffix', 'RASP_ENABLED', 'RASP_BACKEDN_URL', 'APM2_ENABLED',
              'APM2_BACKEND_SERVICE', 'APM2_KAFKA', 'SW_CONFIG', 'KMS_SERVICEBASE_URL', 'IAM_ENDPOINT',
              'guomi.encrypt.sm4.enabled', 'guomi.hmac.enabled', 'guomi.gmtls.enabled', 'ROCKETMQ_CLIENT_LOGUSESLF4J',
              'business.rocketmq.client.logUseSlf4j', 'business.starling.metadata.loader.init-async',
              'business.starling.service.mqs.start-before-ready.enabled', 'image.additional.java.opts',
              'image.additional.mount.cert.list', 'image.pull.secret.enabled', 'log4j2.content')
TEMPLATE_INPUT_PREFIXES = ('image.deploy.', 'image.hpa.')
# The platform keeps some template inputs under its own name.
PLATFORM_NAMES = {'log4j2.content': 'log4j2-std.xml'}
# Without an export value, a value every workload of the environment loads stands in for the input.
RUNTIME_FALLBACK = ('APM2_ENABLED', 'APM2_BACKEND_SERVICE', 'APM2_KAFKA', 'SW_CONFIG', 'RASP_ENABLED', 'RASP_BACKEDN_URL',
                    'hwenvironment', 'slice_id')
HIDDEN = '〈敏感值已隐藏〉'
CREDENTIAL = re.compile(r'(?i)(pass(word|wd)?$|pass(word|wd)?[._-]|secret|token$|(^|[._])(ak|sk)($|[._])|access[._]?key|private[._-]?key|credential|signkey)')
SHEET_NS = {'m': 'http://schemas.openxmlformats.org/spreadsheetml/2006/main'}
REL_NS = '{http://schemas.openxmlformats.org/officeDocument/2006/relationships}'
# Deploy architecture sheet column -> resource requirement of an environment.
ARCHITECTURE_SLOTS = {'infrastructure::cce_cluster': 'cluster', 'infrastructure::redis_cluster': 'redis', 'infrastructure::kafka': 'kafka',
                      'infrastructure::ingress_elb': 'elb', 'infrastructure::gauss_cluster': 'gauss_cluster', 'infrastructure::etcd': 'etcd',
                      'infrastructure::elb_certificate': 'elb_certificate', 'application::gauss_db': 'gauss_db'}


def private_write(path, data):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    text = data if isinstance(data, str) else json.dumps(data, ensure_ascii=False, indent=1, sort_keys=True) + '\n'
    with open(os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), 'w', encoding='utf-8') as handle:
        handle.write(text)
    os.chmod(path, 0o600)


def read_workbook(path):
    """Return {sheet name: rows} for the plain-value cells of an xlsx file."""
    archive = zipfile.ZipFile(path)
    # Workbooks zipped on Windows use backslashes in member names.
    members = {name.replace('\\', '/'): name for name in archive.namelist()}

    def xml(name):
        return ElementTree.fromstring(archive.read(members[name]))

    shared = []
    if 'xl/sharedStrings.xml' in members:
        for item in xml('xl/sharedStrings.xml').findall('m:si', SHEET_NS):
            shared.append(''.join(t.text or '' for t in item.iter('{%s}t' % SHEET_NS['m'])))
    targets = {rel.get('Id'): rel.get('Target') for rel in xml('xl/_rels/workbook.xml.rels')}
    sheets = {}
    for sheet in xml('xl/workbook.xml').find('m:sheets', SHEET_NS):
        target = targets[sheet.get(REL_NS + 'id')].lstrip('/')
        target = target if target.startswith('xl/') else 'xl/' + target
        rows = []
        for row in xml(target).iter('{%s}row' % SHEET_NS['m']):
            cells = []
            for cell in row.findall('m:c', SHEET_NS):
                column = 0
                for letter in re.match(r'[A-Z]+', cell.get('r', 'A')).group():
                    column = column * 26 + ord(letter) - 64
                while len(cells) < column - 1:
                    cells.append('')
                value = cell.find('m:v', SHEET_NS)
                if cell.get('t') == 's' and value is not None:
                    text = shared[int(value.text)]
                elif cell.get('t') == 'inlineStr':
                    text = ''.join(t.text or '' for t in cell.iter('{%s}t' % SHEET_NS['m']))
                else:
                    text = value.text if value is not None and value.text is not None else ''
                cells.append(text)
            rows.append(cells)
        sheets[sheet.get('name')] = rows
    return sheets


def properties(text):
    """Parse the key=value lines of a Java properties file, keeping values as written."""
    out, pending = {}, ''
    for raw in (text or '').splitlines():
        line = pending + raw.strip() if pending else raw.strip()
        pending = ''
        if not line or line[0] in '#!':
            continue
        if line.endswith('\\') and not line.endswith('\\\\'):
            pending = line[:-1]
            continue
        match = re.search(r'(?<!\\)[=:]', line)
        if not match:
            out[line] = ''
            continue
        out[line[:match.start()].strip()] = line[match.end():].strip()
    return out


def looks_secret(key):
    return bool(CREDENTIAL.search(key))


def export_global(folder, prefix):
    """全局配置 export: key -> {value, description, group, flow}."""
    out = {}
    for path in sorted(Path(folder).glob(prefix + '-global-config-*.xlsx')):
        rows = next(iter(read_workbook(path).values()))
        header = {name: i for i, name in enumerate(rows[0])}
        for row in rows[1:]:
            row = row + [''] * (len(rows[0]) - len(row))
            key = row[header['键']].strip()
            if key:
                out[key] = {'value': row[header['值']], 'description': row[header['描述']].strip(),
                            'group': row[header['分组']].strip(), 'flow': row[header['业务流程类型']].strip()}
    return out


def deploy_architecture(folder, prefix):
    """DeployArch export: the instance each resource type uses most, by requirement."""
    slots = {}
    for path in sorted(Path(folder).glob(prefix + '-deploy-arch-*.xlsx')):
        rows = read_workbook(path).get('DeployArch') or []
        if not rows:
            continue
        header = {name: i for i, name in enumerate(rows[0])}
        for column, requirement in ARCHITECTURE_SLOTS.items():
            if column not in header:
                continue
            names = collections.Counter(row[header[column]].strip() for row in rows[1:] if len(row) > header[column] and row[header[column]].strip())
            if names:
                slots[requirement] = sorted(names.items(), key=lambda item: (-item[1], item[0]))[0][0]
    return slots


def snapshot_environment(snapshot):
    """Shared packages of one snapshot, and the project of every workload that mounts one."""
    packages, users, projects, namespaces, workloads, runtime = {}, collections.defaultdict(set), {}, [], 0, []
    for ns in snapshot.get('namespaces') or []:
        namespaces.append(ns['name'])
        maps = {cm['name']: cm.get('data') or {} for cm in ns.get('configmaps') or []}
        for name, data in maps.items():
            if name.startswith(SHARED_PACKAGE):
                packages[(ns['name'], name)] = {f: properties(data.get(f)) for f in SHARED_FILES}
        for workload in ns.get('workloads') or []:
            workloads += 1
            project, variables = '', {}
            for container in workload.get('containers') or []:
                for ref in container.get('envFrom') or []:
                    data = maps.get(ref.get('name') or '') or {}
                    project = project or str(data.get('project') or data.get('pcloud_app_name') or '').strip()
                    variables.update({key: str(value) for key, value in data.items()})
            runtime.append(variables)
            mounted = set()
            for volume in workload.get('volumes') or []:
                source = volume.get('configMap') if isinstance(volume.get('configMap'), dict) else {}
                name = source.get('name') or volume.get('source') or ''
                if isinstance(name, str) and (ns['name'], name) in packages:
                    mounted.add((ns['name'], name))
            for package in mounted:
                users[package].add(workload['name'])
                if project:
                    projects.setdefault(package, set()).add(project)
    return {'packages': packages, 'users': users, 'projects': projects, 'namespaces': namespaces, 'workloads': workloads, 'runtime': runtime}


def entry(key, filename, value, meta):
    item = {'key': key}
    if filename:
        item['file'] = filename
    # A reference or an empty value is not a credential; a literal under a credential-like name is.
    secret = looks_secret(key) and bool(value) and '${' not in value
    if value == HIDDEN or secret:
        item['secret'] = True
    else:
        item['value'] = value
    info = meta.get(key) or {}
    for field in ('description', 'group', 'flow'):
        if info.get(field):
            item[field] = info[field]
    return item


def shared_values(observed, meta):
    """Split the properties of the mounted packages into environment values and project overrides.

    A property is an environment value when every mounted package carries it with one value.
    Otherwise each project receives the value of the package its workloads mount.
    """
    mounted = {package: files for package, files in observed['packages'].items() if observed['users'].get(package)}
    base, overrides, skipped = [], collections.defaultdict(list), []
    for filename in SHARED_FILES:
        keys = sorted({key for files in mounted.values() for key in files[filename]})
        for key in keys:
            values = {package: files[filename].get(key) for package, files in mounted.items()}
            distinct = set(values.values())
            if len(distinct) == 1:
                base.append(entry(key, filename, distinct.pop(), meta))
                continue
            per_project = collections.defaultdict(set)
            for package, value in values.items():
                for project in observed['projects'].get(package) or ():
                    per_project[project].add(value)
            for project, seen in sorted(per_project.items()):
                seen.discard(None)
                if len(seen) == 1:
                    overrides[project].append(entry(key, filename, seen.pop(), meta))
                elif seen:
                    skipped.append({'key': key, 'file': filename, 'project': project, 'reason': '同一项目的工作负载挂载的共享包取值不一致'})
    return base, overrides, skipped


def render_inputs(observed, meta, taken):
    """Template inputs of the environment, from its export or, failing that, its workloads."""
    inputs = []
    keys = set(TEMPLATE_INPUTS) | {key for key in meta if key.startswith(TEMPLATE_INPUT_PREFIXES)}
    variables = observed['runtime']
    for key in sorted(keys):
        name = PLATFORM_NAMES.get(key, key)
        if name in taken or looks_secret(key):
            continue
        if key in meta:
            value = meta[key]['value']
        elif key in RUNTIME_FALLBACK and variables:
            values = {item.get(key) for item in variables}
            if len(values) != 1 or None in values:
                continue
            value = values.pop()
        else:
            continue
        item = entry(name, '', value, {name: meta.get(key) or {}})
        if name != key:
            item['description'] = ('%s。' % key + item.get('description', '')).rstrip('。') + '。'
        inputs.append(item)
    return inputs


def build(args):
    site = json.loads(Path(args.site).read_text(encoding='utf-8'))
    out = Path(args.out)
    out.mkdir(parents=True, exist_ok=True)
    out.chmod(0o700)
    names = Path(args.names).read_text(encoding='utf-8') if args.names else ''
    aliases = json.loads(Path(args.aliases).read_text(encoding='utf-8')) if args.aliases else {}
    projects = json.loads(Path(args.projects).read_text(encoding='utf-8')) if args.projects else {}
    snapshots, sources = {}, []
    for path in sorted(Path(args.snapshots).glob('*.json')):
        raw = path.read_bytes()
        data = json.loads(raw)
        if data.get('format') != 'swr-cce-snapshot-v1':
            continue
        tiers = (data.get('cluster') or {}).get('tiers')
        if not isinstance(tiers, list) or len(tiers) != 1:
            raise ValueError('快照须明确一个环境级别：' + path.name)
        if tiers[0] in snapshots:
            raise ValueError('同一级别存在多份快照：' + tiers[0])
        snapshots[tiers[0]] = data
        sources.append({'name': path.name, 'sha256': hashlib.sha256(raw).hexdigest()})
    if args.exports:
        for path in sorted(Path(args.exports).glob('*.xlsx')):
            sources.append({'name': path.name, 'sha256': hashlib.sha256(path.read_bytes()).hexdigest()})
    environments, report = [], []
    for definition in site['environments']:
        tier = definition['tier']
        snapshot = snapshots.get(definition.get('snapshot') or tier)
        if snapshot is None:
            raise ValueError('缺少环境 %s 的快照' % definition['code'])
        meta = export_global(args.exports, definition['export_prefix']) if args.exports and definition.get('export_prefix') else {}
        observed = snapshot_environment(snapshot)
        base, overrides, skipped = shared_values(observed, meta)
        taken = {item['key'] for item in base} | {item['key'] for items in overrides.values() for item in items}
        inputs = render_inputs(observed, meta, taken)
        base += inputs
        baseline = 'baseline-%s.json' % definition['code'].lower()
        private_write(out / baseline, {'format': 'swr-cce-baseline-input-v1', 'snapshot': snapshot, 'display_names': names,
                                       'repository_aliases': aliases, 'project_names': projects})
        environment = {key: definition[key] for key in ('code', 'name', 'tier') if key in definition}
        for key in ('description', 'arch', 'slice', 'docker_env', 'region'):
            if definition.get(key):
                environment[key] = definition[key]
        environment['cluster'] = definition.get('cluster') or (snapshot.get('cluster') or {}).get('name') or ''
        environment['baseline'] = {'file': baseline, 'sha256': hashlib.sha256((out / baseline).read_bytes()).hexdigest()}
        environment['shared'] = base
        environment['projects'] = [{'project': project, 'name': projects.get(project, ''), 'shared': items} for project, items in sorted(overrides.items())]
        slots = deploy_architecture(args.exports, definition['export_prefix']) if args.exports and definition.get('export_prefix') else {}
        if slots:
            environment['slots'] = slots
        environments.append(environment)
        used = {item['key'] for item in base} | {item['key'] for items in overrides.values() for item in items}
        same = sum(1 for item in base if 'value' in item and meta.get(item['key'], {}).get('value') == item['value'])
        report.append({'code': definition['code'], 'namespaces': observed['namespaces'], 'workloads': observed['workloads'],
                       'packages': {'/'.join(package): sorted(observed['users'].get(package) or []) for package in sorted(observed['packages'])},
                       'environment_values': len(base) - len(inputs), 'render_inputs': len(inputs),
                       'project_overrides': {project: len(items) for project, items in sorted(overrides.items())},
                       'secret_without_value': sorted(item['key'] for item in base if item.get('secret')),
                       'export_keys': len(meta), 'export_keys_used': len(used & set(meta)), 'export_keys_unused': len(set(meta) - used),
                       'export_same_value': same, 'skipped': skipped, 'slots': slots})
    bundle = {'format': FORMAT, 'name': site.get('name') or 'site', 'sources': sources, 'environments': environments}
    private_write(out / 'site-seed.json', bundle)
    private_write(out / 'report.json', report)
    print(json.dumps({'out': str(out), 'environments': report}, ensure_ascii=False, indent=1))


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('--site', required=True, help='站点定义 JSON：environments[].code/name/tier/snapshot/export_prefix/cluster')
    parser.add_argument('--snapshots', required=True, help='swr-cce-snapshot-v1 快照目录')
    parser.add_argument('--exports', help='配置导出表目录（<前缀>-global-config-*.xlsx、<前缀>-deploy-arch-*.xlsx）')
    parser.add_argument('--names', help='应用中文名称对照')
    parser.add_argument('--aliases', help='镜像仓库别名 JSON')
    parser.add_argument('--projects', help='项目名称 JSON')
    parser.add_argument('--out', required=True, help='输出目录（权限 0700，文件 0600）')
    args = parser.parse_args()
    try:
        build(args)
    except (OSError, ValueError, KeyError, zipfile.BadZipFile) as error:
        print('生成失败：%s' % error, file=sys.stderr)
        sys.exit(1)


if __name__ == '__main__':
    main()

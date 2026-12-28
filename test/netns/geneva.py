"""Exercise path selection on an isolated LAN, router and synthetic WAN."""
from contextlib import contextmanager, ExitStack
import json
import os
import re
from pathlib import Path
import subprocess as sp
import sys
import tempfile
import time

from geneva_wan import certificate, HEALTH, TARGET

UUID = '11111111-2222-3333-4444-555555555555'
WAN = '198.51.100.2'
LAN = '192.168.77.1'
WANT = '198.51.100.1'
HELPER = Path(__file__).with_name('geneva_wan.py')
WORK = HELPER.parents[2]


def run(*args, **kw):
    return sp.check_output(list(map(str, args)), text=True, timeout=20, **kw)


def ns(side, *args, **kw):
    return run('ip', 'netns', 'exec', 'gnv-' + side, *args, **kw)


def wait(fn, seconds=25):
    end = time.monotonic() + seconds
    while time.monotonic() < end:
        try:
            if fn():
                return
        except sp.CalledProcessError:
            pass
        time.sleep(.2)
    raise RuntimeError(f'condition timed out: {fn}')


@contextmanager
def launched(side, name, *args):
    with (root / name).open('w') as log:
        p = sp.Popen(['ip', 'netns', 'exec', 'gnv-' + side, *map(str, args)], stdout=log, stderr=log)
        try:
            yield p
        finally:
            if p.poll() is None:
                p.terminate()
            try:
                p.wait(12)
            except sp.TimeoutExpired:
                p.kill()
                p.wait()
                raise


def topology(stack):
    for side in ('r', 'lan', 'wan'):
        name = 'gnv-' + side
        run('ip', 'netns', 'add', name)
        stack.callback(run, 'ip', 'netns', 'del', name)
        ns(side, 'ip', 'link', 'set', 'lo', 'up')
    for side, local, remote in [('lan', LAN, '192.168.77.10'), ('wan', WANT, WAN)]:
        dev = side + '0'
        ns('r', 'ip', 'link', 'add', dev, 'type', 'veth', 'peer', 'name', 'eth0', 'netns', 'gnv-' + side)
        for name, interface, addr in [('r', dev, local), (side, 'eth0', remote)]:
            ns(name, 'ip', 'addr', 'add', addr + '/24', 'dev', interface)
            ns(name, 'ip', 'link', 'set', interface, 'up')
        ns(side, 'ip', 'route', 'add', 'default', 'via', local)
    ns('r', 'ip', 'route', 'add', 'default', 'via', WAN)
    for addr in [TARGET, *HEALTH.values()]:
        ns('wan', 'ip', 'addr', 'add', addr + '/32', 'dev', 'lo')
    ns('r', 'sh', '-ec', 'echo 1 >/proc/sys/net/ipv4/ip_forward; echo 1 >/proc/sys/net/netfilter/nf_conntrack_acct')
    ns('r', 'iptables', '-t', 'mangle', '-N', 'UNRELATED')
    certificate(root)
    peer = {'inbounds': [{'type': 'vless', 'listen': WAN, 'listen_port': 18081, 'users': [{'uuid': UUID}]}],
            'outbounds': [{'type': 'direct'}]}
    (root / 'peer.json').write_text(json.dumps(peer))
    stack.enter_context(launched('wan', 'peer.log', WORK / 'sbserver', root / 'peer.json'))
    stack.enter_context(launched('wan', 'wan.log', sys.executable, HELPER, 'serve', root))
    wait((root / 'ready').exists)


def api(path='status', data=None):
    args = ['curl', '-fsS', '--max-time', '10', '-H', 'Authorization: Bearer synthetic-token']
    if data is not None:
        args += ['-X', 'PUT' if path == 'config' else 'POST', '-H', 'Content-Type: application/json', '-d', json.dumps(data)]
    return json.loads(ns('r', *args, 'http://127.0.0.1:8086/api/' + path))


def state():
    status = api()['geneva']
    marker = (status['state'], status['reason'], status['active_slots'])
    if marker != getattr(state, 'last', None):
        print('Geneva status:', status, flush=True)
        state.last = marker
    return status


def records():
    return [json.loads(row) for row in (root / 'wan.log').read_text().splitlines() if row.startswith('[')]


def client(host, route, dns=False, negative=False):
    start = len(records())
    try:
        ns('lan', sys.executable, HELPER, 'fetch', root, host, LAN, '0' if dns else '1')
    except sp.CalledProcessError as e:
        if e.returncode != (3 if negative else 2) or route or dns:
            raise
    else:
        assert route or dns, ('unexpected success', host)
    rows = [r for r in records()[start:] if r[:2] == ['/client', host]]
    assert len(rows) == int(bool(route)), (host, rows)
    if route:
        assert (rows[0][2] == WANT) == (route == 'direct'), (host, route, rows)


def restrict(op):
    ns('r', 'iptables', op, 'OUTPUT', '-p', 'tcp', '-d', TARGET, '--dport', '443', '-m', 'mark',
       '--mark', '0', '-j', 'REJECT', '--reject-with', 'tcp-reset')


def packets():
    text = ns('r', 'iptables', '-t', 'mangle', '-nvxL', 'POXUI_GNV_OUT')
    return sum(int(line.split()[0]) for line in text.splitlines() if re.search(r'NFQUEUE num 32[01]\b', line))


def children(proc):
    found = set()
    for file in Path(f'/proc/{proc.pid}/task').glob('*/children'):
        try:
            pids = file.read_text().split()
        except FileNotFoundError:
            continue
        for pid in pids:
            try:
                if Path(f'/proc/{pid}/comm').read_text().strip() == 'geneva':
                    found.add(int(pid))
            except FileNotFoundError:
                continue  # Transient firewall commands can already be reaped.
    return found


def resets():
    text = ns('r', 'iptables', '-nvxL', 'OUTPUT')
    return sum(int(line.split()[0]) for line in text.splitlines() if TARGET in line and 'tcp-reset' in line)


def group(target, domain):
    return {'name': domain, 'target': target, 'entries': [domain]}


@contextmanager
def daemon(case, groups, vpn=True, available=True):
    folder = root / case
    folder.mkdir()
    (folder / 'token').write_text('synthetic-token\n')
    config = {'api': {'listen': '127.0.0.1:8086', 'token_file': str(folder / 'token')},
              'lan': {'interface': 'lan0', 'wan': 'wan0'}, 'intercept': {'mode': 'tproxy'},
              'dns': {'listen': '0.0.0.0:5354', 'upstreams': ['udp://' + WAN + ':53']},
              'geoip': {'databases': [{'id': 'dbip', 'enabled': False}]},
              'networks': [{'name': 'lan', 'cidr': '192.168.77.0/24', 'mode': 'split'}],
              'connections': [{'id': 'proxy', 'type': 'link', 'disabled': not vpn,
                               'link': f'vless://{UUID}@{WAN}:18081?type=tcp&security=none'}],
              'geneva': {'enabled': True, 'workers': 2}, 'groups': groups}
    path = folder / 'config.yaml'
    path.write_text(json.dumps(config))
    print('Geneva:', case, flush=True)
    with launched('r', 'daemon.log', 'env', 'SSL_CERT_FILE=' + str(root / 'ca.pem'), WORK / 'poxui',
                  '-config', path, '-rule-sets', folder / 'rules', '-watch', '1s',
                  '-iptables', '/usr/sbin/iptables', '-iptables-restore', '/usr/sbin/iptables-restore') as proc:
        def ready():
            if proc.poll() is not None:
                raise RuntimeError('daemon exited')
            return api()['firewall'] and (state()['state'] == 'idle' if available else state()['reason'] == 'firewall')
        wait(ready)
        yield proc
        running = children(proc)
    assert proc.returncode == 0, proc.returncode
    assert not any(Path(f'/proc/{pid}').exists() for pid in running)
    for table in ('mangle', 'raw'):
        rules = ns('r', 'iptables', '-t', table, '-S')
        assert 'POXUI_GNV' not in rules and (table != 'mangle' or 'UNRELATED' in rules), rules
    if ns('r', 'sh', '-c', 'test ! -e /proc/net/netfilter/nfnetlink_queue || echo present'):
        assert not ns('r', 'cat', '/proc/net/netfilter/nfnetlink_queue').strip()


def no_queue():
    ns('r', 'sh', '-ec', 'test ! -e /proc/net/netfilter/nfnetlink_queue')
    with daemon('no-queue', [group('geneva', 'example.test')], available=False):
        restrict('-I')
        client('auto.example.test', 'vpn')
        wait(lambda: state()['detection']['confirmed'] == 1 and state()['state'] == 'unavailable')
        client('auto.example.test', 'vpn')
        assert state()['active_slots'] == 0
    print('PASS: VLESS fallback without NFQUEUE')


def verify():
    with daemon('empty', []) as proc:
        client('found.test', None, dns=True)
        client('healthy.test', 'direct')
        assert not any(row[0] == '/' for row in records())
        assert state()['queued'] == packets() == 0
        restrict('-I')
        client('found.test', None)
        wait(lambda: state()['active_slots'] == 1 and state()['state'] == 'idle')
        assert state()['detection']['confirmed'] == 1
        assert resets() == 3, 'expected one failed client dial and two direct probes'
        assert ['dns', 'found.test', WANT] in records()
        assert sum(r[:2] == ['/', 'found.test'] and r[2] != WANT for r in records()) == 1
        before = packets()
        client('found.test', 'direct')
        assert packets() > before
        # The next name must pass its own probe on the existing slot.
        original = children(proc)
        client('other.test', None)
        wait(lambda: state()['reused'] == 1)
        assert children(proc) == original and len(original) == 1
        assert state()['strategies'][0]['domains'] == 2
        client('other.test', 'direct')
        # With no surviving runtime, history must win before library search.
        os.kill(original.pop(), 9)
        wait(lambda: state()['active_slots'] == 0)
        client('saved.example.test', None)
        wait(lambda: state()['reused'] == 2)
        client('saved.example.test', 'direct')
        assert state()['strategies'][0]['domains'] == 3
        api('geneva/strategies/clear', {})
        assert not state()['strategies']
        restrict('-D')
        before = state()['decisions']['geneva']
        client('healthy.test', 'direct')
        assert state()['decisions']['geneva'] == before and not api('config').get('groups')
        ns('r', 'iptables', '-t', 'mangle', '-D', 'OUTPUT', '-j', 'POXUI_GNV_OUT')
        wait(lambda: ns('r', 'iptables', '-t', 'mangle', '-C', 'OUTPUT', '-j', 'POXUI_GNV_OUT') == '')
    with daemon('no-vpn', [], False):
        client('one.test', 'direct')
        restrict('-I')
        client('other.test', None)
        wait(lambda: state()['detection']['inconclusive'] == 1)
        assert not state()['active_slots']
        client('two.test', 'direct')
        client('found.test', None)
        wait(lambda: state()['active_slots'] == 1 and state()['state'] == 'idle')
        assert state()['detection']['probable'] == 1
        client('found.test', 'direct')
        restrict('-D')
    groups = [group('geneva', 'example.test'), group('vpn-only', 'vpn.example.test'),
              group('direct-only', 'direct.example.test'), group('block', 'deny.example.test')]
    with daemon('groups', groups) as proc:
        client('open.example.test', 'vpn')
        wait(lambda: state()['detection']['reachable'] == 1)
        client('open.example.test', 'direct')
        restrict('-I')
        client('auto.example.test', 'vpn')
        wait(lambda: state()['active_slots'] == 1 and state()['state'] == 'idle')
        before = packets()
        client('auto.example.test', 'direct')
        assert packets() > before
        restrict('-D')
        before = len(records())
        client('vpn.example.test', 'vpn')
        client('direct.example.test', 'direct')
        client('deny.example.test', None, negative=True)
        assert not any(r[0] == '/' for r in records()[before:])
        pids = children(proc)
        assert len(pids) == 1
        os.kill(pids.pop(), 9)
        wait(lambda: state()['active_slots'] == 0)
        client('auto.example.test', 'vpn')
        restrict('-I')
        client('slow.example.test', 'vpn')
        wait(lambda: state()['state'] == 'searching')
        api('geneva/pause', {})
        wait(lambda: state()['state'] == 'paused')
        wait(lambda: not children(proc))
        before = len(records())
        client('new.example.test', 'vpn')
        assert not state()['queued'] and not any(r[0] == '/' for r in records()[before:])
        api('geneva/resume', {})
        assert not state()['queued']
        restrict('-D')
        cfg = api('config')
        cfg['connections'][0]['disabled'] = True
        api('config', cfg)
        client('vpn.example.test', None)
        client('new.example.test', None)
    with daemon('apply', groups) as proc:
        restrict('-I')
        client('slow.example.test', 'vpn')
        wait(lambda: state()['state'] == 'searching')
        cfg = api('config')
        cfg['groups'].append(group('vpn-only', 'slow.example.test'))
        cfg['dns'].update(route='connection', connection='proxy', failure='strict',
                          upstreams=['tls://' + WAN + ':853'])
        api('config', cfg)
        wait(lambda: not children(proc) and state()['state'] == 'idle')
        restrict('-D')
        before = len(records())
        client('slow.example.test', 'vpn')
        client('vpn.example.test', 'vpn')
        assert any(r[:2] == ['dns', 'vpn.example.test'] and r[2] != WANT for r in records()[before:])
        assert not any(r[0] == '/' for r in records()[before:])
        cfg = api('config')
        cfg['dns']['upstreams'] = ['tls://' + WAN + ':5555']
        api('config', cfg)
        before = len(records())
        client('failure.example.test', None, negative=True)
        assert not any(r[1] == 'failure.example.test' for r in records()[before:])
    ns('r', 'sh', '-ec', 'echo 0 >/proc/sys/net/netfilter/nf_conntrack_acct')
    with daemon('unavailable', groups, available=False):
        assert state()['state'] == 'unavailable'
        client('vpn.example.test', 'vpn')
    print('PASS: isolated Geneva and VLESS paths, DNS, policy and cleanup')


if __name__ == '__main__':
    with tempfile.TemporaryDirectory() as tmp, ExitStack() as stack:
        root = Path(tmp)
        topology(stack)
        try:
            if sys.argv[1:] == ['--no-queue']:
                no_queue()
            else:
                verify()
        except Exception:
            for path in root.glob('*.log'):
                print(path.name, path.read_text()[-2400:])
            raise

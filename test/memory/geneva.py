"""256 MiB certification: measure the router cgroup from outside it."""
import argparse
import json
from pathlib import Path
import signal
import statistics
import sys
import threading
import time

import micro
import protocol
import scenario

MIB = 1024 * 1024
WAN = Path(__file__).with_name('geneva_wan.py')
RUNTIME_HOSTS = ('auto.example.test', 'second.example.test')


def counters(path):
    return {name: int(value) for name, value in (s.split() for s in path.read_text().splitlines())}


def verify_sample(row):
    events = row['events']
    if events['oom'] or events['oom_kill']:
        raise micro.MicroError('router cgroup OOM')
    if not 0 < row['current'] <= row['peak'] <= 128 * MIB:
        raise micro.MicroError('missing or excessive cgroup peak')
    if sum(p['role'] == 'daemon' for p in row['processes']) != 1 or row['cpu']['usage_usec'] <= 0:
        raise micro.MicroError('missing process or CPU evidence')
    rss = 0
    for p in row['processes']:
        if p.get('cpu_ticks', -1) < 0:
            raise micro.MicroError('missing process CPU counters')
        if not 0 < p['rss'] <= p['hwm']:
            raise micro.MicroError('missing or inconsistent process RSS/VmHWM')
        rss += p['rss']
    if rss > 96 * MIB:
        raise micro.MicroError('combined RSS exceeds 96 MiB')


def sample(root, daemon):
    row = {'time': time.monotonic(), 'processes': [], 'events': counters(root / 'memory.events'),
           'cpu': counters(root / 'cpu.stat'), 'current': int((root / 'memory.current').read_text()),
           'peak': int((root / 'memory.peak').read_text())}
    pids = (root / 'cgroup.procs').read_text().split()
    if str(daemon) not in pids:
        raise micro.MicroError('daemon left the measured cgroup')
    for pid in pids:
        proc = Path('/proc') / pid
        try:
            argv = (proc / 'cmdline').read_bytes().split(b'\0')
            info = (proc / 'status').read_text().splitlines()
            # The comm field can contain spaces and parentheses. The suffix
            # starts at field 3 (state), with utime and stime at 14 and 15.
            stat = (proc / 'stat').read_text().rsplit(')', 1)[1].split()
        except (FileNotFoundError, ProcessLookupError):
            if pid in (root / 'cgroup.procs').read_text().split():
                raise
            continue
        mem = {s.split(':')[0]: int(s.split()[1]) * 1024 for s in info if s.startswith(('VmRSS:', 'VmHWM:'))}
        if not mem and (stat[0] == 'Z' or pid not in (root / 'cgroup.procs').read_text().split()):
            continue
        if int(pid) == daemon:
            role = 'daemon'
        elif argv[0].endswith(b'/geneva') and len(argv) > 1:
            role = argv[1].decode()
        else:
            role = 'other'
        row['processes'].append({'pid': int(pid), 'role': role, 'rss': mem['VmRSS'], 'hwm': mem['VmHWM'],
                                 'cpu_ticks': int(stat[11]) + int(stat[12])})
    return row


class GenevaFixture(micro.MicroFixture):
    def configuration(self):
        config, server = super().configuration()
        config['geneva'] = {'enabled': True, 'processes': self.args.processes,
                            'workers': self.args.workers, 'timeout_seconds': 15}
        config['groups'].append({'name': 'Geneva', 'target': 'geneva', 'entries': ['example.test']})
        self.handshake.mkdir(parents=True, exist_ok=True)
        self.execute(self.router, 'sysctl', '-w', 'net.netfilter.nf_conntrack_acct=1')
        self.execute(self.wan, sys.executable, WAN, 'cert', self.handshake)
        self.launch(self.wan, 'geneva-wan', sys.executable, WAN, 'serve', self.handshake)
        scenario.wait_for((self.handshake / 'ready').exists, 10, 'isolated WAN')
        from geneva_wan import SECOND
        self.ip(self.wan, 'addr', 'add', SECOND + '/32', 'dev', 'lo')
        self.execute(self.router, 'iptables', '-I', 'OUTPUT', '-d', micro.CONTROL, '-p', 'tcp',
                     '--dport', '443', '-m', 'mark', '--mark', '0', '-j', 'REJECT', '--reject-with', 'tcp-reset')
        # The second name lives on its own WAN IP. Its direct path fails, and
        # the first slot's mark fails there too, so its probe must find a
        # different strategy and fill the second slot.
        # choose() allocates slot 321 first. Leave 320 usable for confirmation.
        for mark in ('0', '0x11000000'):
            self.execute(self.router, 'iptables', '-I', 'OUTPUT', '-d', SECOND, '-p', 'tcp',
                         '--dport', '443', '-m', 'mark', '--mark', mark, '-j', 'REJECT',
                         '--reject-with', 'tcp-reset')
        return config, server

    def status(self):
        status = self.api('status')['geneva']
        self.evidence['api'].append({'time': time.monotonic(), 'status': status})
        return status

    def fetch(self, name):
        response = self.execute(self.client, sys.executable, WAN, 'fetch', self.handshake, name, '192.168.77.1', '1')
        self.evidence['probes'].append({'host': name, 'time': time.monotonic(), **json.loads(response)})

    def queue_counts(self):
        rules = self.execute(self.router, 'iptables', '-t', 'mangle', '-nvxL', 'POXUI_GNV_OUT')
        return [int(line.split()[0]) for line in rules.splitlines() if 'NFQUEUE' in line]

    def monitor(self, result):
        self.evidence = result['geneva'] = {'api': [], 'probes': [], 'samples': []}
        membership = Path(f'/proc/{self.daemon_pid}/cgroup').read_text().splitlines()
        path = next(line[3:] for line in membership if line.startswith('0::/'))
        if self.args.router_id not in path:
            raise micro.MicroError('router cgroup identity mismatch')
        root = Path('/sys/fs/cgroup') / path.lstrip('/')
        self.stop = threading.Event()
        self.errors = []

        def watch():
            try:
                while not self.stop.is_set():
                    row = sample(root, self.daemon_pid)
                    self.evidence['samples'].append(row)
                    verify_sample(row)
                    self.stop.wait(.1)
            except Exception as exc:
                self.errors.append(exc)

        sampler = threading.Thread(target=watch)
        sampler.start()
        self.cleanup.add(lambda: self.join(sampler))

    def join(self, thread):
        self.stop.set()
        thread.join(timeout=10)
        if thread.is_alive() or self.errors:
            raise micro.MicroError('Geneva sampling failed: ' + str(self.errors))
        if 'load_end' in self.evidence:
            self.evidence['rss'] = rss_summary(self.evidence)

    def prepare_slots(self):
        self.fetch('auto.example.test')
        scenario.wait_for(lambda: self.status()['active_slots'] == 1 and self.status()['state'] == 'idle',
                          25, 'confirmed runtime slot')
        self.fetch('second.example.test')
        scenario.wait_for(lambda: self.status()['active_slots'] == 2 and self.status()['state'] == 'idle',
                          40, 'second confirmed runtime slot')

    def start_load(self):
        self.prepare_slots()
        self.start_searches('slow')

    def start_searches(self, prefix):
        self.evidence['before'] = self.queue_counts()
        self.evidence.update(processes=self.args.processes, workers=self.args.workers)
        for lane in range(self.args.processes):
            self.fetch(f'{prefix}{lane}.example.test')
        self.end_load = threading.Event()

        def traffic():
            try:
                while not self.end_load.is_set():
                    for host in RUNTIME_HOSTS:
                        self.fetch(host)
                    self.status()
                    self.end_load.wait(.4)
            except Exception as exc:
                self.errors.append(exc)

        self.client_thread = threading.Thread(target=traffic)
        self.client_thread.start()
        self.cleanup.add(self.stop_load)
        self.evidence['load_start'] = time.monotonic()

    def stop_load(self):
        self.end_load.set()
        self.client_thread.join(timeout=10)
        if self.client_thread.is_alive() or self.errors:
            raise micro.MicroError('Geneva traffic failed: ' + str(self.errors))


def full_concurrency(row, n):
    return (sum(p['role'] == 'run' for p in row['processes']) == 2 and
            sum(p['role'] in ('eval', 'evolve') for p in row['processes']) == n)


def rss_summary(ev):
    """Report summed RSS, not unique physical memory. Never filter the gate."""
    start, end = ev['load_start'], ev['load_end']
    groups = {'all': [], 'before_load': [], 'loaded': [], 'full_concurrency': []}
    for row in ev['samples']:
        value = sum(p['rss'] for p in row['processes'])
        groups['all'].append(value)
        if row['time'] < start:
            groups['before_load'].append(value)
        elif row['time'] <= end:
            groups['loaded'].append(value)
            if full_concurrency(row, ev['processes']):
                groups['full_concurrency'].append(value)

    result = {}
    for phase, values in groups.items():
        if not values:
            raise micro.MicroError('missing RSS samples: ' + phase)
        values.sort()
        # Nearest rank: ceil(0.95 * n) - 1, including short samples.
        result[phase] = {'samples': len(values), 'peak_bytes': values[-1],
                         'median_bytes': statistics.median(values),
                         'p95_bytes': values[(95 * len(values) - 1) // 100]}
    return result


def check_load(ev):
    start, end = ev['load_start'], ev['load_end']
    n = ev['processes']
    overlap = [row['time'] for row in ev['samples'] if start <= row['time'] <= end and
               full_concurrency(row, n)]
    for host in RUNTIME_HOSTS:
        if not any(p['host'] == host and p['bytes'] == 65536 and
                   any(abs(t - p['time']) <= .2 for t in overlap) for p in ev['probes']):
            raise micro.MicroError('no verified concurrent runtime and search traffic: ' + host)
    before, after = ev['before'], ev['after']
    if len(before) != 5 or len(after) != 5 or any(after[i] <= before[i] for i in range(2 + n)):
        raise micro.MicroError('missing runtime or search queue traffic')
    last = ev['api'][-1]['status']
    if (last['decisions']['geneva'] < 2 or last['detection']['confirmed'] < 2 + n or
            last['active_slots'] != 2 or len(last['strategies']) < 2):
        raise micro.MicroError('Geneva fallback cannot certify two working slots')
    if not any(start <= r['time'] <= end and r['status']['active_searches'] == n and
               r['status']['effective_workers'] == ev['workers'] for r in ev['api']):
        raise micro.MicroError('missing configured-worker search')


def observe(fixture, result, phase):
    micro.record_cgroup(fixture, result, phase)
    if phase == 'cold':
        fixture.monitor(result)
    elif phase == 'loaded':
        fixture.stop_load()
        fixture.evidence['load_end'] = time.monotonic()
        fixture.evidence['after'] = fixture.queue_counts()
        fixture.status()
        check_load(fixture.evidence)
    elif phase == 'reapplied':
        if result['apply_count'] != 10:
            raise micro.MicroError('incomplete Apply sequence')
        if result['router_cgroup']['reapplied']['peak_bytes'] > 128 * MIB:
            raise micro.MicroError('router cgroup peak exceeded')


def verify_routing(fixture, evidence):
    config = fixture.api('config')
    config['geneva']['enabled'] = False
    fixture.api('config', config)
    disabled = time.monotonic()

    def drained():
        row = fixture.evidence['samples'][-1]
        return (row['time'] > disabled and len(row['processes']) == 1 and
                fixture.status()['state'] == 'disabled' and
                not fixture.execute(fixture.router, 'cat', '/proc/net/netfilter/nfnetlink_queue').strip() and
                all('POXUI_GNV' not in fixture.execute(fixture.router, 'iptables', '-t', table, '-S')
                    for table in ('mangle', 'raw')))

    scenario.wait_for(drained, 10, 'empty Geneva queues, rules and children')
    # Restore the original Micro policy for its raw-IP echo checks. Merely
    # disabling search keeps the Geneva group's DNS fallback on the VPN,
    # including the control IP shared with the HTTPS fixture.
    config = fixture.api('config')
    config['groups'] = [g for g in config['groups'] if g['target'] != 'geneva']
    fixture.api('config', config)
    micro.verify_routing(fixture, evidence)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for key in ('binary', 'server', 'output', 'router-id', 'handshake', 'geo-mode', 'geo-size'):
        parser.add_argument('--' + key, required=True)
    parser.add_argument('--router-pid', type=int, required=True)
    parser.add_argument('--processes', type=int, default=2, choices=(1, 2, 3))
    parser.add_argument('--workers', type=int, default=1, choices=(1, 2))
    parser.set_defaults(scenario='vless', geo_matrix=False)
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    protocol.run(parser.parse_args(), micro.new_result(), GenevaFixture, micro.check_sample,
                 verify_routing, observe_phase=observe, after_ready=lambda fixture, _: fixture.start_load())


if __name__ == '__main__':
    main()

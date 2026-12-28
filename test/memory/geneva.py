"""256 MiB certification: measure the router cgroup from outside it."""
import argparse
import json
from pathlib import Path
import signal
import sys
import threading
import time

import micro
import protocol
import scenario

MIB = 1024 * 1024
WAN = Path(__file__).with_name('geneva_wan.py')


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
        config['geneva'] = {'enabled': True, 'workers': 2, 'timeout_seconds': 15}
        config['groups'].append({'name': 'Geneva', 'target': 'geneva', 'entries': ['example.test']})
        self.handshake.mkdir(parents=True, exist_ok=True)
        self.execute(self.router, 'sysctl', '-w', 'net.netfilter.nf_conntrack_acct=1')
        self.execute(self.wan, sys.executable, WAN, 'cert', self.handshake)
        self.launch(self.wan, 'geneva-wan', sys.executable, WAN, 'serve', self.handshake)
        scenario.wait_for((self.handshake / 'ready').exists, 10, 'isolated WAN')
        self.execute(self.router, 'iptables', '-I', 'OUTPUT', '-d', micro.CONTROL, '-p', 'tcp',
                     '--dport', '443', '-m', 'mark', '--mark', '0', '-j', 'REJECT', '--reject-with', 'tcp-reset')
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

    def start_load(self):
        self.fetch('auto.example.test')
        scenario.wait_for(lambda: self.status()['active_slots'] == 1 and self.status()['state'] == 'idle',
                          25, 'confirmed runtime slot')
        self.evidence['before'] = self.queue_counts()
        self.fetch('slow.example.test')
        self.end_load = threading.Event()

        def traffic():
            try:
                while not self.end_load.is_set():
                    self.fetch('auto.example.test')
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


def check_load(ev):
    start, end = ev['load_start'], ev['load_end']
    overlap = [row['time'] for row in ev['samples'] if start <= row['time'] <= end and
               any(p['role'] == 'run' for p in row['processes']) and
               any(p['role'] in ('eval', 'evolve') for p in row['processes'])]
    if not any(p['host'] == 'auto.example.test' and p['bytes'] == 65536 and
               any(abs(t - p['time']) <= .2 for t in overlap) for p in ev['probes']):
        raise micro.MicroError('no verified concurrent Geneva runtime and search traffic')
    before, after = ev['before'], ev['after']
    if len(before) != 3 or len(after) != 3 or sum(after[:2]) <= sum(before[:2]) or after[2] <= before[2]:
        raise micro.MicroError('missing runtime or search queue traffic')
    last = ev['api'][-1]['status']
    if last['decisions']['geneva'] < 1 or last['detection']['confirmed'] < 2 or last['active_slots'] != 1:
        raise micro.MicroError('Geneva fallback cannot certify a working slot')
    if not any(start <= r['time'] <= end and r['status']['state'] == 'searching' and
               r['status']['effective_workers'] == 2 for r in ev['api']):
        raise micro.MicroError('missing two-worker search')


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
    parser.set_defaults(scenario='vless', geo_matrix=False)
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    protocol.run(parser.parse_args(), micro.new_result(), GenevaFixture, micro.check_sample,
                 verify_routing, observe_phase=observe, after_ready=lambda fixture, _: fixture.start_load())


if __name__ == '__main__':
    main()

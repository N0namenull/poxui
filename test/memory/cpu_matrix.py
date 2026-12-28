"""One fixed-rate comparison in a fresh router cgroup, not a memory certification."""
import argparse
import os
from pathlib import Path
import signal
import time

import geneva
import micro
import protocol
import scenario


class Fixture(geneva.GenevaFixture):
    def configuration(self):
        if self.args.processes == 0:
            return micro.MicroFixture.configuration(self)
        return super().configuration()


def summarize(rows, ticks):
    if len(rows) < 2:
        raise micro.MicroError('missing CPU interval')
    elapsed = rows[-1]['time'] - rows[0]['time']
    cpu = rows[-1]['cpu']['usage_usec'] - rows[0]['cpu']['usage_usec']
    if elapsed <= 0 or cpu < 0:
        raise micro.MicroError('invalid cgroup CPU counters')
    # /proc/PID/stat aggregates threads. Count only observed ticks; the last
    # fraction before a process exits is not recoverable from procfs.
    roles = {}
    previous = {}
    for i, row in enumerate(rows):
        for p in row['processes']:
            key = p['pid'], p['role']
            value = p['cpu_ticks']
            delta = value - previous.get(key, 0 if i else value)
            if delta < 0:
                raise micro.MicroError('process CPU counter decreased')
            roles[p['role']] = roles.get(p['role'], 0) + delta
            previous[key] = value
    result = {'seconds': elapsed, 'samples': len(rows), 'cpu_pct': cpu / elapsed / 20000,
              'throttled': rows[-1]['cpu']['nr_throttled'] - rows[0]['cpu']['nr_throttled'],
              'role_pct': {role: value * 50 / ticks / elapsed for role, value in roles.items()}}
    if 'verified' in rows[0]:
        duration = rows[-1]['published'] - rows[0]['published']
        verified = rows[-1]['verified'] - rows[0]['verified']
        if duration <= 0 or verified <= 0:
            raise micro.MicroError('no verified throughput')
        result['mbps'] = verified * 8 / duration / 1e6
    return result


def benchmark(f, result):
    args = f.args
    ticks = os.sysconf('SC_CLK_TCK')
    result.update(profile=args.profile, target=args.mbps, round=args.round, ticks=ticks, phases={}, rows={})
    f.evidence = result['geneva'] = {'api': [], 'probes': []}
    f.errors = []
    path, = [v[3:] for v in Path(f'/proc/{f.daemon_pid}/cgroup').read_text().splitlines() if v.startswith('0::/')]
    if args.router_id not in path:
        raise micro.MicroError('wrong CPU cgroup')
    root = Path('/sys/fs/cgroup') / path.lstrip('/')
    traffic = None

    def measure(name, seconds, searching=False):
        rows = result['rows'][name] = []
        end = time.monotonic() + seconds
        while time.monotonic() < end:
            f.healthy()
            row = geneva.sample(root, f.daemon_pid)
            geneva.verify_sample(row)
            if traffic:
                state = protocol.read_state(traffic[1])
                protocol.validate_load(state, time.monotonic())
                row.update(verified=state['tcp_bytes'], published=state['published_at'])
            rows.append(row)
            if searching and len(rows) % 4 == 0:
                status = f.status()
                if status['detection']['confirmed'] >= 2 + args.processes and not status['jobs']:
                    break
            time.sleep(.1)
        else:
            if searching:
                raise micro.MicroError('search did not finish')
        result['phases'][name] = summarize(rows, ticks)

    if args.processes:
        f.prepare_slots()
    measure('idle', 3)
    traffic = protocol.launch_traffic(f, args.mbps)
    protocol.wait_ready(f, traffic)
    if args.processes:
        f.start_searches('cpu-search')
        measure('search', 30, True)
        rows = result['rows']['search']
        f.evidence.update(load_end=time.monotonic(), after=f.queue_counts(), samples=rows)
        f.status()
        geneva.check_load(f.evidence)
        del f.evidence['samples']
        if not {'run', 'eval', 'evolve'} <= result['phases']['search']['role_pct'].keys():
            raise micro.MicroError('missing runtime, evaluation or evolution CPU evidence')
        after_start = time.monotonic()
        measure('after', 5)
        f.stop_load()
        for host in geneva.RUNTIME_HOSTS:
            if not any(probe['host'] == host and probe['time'] >= after_start and probe['bytes'] == 65536
                       for probe in f.evidence['probes']):
                raise micro.MicroError('missing runtime traffic after search')
        if f.status()['active_slots'] != 2 or any(p['role'] in ('eval', 'evolve')
                for row in result['rows']['after'] for p in row['processes']):
            raise micro.MicroError('invalid steady state after search')
    else:
        measure('vless', 8)
    protocol.stop_traffic(f, traffic)
    protocol.validate_final(protocol.read_state(traffic[1]))
    protocol.wait_drained(f)


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    for key in ('binary', 'server', 'output', 'router-id', 'handshake', 'geo-mode', 'geo-size', 'profile'):
        parser.add_argument('--' + key, required=True)
    for key in ('round', 'mbps', 'router-pid'):
        parser.add_argument('--' + key, type=int, required=True)
    parser.set_defaults(scenario='vless', geo_matrix=False)
    args = parser.parse_args()
    if args.profile == 'direct':
        args.processes, args.workers = 2, 1
        from direct_geneva import direct_benchmark
        def benchmark(fixture, result):
            direct_benchmark(fixture, result, summarize)
    else:
        args.processes, args.workers = (0, 0) if args.profile == 'vless' else map(int, args.profile.split('x'))
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    protocol.run(args, {}, Fixture, benchmark=benchmark)

"""A healthy daemon alone cannot certify the combined memory profile."""
import unittest

import cpu_matrix
import direct_geneva
import geneva
from micro import MicroError


class GenevaGateTests(unittest.TestCase):
    def test_bulk_requires_two_slots_and_no_fallback(self):
        before = {'decisions': {'geneva': 1, 'vpn': 2}}
        after = {'active_slots': 2, 'jobs': [], 'decisions': {'geneva': 9, 'vpn': 2}}
        counts = [48, 48, 0, 0, 0]
        direct_geneva.verify_route(before, after, counts, 8)
        for changes, packets in [({'active_slots': 1}, counts),
                                 ({'decisions': {'geneva': 8, 'vpn': 3}}, counts),
                                 ({}, [96, 0, 0, 0, 0]), ({}, [48, 48, 1, 0, 0])]:
            with self.assertRaises(MicroError):
                direct_geneva.verify_route(before, {**after, **changes}, packets, 8)

    def test_cpu_uses_two_core_quota_and_verified_payload(self):
        def row(t, usage, ticks):
            return {'time': t, 'cpu': {'usage_usec': usage, 'nr_throttled': 0},
                    'published': t, 'verified': t * 125_000_000,
                    'processes': [{'pid': pid, 'role': role, 'cpu_ticks': n} for pid, role, n in ticks]}

        rows = [row(1, 200000, [(1, 'daemon', 100), (2, 'run', 25)]),
                row(2, 700000, [(1, 'daemon', 130), (2, 'run', 30), (3, 'eval', 10)]),
                row(3, 1200000, [(1, 'daemon', 160), (2, 'run', 35), (4, 'evolve', 4)])]
        result = cpu_matrix.summarize(rows, 100)
        self.assertEqual(result['cpu_pct'], 25)
        self.assertEqual(result['mbps'], 1000)
        self.assertEqual(result['role_pct'], {'daemon': 15, 'run': 2.5, 'eval': 2.5, 'evolve': 1})
        rows[-1]['verified'] = rows[0]['verified']
        with self.assertRaisesRegex(MicroError, 'throughput'):
            cpu_matrix.summarize(rows, 100)
    def test_combined_limits_and_missing_samples(self):
        mib = geneva.MIB
        row = {'events': {'oom': 0, 'oom_kill': 0}, 'current': 100 * mib, 'peak': 128 * mib,
               'cpu': {'usage_usec': 1024},
               'processes': [{'role': role, 'rss': n * mib, 'hwm': n * mib, 'cpu_ticks': 0}
                             for role, n in [('daemon', 64), ('run', 24), ('eval', 8)]]}
        geneva.verify_sample(row)
        for change in ({'peak': 128 * mib + 1}, {'processes': []}, {'current': 0},
                       {'events': {'oom': 1, 'oom_kill': 0}}, {'events': {'oom': 0, 'oom_kill': 1}},
                       {'processes': row['processes'][1:]},
                       {'processes': [{'role': 'daemon', 'rss': 4096, 'hwm': 4096}]},
                       {'processes': row['processes'] + [{'role': 'run', 'rss': 4096, 'hwm': 4096, 'cpu_ticks': 1}]}):
            with self.subTest(change=change), self.assertRaises(MicroError):
                geneva.verify_sample({**row, **change})

    def test_rss_separates_startup_load_and_full_concurrency(self):
        def row(t, value, roles):
            return {'time': t, 'processes': [{'role': role, 'rss': value} for role in roles]}

        roles = ['daemon', 'run', 'run', 'eval', 'evolve', 'other']
        rows = [row(0, 40, ['daemon', 'other']), row(1, 25, ['daemon', 'run', 'eval'])]
        rows.extend(row(t, t, roles) for t in range(2, 22))
        rows.append(row(22, 150, ['daemon']))
        ev = {'load_start': 1, 'load_end': 21, 'processes': 2, 'samples': rows}
        rss = geneva.rss_summary(ev)
        self.assertEqual(rss['all']['peak_bytes'], 150)
        self.assertEqual(rss['before_load']['peak_bytes'], 80)
        self.assertEqual(rss['loaded']['samples'], 21)
        self.assertEqual(rss['full_concurrency'], {
            'samples': 20, 'median_bytes': 69, 'p95_bytes': 120, 'peak_bytes': 126})
        with self.assertRaisesRegex(MicroError, 'full_concurrency'):
            geneva.rss_summary({**ev, 'processes': 3})

    def test_load_requires_simultaneous_verified_traffic(self):
        workers = [{'role': 'run'}] * 2 + [{'role': 'eval'}] * 3
        evidence = {'load_start': 1, 'load_end': 4, 'before': [1]*5, 'after': [2]*5,
                    'workers': 2, 'processes': 3,
                    'samples': [{'time': t, 'processes': workers} for t in (2, 2.5, 3)],
                    'probes': [{'time': 2.5, 'host': host, 'bytes': 65536} for host in geneva.RUNTIME_HOSTS],
                    'api': [{'time': 2.5, 'status': {'active_searches': 3, 'effective_workers': 2,
                             'decisions': {'geneva': 2}, 'detection': {'confirmed': 5},
                             'active_slots': 2, 'strategies': ['a', 'b']}}]}
        geneva.check_load(evidence)
        for change in ({'after': [1, 2, 2, 2, 2]}, {'after': [2, 2, 2, 2, 1]}, {'probes': []},
                       {'samples': [{'time': 2.5, 'processes': workers[:-1]}]},
                       {'load_end': 2}, {'samples': [{'time': 2, 'processes': workers[:1]}]}):
            with self.subTest(change=change), self.assertRaises(MicroError):
                geneva.check_load({**evidence, **change})

"""A healthy daemon alone cannot certify the combined memory profile."""
import unittest

import geneva
from micro import MicroError


class GenevaGateTests(unittest.TestCase):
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

    def test_load_requires_simultaneous_verified_traffic(self):
        workers = [{'role': 'run'}, {'role': 'eval'}]
        evidence = {'load_start': 1, 'load_end': 4, 'before': [0, 0, 1], 'after': [0, 2, 4],
                    'samples': [{'time': t, 'processes': workers} for t in (2, 2.5, 3)],
                    'probes': [{'time': 2.5, 'host': 'auto.example.test', 'bytes': 65536}],
                    'api': [{'time': 2.5, 'status': {'state': 'searching', 'effective_workers': 2,
                                        'decisions': {'geneva': 1}, 'detection': {'confirmed': 2}, 'active_slots': 1}}]}
        geneva.check_load(evidence)
        for change in ({'after': [0, 0, 2]}, {'after': [1, 0, 1]}, {'probes': []},
                       {'load_end': 2}, {'samples': [{'time': 2, 'processes': workers[:1]}]}):
            with self.subTest(change=change), self.assertRaises(MicroError):
                geneva.check_load({**evidence, **change})

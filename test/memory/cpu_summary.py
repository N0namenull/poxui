"""Summarize all 72 measured runs. No substitution for missing repeats."""
import json
from pathlib import Path
from statistics import median
import sys


def summarize(root):
    report = []
    print('### Router CPU (% of two cores), median of three independent runs')
    print('TCP Mbps are verified echo payload in one direction. Role estimates use sampled process ticks; a zero may be below resolution.')
    print('|Target|Profile|Phase|Mbps|CPU %|Daemon|run|eval|evolve|Throttled periods (sum)|')
    print('|---:|---|---|---:|---:|---:|---:|---:|---:|---:|')
    for rate in (50, 100, 300, 1000):
        for profile in ('vless', '1x1', '1x2', '2x1', '2x2', '3x2'):
            runs = []
            for i in (1, 2, 3):
                run = json.loads((root / f'{profile}-{rate}-{i}/micro.json').read_text())
                if not run['success'] or (run['target'], run['profile'], run['round']) != (rate, profile, i):
                    raise ValueError('invalid comparison run')
                runs.append(run['phases'])
            for name in (('idle', 'vless') if profile == 'vless' else ('idle', 'search', 'after')):
                rows = [run[name] for run in runs]
                values = {'mbps': median(row['mbps'] for row in rows) if name != 'idle' else None,
                          'cpu_pct': median(row['cpu_pct'] for row in rows)}
                for role in ('daemon', 'run', 'eval', 'evolve'):
                    values[role] = (median(row['role_pct'][role] for row in rows)
                                    if all(role in row['role_pct'] for row in rows) else None)
                throttled = sum(row['throttled'] for row in rows)
                report.append(dict(target=rate, profile=profile, phase=name, **values, throttled=throttled))
                text = '|'.join('—' if v is None else f'{v:.3f}' for v in values.values())
                print(f'|{rate}|{profile}|{name}|{text}|{throttled}|')
    return report


if __name__ == '__main__':
    root = Path(sys.argv[1])
    (root / 'summary.json').write_text(json.dumps(summarize(root), indent=2))

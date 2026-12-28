"""Verified HTTPS goodput over two established Geneva runtime slots."""
import json
import os
import sys

import geneva
import micro


def verify_route(before, after, packets, streams):
    if after['active_slots'] != 2 or after['jobs']:
        raise micro.MicroError('runtime slots not stable')
    if (after['decisions']['geneva'] - before['decisions']['geneva'] != streams or
            after['decisions']['vpn'] != before['decisions']['vpn']):
        raise micro.MicroError('not all bulk connections used Geneva')
    if len(packets) != 5 or min(packets[:2]) < streams // 2 or any(packets[2:]):
        raise micro.MicroError('expected traffic on both runtime queues only')


def direct_benchmark(f, result, summarize):
    from geneva_wan import STREAMS, DATA, blocks

    args = f.args
    ticks = os.sysconf('SC_CLK_TCK')
    result.update(profile='direct', target=args.mbps, round=args.round, ticks=ticks, phases={})
    f.monitor(result)
    f.prepare_slots()
    for direction in ('download', 'upload'):
        before = f.status()
        counts = f.queue_counts()
        transfer = json.loads(f.execute(f.client, sys.executable, geneva.WAN, 'bulk', f.handshake,
                                        '192.168.77.1', str(args.mbps), direction, *geneva.RUNTIME_HOSTS,
                                        timeout=60))
        packets = [a - b for a, b in zip(f.queue_counts(), counts, strict=True)]
        verify_route(before, f.status(), packets, STREAMS)
        if transfer['streams'] != STREAMS or transfer['bytes'] != blocks(args.mbps) * len(DATA) * STREAMS:
            raise micro.MicroError('incomplete verified transfer')
        rows = [r for r in f.evidence['samples'] if transfer['start'] <= r['time'] <= transfer['end']]
        if any(not geneva.full_concurrency(row, 0) for row in rows):
            raise micro.MicroError('unexpected process mix during bulk transfer')
        phase = summarize(rows, ticks)
        seconds = transfer['end'] - transfer['start']
        if phase['seconds'] < seconds * .9:
            raise micro.MicroError('missing bulk CPU measurements')
        phase.update(transfer=transfer, packets=packets, mbps=transfer['bytes'] * 8 / seconds / 1e6)
        result['phases'][direction] = phase

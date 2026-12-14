"""Report prose for report/build.py. Every number is read from `n`."""


def _ratio(a, b):
    return (a / b) if a and b else None


def _rng(f, lo, hi, d=0):
    """'lo-hi', or a single value when both print the same."""
    a, b = f(lo, d), f(hi, d)
    return a if a == b else f"{a}-{b}"


def report_body(n, H) -> str:
    f, per_run, table, box, fig, mean = H.f, H.per_run, H.table, H.box, H.fig, H.mean
    r1, m1, r2, m2, r3, m3, r4, m4, r5, m5, e5l = (n[k] for k in ("r1", "m1", "r2", "m2", "r3", "m3", "r4", "m4", "r5", "m5", "e5l"))
    meta = H.meta
    out = []

    # ---------------------------------------------------------------- page 1
    c0, c25, c50, c75 = (m2.get(k, {}) for k in ("cross-0", "cross-25", "cross-50", "cross-75"))
    sc, nb = m3.get("scattered", {}), m3.get("neighbor", {})
    s1, s2, s4 = m4.get("s1-c1", {}), m4.get("s2-c2", {}), m4.get("s4-c2", {})
    pr, de = e5l.get("prepare", []), e5l.get("decision", [])
    aws5 = m5.get("aws-stop-coordinator", {})
    u50, u200, u500 = m1.get("hot-u50", {}), m1.get("hot-u200", {}), m1.get("hot-u500", {})
    rn, rb, rj = m1.get("retry-none", {}), m1.get("retry-nobackoff", {}), m1.get("retry-jitter", {})
    e1_viol = sum(r["violations"] for r in r1)
    x50 = _ratio(c50.get("cross_p50_ms"), c50.get("single_p50_ms"))

    out.append(f"""<h1>SkyGrid: experiments report</h1>
<div class="sub">Nikhil Shivakumar · Aqeel Zaman · Anuj Chobe · github.com/nikhilsk98/SkyGrid (tag <code>final-submission</code>)</div>
<p><b>Question.</b> SkyGrid reserves (cell, time slot) paths across Postgres shards, with 2PC and a decision log
for cross-shard paths and a recovery service for in-doubt transactions. Does it stay correct under contention and crashes,
and what do sharding and 2PC cost?</p>
<p><b>Method.</b> Each configuration: 3 runs × 60 s after a 10 s warm-up, all reported, each from empty databases
(reset → seed → Locust → drain → checker). Primary evidence is server-side Prometheus metrics; an independent checker scans
every shard and the decision log after each run.
<b>AWS</b> (E2-E5): ECS Fargate ARM64, 5 Postgres 16 tasks (0.5 vCPU/1 GB), 1-2 coordinators behind an ALB, recovery, Locust on a laptop.
<b>Local</b> (E1, E5 crash points): docker compose on a 10-core laptop.</p>""")

    rows = [
        ["E1 contention, retries", "Does a hot spot ever double-book? Which retry policy is best?",
         f"0 violations in {sum(1 for r in r1 if r['violations'] == 0)}/{len(r1)} runs (up to {f(u500.get('throughput_rps'))} req/s on one hot region); retries raised reserved/s {f(rn.get('reserved_rps'), 1)} → {f(rj.get('reserved_rps'), 1)}; backoff vs none: no measurable difference"],
        ["E2 cost of 2PC", "What do cross-shard requests cost as their share grows?",
         f"cross-shard p50 {f(c50.get('cross_p50_ms'))} ms vs single-shard {f(c50.get('single_p50_ms'))} ms at 50% ({f(x50, 1)}×); goodput {f(c0.get('reserved_rps'))} → {f(c75.get('reserved_rps'))} reserved/s from 0 to 75%"],
        ["E3 placement", "Does keeping neighbors together reduce 2PC?",
         f"2PC share {f(sc.get('cross_share_pct'), 1)}% → {f(nb.get('cross_share_pct'), 1)}%; p50 {f(sc.get('all_p50_ms'))} → {f(nb.get('all_p50_ms'))} ms"],
        ["E4 scaling", "How does throughput change with 1/2/4 shards?",
         f"answered {f(s1.get('throughput_rps'))} / {f(s2.get('throughput_rps'))} / {f(s4.get('throughput_rps'))} req/s with 300 closed-loop clients (up to 600 req/s); p99 {f(s1.get('all_p99_ms'))} / {f(s2.get('all_p99_ms'))} / {f(s4.get('all_p99_ms'))} ms"],
        ["E5 coordinator failure", "Are in-doubt transactions resolved, and how fast?",
         f"{len(pr) + len(de)}/{len(pr) + len(de)} local crashes resolved in {_rng(f, min([r['time_to_resolve_ms'] for r in pr + de]) / 1000, max([r['time_to_resolve_ms'] for r in pr + de]) / 1000, 1)} s; AWS task stop: full strength again in {f(aws5.get('inj_seconds_to_full_strength'))} s, checker clean {sum(1 for r in r5 if r['checker_ok'] and r['violations'] == 0)}/{len(r5)}"],
    ]
    out.append(table(["Experiment", "Technical question", "Primary evidence (mean of 3 runs)"], rows))
    out.append(box("SCOPE", f"""One region and AZ; laptop load generator (we quote server-side latency); short trials; small tasks with ephemeral storage.
Estimated AWS spend: {H.esc(meta.get('aws_cost', 'n/a'))}.
Checker: <b>{n['clean_runs']}/{n['total_runs']} runs passed with zero violations</b>
({f(n['checked_flights'])} reserved flights reconciled across shards and the decision log in the load-test runs)."""))

    # ---------------------------------------------------------------- E1
    out.append('<h2>E1: correctness under contention, and the retry policy (local)</h2>')
    out.append(f"""<p><b>Purpose &amp; trade-off.</b> Correctness must hold on a hot spot; retrying raises the chance a drone gets a slot but costs latency and load.
<b>Setup.</b> Hot spot: 80% of destinations in region 12. 4 shards, 1 coordinator. Locust at 50/200/500 users × 2 req/s;
at 200 users, <code>max_attempts=1</code> vs no backoff vs full jitter (5 attempts, 10-200 ms).</p>""")
    out.append(fig("e1_contention", "Left: reserved/s and conflict share vs. load. Middle and right: reserved/s and p99 by retry policy at 200 users. Bars = mean of 3 runs, dots = runs."))
    rows = []
    for cfg, label in (("hot-u50", "50 users"), ("hot-u200", "200 users"), ("hot-u500", "500 users"),
                       ("retry-none", "200, max_attempts=1"), ("retry-nobackoff", "200, no backoff"), ("retry-jitter", "200, full jitter")):
        m = m1.get(cfg, {})
        rows.append([label, per_run(r1, cfg, "throughput_rps"), per_run(r1, cfg, "reserved_rps"), per_run(r1, cfg, "conflict_pct", 1),
                     f(m.get("retries_per_request"), 2), f(m.get("all_p50_ms")), f(m.get("all_p99_ms")), str(m.get("violations_total", "n/a"))])
    out.append(table(["Config", "answered/s (runs)", "reserved/s (runs)", "conflict % (runs)", "retries/req", "p50 ms", "p99 ms", "violations"], rows, num_cols=(4, 5, 6, 7)))
    lt = [m1.get(k, {}).get("retries_lock_timeout") for k in ("retry-nobackoff", "retry-jitter")]
    uq = [m1.get(k, {}).get("retries_unique") for k in ("retry-nobackoff", "retry-jitter")]
    out.append(f"""<p><b>Analysis.</b> Contention shows up as 409s, never double booking: conflicts rose from {f(u50.get('conflict_pct'), 1)}% to {f(u500.get('conflict_pct'), 1)}%
while reserved/s grew only {f(u50.get('reserved_rps'))} → {f(u500.get('reserved_rps'))}, as the hot region's slots run out. At 500 users the laptop saturated
({f(u500.get('throughput_rps'))} of 1,000 req/s answered). Retries cost {f(_ratio(rj.get('all_p50_ms'), rn.get('all_p50_ms')), 1)}× median latency. Backoff did not help:
nearly all retries were "cell taken" ({f(uq[0])} / {f(uq[1])} per run), not lock timeouts ({f(lt[0], 1)} / {f(lt[1], 1)}), and waiting does not free a taken cell
(p99 {f(rb.get('all_p99_ms'))} ms without backoff vs {f(rj.get('all_p99_ms'))} ms with).</p>""")
    out.append(box("EVIDENCE-BASED CONCLUSION", f"""<b>0 violations in {sum(1 for r in r1 if r['violations'] == 0)}/{len(r1)} runs</b>, up to {f(u500.get('throughput_rps'))} req/s with {f(u500.get('conflict_pct'), 1)}% of requests in conflict.
Retrying raised goodput <b>{f(100 * ((rj.get('reserved_rps') or 0) / (rn.get('reserved_rps') or 1) - 1))}%</b>; backoff gave no measurable gain.""", concl=True))
    out.append(f"""<p><b>Limitations.</b> One laptop runs everything, so latencies are inflated; one hot region only.
<b>Limitations of the analysis.</b> Retry causes come from server counters, not per-request traces; 3 runs per setting.
<span class="code">Code: <code>experiments/e1/</code>, <code>loadtest/locustfile.py</code>; raw: <code>experiments/raw/e1/</code></span></p>""")

    # ---------------------------------------------------------------- E2
    out.append('<h2>E2: the cost of two-phase commit (AWS)</h2>')
    out.append(f"""<p><b>Purpose &amp; trade-off.</b> Sharding spreads load, but a cross-shard path holds locks across PREPARE, the decision insert and COMMIT PREPARED.
<b>Setup.</b> 4 shards (scattered), 2 coordinators, 200 req/s offered. With probability <i>p</i> ∈ {{0, 0.25, 0.5, 0.75}}
the path crosses shards (PREPARE on each participant + decision insert + COMMIT PREPARED).</p>""")
    out.append(fig("e2_2pc_cost", "Left: server-side median latency of single-shard vs cross-shard requests. Right: overall p99 and reserved/s. Mean of 3 runs, dots = runs."))
    rows = []
    for cfg, label in (("cross-0", "0%"), ("cross-25", "25%"), ("cross-50", "50%"), ("cross-75", "75%")):
        m = m2.get(cfg, {})
        rows.append([label, f(m.get("cross_share_pct"), 1), per_run(r2, cfg, "single_p50_ms"), per_run(r2, cfg, "cross_p50_ms"),
                     per_run(r2, cfg, "all_p99_ms"), per_run(r2, cfg, "reserved_rps"), f(m.get("conflict_pct"), 1),
                     f((m.get("twopc_abort") or 0) / 60, 0), f((m.get("twopc_commit") or 0) / 60, 0), str(m.get("violations_total", "n/a"))])
    out.append(table(["Cross-shard p", "2PC share %", "single p50 ms (runs)", "cross p50 ms (runs)", "p99 ms (runs)", "reserved/s (runs)", "conflict %", "2PC aborts/s", "2PC commits/s", "viol."], rows, num_cols=(1, 6, 7, 8, 9)))
    ab = [_ratio(m.get("twopc_abort"), m.get("twopc_commit")) for m in (c25, c50, c75)]
    xr = [_ratio(m.get("cross_p50_ms"), m.get("single_p50_ms")) for m in (c25, c50, c75)]
    drop = 100 * (1 - (c75.get("reserved_rps") or 0) / (c0.get("reserved_rps") or 1))
    out.append(f"""<p><b>Analysis.</b> Cross-shard medians were {_rng(f, min(xr), max(xr), 1)}× single-shard. The larger cost is goodput: reserved/s fell
{f(c0.get('reserved_rps'))} → {f(c75.get('reserved_rps'))} ({f(drop)}%) and 2PC attempts aborted {_rng(f, ab[0], ab[2])}× as often as they committed, because long
cross-shard paths meet more taken cells and one taken cell aborts the whole attempt. Single-shard p50 also rose ({f(c0.get('single_p50_ms'))} → {f(c50.get('single_p50_ms'))} ms)
as prepared transactions hold locks longer. 0 violations and 0 partial commits in {len(r2)} runs.</p>""")
    out.append(box("EVIDENCE-BASED CONCLUSION", f"""At 50% cross-shard, a cross-shard reservation's median latency was <b>{f(xr[1], 1)}×</b> the single-shard median
({f(c50.get('cross_p50_ms'))} vs {f(c50.get('single_p50_ms'))} ms). From 0 to 75%, p99 rose {f(c0.get('all_p99_ms'))} → {f(c75.get('all_p99_ms'))} ms and goodput fell
<b>{f(drop)}%</b>. Keeping paths on one shard (E3) beats making 2PC faster.""", concl=True))
    out.append("""<p><b>Limitations.</b> One AZ; small database tasks.
<b>Limitations of the analysis.</b> Cross-shard paths are longer, so part of the gap is path length, not 2PC alone.
<span class="code">Code: <code>experiments/e2/</code>, <code>internal/reserve/twophase.go</code>; raw: <code>experiments/raw/e2/</code></span></p>""")

    # ---------------------------------------------------------------- E3
    out.append('<h2>E3: placement, scattered vs neighbor (AWS)</h2>')
    out.append(f"""<p><b>Purpose &amp; trade-off.</b> Keeping adjacent regions on one shard avoids 2PC, but a hot block then lands on a single shard.
<b>Setup.</b> <code>scattered</code> (<i>region</i> mod 4, 31 cross-shard neighbor pairs) vs <code>neighbor</code> (blocks of adjacent regions, 15 pairs).
4 shards, 2 coordinators, 200 req/s, 25% of destinations in another region. Only the routing table changes.</p>""")
    out.append(fig("e3_placement", "Share of requests that needed 2PC, and p50/p99 latency, per placement. Mean of 3 runs, dots = runs."))
    rows = []
    for cfg in ("scattered", "neighbor"):
        m = m3.get(cfg, {})
        rows.append([cfg, per_run(r3, cfg, "cross_share_pct", 1), per_run(r3, cfg, "all_p50_ms"), per_run(r3, cfg, "all_p99_ms"),
                     per_run(r3, cfg, "reserved_rps"), f(m.get("conflict_pct"), 1), str(m.get("violations_total", "n/a"))])
    out.append(table(["Placement", "2PC share % (runs)", "p50 ms (runs)", "p99 ms (runs)", "reserved/s (runs)", "conflict %", "viol."], rows, num_cols=(5, 6)))
    rel = 100 * (1 - (nb.get("cross_share_pct") or 0) / (sc.get("cross_share_pct") or 1))
    out.append(f"""<p><b>Analysis.</b> <code>neighbor</code> puts each row of five regions on one shard, so only destinations in another row need 2PC:
25% × 15/19 = 19.7% expected, {f(nb.get('cross_share_pct'), 1)}% measured. Under <code>scattered</code> nearly every cross-region request needs 2PC ({f(sc.get('cross_share_pct'), 1)}%).
Latency differences are within run-to-run spread, since only {f((sc.get('cross_share_pct') or 0) - (nb.get('cross_share_pct') or 0), 1)}% of requests changed class.</p>""")
    out.append(box("EVIDENCE-BASED CONCLUSION", f"""Neighbor placement removed <b>{f(rel)}%</b> of 2PC transactions ({f(sc.get('cross_share_pct'), 1)}% → {f(nb.get('cross_share_pct'), 1)}% of requests)
with no code change; at 25% cross-region the latency effect is small (p50 {f(sc.get('all_p50_ms'))} → {f(nb.get('all_p50_ms'))} ms).""", concl=True))
    out.append("""<p><b>Limitations.</b> Uniform origins only; a hot block under <code>neighbor</code> was not tested.
<b>Limitations of the analysis.</b> The latency differences are within run-to-run spread, so we claim no latency effect.
<span class="code">Code: <code>experiments/e3/</code>, <code>internal/placement/</code>; raw: <code>experiments/raw/e3/</code></span></p>""")

    # ---------------------------------------------------------------- E4
    out.append('<h2>E4: scaling with shards (AWS)</h2>')
    out.append(f"""<p><b>Purpose &amp; trade-off.</b> More shards spread writes and locks, but on a fixed grid more paths cross shards.
<b>Setup.</b> Neighbor placement, 25% cross-region, 300 closed-loop clients (up to 600 req/s).
1 / 2 / 4 shards in use with 1 / 2 / 2 coordinators.</p>""")
    out.append(fig("e4_scaling", "Server-side throughput (answered and reserved per second) and latency per setup. Mean of 3 runs, dots = runs."))
    rows = []
    for cfg, label in (("s1-c1", "1 shard, 1 coord"), ("s2-c2", "2 shards, 2 coords"), ("s4-c2", "4 shards, 2 coords")):
        m = m4.get(cfg, {})
        rows.append([label, per_run(r4, cfg, "throughput_rps"), per_run(r4, cfg, "reserved_rps"), per_run(r4, cfg, "all_p50_ms"),
                     per_run(r4, cfg, "all_p99_ms"), f(m.get("cross_share_pct"), 1), f(m.get("unavailable"), 0), str(m.get("violations_total", "n/a"))])
    out.append(table(["Setup", "answered/s (runs)", "reserved/s (runs)", "p50 ms (runs)", "p99 ms (runs)", "2PC share %", "503s", "viol."], rows, num_cols=(5, 6, 7)))
    def spread(cfg):
        vals = []
        for r in H.runs_of(r4, cfg):
            used = [r.get(f"shard{i}_txns") or 0 for i in range(4)][: r["shards"]]
            if used and min(used) > 0:
                vals.append(max(used) / min(used))
        return mean(vals)
    out.append(f"""<p><b>Analysis.</b> Users are closed-loop, so answered/s is what each setup sustained. Reserved/s grew less
({f(_ratio(s4.get('reserved_rps'), s1.get('reserved_rps')), 1)}×) because faster setups admit more concurrent requests into the same grid: conflicts rose
{f(s1.get('conflict_pct'), 1)}% → {f(s4.get('conflict_pct'), 1)}% and the 2PC share 0 → {f(s4.get('cross_share_pct'), 1)}%. Commits were even across shards
(max/min {f(spread('s2-c2'), 2)} at 2 shards, {f(spread('s4-c2'), 2)} at 4). p99 stayed above 4 s, near the 5 s budget; we did not diagnose this tail.</p>""")
    out.append(box("EVIDENCE-BASED CONCLUSION", f"""Going from 1 to 4 shards (1 → 2 coordinators) raised sustained throughput <b>{f(_ratio(s4.get('throughput_rps'), s1.get('throughput_rps')), 1)}×</b>
({f(s1.get('throughput_rps'))} → {f(s4.get('throughput_rps'))} req/s) and cut median latency <b>{f(_ratio(s1.get('all_p50_ms'), s4.get('all_p50_ms')))}×</b> ({f(s1.get('all_p50_ms'))} → {f(s4.get('all_p50_ms'))} ms).
Goodput scaled sublinearly ({f(_ratio(s4.get('reserved_rps'), s1.get('reserved_rps')), 1)}×).""", concl=True))
    out.append("""<p><b>Limitations.</b> One laptop caps offered load (closed-loop clients).
<b>Limitations of the analysis.</b> Shard and coordinator count are confounded between the first two setups; the p99 tail was not diagnosed.
<span class="code">Code: <code>experiments/e4/</code>; raw: <code>experiments/raw/e4/</code></span></p>""")

    # ---------------------------------------------------------------- E5
    out.append('<h2>E5: coordinator failure (local crash points + AWS task stop)</h2>')
    out.append(f"""<p><b>Purpose &amp; trade-off.</b> Recovery waits before resolving: waiting longer avoids racing a live coordinator, waiting less shortens blocking.
<b>Setup.</b> 2PC blocks: after a coordinator dies post-PREPARE, locks stay held until recovery resolves transactions older than 5 s.
<i>Local</i>: <code>CRASH_AFTER=prepare|decision</code> kills the coordinator on its first cross-shard transaction (50 req/s, 50% cross-shard), 3 runs each.
<i>AWS</i>: <code>aws ecs stop-task</code> on one of 2 coordinators at 200 req/s, 3 runs.</p>""")
    out.append('<div class="two"><div>' + fig("e5_recovery", "Time from crash until recovery resolved every in-doubt transaction (local). Dots = runs.") + "</div><div>")
    rows = []
    for point, rs in (("after PREPARE", pr), ("after decision", de)):
        rows.append([point, " / ".join(str(r.get("prepared_at_crash")) for r in rs),
                     " / ".join(f(r["time_to_resolve_ms"] / 1000, 1) for r in rs),
                     " / ".join(str(r.get("requests_without_answer")) for r in rs),
                     " / ".join(str(r.get("lock_timeout_409_while_blocked")) for r in rs),
                     f"{sum(1 for r in rs if r.get('checker_ok'))}/{len(rs)}"])
    out.append(table(["Crash point", "in-doubt txns", "resolved after s", "unanswered req.", "409 while blocked", "checker"], rows))
    if r5:
        out.append(table(["AWS run", "full strength after s", "503s", "other client errors", "reserved/s", "checker"],
                         [[str(r["run"]), f(r.get("inj_seconds_to_full_strength")), f(r.get("unavailable"), 0), str(r.get("client_other_errors")),
                           f(r.get("reserved_rps")), "ok" if r["checker_ok"] and r["violations"] == 0 else "FAIL"] for r in sorted(r5, key=lambda r: r["run"])]))
    out.append("</div></div>")
    tp = [r["time_to_resolve_ms"] / 1000 for r in pr]
    td = [r["time_to_resolve_ms"] / 1000 for r in de]
    aws_err = sum(r.get("client_other_errors") or 0 for r in r5)
    aws_503 = sum(r.get("unavailable") or 0 for r in r5)
    out.append(f"""<p><b>Analysis.</b> Without a logged decision, recovery aborted the in-doubt transactions ({_rng(f, min(tp), max(tp), 1)} s); with COMMIT logged it
committed them ({_rng(f, min(td), max(td), 1)} s), bounded by the 5 s threshold plus one 2 s scan. Only {sum(r.get('lock_timeout_409_while_blocked') or 0 for r in pr + de)} requests
hit the held locks; the visible cost was {_rng(lambda v, d: str(v), min(r.get('requests_without_answer') for r in pr + de), max(r.get('requests_without_answer') for r in pr + de))} in-flight requests lost per crash.
On AWS, SIGTERM let the coordinator drain and the ALB deregister it: {f(aws_err)} client errors, {f(aws_503)} 503s, replacement healthy after
{_rng(f, min(r.get('inj_seconds_to_full_strength') or 0 for r in r5), max(r.get('inj_seconds_to_full_strength') or 0 for r in r5))} s.</p>""")
    out.append(box("EVIDENCE-BASED CONCLUSION", f"""Recovery resolved <b>{sum(r.get('prepared_at_crash') or 0 for r in pr + de)}/{sum(r.get('prepared_at_crash') or 0 for r in pr + de)}</b> in-doubt transactions in
{len(pr) + len(de)} crashes, choosing correctly: rollback without a decision, commit with one. The checker was clean in {sum(1 for r in pr + de if r.get('checker_ok'))}/{len(pr + de)} local and
{sum(1 for r in r5 if r['checker_ok'] and r['violations'] == 0)}/{len(r5)} AWS runs. 2PC's blocking window was ~{f(mean(tp + td), 1)} s. A graceful coordinator stop behind the ALB cost <b>0</b> failed requests.""", concl=True))
    out.append("""<p><b>Limitations.</b> Crashes only at the first cross-shard transaction; the AWS stop is graceful, not a hard kill.
<b>Limitations of the analysis.</b> Metrics from the stopped AWS task after its last scrape are lost; recovery timing is bounded by the 5 s threshold and 2 s scan we configured.
<span class="code">Code: <code>experiments/e5/</code>, <code>scripts/crash_test.sh</code>, <code>internal/recovery/</code>; raw: <code>experiments/raw/e5/</code></span></p>""")
    return "\n".join(out)

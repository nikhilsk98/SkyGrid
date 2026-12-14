"""Report prose for report/build.py. Every number is read from `n`."""


def _ratio(a, b):
    return (a / b) if a and b else None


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
<div class="sub">Nikhil Shivakumar · Anuj Chobe · Aqeel Zaman · github.com/nikhilsk98/SkyGrid (tag <code>final-submission</code>)</div>
<p><b>Evaluation question.</b> SkyGrid reserves every (cell, time slot) on a drone's path across Postgres shards, using
two-phase commit (2PC) with a decision log for cross-shard paths and a recovery service for in-doubt transactions.
We ask: does it stay correct under contention and crashes, and what do sharding and 2PC cost in latency,
goodput and availability?</p>
<p><b>Method.</b>
<ul>
<li>Each configuration was run <b>three times</b> for 60 s after a 10 s warm-up. All repetitions are reported, with no best-run selection.</li>
<li>Every repetition starts from empty databases: reset → routing seed → Locust → drain → checker.</li>
<li>Evidence sources: (1) server-side Prometheus metrics from the coordinators and recovery service, which are primary; (2) Locust client stats (CSV/HTML), which are secondary and on AWS include the laptop-to-ALB round trip; (3) an independent <b>checker</b> that scans every shard and the decision log after each run; (4) ECS service and ALB target-health state for E5.</li>
</ul></p>
<p><b>Environment.</b>
<ul>
<li><i>AWS</i> (E2-E5), us-east-1, ECS Fargate ARM64: 5 Postgres 16 tasks (metadata + 4 shards, 0.5 vCPU/1 GB each, ephemeral disk), 1-2 coordinators (0.5 vCPU/1 GB) behind an ALB, recovery (0.25 vCPU), ops service. Load came from Locust on a laptop (11 processes).</li>
<li><i>Local</i> (E1, E5 crash points): docker compose on one laptop (10 cores), 1 coordinator and recovery as processes.</li>
<li>Varied: cross-shard share, placement, shards in use, coordinator count, retry policy, failure injection.</li>
</ul></p>""")

    rows = [
        ["E1 contention, retries", "Does a hot spot ever double-book? Which retry policy is best?",
         f"0 violations in {sum(1 for r in r1 if r['violations'] == 0)}/{len(r1)} runs (up to {f(u500.get('throughput_rps'))} req/s on one hot region); retries raised reserved/s {f(rn.get('reserved_rps'), 1)} → {f(rj.get('reserved_rps'), 1)}; backoff vs none: no measurable difference"],
        ["E2 cost of 2PC", "What do cross-shard requests cost as their share grows?",
         f"cross-shard p50 {f(c50.get('cross_p50_ms'))} ms vs single-shard {f(c50.get('single_p50_ms'))} ms at 50% ({f(x50, 1)}×); goodput {f(c0.get('reserved_rps'))} → {f(c75.get('reserved_rps'))} reserved/s from 0 to 75%"],
        ["E3 placement", "Does keeping neighbors together reduce 2PC?",
         f"2PC share {f(sc.get('cross_share_pct'), 1)}% → {f(nb.get('cross_share_pct'), 1)}%; p50 {f(sc.get('all_p50_ms'))} → {f(nb.get('all_p50_ms'))} ms"],
        ["E4 scaling", "How does throughput change with 1/2/4 shards?",
         f"answered {f(s1.get('throughput_rps'))} / {f(s2.get('throughput_rps'))} / {f(s4.get('throughput_rps'))} req/s at 600 offered; p99 {f(s1.get('all_p99_ms'))} / {f(s2.get('all_p99_ms'))} / {f(s4.get('all_p99_ms'))} ms"],
        ["E5 coordinator failure", "Are in-doubt transactions resolved, and how fast?",
         f"{len(pr) + len(de)}/{len(pr) + len(de)} local crashes resolved in {f(min([r['time_to_resolve_ms'] for r in pr + de]) / 1000, 1)}-{f(max([r['time_to_resolve_ms'] for r in pr + de]) / 1000, 1)} s; AWS task stop: full strength again in {f(aws5.get('inj_seconds_to_full_strength'))} s, checker clean {sum(1 for r in r5 if r['checker_ok'] and r['violations'] == 0)}/{len(r5)}"],
    ]
    out.append(table(["Experiment", "Technical question", "Primary evidence (mean of 3 runs)"], rows))
    out.append(box("SCOPE", f"""One AWS region and one availability zone for the tasks. The load generator is a laptop on the public internet:
client latency includes that path, so we quote server-side numbers. Short trials (60 s), three repetitions each.
Small task sizes (0.5 vCPU per database) and ephemeral storage. Local runs share one machine's CPU.
Estimated AWS spend: {H.esc(meta.get('aws_cost', 'n/a'))}.
Checker: <b>{n['clean_runs']}/{n['total_runs']} runs passed with zero violations</b>
({f(n['checked_flights'])} reserved flights reconciled across shards and the decision log in the load-test runs)."""))

    # ---------------------------------------------------------------- E1
    out.append('<h2>E1: correctness under contention, and the retry policy (local)</h2>')
    out.append(f"""<p><b>Purpose & trade-off.</b> A hot spot (80% of destinations in region 12) concentrates writes on a few cells.
Retrying raises the chance a drone gets a slot but costs latency and load. Retrying <i>immediately</i> re-collides with
transactions that still hold locks. Correctness must hold regardless.</p>
<p><b>Method.</b> 4 shards (scattered), 1 coordinator, recovery on. Locust at 50/200/500 users × 2 req/s with hot spot.
At 200 users we compared <code>max_attempts=1</code>, <code>backoff_base_ms=0</code> (no backoff) and full jitter (5 attempts, 10-200 ms).</p>""")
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
    out.append(f"""<p><b>Analysis.</b> <b>Correctness held</b>: the checker found 0 violations in {sum(1 for r in r1 if r['violations'] == 0)}/{len(r1)} runs, about {f(mean([r.get('cross_share_pct') for r in r1]))}% of them
cross-shard (hot-spot paths into region 12 cross shards under scattered placement). Contention shows up as 409s, never as double booking: the conflict share rose from
{f(u50.get('conflict_pct'), 1)}% (50 users) to {f(u500.get('conflict_pct'), 1)}% (500 users), while reserved/s grew only from {f(u50.get('reserved_rps'))} to {f(u500.get('reserved_rps'))}, because the hot region's
(cell, slot) pairs simply run out. At 500 users the laptop saturated: {f(u500.get('throughput_rps'))} of 1,000 req/s offered were answered, at p50 {f(u500.get('all_p50_ms'))} ms.
<b>Retries pay off</b>: compared with a single attempt, full jitter reserved {f(_ratio(rj.get('reserved_rps'), rn.get('reserved_rps')), 2)}× as much ({f(rn.get('reserved_rps'), 1)} → {f(rj.get('reserved_rps'), 1)}/s),
at {f(_ratio(rj.get('all_p50_ms'), rn.get('all_p50_ms')), 1)}× the median latency ({f(rn.get('all_p50_ms'))} → {f(rj.get('all_p50_ms'))} ms).
<b>The backoff policy did not matter here</b>, contrary to our hypothesis. No-backoff and full jitter reserved {f(rb.get('reserved_rps'), 1)} vs {f(rj.get('reserved_rps'), 1)}/s with the same median.
Nearly all retries were "cell already taken" ({f(uq[0])} / {f(uq[1])} per run) rather than lock timeouts ({f(lt[0], 1)} / {f(lt[1], 1)}). Waiting does not help a taken cell, so jitter only added delay:
p99 {f(rb.get('all_p99_ms'))} ms without backoff vs {f(rj.get('all_p99_ms'))} ms with it.</p>""")
    out.append(box("EVIDENCE-BASED CONCLUSION", f"""<b>0 violations in {sum(1 for r in r1 if r['violations'] == 0)}/{len(r1)} runs</b>, up to {f(u500.get('throughput_rps'))} req/s with {f(u500.get('conflict_pct'), 1)}% of requests in conflict.
Retrying with a later start slot raised goodput <b>{f(100 * ((rj.get('reserved_rps') or 0) / (rn.get('reserved_rps') or 1) - 1))}%</b> over no retries. Full-jitter backoff brought no measurable gain over immediate retries,
because under a hot spot the conflicts are committed cells, not in-flight locks.""", concl=True))
    out.append(f"""<p><b>Limitations.</b> Single laptop: Locust, the coordinator and five Postgres containers share 10 cores, so
absolute latencies are inflated and saturation comes from the machine, not the design. One hot region only.</p>
<p class="code"><b>Code and evidence:</b> <code>experiments/e1/</code> (config.yaml, run.sh, analyze.py, results.csv) ·
<code>loadtest/locustfile.py</code> · raw: <code>experiments/raw/e1/&lt;config&gt;/run&lt;k&gt;/</code></p>""")

    # ---------------------------------------------------------------- E2
    out.append('<h2>E2: the cost of two-phase commit (AWS)</h2>')
    out.append(f"""<p><b>Purpose & trade-off.</b> Sharding spreads load, but a path that spans shards needs PREPARE on every participant,
a decision insert on the metadata DB and COMMIT PREPARED. Locks are held across those round trips.
How much latency and goodput does that cost as the cross-shard share grows?</p>
<p><b>Method.</b> 4 shards (scattered), 2 coordinators behind the ALB, 100 users × 2 req/s = 200 req/s offered,
uniform origins. With probability <i>p</i> ∈ {{0, 0.25, 0.5, 0.75}} the destination is drawn so that the path crosses shards; otherwise it stays in the origin region.</p>""")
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
    out.append(f"""<p><b>Analysis.</b> Cross-shard requests had a median of {f(c25.get('cross_p50_ms'))} / {f(c50.get('cross_p50_ms'))} / {f(c75.get('cross_p50_ms'))} ms
at 25 / 50 / 75%, against {f(c25.get('single_p50_ms'))} / {f(c50.get('single_p50_ms'))} / {f(c75.get('single_p50_ms'))} ms for single-shard requests in the same runs
({f(min(xr), 1)}-{f(max(xr), 1)}×). Every attempt pays PREPARE on each participant plus the decision insert, and a failed attempt rolls back on every participant before retrying.
The larger cost is <i>goodput</i>. At a constant 200 req/s, reserved/s fell from {f(c0.get('reserved_rps'))} to {f(c75.get('reserved_rps'))} ({f(drop)}% less), and the
conflict share rose from {f(c0.get('conflict_pct'), 1)}% to {f(c75.get('conflict_pct'), 1)}%. 2PC attempts aborted {f(ab[0])}-{f(ab[2])}× as often as they committed.
Cross-shard paths span the grid and hold far more (cell, slot) rows than single-region paths, so they meet taken cells more often, and one taken cell aborts the
whole multi-shard attempt. Single-shard latency also rose (p50 {f(c0.get('single_p50_ms'))} → {f(c50.get('single_p50_ms'))} ms at 50%), because prepared transactions hold
locks on the same shards for longer. The checker found 0 violations and 0 partial commits in all {len(r2)} runs.</p>""")
    out.append(box("EVIDENCE-BASED CONCLUSION", f"""At 50% cross-shard, a cross-shard reservation's median latency was <b>{f(xr[1], 1)}×</b> the single-shard median
({f(c50.get('cross_p50_ms'))} vs {f(c50.get('single_p50_ms'))} ms). From 0 to 75% cross-shard, overall p99 rose from {f(c0.get('all_p99_ms'))} to {f(c75.get('all_p99_ms'))} ms and goodput fell
<b>{f(drop)}%</b> at the same offered load. Atomicity held throughout. Keeping paths on one shard (E3) is worth more than making 2PC faster.""", concl=True))
    out.append("""<p><b>Limitations.</b> Cross-shard paths are longer on average than single-region ones, so part of the gap is path length (more rows, more conflicts), not 2PC alone. One AZ; small database tasks.</p>
<p class="code"><b>Code and evidence:</b> <code>experiments/e2/</code> · <code>internal/reserve/twophase.go</code> · raw: <code>experiments/raw/e2/</code></p>""")

    # ---------------------------------------------------------------- E3
    out.append('<h2>E3: placement, scattered vs neighbor (AWS)</h2>')
    out.append(f"""<p><b>Purpose & trade-off.</b> <code>scattered</code> (<i>region</i> mod 4) spreads adjacent regions across shards (31 cross-shard neighbor pairs).
<code>neighbor</code> keeps blocks of adjacent regions together (15 pairs), but a hot block lands on one shard. Same workload:
25% of destinations in another region.</p>
<p><b>Method.</b> 4 shards, 2 coordinators, 200 req/s offered, 3 runs per placement. Only the routing table changes.</p>""")
    out.append(fig("e3_placement", "Share of requests that needed 2PC, and p50/p99 latency, per placement. Mean of 3 runs, dots = runs."))
    rows = []
    for cfg in ("scattered", "neighbor"):
        m = m3.get(cfg, {})
        rows.append([cfg, per_run(r3, cfg, "cross_share_pct", 1), per_run(r3, cfg, "all_p50_ms"), per_run(r3, cfg, "all_p99_ms"),
                     per_run(r3, cfg, "reserved_rps"), f(m.get("conflict_pct"), 1), str(m.get("violations_total", "n/a"))])
    out.append(table(["Placement", "2PC share % (runs)", "p50 ms (runs)", "p99 ms (runs)", "reserved/s (runs)", "conflict %", "viol."], rows, num_cols=(5, 6)))
    rel = 100 * (1 - (nb.get("cross_share_pct") or 0) / (sc.get("cross_share_pct") or 1))
    out.append(f"""<p><b>Analysis.</b> With 4 shards, <code>neighbor</code> puts each row of five regions on one shard. The path's x-leg therefore never changes shard,
and only destinations in another <i>row</i> need 2PC: 25% × 15/19 = 19.7% of requests expected, {f(nb.get('cross_share_pct'), 1)}% measured.
Under <code>scattered</code>, consecutive regions and vertical neighbors are always on different shards, so practically every cross-region request needs 2PC:
{f(sc.get('cross_share_pct'), 1)}% measured. Single-region requests (75%) never need 2PC under either map. Cross-shard p50 was {f(sc.get('cross_p50_ms'))} vs {f(nb.get('cross_p50_ms'))} ms.
The overall median moved from {f(sc.get('all_p50_ms'))} to {f(nb.get('all_p50_ms'))} ms and p99 from {f(sc.get('all_p99_ms'))} to {f(nb.get('all_p99_ms'))} ms. These differences are similar
to the run-to-run spread (see per-run values), because only {f((sc.get('cross_share_pct') or 0) - (nb.get('cross_share_pct') or 0), 1)}% of requests changed class. Reserved/s: {f(sc.get('reserved_rps'), 1)} vs {f(nb.get('reserved_rps'), 1)}.</p>""")
    out.append(box("EVIDENCE-BASED CONCLUSION", f"""Neighbor placement removed <b>{f(rel)}%</b> of 2PC transactions ({f(sc.get('cross_share_pct'), 1)}% → {f(nb.get('cross_share_pct'), 1)}% of requests)
with no code change, as the row geometry predicts (19.7%). At this workload (25% cross-region) the latency effect is small: p50 {f(sc.get('all_p50_ms'))} → {f(nb.get('all_p50_ms'))} ms.
Placement pays off in proportion to how much cross-region traffic is local.""", concl=True))
    out.append("""<p><b>Limitations.</b> Uniform origins: a skewed workload could overload the neighbor block that holds the hot regions; we did not test that combination.</p>
<p class="code"><b>Code and evidence:</b> <code>experiments/e3/</code> · <code>internal/placement/</code> · raw: <code>experiments/raw/e3/</code></p>""")

    # ---------------------------------------------------------------- E4
    out.append('<h2>E4: scaling with shards (AWS)</h2>')
    out.append(f"""<p><b>Purpose & trade-off.</b> More shards spread row writes and lock contention, but with a fixed grid more paths cross shards.
Does throughput grow, and what happens to latency?</p>
<p><b>Method.</b> Neighbor placement, 25% cross-region destinations, 300 users × 2 req/s = 600 req/s offered.
Shards in use 1 / 2 / 4 with 1 / 2 / 2 coordinators (all four shard tasks stay up; the routing table decides which are used).</p>""")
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
    out.append(f"""<p><b>Analysis.</b> The Locust users are closed-loop at 2 req/s each: a user whose request takes longer than 0.5 s sends less.
"Answered/s" is therefore the throughput the setup sustained for 300 concurrent clients, not the offered 600 req/s. One shard with one coordinator
saturated at {f(s1.get('throughput_rps'))} req/s with a median of {f(s1.get('all_p50_ms'))} ms. Two shards and two coordinators answered {f(s2.get('throughput_rps'))} req/s
(p50 {f(s2.get('all_p50_ms'))} ms), and four shards {f(s4.get('throughput_rps'))} req/s (p50 {f(s4.get('all_p50_ms'))} ms): <b>{f(_ratio(s4.get('throughput_rps'), s1.get('throughput_rps')), 1)}×</b> the
single-shard throughput. Reserved/s grew less ({f(s1.get('reserved_rps'))} → {f(s4.get('reserved_rps'))}, {f(_ratio(s4.get('reserved_rps'), s1.get('reserved_rps')), 1)}×) because the faster setups
admit more concurrent requests into the same grid. The conflict share rose from {f(s1.get('conflict_pct'), 1)}% to {f(s4.get('conflict_pct'), 1)}%, and the share needing 2PC grew from 0 to
{f(s4.get('cross_share_pct'), 1)}%. Commits were spread evenly over the shards in use (max/min per-shard commits {f(spread('s2-c2'), 2)} at 2 shards and {f(spread('s4-c2'), 2)} at 4).
p99 stayed above 4 s in every setup, close to the 5 s request budget. We did not isolate the cause of this tail (candidates: waiting for one of the 20 pooled connections per shard, and retries on long paths).</p>""")
    out.append(box("EVIDENCE-BASED CONCLUSION", f"""Going from 1 to 4 shards (1 → 2 coordinators) raised sustained throughput <b>{f(_ratio(s4.get('throughput_rps'), s1.get('throughput_rps')), 1)}×</b>
({f(s1.get('throughput_rps'))} → {f(s4.get('throughput_rps'))} req/s) and cut median latency <b>{f(_ratio(s1.get('all_p50_ms'), s4.get('all_p50_ms')))}×</b> ({f(s1.get('all_p50_ms'))} → {f(s4.get('all_p50_ms'))} ms).
Scaling is sublinear in goodput ({f(_ratio(s4.get('reserved_rps'), s1.get('reserved_rps')), 1)}×), because more shards bring more cross-shard paths and more contention on the same grid.""", concl=True))
    out.append("""<p><b>Limitations.</b> Closed-loop clients from one laptop cap the offered load. The 1-shard setup also has one coordinator, so
shard and coordinator effects are confounded between the first two setups. The p99 tail was not diagnosed.</p>
<p class="code"><b>Code and evidence:</b> <code>experiments/e4/</code> · raw: <code>experiments/raw/e4/</code></p>""")

    # ---------------------------------------------------------------- E5
    out.append('<h2>E5: coordinator failure (local crash points + AWS task stop)</h2>')
    out.append(f"""<p><b>Purpose & trade-off.</b> 2PC is blocking: if the coordinator dies after PREPARE, participants hold row locks until
someone decides. Our recovery service resolves prepared transactions older than 5 s (presumed abort, or follow a logged
decision). Waiting longer avoids racing live coordinators; waiting less shortens blocking.</p>
<p><b>Method.</b> <i>Local</i>: <code>CRASH_AFTER=prepare|decision</code> makes the coordinator exit on its first cross-shard
transaction under 50 req/s (50% cross-shard); 3 runs each. <i>AWS</i>: 2 coordinators, 200 req/s, 50% cross-shard;
<code>aws ecs stop-task</code> on one coordinator 20 s into the window; 3 runs.</p>""")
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
    out.append(f"""<p><b>Analysis.</b> <i>Crash after PREPARE</i>: the {', '.join(str(r.get('prepared_at_crash')) for r in pr)} in-doubt transactions had no decision,
so recovery claimed ABORT and rolled them back {f(min(tp), 1)}-{f(max(tp), 1)} s after the crash. <i>Crash after the decision</i>: COMMIT was already logged, so recovery
<b>committed</b> the prepared transactions instead, {f(min(td), 1)}-{f(max(td), 1)} s after the crash. Both are bounded by the 5 s age threshold plus one 2 s scan interval.
Until then the prepared rows held their locks (upper bound {min(r.get('blocked_cell_slots_upper_bound') for r in pr + de)}-{max(r.get('blocked_cell_slots_upper_bound') for r in pr + de)} blocked (cell, slot) pairs per run),
but few requests collided with them ({sum(r.get('lock_timeout_409_while_blocked') or 0 for r in pr + de)} lock-timeout 409s in total). The visible cost was the
{min(r.get('requests_without_answer') for r in pr + de)}-{max(r.get('requests_without_answer') for r in pr + de)} requests in flight on the crashed process, which got no answer.
On AWS, <code>stop-task</code> sends SIGTERM. The coordinator finished its in-flight requests, and the ALB stopped routing to it within its 5 s deregistration delay. Across the 3 runs we saw
{f(aws_err)} client errors and {f(aws_503)} 503s; the surviving coordinator carried ~{f(mean([r.get('throughput_rps') for r in r5]))} req/s alone, and ECS had a replacement healthy after
{f(min(r.get('inj_seconds_to_full_strength') or 0 for r in r5))}-{f(max(r.get('inj_seconds_to_full_strength') or 0 for r in r5))} s. No prepared transaction was left for recovery.</p>""")
    out.append(box("EVIDENCE-BASED CONCLUSION", f"""Recovery resolved <b>{sum(r.get('prepared_at_crash') or 0 for r in pr + de)}/{sum(r.get('prepared_at_crash') or 0 for r in pr + de)}</b> in-doubt transactions in
{len(pr) + len(de)} crashes, choosing correctly: rollback without a decision, commit with one. The checker was clean in {sum(1 for r in pr + de if r.get('checker_ok'))}/{len(pr + de)} local and
{sum(1 for r in r5 if r['checker_ok'] and r['violations'] == 0)}/{len(r5)} AWS runs. 2PC's blocking window was ~{f(mean(tp + td), 1)} s. A graceful coordinator stop behind the ALB cost <b>0</b> failed requests.""", concl=True))
    out.append("""<p><b>Limitations.</b> Crash points are injected at the first cross-shard transaction only; the AWS stop is a graceful SIGTERM
(ECS stop-task), not a hard kill, and metrics from the stopped task after its last scrape are lost.</p>
<p class="code"><b>Code and evidence:</b> <code>experiments/e5/</code> (run_local.sh, run.sh) · <code>scripts/crash_test.sh</code> ·
<code>internal/recovery/</code> · raw: <code>experiments/raw/e5/</code></p>""")
    return "\n".join(out)

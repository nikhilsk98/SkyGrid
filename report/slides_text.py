"""Slide content for report/build.py. Numbers come from `n` (see build.numbers)."""


def _slide(body: str, k: int, total: int) -> str:
    return f'<section class="slide">{body}<div class="foot">SkyGrid · {k}/{total}</div></section>'


PROTOCOL_SVG = """
<svg viewBox="0 0 1100 430" width="100%">
  <defs><marker id="a" markerWidth="10" markerHeight="8" refX="9" refY="4" orient="auto"><path d="M0,0 L10,4 L0,8 z" fill="#374151"/></marker></defs>
  <g font-size="19">
    <rect x="20" y="20" width="190" height="390" rx="10" fill="#eef2ff" stroke="#2563eb"/><text x="115" y="50" text-anchor="middle" font-weight="700">Coordinator</text>
    <rect x="455" y="20" width="190" height="390" rx="10" fill="#fff7ed" stroke="#f97316"/><text x="550" y="50" text-anchor="middle" font-weight="700">Shards A, B</text>
    <rect x="890" y="20" width="190" height="390" rx="10" fill="#ecfdf5" stroke="#16a34a"/><text x="985" y="50" text-anchor="middle" font-weight="700">Metadata DB</text>
    <line x1="210" y1="95" x2="455" y2="95" stroke="#374151" stroke-width="2.5" marker-end="url(#a)"/><text x="330" y="85" text-anchor="middle">1. INSERT rows; PREPARE TRANSACTION</text>
    <line x1="455" y1="135" x2="210" y2="135" stroke="#374151" stroke-width="2.5" marker-end="url(#a)"/><text x="330" y="160" text-anchor="middle">prepared (locks held)</text>
    <path d="M210,205 C500,205 600,205 890,205" stroke="#16a34a" stroke-width="3.5" fill="none" marker-end="url(#a)"/><text x="550" y="195" text-anchor="middle" font-weight="700" fill="#166534">2. INSERT decision_log(txn, COMMIT)  ← commit point</text>
    <line x1="210" y1="280" x2="455" y2="280" stroke="#374151" stroke-width="2.5" marker-end="url(#a)"/><text x="330" y="270" text-anchor="middle">3. COMMIT PREPARED</text>
    <rect x="660" y="300" width="215" height="105" rx="8" fill="#fff" stroke="#9ca3af" stroke-dasharray="6 4"/>
    <text x="767" y="326" text-anchor="middle" font-weight="700">Recovery</text>
    <text x="767" y="352" text-anchor="middle" font-size="16">prepared &gt; 5 s old:</text>
    <text x="767" y="374" text-anchor="middle" font-size="16">INSERT ABORT (same key)</text>
    <text x="767" y="396" text-anchor="middle" font-size="16">loser reads the winner</text>
    <line x1="875" y1="340" x2="890" y2="300" stroke="#9ca3af" stroke-width="2" marker-end="url(#a)"/>
  </g>
</svg>"""

ARCH_SVG = """
<svg viewBox="0 0 1100 400" width="100%"><g font-size="19">
  <defs><marker id="b" markerWidth="10" markerHeight="8" refX="9" refY="4" orient="auto"><path d="M0,0 L10,4 L0,8 z" fill="#374151"/></marker></defs>
  <rect x="10" y="160" width="150" height="70" rx="8" fill="#f3f4f6" stroke="#6b7280"/><text x="85" y="192" text-anchor="middle">Locust</text><text x="85" y="214" text-anchor="middle" font-size="15">(laptop)</text>
  <rect x="220" y="160" width="110" height="70" rx="8" fill="#f3f4f6" stroke="#6b7280"/><text x="275" y="202" text-anchor="middle">ALB</text>
  <rect x="390" y="100" width="190" height="60" rx="8" fill="#eef2ff" stroke="#2563eb"/><text x="485" y="137" text-anchor="middle">coordinator 1</text>
  <rect x="390" y="230" width="190" height="60" rx="8" fill="#eef2ff" stroke="#2563eb"/><text x="485" y="267" text-anchor="middle">coordinator 2</text>
  <g fill="#fff7ed" stroke="#f97316">
    <rect x="680" y="30" width="150" height="55" rx="8"/><rect x="680" y="100" width="150" height="55" rx="8"/><rect x="680" y="170" width="150" height="55" rx="8"/><rect x="680" y="240" width="150" height="55" rx="8"/></g>
  <text x="755" y="64" text-anchor="middle">shard 0</text><text x="755" y="134" text-anchor="middle">shard 1</text><text x="755" y="204" text-anchor="middle">shard 2</text><text x="755" y="274" text-anchor="middle">shard 3</text>
  <rect x="900" y="120" width="190" height="110" rx="8" fill="#ecfdf5" stroke="#16a34a"/><text x="995" y="155" text-anchor="middle">metadata DB</text><text x="995" y="182" text-anchor="middle" font-size="15">routing_table</text><text x="995" y="204" text-anchor="middle" font-size="15">decision_log · flights</text>
  <rect x="680" y="325" width="150" height="55" rx="8" fill="#fff" stroke="#9ca3af" stroke-dasharray="6 4"/><text x="755" y="359" text-anchor="middle">recovery</text>
  <rect x="390" y="325" width="190" height="55" rx="8" fill="#fff" stroke="#9ca3af" stroke-dasharray="6 4"/><text x="485" y="359" text-anchor="middle">Prometheus/Grafana</text>
  <g stroke="#374151" stroke-width="2" marker-end="url(#b)">
    <line x1="160" y1="195" x2="220" y2="195"/><line x1="330" y1="185" x2="390" y2="135"/><line x1="330" y1="205" x2="390" y2="260"/>
    <line x1="580" y1="130" x2="680" y2="130"/><line x1="580" y1="260" x2="680" y2="200"/><line x1="580" y1="140" x2="900" y2="170"/></g>
</g></svg>"""


def slides_body(n, H) -> str:
    f, m2, m3, m4, m1, m5 = H.f, n["m2"], n["m3"], n["m4"], n["m1"], n["m5"]
    e5l = n["e5l"]
    s = []

    s.append("""<div class="title"><h1>SkyGrid</h1>
      <div class="lead">Sharded airspace reservations for delivery drones:<br>2PC, recovery, and what it costs on AWS</div>
      <p>Nikhil Shivakumar · Anuj Chobe · Aqeel Zaman</p>
      <p class="muted small">github.com/nikhilsk98/SkyGrid</p></div>""")

    s.append("""<h2>The problem</h2><div class="cols"><div><ul>
      <li>Drones reserve every <b>(cell, time slot)</b> on their path before flying</li>
      <li>100 × 100 grid, 1-second slots, 20 logical regions</li>
      <li><b>Safety:</b> no two drones ever hold the same cell at the same time, even when coordinators crash</li>
      <li>Paths cross regions, and regions live on different shards</li></ul></div>
      <div><div class="box">Why it is interesting: a crisp, checkable invariant, natural hot spots, and partitioned data that forces <b>distributed transactions</b>.</div></div></div>""")

    s.append(f"""<h2>Architecture</h2>{ARCH_SVG}
      <p class="small muted">20 regions → N shards through a versioned routing table (scattered or neighbor placement). Coordinators are stateless; Postgres enforces the unique (cell, slot) key on each shard.</p>""")

    s.append(f"""<h2>Reservation protocol: 2PC + decision log + recovery race</h2>{PROTOCOL_SVG}
      <p class="small">One shard: local transaction. Several shards: PREPARE everywhere, then the decision insert is the commit point. Presumed abort: no decision means ABORT. Recovery and coordinator race on the same primary key, and the loser follows the stored decision.</p>""")

    s.append("""<h2>AWS deployment (lab account, cost-aware)</h2><div class="cols"><div><ul>
      <li>ECS Fargate, <b>ARM64</b>, us-east-1</li>
      <li>Postgres 16 as Fargate tasks: metadata + 4 shards (0.5 vCPU / 1 GB)</li>
      <li>Coordinators behind an ALB; recovery + ops services</li>
      <li>No NAT, RDS or service discovery (denied in the lab): DB IPs passed in by a two-stage deploy</li></ul></div>
      <div><ul><li>Prometheus + Grafana on the laptop scrape the tasks</li>
      <li>Every session: <code>deploy.sh</code> → experiments → <code>destroy.sh</code> + leftover check, under a <code>trap</code></li>
      <li>Estimated spend: <b>""" + H.esc(H.meta.get("aws_cost_short", "see report")) + """</b></li></ul></div></div>""")

    rows = [["E1", "Correct under contention? Best retry policy?", "local"],
            ["E2", "Cost of 2PC vs cross-shard share", "AWS"],
            ["E3", "Placement: scattered vs neighbor", "AWS"],
            ["E4", "Scaling 1 / 2 / 4 shards", "AWS"],
            ["E5", "Coordinator crash mid-2PC", "local + AWS"]]
    s.append("<h2>Experiments</h2>" + H.table(["#", "Question", "Where"], rows) +
             f"""<p class="small">3 repetitions × 60 s per configuration (10 s warm-up), all reported. Server-side Prometheus metrics; an independent checker after every run: <b>{n['clean_runs']}/{n['total_runs']} runs clean</b>.</p>""")

    if m1:
        u500, none, nob, jit = (m1.get(k, {}) for k in ("hot-u500", "retry-none", "retry-nobackoff", "retry-jitter"))
        s.append(f"""<h2>E1: contention and retries</h2><img class="chart wide" src="../experiments/figures/e1_contention.png"><div><div class="box concl"><b>0 violations</b> in {sum(1 for r in n['r1'] if r['violations'] == 0)}/{len(n['r1'])} runs, up to {f(u500.get('throughput_rps'))} req/s on one hot region. Retrying with a later slot: <b>{f(none.get('reserved_rps'), 1)} → {f(jit.get('reserved_rps'), 1)}</b> reserved/s. Backoff vs immediate retry: no measurable difference ({f(nob.get('reserved_rps'), 1)} vs {f(jit.get('reserved_rps'), 1)}/s), because the conflicts are taken cells, not held locks.</div></div>""")

    if m2:
        c0, c50 = m2.get("cross-0", {}), m2.get("cross-50", {})
        s.append(f"""<h2>E2: what 2PC costs</h2><img class="chart wide" src="../experiments/figures/e2_2pc_cost.png"><div><div class="box concl">At 50% cross-shard, cross-shard requests have a median of <b>{f(c50.get('cross_p50_ms'))} ms</b> against <b>{f(c50.get('single_p50_ms'))} ms</b> single-shard (<b>{f((c50.get('cross_p50_ms') or 0) / (c50.get('single_p50_ms') or 1), 1)}×</b>).</div>
          <p class="small">Goodput {f(c0.get('reserved_rps'))} → {f(c50.get('reserved_rps'))} reserved/s at the same 200 req/s offered: long cross-shard paths collide more, and one collision aborts the whole 2PC attempt.</p></div>""")
    if m3:
        sc, nb = m3.get("scattered", {}), m3.get("neighbor", {})
        s.append(f"""<h2>E3: placement matters</h2><img class="chart wide" src="../experiments/figures/e3_placement.png"><div><div class="box concl">Neighbor placement cut the share of requests needing 2PC from <b>{f(sc.get('cross_share_pct'), 1)}%</b> to <b>{f(nb.get('cross_share_pct'), 1)}%</b>, and p50 from {f(sc.get('all_p50_ms'))} to {f(nb.get('all_p50_ms'))} ms.</div></div>""")
    if m4:
        a, c = m4.get("s1-c1", {}), m4.get("s4-c2", {})
        s.append(f"""<h2>E4: scaling with shards</h2><img class="chart wide" src="../experiments/figures/e4_scaling.png"><div><div class="box concl">1 shard + 1 coordinator answered <b>{f(a.get('throughput_rps'))}</b> req/s; 4 shards + 2 coordinators answered <b>{f(c.get('throughput_rps'))}</b> req/s at 600 req/s offered. Median latency {f(a.get('all_p50_ms'))} → {f(c.get('all_p50_ms'))} ms.</div></div>""")

    pr, de = e5l.get("prepare", []), e5l.get("decision", [])
    aws5 = m5.get("aws-stop-coordinator", {}) if m5 else {}
    s.append(f"""<h2>E5: coordinator crash mid-2PC</h2><div class="cols3"><div><img class="chart" src="../experiments/figures/e5_recovery.png"></div>
      <div><ul class="small"><li>Crash after PREPARE: recovery <b>rolled back</b> all in-doubt transactions in {f(H.mean([r['time_to_resolve_ms'] / 1000 for r in pr]), 1)} s on average</li>
      <li>Crash after the decision: recovery <b>committed</b> them in {f(H.mean([r['time_to_resolve_ms'] / 1000 for r in de]), 1)} s</li>
      <li>Checker clean in {sum(1 for r in pr + de if r.get('checker_ok'))}/{len(pr + de)} local runs</li>
      <li>AWS, one of 2 coordinators stopped: <b>0 failed requests</b>, full strength again in {f(aws5.get('inj_seconds_to_full_strength'))} s; checker clean in {sum(1 for r in n['r5'] if r['checker_ok'] and r['violations'] == 0)}/{len(n['r5'])} runs</li></ul>
      <div class="box">Blocking is the price of 2PC: locks stay held for ~threshold + one scan.</div></div></div>""")

    s.append("""<h2>Lessons, trade-offs and future work</h2><div class="cols"><div><ul>
      <li><b>Placement beats tuning:</b> fewer cross-shard paths is the cheapest 2PC</li>
      <li><b>2PC blocks:</b> a dead coordinator holds locks until recovery acts (~6-7 s)</li>
      <li><b>Retries help, backoff did not:</b> hot-spot conflicts are taken cells, not held locks</li>
      <li><b>Measure server-side;</b> always destroy (trap + leftover check)</li></ul></div>
      <div><p><b>Future work</b></p><ul class="small">
      <li>Load generator inside the VPC; longer runs; diagnose the 4 s p99 tail in E4</li>
      <li>Online region migration (routing table already has a <i>migrating</i> state)</li>
      <li>Replicated decision log (metadata DB is a single point of failure)</li>
      <li>Persistent storage for Postgres tasks; 8+ shards</li></ul></div></div>""")

    total = len(s)
    return "".join(_slide(b, i + 1, total) for i, b in enumerate(s))

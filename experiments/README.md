# Experiments

Five experiments. Each folder has `config.yaml` (configurations), `run.sh`
(runs them and aggregates), `analyze.py` (writes `runs.csv`, `results.csv`,
`results.json`) and a `README.md` with the hypothesis and the outcome.
Owner label: Aqeel (workload and runners).

| # | Question | Where |
|---|---|---|
| [E1](e1/) | Does the system stay correct under heavy contention, and which retry policy works best? | local |
| [E2](e2/) | What does 2PC cost as the cross-shard share grows? | AWS |
| [E3](e3/) | How much does region placement change the 2PC share and latency? | AWS |
| [E4](e4/) | How does throughput change with 1, 2, 4 shards? | AWS |
| [E5](e5/) | What happens when a coordinator dies mid-transaction? | local + AWS |

## Method (all experiments)

One repetition (`skyrun.repetition`):

1. **reset**: roll back leftover SkyGrid prepared transactions, truncate
   reservations, flights and the decision log (`ops reset`)
2. **seed**: write the routing table for the configuration (`ops seed`),
   then wait 2.5 s so every coordinator reloads it
3. **load**: Locust (`loadtest/locustfile.py`, `--processes -1`) for
   warm-up + run seconds (default 10 + 60), `constant_throughput` per user
4. **drain**: wait for in-flight requests and one more Prometheus scrape
5. **check**: the consistency checker (`ops check`) over every shard

Three repetitions per configuration; charts show the mean as a bar and each
run as a dot.

**Primary numbers are server-side**: Prometheus `increase()` / 
`histogram_quantile()` over the measurement window (warm-up excluded) on the
coordinators' own metrics. Prometheus extrapolates `increase()` to the
window edges, so counts are not always whole numbers. Locust's CSV/HTML
files are kept as a client-side view. On AWS they include the round trip from
the laptop to the ALB.

```bash
make up obs-up build                                 # local databases, Prometheus/Grafana, binaries
TARGET=local experiments/e1/run.sh                   # E1
experiments/e5/run_local.sh                          # E5, local crash injection
infra/scripts/deploy.sh                              # AWS (see infra/README.md)
TARGET=aws experiments/e2/run.sh                     # E2-E4, E5 AWS part
infra/scripts/destroy.sh
python experiments/plot_all.py                       # figures/ (PNG 200 dpi + PDF)
python experiments/grafana_snapshot.py out.png T0 T1 # dashboard screenshot
```

`DRY=1` runs 20 s repetitions into `raw-dry/` (dry run). Output per run:
`raw/<exp>/<config>/run<k>/summary.json` (server metrics, checker summary,
client outcome counts), `checker.json`, Locust `locust_stats.csv` and
`locust.html`.

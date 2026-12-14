# Piazza post draft (ready to paste once the TODO slots are filled)

**Title:** SkyGrid: sharded drone-airspace reservations with 2PC, final report and code

Hi all! Our team (Nikhil Shivakumar, Anuj Chobe, Aqeel Zaman) built
**SkyGrid**, a reservation service where delivery drones reserve every
(cell, time slot) on their flight path. The city grid is split into 20
logical regions on Postgres shards. Paths that cross shards commit with
two-phase commit and a decision log, and a recovery service resolves
transactions left in doubt by a crashed coordinator. An independent checker
verifies after every run that no two drones ever hold the same cell at the
same time.

- Report (PDF, 5 pages): TODO link to the report
- Code: https://github.com/nikhilsk98/SkyGrid
- Slides: TODO link to the slides

**Headline results:** TODO, copy the summary table from page 1 of the report.

## Related projects

Look for projects with:
- sharded or partitioned stores
- distributed transactions or reservations (booking, inventory, seat reservation)
- geo-partitioned systems (ride matching, delivery dispatch, location services)
- fault-injection or crash-recovery studies

### 1. TODO: project title
- Link: TODO (Piazza post URL)
- Similarities: TODO
- Differences: TODO
- What we learned from it: TODO

### 2. TODO: project title
- Link: TODO (Piazza post URL)
- Similarities: TODO
- Differences: TODO
- What we learned from it: TODO

### 3. TODO: project title
- Link: TODO (Piazza post URL)
- Similarities: TODO
- Differences: TODO
- What we learned from it: TODO

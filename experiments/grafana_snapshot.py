"""Screenshots the SkyGrid Grafana dashboard for a time window.

    python experiments/grafana_snapshot.py OUT.png [FROM_UNIX_S TO_UNIX_S]

Needs the obs profile running (make obs-up) and Playwright's Chromium.
"""
import sys
import time

from playwright.sync_api import sync_playwright

GRAFANA = "http://localhost:3000"


def main() -> int:
    out = sys.argv[1]
    t1 = float(sys.argv[3]) if len(sys.argv) > 3 else time.time()
    t0 = float(sys.argv[2]) if len(sys.argv) > 2 else t1 - 600
    url = f"{GRAFANA}/d/skygrid/skygrid?orgId=1&from={int(t0 * 1000)}&to={int(t1 * 1000)}&kiosk"
    with sync_playwright() as p:
        b = p.chromium.launch()
        pg = b.new_page(viewport={"width": 1600, "height": 1000}, device_scale_factor=1.5)
        pg.goto(url, wait_until="networkidle")
        pg.wait_for_timeout(3000)
        pg.screenshot(path=out, full_page=True)
        b.close()
    print("wrote", out)
    return 0


if __name__ == "__main__":
    sys.exit(main())

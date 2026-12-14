"""Builds report/report.html and report/slides.html from experiment results,
then renders them to 3-experiments-report/experiments-report.pdf and
5-presentation-slides/slides.pdf with Playwright Chromium.

    python report/build.py            # HTML + PDF
    python report/build.py --html     # HTML only

Every number comes from experiments/eN/results.json (aggregated by
experiments/eN/analyze.py) or experiments/raw/e5/local-*/run*/result.json.
"""
from __future__ import annotations

import html
import json
import statistics
import sys
from pathlib import Path

REPO = Path(__file__).resolve().parent.parent
EXP = REPO / "experiments"
REP = REPO / "report"
FIG = EXP / "figures"
META = json.loads((REP / "meta.json").read_text()) if (REP / "meta.json").exists() else {}


# ------------------------------------------------------------------ data --

def results(exp: str):
    p = EXP / exp / "results.json"
    if not p.exists():
        return [], {}
    d = json.loads(p.read_text())
    return d["runs"], {m["config"]: m for m in d["means"]}


def runs_of(runs, cfg):
    return sorted((r for r in runs if r["config"] == cfg), key=lambda r: r["run"])


def e5_local():
    out = {}
    for point in ("prepare", "decision"):
        rs = []
        for p in sorted((EXP / "raw" / "e5" / f"local-{point}").glob("run*/result.json")):
            rs.append(json.loads(p.read_text()))
        out[point] = rs
    return out


def f(v, nd=0, unit=""):
    if v is None:
        return "n/a"
    return f"{v:,.{nd}f}{unit}"


def mean(xs):
    xs = [x for x in xs if x is not None]
    return statistics.fmean(xs) if xs else None


def per_run(runs, cfg, key, nd=0):
    return " / ".join(f(r.get(key), nd) for r in runs_of(runs, cfg))


def esc(s: str) -> str:
    return html.escape(s, quote=False)


def fig(name: str, caption: str) -> str:
    return f'<figure><img src="../experiments/figures/{name}.png"><figcaption>{caption}</figcaption></figure>'


def table(headers, rows, num_cols=()):
    h = "".join(f'<th class="{"n" if i in num_cols else ""}">{x}</th>' for i, x in enumerate(headers))
    body = ""
    for r in rows:
        body += "<tr>" + "".join(f'<td class="{"n" if i in num_cols else ""}">{x}</td>' for i, x in enumerate(r)) + "</tr>"
    return f"<table><tr>{h}</tr>{body}</table>"


def box(title, text, concl=False):
    return f'<div class="box{" concl" if concl else ""}"><b class="t">{title}</b>{text}</div>'


# ------------------------------------------------------------- numbers --

def numbers() -> dict:
    """All values quoted in the prose, computed once."""
    n: dict = {}
    r1, m1 = results("e1")
    r2, m2 = results("e2")
    r3, m3 = results("e3")
    r4, m4 = results("e4")
    r5, m5 = results("e5")
    n.update(r1=r1, m1=m1, r2=r2, m2=m2, r3=r3, m3=m3, r4=r4, m4=m4, r5=r5, m5=m5, e5l=e5_local())
    allruns = r1 + r2 + r3 + r4 + r5
    n["total_runs"] = len(allruns) + sum(len(v) for v in n["e5l"].values())
    n["clean_runs"] = sum(1 for r in allruns if r["checker_ok"] and r["violations"] == 0) + \
        sum(1 for v in n["e5l"].values() for r in v if r.get("checker_ok"))
    n["checked_flights"] = sum(r.get("checked_flights") or 0 for r in allruns)
    return n


# ---------------------------------------------------------------- report --

def build_report(n: dict) -> str:
    from report_text import report_body  # prose lives next to this file
    css = (REP / "style.css").read_text()
    return f"""<!DOCTYPE html><html><head><meta charset="utf-8"><title>SkyGrid experiments report</title>
<style>{css}</style></head><body>{report_body(n, H)}</body></html>"""


def build_slides(n: dict) -> str:
    from slides_text import slides_body
    css = (REP / "slides.css").read_text()
    return f"""<!DOCTYPE html><html><head><meta charset="utf-8"><title>SkyGrid slides</title>
<style>{css}</style></head><body>{slides_body(n, H)}</body></html>"""


class H:  # helpers handed to the text modules
    f = staticmethod(f)
    mean = staticmethod(mean)
    per_run = staticmethod(per_run)
    runs_of = staticmethod(runs_of)
    fig = staticmethod(fig)
    table = staticmethod(table)
    box = staticmethod(box)
    esc = staticmethod(esc)
    meta = META


def render_pdf(html_path: Path, pdf_path: Path, slides: bool = False) -> int:
    from playwright.sync_api import sync_playwright
    from pypdf import PdfReader
    with sync_playwright() as p:
        b = p.chromium.launch()
        pg = b.new_page()
        pg.goto(html_path.as_uri(), wait_until="networkidle")
        if slides:
            pg.pdf(path=str(pdf_path), width="13.333in", height="7.5in", print_background=True,
                   margin={"top": "0", "right": "0", "bottom": "0", "left": "0"})
        else:
            pg.pdf(path=str(pdf_path), format="Letter", print_background=True,
                   margin={"top": "0.6in", "right": "0.6in", "bottom": "0.6in", "left": "0.6in"})
        b.close()
    return len(PdfReader(str(pdf_path)).pages)


def main() -> int:
    sys.path.insert(0, str(REP))
    n = numbers()
    (REP / "report.html").write_text(build_report(n))
    (REP / "slides.html").write_text(build_slides(n))
    print("wrote report.html and slides.html")
    if "--html" in sys.argv:
        return 0
    pages = render_pdf(REP / "report.html", REPO / "3-experiments-report" / "experiments-report.pdf")
    print(f"experiments-report.pdf: {pages} pages")
    spages = render_pdf(REP / "slides.html", REPO / "5-presentation-slides" / "slides.pdf", slides=True)
    print(f"slides.pdf: {spages} slides")
    return 0 if pages <= 5 else 1


if __name__ == "__main__":
    sys.exit(main())

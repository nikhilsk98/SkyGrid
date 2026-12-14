"""Renders a Markdown file to PDF (Letter, 0.6 in margins) with Playwright.

    python docs/tools/md2pdf.py 2-project-management/project-management.md 2-project-management/project-management.pdf
"""
import sys
from pathlib import Path

import markdown
from playwright.sync_api import sync_playwright

CSS = """
@page { size: Letter; margin: 0.6in; }
body { font-family: "Helvetica Neue", Helvetica, Arial, sans-serif; font-size: 10pt; line-height: 1.35; color: #111827; }
h1 { font-size: 17pt; margin: 0 0 6pt; } h2 { font-size: 12.5pt; border-bottom: 1.5px solid #2563eb; padding-bottom: 2pt; margin-top: 14pt; }
table { border-collapse: collapse; width: 100%; font-size: 8.8pt; margin: 4pt 0 8pt; }
th, td { border-bottom: 1px solid #d1d5db; padding: 3pt 5pt; text-align: left; vertical-align: top; }
th { background: #f3f4f6; } tr { break-inside: avoid; }
img { max-width: 100%; } code { font-size: 8.8pt; } em { color: #4b5563; }
"""


def main() -> int:
    src, dst = Path(sys.argv[1]).resolve(), Path(sys.argv[2]).resolve()
    body = markdown.markdown(src.read_text(), extensions=["tables", "fenced_code"])
    html_path = dst.with_suffix(".tmp.html")
    html_path.write_text(f"<!DOCTYPE html><html><head><meta charset='utf-8'><style>{CSS}</style></head><body>{body}</body></html>")
    # Relative image paths resolve against the source folder.
    html_path = html_path.replace(src.parent / html_path.name)
    with sync_playwright() as p:
        b = p.chromium.launch()
        pg = b.new_page()
        pg.goto(html_path.as_uri(), wait_until="networkidle")
        pg.pdf(path=str(dst), format="Letter", print_background=True,
               margin={"top": "0.6in", "right": "0.6in", "bottom": "0.6in", "left": "0.6in"})
        b.close()
    html_path.unlink()
    print("wrote", dst)
    return 0


if __name__ == "__main__":
    sys.exit(main())

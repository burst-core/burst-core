"""Fail the build if a page's go-import tag would be unreadable to `go get`.

`go get burst-core.dev/burst-core/...` fetches the page (often the 404 page)
and reads its <head> with a lenient XML decoder. The decoder stops at the
first syntax error unless it has already found a go-import tag, and inline
<script> and <style> elements can hold text such as `e<<5` that it cannot
parse. So the go-import tag must come before the first of them.
"""

import logging
from pathlib import Path

from mkdocs.exceptions import PluginError

log = logging.getLogger("mkdocs.hooks.goimport")

TAG = (
    '<meta name="go-import" content="burst-core.dev/burst-core git '
    'https://github.com/burst-core/burst-core">'
)
PAGES = ("index.html", "404.html", "burst-core/index.html")


def on_post_build(config, **kwargs):
    site = Path(config["site_dir"])
    for name in PAGES:
        html = (site / name).read_text(encoding="utf-8")
        at = html.find(TAG)
        if at < 0:
            raise PluginError(f"{name}: no go-import tag ({TAG})")
        head = html[: html.find("</head>")]
        blockers = [i for i in (head.find("<script"), head.find("<style")) if i >= 0]
        if blockers and min(blockers) < at:
            raise PluginError(
                f"{name}: the go-import tag comes after an inline <script> or "
                "<style>, so `go get` cannot read it; keep it in the "
                "site_meta block of overrides/main.html"
            )
    log.info("go-import tag is ahead of inline scripts on %s", ", ".join(PAGES))

"""mkdocs hook: fill in library versions at build time, so they can't go stale.

Pages use one token, replaced before Markdown rendering:

- ``[[version:adder]]`` -> the library's latest release, linked to it.

Versions come from each repo's latest GitHub release (staRburst: CRAN). If
that can't be reached (offline builds, rate limits, or
``BURST_DOCS_OFFLINE=1``), the hook falls back to the version in the
library's manifest: the clone docs.yml puts next to this file's repo, or this
repo itself for burst-core and aji. A token naming an unknown library is a
warning, so ``mkdocs build --strict`` catches typos.

Set ``GITHUB_TOKEN`` to raise the GitHub API rate limit (docs.yml does).
"""

from __future__ import annotations

import json
import logging
import os
import re
import tomllib
import urllib.request
from pathlib import Path

log = logging.getLogger("mkdocs.hooks.burst_versions")

# name -> (source, where to look it up, manifest path relative to this repo,
#          manifest kind). Directories match the clones made by docs.yml.
LIBS = {
    "burst-core": ("github", "burst-core/burst-core", "aji/aji.go", "go-const"),
    "aji": ("github", "burst-core/burst-core", "aji/aji.go", "go-const"),
    "adder": ("github", "scttfrdmn/adder", "adder/pyproject.toml", "pyproject"),
    "stet": ("github", "scttfrdmn/stet", "stet/package.json", "package.json"),
    "fatou": ("github", "scttfrdmn/Fatou.jl", "Fatou.jl/Project.toml", "project.toml"),
    "starburst": ("cran", "starburst", None, None),
    "ferro": ("github", "scttfrdmn/ferro", "ferro/Cargo.toml", "cargo"),
    "kopi": ("github", "scttfrdmn/kopi", "kopi/build.gradle", "gradle"),
    "tacet": ("github", "scttfrdmn/tacet", "tacet/src/Tacet/Tacet.csproj", "csproj"),
}

TOKEN = re.compile(r"\[\[version:([a-z-]+)\]\]")
SEMVER = re.compile(r"^v?(\d+\.\d+\.\d+)$")

# name -> (version, url) or None
_found: dict[str, tuple[str, str] | None] = {}


def _get_json(url: str) -> dict | None:
    req = urllib.request.Request(
        url, headers={"Accept": "application/json", "User-Agent": "burst-core-docs"}
    )
    token = os.environ.get("GITHUB_TOKEN")
    if token and url.startswith("https://api.github.com/"):
        req.add_header("Authorization", f"Bearer {token}")
    try:
        with urllib.request.urlopen(req, timeout=10) as r:
            return json.load(r)
    except Exception as e:  # network, HTTP or JSON error: fall back
        log.info("burst_versions: %s failed (%s)", url, e)
        return None


def _from_release(source: str, ref: str) -> tuple[str, str] | None:
    if os.environ.get("BURST_DOCS_OFFLINE") == "1":
        return None
    if source == "cran":
        d = _get_json(f"https://crandb.r-pkg.org/{ref}")
        if d and d.get("Version"):
            return d["Version"], f"https://cran.r-project.org/package={ref}"
        return None
    d = _get_json(f"https://api.github.com/repos/{ref}/releases/latest")
    m = SEMVER.match((d or {}).get("tag_name", ""))
    if m:
        return m.group(1), d["html_url"]
    return None


def _from_manifest(path: Path, kind: str) -> str | None:
    try:
        text = path.read_text()
    except OSError:
        return None
    try:
        if kind == "pyproject":
            return tomllib.loads(text)["project"]["version"]
        if kind == "cargo":
            return tomllib.loads(text)["package"]["version"]
        if kind == "project.toml":
            return tomllib.loads(text)["version"]
        if kind == "package.json":
            return json.loads(text)["version"]
    except Exception:
        return None
    patterns = {
        "go-const": r'const version = "([^"]+)"',
        "gradle": r"version\s*=\s*['\"]([^'\"]+)['\"]",
        "csproj": r"<Version>([^<]+)</Version>",
    }
    m = re.search(patterns.get(kind, r"$^"), text)
    return m.group(1) if m else None


def on_config(config, **kwargs):
    root = Path(config.config_file_path).parent
    for name, (source, ref, manifest, kind) in LIBS.items():
        found = _from_release(source, ref)
        if not found and manifest:
            v = _from_manifest(root / manifest, kind)
            repo = f"https://github.com/{ref}" if source == "github" else None
            found = (v, repo) if v and repo else None
        _found[name] = found
    log.info("burst_versions: %s", {k: v and v[0] for k, v in _found.items()})
    return config


def on_page_markdown(markdown, page, config, files, **kwargs):
    def sub(m: re.Match) -> str:
        name = m.group(1)
        if name not in LIBS:
            log.warning(
                "burst_versions: %s: unknown library %r", page.file.src_uri, name
            )
            return m.group(0)
        found = _found.get(name)
        if not found:
            return "—"
        version, url = found
        return f"[{version}]({url})"

    return TOKEN.sub(sub, markdown)

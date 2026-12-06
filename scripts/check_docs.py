#!/usr/bin/env python3
"""Check the docs site: links, anchors, the URL list, and redirects.

Usage:
    python3 scripts/check_docs.py          # check, exit 1 on a violation
    python3 scripts/check_docs.py --write  # regenerate docs/urls.txt

Every page and heading anchor is a published URL. docs/urls.txt records them,
so a rename shows up as a diff in review. When a page or anchor leaves the
list, add a line to docs/redirects.txt:

    old.md#old-anchor -> new.md#new-anchor

A deleted page redirects to its nearest surviving parent page.
"""
from __future__ import annotations

import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
DOCS = ROOT / "docs"
URLS = DOCS / "urls.txt"
REDIRECTS = DOCS / "redirects.txt"

HEADING = re.compile(r"^#{1,6}\s+(.+?)\s*$", re.M)
LINK = re.compile(r"\]\(([^)\s]+)\)")
SCHEME = ("http://", "https://", "mailto:")


def slug(heading: str) -> str:
    """Approximate GitHub's heading anchor: lowercase, drop punctuation, hyphenate."""
    text = heading.strip().lower()
    text = re.sub(r"[^\w가-힣\s-]", "", text)
    return re.sub(r"\s+", "-", text)


def pages() -> list[Path]:
    found = sorted(DOCS.rglob("*.md"))
    root_readme = ROOT / "README.md"
    if root_readme.exists():
        found.append(root_readme)
    return found


def rel(path: Path) -> str:
    return path.relative_to(ROOT).as_posix()


def anchors(path: Path) -> set[str]:
    return {slug(m) for m in HEADING.findall(path.read_text(encoding="utf-8"))}


def url_list(paths: list[Path]) -> list[str]:
    urls: list[str] = []
    for path in paths:
        urls.append(rel(path))
        urls.extend(f"{rel(path)}#{a}" for a in sorted(anchors(path)))
    return sorted(urls)


def read_redirects() -> dict[str, str]:
    if not REDIRECTS.exists():
        return {}
    mapping: dict[str, str] = {}
    entries = False
    for line in REDIRECTS.read_text(encoding="utf-8").splitlines():
        stripped = line.strip()
        if stripped.startswith("## "):
            entries = True
            continue
        if not entries or not stripped or stripped.startswith("#"):
            continue
        stripped = stripped.removeprefix("- ").strip().strip("`").strip()
        old, _, new = stripped.partition("->")
        old, new = old.strip().strip("`").strip(), new.strip().strip("`").strip()
        if not new:
            raise SystemExit(f"redirects.txt: expected 'old -> new', got: {line}")
        mapping[old.strip()] = new.strip()
    return mapping


def resolve(target: str) -> str:
    """Follow redirect chains until the target stops changing."""
    seen = set()
    while target in REDIRECTS_MAP and target not in seen:
        seen.add(target)
        target = REDIRECTS_MAP[target]
    return target


def check_links(paths: list[Path]) -> list[str]:
    errors: list[str] = []
    for path in paths:
        text = path.read_text(encoding="utf-8")
        for raw in LINK.findall(text):
            if raw.startswith(SCHEME):
                continue
            target = resolve(raw)
            page, _, frag = target.partition("#")
            page = page.replace("%20", " ")
            resolved_page = (path.parent / page).resolve() if page else path
            try:
                shown = rel(resolved_page)
            except ValueError:
                shown = page
            if not resolved_page.exists():
                errors.append(f"{rel(path)}: broken link to {raw} (resolves to {target})")
                continue
            if frag and resolved_page.suffix == ".md":
                if slug(frag) not in anchors(resolved_page):
                    errors.append(
                        f"{rel(path)}: missing anchor #{frag} in {shown} (link: {raw})"
                    )
    return errors


def check_urls(paths: list[Path]) -> list[str]:
    if not URLS.exists():
        return [f"{rel(URLS)} is missing; run with --write"]
    committed = [line.strip() for line in URLS.read_text(encoding="utf-8").splitlines() if line.strip()]
    current = url_list(paths)
    removed = [u for u in committed if u not in set(current)]
    errors: list[str] = []
    for url in removed:
        # A page alias redirects every anchor on the page; an anchor alias redirects one.
        if url in REDIRECTS_MAP or url.split("#")[0] in REDIRECTS_MAP:
            continue
        errors.append(f"removed URL {url}: add a redirect or alias to docs/redirects.txt")
    added = [u for u in current if u not in set(committed)]
    if added:
        errors.append(
            f"{rel(URLS)} is stale ({len(added)} new urls); run --write and commit the result"
        )
    return errors


def check_redirect_targets() -> list[str]:
    errors: list[str] = []
    for old, new in REDIRECTS_MAP.items():
        page, _, frag = new.partition("#")
        path = (ROOT / page).resolve() if page else None
        if path is None or not path.exists():
            errors.append(f"redirect {old} points to missing page {new}")
        elif frag and path.suffix == ".md" and slug(frag) not in anchors(path):
            errors.append(f"redirect {old} points to missing anchor {new}")
    return errors


def removed_without_redirect(paths: list[Path]) -> list[str]:
    """URLs that left the committed list without an alias."""
    if not URLS.exists():
        return []
    committed = {line.strip() for line in URLS.read_text(encoding="utf-8").splitlines() if line.strip()}
    current = set(url_list(paths))
    return sorted(
        url
        for url in committed - current
        if url not in REDIRECTS_MAP and url.split("#")[0] not in REDIRECTS_MAP
    )


def main() -> int:
    paths = pages()
    unaliased = removed_without_redirect(paths)
    if "--write" in sys.argv:
        if unaliased:
            print("refusing to regenerate the URL list; these URLs have no redirect:")
            for url in unaliased:
                print(f"  {url}")
            print("Add an alias to docs/redirects.txt first.")
            return 1
        URLS.write_text("\n".join(url_list(paths)) + "\n", encoding="utf-8")
        print(f"wrote {rel(URLS)} ({len(url_list(paths))} urls)")
    errors = check_links(paths) + check_urls(paths) + check_redirect_targets()
    for error in errors:
        print(error)
    print(f"{len(paths)} pages, {len(url_list(paths))} urls, {len(errors)} problems")
    return 1 if errors else 0


REDIRECTS_MAP = read_redirects()

if __name__ == "__main__":
    sys.exit(main())

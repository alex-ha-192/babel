#!/usr/bin/env python3
"""Rebuilds the XPointer cases and checks them against the books' own source.

    KOREADER=/path/to/lib/koreader python3 testdata/xpointer/build.py <name>

writes cases/<name>.json, where <name> is the KOReader release, e.g. v2026.07.1.
With --check it writes nothing and fails if the engine now answers differently.
"""

import hashlib
import html
import json
import os
import pathlib
import re
import subprocess
import sys
import tempfile
import xml.etree.ElementTree as ET
import zipfile

import generate

HERE = pathlib.Path(__file__).resolve().parent
OPF = "{http://www.idpf.org/2007/opf}"


def squash(text):
    """Comparison form: no white space at all, so block breaks cannot matter.
    Soft hyphens go too, because the engine leaves them out."""
    return re.sub(r"[\s\u00ad]+", "", text)


def visible(element):
    """The text the engine reports: <rp> and display:none content are left out."""
    if element.tag.endswith("}rp") or "display:none" in element.get("style", "").replace(" ", ""):
        return ""
    inner = "".join(visible(child) + (child.tail or "") for child in element)
    return (element.text or "") + inner


def chapters(path):
    """[(href, squashed text)] for the spine items that exist, in spine order."""
    with zipfile.ZipFile(path) as z:
        package = ET.fromstring(z.read("OPS/content.opf"))
        hrefs = {item.get("id"): item.get("href") for item in package.iter(OPF + "item")}
        result = []
        for ref in package.iter(OPF + "itemref"):
            href = hrefs.get(ref.get("idref"))
            if href is None:
                continue  # the engine gives a missing item no DocFragment
            source = z.read("OPS/" + href).decode("utf-8")
            body = ET.fromstring(source.split("<!DOCTYPE html>\n", 1)[-1]).find("{http://www.w3.org/1999/xhtml}body")
            result.append(("OPS/" + href, squash(visible(body))))
        return result


def build(koreader):
    with tempfile.TemporaryDirectory() as tmp:
        raw = pathlib.Path(tmp) / "raw.json"
        subprocess.run(
            ["./luajit", str(HERE / "oracle.lua"), str(HERE.parent.parent), tmp + "/cache", str(raw)],
            cwd=koreader, check=True, stdout=subprocess.DEVNULL,
        )
        data = json.loads(raw.read_text(encoding="utf-8"))
    total = 0
    for book in data["books"]:
        path = HERE / book["file"]
        book["file_sha256"] = hashlib.sha256(path.read_bytes()).hexdigest()
        spine = chapters(path)
        for number, case in enumerate(book["cases"]):
            href, text = spine[case["spine_index"]]
            case["id"] = f"{path.name.split('.')[0]}-{number:03d}"
            case["href"] = href
            quote = case["text"]
            joined = squash(quote["before"] + quote["exact"] + quote["after"])
            if squash(quote["exact"]) not in text or joined not in text:
                sys.exit(f"{case['id']}: the engine's text is not in {href}: {html.escape(quote['exact'])!r}")
        total += len(book["cases"])
    if total < 200:
        sys.exit(f"only {total} cases")
    return data, total


def main():
    koreader = os.environ.get("KOREADER")
    args = [a for a in sys.argv[1:] if a != "--check"]
    if not koreader or len(args) != 1:
        sys.exit(__doc__)
    before = {p.name: p.read_bytes() for p in (HERE / "books").glob("*.epub")}
    for make in (generate.inline, generate.blocks, generate.scripts, generate.kepub,
                 generate.spine, generate.single, generate.long):
        make()
    data, total = build(koreader)
    target = HERE / "cases" / (args[0] + ".json")
    text = json.dumps(data, ensure_ascii=False, indent=1, sort_keys=True) + "\n"
    if "--check" in sys.argv:
        changed = [n for n, b in before.items() if (HERE / "books" / n).read_bytes() != b]
        if changed or not target.exists() or target.read_text(encoding="utf-8") != text:
            sys.exit(f"the cases differ from {target.name}")
    else:
        target.parent.mkdir(exist_ok=True)
        target.write_text(text, encoding="utf-8")
    print(f"{total} cases, all found in the books")


if __name__ == "__main__":
    main()

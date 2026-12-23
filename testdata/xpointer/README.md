# XPointer cases

What KOReader's engine says about places in real (small) books, so the server's
converter can be tested against it without KOReader.

| Path | What |
|---|---|
| `books/*.epub` | Test books, made by `generate.py` |
| `cases/<KOReader release>.json` | The engine's answers, made by `build.py` |
| `oracle.lua` | The script that asks the engine |

## Format

```
{ "cre_dom_version": 20240114,
  "books": [ { "file": "books/inline.epub", "file_sha256": "...",
    "cases": [ {
      "id": "inline-000",
      "kind": "page" | "word" | "range" | "target",
      "spine_index": 0,              // DocFragment[N] - 1
      "href": "OPS/text/c0.xhtml",   // path inside the zip
      "xpointer": "/body/DocFragment[1]/body/p[1]/text().0",
      "xpointer_end": "...",         // only for range and target
      "total_progression": 0.0123,   // what a Kobo would send; engine layout, not text share
      "text": { "before": "...", "exact": "...", "after": "..." }
    } ] } ] }
```

`text` is exactly what the plugin sends (`babel/position.lua`). `page` and
`word` cases are reading positions, the others are highlights.

## What the server must do

- Kobo to phone: from `xpointer` (and `xpointer_end`), find text equal to
  `text.exact` after collapsing white space.
- Phone to Kobo: from `href` and `text`, give back `xpointer`.
- Every case is either right or marked `approximate`. Never wrong and `exact`.

## Things the engine does that a converter has to copy

- A comment or CDATA section splits a text node, so `text()[2]` can follow
  `text()[1]` with no element in between.
- Text nodes longer than 8192 characters are split.
- Block boundaries appear as `\n` in `text`. Offsets count code points after
  white space is collapsed, except in `pre`.
- Soft hyphens (U+00AD) are left out of `text`. Offsets still count them in the
  node, so strip them only when comparing.
- `<rp>` and `display:none` content is left out of `text`.
- A spine `itemref` with no manifest item gets no `DocFragment`
  (`spine.epub`): `spine_index` counts only the items that exist.
- Items marked `linear="no"` do get one.
- A book with one spine item has `DocFragment` without a number.

## Rebuilding

```
KOREADER=/path/to/lib/koreader python3 testdata/xpointer/build.py v2026.07.1
```

Add `--check` to fail when an engine answers differently from the stored file.

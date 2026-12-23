#!/usr/bin/env python3
"""Builds the books behind the XPointer cases. Same input, same bytes.

    python3 testdata/xpointer/generate.py
"""

import pathlib
import zipfile

HERE = pathlib.Path(__file__).parent

CONTAINER = (
    '<?xml version="1.0"?>\n<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">'
    '<rootfiles><rootfile full-path="OPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles>'
    "</container>\n"
)


def page(body, lang="en", head=""):
    return (
        '<?xml version="1.0" encoding="utf-8"?>\n<!DOCTYPE html>\n'
        f'<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops" lang="{lang}">\n'
        f"<head><title>t</title>{head}</head>\n<body>\n{body}\n</body>\n</html>\n"
    )


def book(name, chapters, nonlinear=(), broken_after=None, extra_manifest=""):
    items = "".join(
        f'<item id="c{i}" href="text/c{i}.xhtml" media-type="application/xhtml+xml"/>' for i in range(len(chapters))
    )
    refs = []
    for i in range(len(chapters)):
        refs.append(f'<itemref idref="c{i}"{" linear=\"no\"" if i in nonlinear else ""}/>')
        if i == broken_after:
            refs.append('<itemref idref="missing"/>')
    opf = (
        '<?xml version="1.0" encoding="utf-8"?>\n'
        '<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="id">'
        '<metadata xmlns:dc="http://purl.org/dc/elements/1.1/">'
        f'<dc:identifier id="id">babel-xpointer-{name}</dc:identifier><dc:title>{name}</dc:title>'
        "<dc:language>en</dc:language></metadata>"
        f"<manifest>{items}{extra_manifest}</manifest><spine>{''.join(refs)}</spine></package>\n"
    )
    entries = [
        ("mimetype", "application/epub+zip"),
        ("META-INF/container.xml", CONTAINER),
        ("OPS/content.opf", opf),
    ] + [(f"OPS/text/c{i}.xhtml", c) for i, c in enumerate(chapters)]
    suffix = ".kepub.epub" if name == "kepub" else ".epub"
    with zipfile.ZipFile(HERE / "books" / (name + suffix), "w") as z:
        for path, data in entries:
            info = zipfile.ZipInfo(path, date_time=(2026, 1, 1, 0, 0, 0))
            info.external_attr = 0o644 << 16
            info.compress_type = zipfile.ZIP_STORED if path == "mimetype" else zipfile.ZIP_DEFLATED
            z.writestr(info, data)


WORDS = (
    "river lantern quiet harbour morning paper winter garden letter window copper meadow "
    "signal orchard stone evening compass thread ladder mirror candle voyage"
).split()


def prose(seed, count):
    """Deterministic filler with no repeats worth speaking of."""
    out, x = [], seed * 7919 + 17
    for i in range(count):
        x = (x * 1103515245 + 12345) % (1 << 31)
        word = WORDS[x % len(WORDS)]
        if i % 11 == 0:
            word = word.capitalize()
        out.append(word + ("." if i % 11 == 10 else "," if i % 7 == 6 else ""))
    return " ".join(out) + "."


def inline():
    one = page(
        "<h1>Nested   inline</h1>\n"
        "<p>Plain <em>emphasis <strong>strong <a href=\"#n\">linked <span>deep</span> text</a></strong> tail</em> after.</p>\n"
        "<p>\n   Leading and trailing   space,\n\ttabs and\nnewlines.   </p>\n"
        "<p><em>one</em> <em>two</em> <em>three</em> <b>four</b><i>five</i> six</p>\n"
        "<p>Water is H<sub>2</sub>O and x<sup>2</sup> is a <small>small</small> square.</p>\n"
        f"<p>{prose(1, 120)}</p>"
    )
    two = page(
        "<p>Entities: fish &amp; chips, 1 &lt; 2 &gt; 0, &quot;quoted&quot;, caf&#233;, dash&#x2014;here.</p>\n"
        "<p>A non&#160;breaking space and a soft hy&#173;phen and a zero&#8203;width one.</p>\n"
        "<p>Before<!-- a comment -->between<!-- another -->after the comments.</p>\n"
        "<p>Left <![CDATA[raw <cdata> & text]]> right.</p>\n"
        "<p>line one<br/>line two<br/><br/>line four</p>\n"
        "<p/>\n<p></p>\n<p> </p>\n<div/>\n"
        "<p>After the empty paragraphs.</p>\n"
        '<p>A picture <img src="none.png" alt="alt text"/> in a line.</p>\n'
        '<p>Shown <span style="display:none">never shown</span> and <span hidden="hidden">marked hidden</span> words.</p>\n'
        '<p style="display:none">A whole hidden paragraph.</p>\n'
        f"<p>{prose(2, 150)}</p>"
    )
    book("inline", [one, two])


def blocks():
    one = page(
        "<h1>Lists</h1>\n<ul>\n  <li>First item</li>\n  <li>Second item with <em>stress</em></li>\n"
        "  <li>Third:\n    <ol><li>nested one</li><li>nested two</li></ol>\n  </li>\n</ul>\n"
        "<dl><dt>Term</dt><dd>Definition of the term.</dd><dt>Other</dt><dd><p>Block definition.</p></dd></dl>\n"
        "<blockquote><p>Quoted words.</p><p>More quoted words.</p></blockquote>\n"
        f"<div><div><div><p>{prose(3, 90)}</p></div></div></div>"
    )
    two = page(
        "<h2>Tables</h2>\n<table>\n  <caption>A table</caption>\n"
        "  <thead><tr><th>Name</th><th>Value</th></tr></thead>\n"
        "  <tbody>\n    <tr><td>alpha</td><td>one</td></tr>\n    <tr><td>beta</td><td><p>two</p></td></tr>\n  </tbody>\n</table>\n"
        "<pre>first line\n    indented line\n\nafter a blank line\ttab</pre>\n"
        "<hr/>\n<figure><figcaption>A caption under nothing.</figcaption></figure>\n"
        '<aside epub:type="footnote" id="n"><p>A footnote of some words.</p></aside>\n'
        "<p>Code: <code>a  =  b</code> done.</p>\n"
        f"<section><p>{prose(4, 100)}</p><p>{prose(5, 100)}</p></section>"
    )
    book("blocks", [one, two])


def scripts():
    one = page(
        "<p><ruby>漢<rt>kan</rt>字<rt>ji</rt></ruby>を<ruby>読<rp>(</rp><rt>よ</rt><rp>)</rp></ruby>む。"
        "これは日本語の文章です。区切りの空白はありません。</p>\n"
        "<p>中文段落没有空格，一个字接着一个字。</p>\n"
        "<p>Emoji 😀 and 👩‍👩‍👧 family, astral 𝔸𝔹ℂ letters, combining é and ñ.</p>\n"
        f"<p>{prose(6, 80)}</p>",
        lang="ja",
    )
    two = page(
        '<p dir="rtl" lang="he">שלום עולם, זהו משפט בעברית עם <em>הדגשה</em> באמצע.</p>\n'
        '<p dir="rtl" lang="ar">هذه جملة باللغة العربية فيها أرقام ١٢٣ و 456.</p>\n'
        '<p>Mixed: the word <span dir="rtl">שלום</span> sits in English.</p>\n'
        "<p>Ελληνικά και Русский текст вместе.</p>\n"
        f"<p>{prose(7, 80)}</p>"
    )
    book("scripts", [one, two])


def kepub():
    def chapter(number):
        paragraphs = []
        for p in range(1, 9):
            spans = "".join(
                f'<span class="koboSpan" id="kobo.{p}.{s}">{prose(number * 100 + p * 10 + s, 6 + (p + s) % 9)} </span>'
                for s in range(1, 5)
            )
            if p % 3 == 0:
                spans += f'<em><span class="koboSpan" id="kobo.{p}.5">Stressed words here.</span></em>'
            paragraphs.append(f"<p>{spans}</p>")
        return page(
            '<div id="book-columns"><div id="book-inner">\n'
            f'<h1><span class="koboSpan" id="kobo.0.1">Chapter {number}</span></h1>\n'
            + "\n".join(paragraphs)
            + "\n</div></div>"
        )

    book("kepub", [chapter(1), chapter(2)])


def spine():
    chapters = [page(f"<h1>Part {i}</h1>\n<p>Marker{i} {prose(10 + i, 60)}</p>\n<p>{prose(20 + i, 40)}</p>") for i in range(6)]
    book("spine", chapters, nonlinear={1, 4}, broken_after=2)


def single():
    paragraphs = "\n".join(f"<p>Paragraph {i}: {prose(30 + i, 40)}</p>" for i in range(30))
    book("single", [page(paragraphs)])


def long():
    repeated = "The same sentence appears again and again. "
    one = page(f"<p>{prose(50, 4000)}</p>\n<p>{prose(51, 30)} <em>{prose(52, 1600)}</em> {prose(53, 30)}</p>")
    two = page("".join(f"<p>{repeated * 3}Only number {i} differs. {repeated * 3}</p>\n" for i in range(12)))
    book("long", [one, two])


if __name__ == "__main__":
    (HERE / "books").mkdir(exist_ok=True)
    for make in (inline, blocks, scripts, kepub, spine, single, long):
        make()

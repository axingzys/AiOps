#!/usr/bin/env python3
"""Export the OpsCenter Markdown product specification to a self-contained DOCX."""

from __future__ import annotations

import html
import re
import shutil
import struct
import subprocess
import tempfile
import urllib.request
import zipfile
from datetime import datetime, timezone
from pathlib import Path
from xml.sax.saxutils import escape


ROOT = Path(__file__).resolve().parents[1]
SPEC = ROOT / "docs/product/opshub-product-specification.md"
MATRIX = ROOT / "docs/product/opshub-feature-acceptance-matrix.md"
OUTPUT = ROOT / "docs/product/OpsCenter-产品说明书-V1.1.docx"
MERMAID_URL = "https://cdn.jsdelivr.net/npm/mermaid@11.4.1/dist/mermaid.min.js"
CHROME_CANDIDATES = (
    "/opt/google/chrome/google-chrome",
    "/opt/google/chrome/chrome",
    "google-chrome",
    "chromium",
)

NS = (
    'xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" '
    'xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" '
    'xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" '
    'xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" '
    'xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture"'
)


def find_chrome() -> str:
    for candidate in CHROME_CANDIDATES:
        resolved = shutil.which(candidate) if "/" not in candidate else candidate
        if resolved and Path(resolved).exists():
            return str(resolved)
    raise RuntimeError("Chrome executable not found; Mermaid diagrams cannot be rendered")


def png_size(path: Path) -> tuple[int, int]:
    with path.open("rb") as file:
        signature = file.read(24)
    if signature[:8] != b"\x89PNG\r\n\x1a\n":
        raise ValueError(f"Unsupported image format: {path}")
    return struct.unpack(">II", signature[16:24])


def render_mermaid(blocks: list[str], temp_dir: Path) -> list[Path]:
    if not blocks:
        return []
    chrome = find_chrome()
    mermaid_js = temp_dir / "mermaid.min.js"
    urllib.request.urlretrieve(MERMAID_URL, mermaid_js)
    results: list[Path] = []
    for index, source in enumerate(blocks, start=1):
        html_path = temp_dir / f"diagram-{index:02d}.html"
        png_path = temp_dir / f"diagram-{index:02d}.png"
        html_path.write_text(
            "<!doctype html><html><head><meta charset='utf-8'>"
            "<style>html,body{margin:0;background:#fff;width:1600px;height:900px;overflow:hidden;}"
            "body{display:flex;align-items:center;justify-content:center;font-family:'Microsoft YaHei','Noto Sans CJK SC',sans-serif;}"
            ".mermaid{width:1500px;height:820px;display:flex;align-items:center;justify-content:center;}"
            ".mermaid svg{width:1500px!important;height:820px!important;max-width:none!important;max-height:none!important;}"
            "</style></head><body><div class='mermaid'>"
            + html.escape(source)
            + "</div><script src='mermaid.min.js'></script>"
            "<script>mermaid.initialize({startOnLoad:true,theme:'neutral',securityLevel:'strict',"
            "fontFamily:'Microsoft YaHei, Noto Sans CJK SC, sans-serif',flowchart:{htmlLabels:true}});</script>"
            "</body></html>",
            encoding="utf-8",
        )
        command = [
            chrome,
            "--headless=new",
            "--no-sandbox",
            "--disable-gpu",
            "--hide-scrollbars",
            "--allow-file-access-from-files",
            "--window-size=1600,900",
            "--virtual-time-budget=5000",
            f"--screenshot={png_path}",
            html_path.as_uri(),
        ]
        result = subprocess.run(command, capture_output=True, text=True, timeout=45)
        if result.returncode != 0 or not png_path.exists():
            raise RuntimeError(f"Mermaid render failed for diagram {index}: {result.stderr.strip()}")
        results.append(png_path)
    return results


def extract_mermaid(markdown: str) -> list[str]:
    return re.findall(r"```mermaid\n(.*?)\n```", markdown, flags=re.DOTALL)


def inline_runs(text: str) -> str:
    tokens = re.split(r"(`[^`]+`|\*\*[^*]+\*\*|\[[^]]+\]\([^)]+\))", text)
    runs: list[str] = []
    for token in tokens:
        if not token:
            continue
        props = ""
        value = token
        if token.startswith("**") and token.endswith("**"):
            value = token[2:-2]
            props = "<w:rPr><w:b/><w:bCs/></w:rPr>"
        elif token.startswith("`") and token.endswith("`"):
            value = token[1:-1]
            props = '<w:rPr><w:rFonts w:ascii="Consolas" w:hAnsi="Consolas"/><w:shd w:fill="F2F4F7"/></w:rPr>'
        elif token.startswith("[") and "](" in token and token.endswith(")"):
            match = re.match(r"\[([^]]+)\]\(([^)]+)\)", token)
            if match:
                value = f"{match.group(1)}（{match.group(2)}）"
                props = '<w:rPr><w:color w:val="0563C1"/><w:u w:val="single"/></w:rPr>'
        runs.append(f'<w:r>{props}<w:t xml:space="preserve">{escape(value)}</w:t></w:r>')
    return "".join(runs)


def paragraph(text: str = "", style: str | None = None, *, keep_next: bool = False,
              page_break_before: bool = False, align: str | None = None,
              indent: int | None = None, spacing_after: int = 100) -> str:
    p_props: list[str] = []
    if style:
        p_props.append(f'<w:pStyle w:val="{style}"/>')
    if keep_next:
        p_props.append("<w:keepNext/>")
    if page_break_before:
        p_props.append("<w:pageBreakBefore/>")
    if align:
        p_props.append(f'<w:jc w:val="{align}"/>')
    if indent is not None:
        p_props.append(f'<w:ind w:left="{indent}" w:hanging="360"/>')
    p_props.append(f'<w:spacing w:after="{spacing_after}" w:line="360" w:lineRule="auto"/>')
    props = f"<w:pPr>{''.join(p_props)}</w:pPr>"
    return f"<w:p>{props}{inline_runs(text)}</w:p>"


def page_break() -> str:
    return '<w:p><w:r><w:br w:type="page"/></w:r></w:p>'


def table(rows: list[list[str]], widths: list[int] | None = None) -> str:
    if not rows:
        return ""
    column_count = max(len(row) for row in rows)
    if widths is None:
        widths = [int(9000 / column_count)] * column_count
    table_parts = [
        "<w:tbl>",
        '<w:tblPr><w:tblStyle w:val="TableGrid"/><w:tblW w:w="0" w:type="auto"/>'
        '<w:tblLayout w:type="autofit"/><w:tblLook w:val="04A0" w:firstRow="1" w:lastRow="0" '
        'w:firstColumn="1" w:lastColumn="0" w:noHBand="0" w:noVBand="1"/></w:tblPr>',
        "<w:tblGrid>" + "".join(f'<w:gridCol w:w="{widths[i] if i < len(widths) else widths[-1]}"/>' for i in range(column_count)) + "</w:tblGrid>",
    ]
    for row_index, row in enumerate(rows):
        table_parts.append("<w:tr>")
        for column_index in range(column_count):
            value = row[column_index] if column_index < len(row) else ""
            fill = '<w:shd w:fill="DCE6F1"/>' if row_index == 0 else ""
            bold = "<w:b/><w:bCs/>" if row_index == 0 else ""
            width = widths[column_index] if column_index < len(widths) else widths[-1]
            table_parts.append(
                f'<w:tc><w:tcPr><w:tcW w:w="{width}" w:type="dxa"/>{fill}'
                '<w:tcMar><w:top w:w="80" w:type="dxa"/><w:left w:w="100" w:type="dxa"/>'
                '<w:bottom w:w="80" w:type="dxa"/><w:right w:w="100" w:type="dxa"/></w:tcMar></w:tcPr>'
                f'<w:p><w:pPr><w:spacing w:after="40" w:line="300" w:lineRule="auto"/></w:pPr>'
                f'<w:r><w:rPr>{bold}</w:rPr><w:t xml:space="preserve">{escape(value)}</w:t></w:r></w:p></w:tc>'
            )
        table_parts.append("</w:tr>")
    table_parts.append("</w:tbl>")
    table_parts.append(paragraph("", spacing_after=80))
    return "".join(table_parts)


class DocxBuilder:
    def __init__(self, work_dir: Path) -> None:
        self.work_dir = work_dir
        self.parts: list[str] = []
        self.relationships: list[tuple[str, str, str]] = []
        self.media: list[tuple[Path, str]] = []
        self.image_index = 0

    def add_image(self, image_path: Path, alt: str, *, max_width_inches: float = 6.5,
                  max_height_inches: float = 7.2) -> None:
        width_px, height_px = png_size(image_path)
        width_inches = width_px / 144.0
        height_inches = height_px / 144.0
        scale = min(max_width_inches / width_inches, max_height_inches / height_inches, 1.0)
        cx = int(width_inches * scale * 914400)
        cy = int(height_inches * scale * 914400)
        self.image_index += 1
        media_name = f"image{self.image_index}.png"
        rel_id = f"rId{self.image_index}"
        self.media.append((image_path, media_name))
        self.relationships.append((
            rel_id,
            "http://schemas.openxmlformats.org/officeDocument/2006/relationships/image",
            f"media/{media_name}",
        ))
        drawing = f"""
<w:p><w:pPr><w:jc w:val="center"/><w:spacing w:after="120"/></w:pPr><w:r><w:drawing>
<wp:inline distT="0" distB="0" distL="0" distR="0">
<wp:extent cx="{cx}" cy="{cy}"/><wp:effectExtent l="0" t="0" r="0" b="0"/>
<wp:docPr id="{self.image_index}" name="{escape(alt)}" descr="{escape(alt)}"/>
<wp:cNvGraphicFramePr><a:graphicFrameLocks noChangeAspect="1"/></wp:cNvGraphicFramePr>
<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/picture">
<pic:pic><pic:nvPicPr><pic:cNvPr id="{self.image_index}" name="{media_name}"/><pic:cNvPicPr/></pic:nvPicPr>
<pic:blipFill><a:blip r:embed="{rel_id}"/><a:stretch><a:fillRect/></a:stretch></pic:blipFill>
<pic:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="{cx}" cy="{cy}"/></a:xfrm>
<a:prstGeom prst="rect"><a:avLst/></a:prstGeom></pic:spPr></pic:pic>
</a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>
"""
        self.parts.append(drawing)

    def add_markdown(self, markdown: str, source_dir: Path, diagrams: list[Path],
                     *, skip_first_h1: bool = False) -> None:
        lines = markdown.splitlines()
        index = 0
        diagram_index = 0
        skipped_h1 = False
        while index < len(lines):
            line = lines[index]
            if line.startswith("```mermaid"):
                index += 1
                while index < len(lines) and lines[index] != "```":
                    index += 1
                if diagram_index >= len(diagrams):
                    raise RuntimeError("Missing rendered Mermaid diagram")
                self.add_image(diagrams[diagram_index], f"流程图 {diagram_index + 1}", max_height_inches=4.4)
                diagram_index += 1
                index += 1
                continue
            image_match = re.match(r"!\[([^]]*)\]\(([^)]+)\)", line)
            if image_match:
                image_path = (source_dir / image_match.group(2)).resolve()
                self.add_image(image_path, image_match.group(1))
                index += 1
                continue
            heading_match = re.match(r"^(#{1,4})\s+(.*)$", line)
            if heading_match:
                level = len(heading_match.group(1))
                title = heading_match.group(2)
                if skip_first_h1 and level == 1 and not skipped_h1:
                    skipped_h1 = True
                else:
                    self.parts.append(paragraph(title, f"Heading{level}", keep_next=True))
                index += 1
                continue
            if line.startswith("|") and index + 1 < len(lines) and re.match(r"^\|?\s*:?-+", lines[index + 1]):
                rows: list[list[str]] = []
                while index < len(lines) and lines[index].startswith("|"):
                    cells = [cell.strip() for cell in lines[index].strip().strip("|").split("|")]
                    if not all(re.fullmatch(r":?-+:?", cell.replace(" ", "")) for cell in cells):
                        rows.append(cells)
                    index += 1
                self.parts.append(table(rows))
                continue
            ordered = re.match(r"^(\d+)\.\s+(.*)$", line)
            bullet = re.match(r"^-\s+(.*)$", line)
            if ordered:
                self.parts.append(paragraph(f"{ordered.group(1)}. {ordered.group(2)}", "ListParagraph", indent=360))
            elif bullet:
                self.parts.append(paragraph(f"• {bullet.group(1)}", "ListParagraph", indent=360))
            elif line.strip() == "---":
                self.parts.append('<w:p><w:pPr><w:pBdr><w:bottom w:val="single" w:sz="6" w:space="1" w:color="B7C9E2"/></w:pBdr></w:pPr></w:p>')
            elif line.strip():
                self.parts.append(paragraph(line.strip()))
            else:
                self.parts.append(paragraph("", spacing_after=40))
            index += 1

    def build(self, output: Path) -> None:
        created = datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
        cover = "".join([
            paragraph("OpsCenter", "Title", align="center", spacing_after=120),
            paragraph("产品说明书", "Subtitle", align="center", spacing_after=320),
            paragraph("V1.1", align="center", spacing_after=120),
            paragraph("基线日期：2026-08-07", align="center", spacing_after=120),
            paragraph("适用对象：产品、研发、测试、实施、售前、运维、DBA、平台工程团队", align="center", spacing_after=120),
            page_break(),
            paragraph("目录", "Heading1", keep_next=True),
            '<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> TOC \\o "1-3" \\h \\z \\u </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>打开文档后右键更新目录</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>',
            page_break(),
        ])
        section = (
            '<w:sectPr><w:pgSz w:w="11906" w:h="16838"/>'
            '<w:pgMar w:top="1134" w:right="1134" w:bottom="1134" w:left="1134" w:header="708" w:footer="708" w:gutter="0"/>'
            '<w:cols w:space="708"/><w:docGrid w:linePitch="312"/></w:sectPr>'
        )
        document_xml = f'<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:document {NS}><w:body>{cover}{"".join(self.parts)}{section}</w:body></w:document>'
        rels_xml = '<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">' + "".join(
            f'<Relationship Id="{rel_id}" Type="{rel_type}" Target="{target}"/>'
            for rel_id, rel_type, target in self.relationships
        ) + "</Relationships>"
        content_types = """<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
<Default Extension="xml" ContentType="application/xml"/>
<Default Extension="png" ContentType="image/png"/>
<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>
<Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/>
<Override PartName="/docProps/core.xml" ContentType="application/vnd.openxmlformats-package.core-properties+xml"/>
<Override PartName="/docProps/app.xml" ContentType="application/vnd.openxmlformats-officedocument.extended-properties+xml"/>
</Types>"""
        package_rels = """<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>
<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties" Target="docProps/core.xml"/>
<Relationship Id="rId3" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/extended-properties" Target="docProps/app.xml"/>
</Relationships>"""
        core_xml = f"""<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:dcterms="http://purl.org/dc/terms/" xmlns:dcmitype="http://purl.org/dc/dcmitype/" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">
<dc:title>OpsCenter 产品说明书</dc:title><dc:subject>产品功能、流程、权限与验收基线</dc:subject><dc:creator>OpsCenter 项目组</dc:creator><cp:lastModifiedBy>OpsCenter 项目组</cp:lastModifiedBy><dcterms:created xsi:type="dcterms:W3CDTF">{created}</dcterms:created><dcterms:modified xsi:type="dcterms:W3CDTF">{created}</dcterms:modified></cp:coreProperties>"""
        app_xml = """<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/extended-properties" xmlns:vt="http://schemas.openxmlformats.org/officeDocument/2006/docPropsVTypes"><Application>OpsCenter Document Exporter</Application><AppVersion>1.0</AppVersion></Properties>"""
        styles_xml = """<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Aptos" w:hAnsi="Aptos" w:eastAsia="Microsoft YaHei"/><w:sz w:val="21"/><w:szCs w:val="21"/><w:lang w:val="zh-CN" w:eastAsia="zh-CN"/></w:rPr></w:rPrDefault><w:pPrDefault><w:pPr><w:spacing w:after="100" w:line="360" w:lineRule="auto"/></w:pPr></w:pPrDefault></w:docDefaults>
<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/><w:qFormat/></w:style>
<w:style w:type="paragraph" w:styleId="Title"><w:name w:val="Title"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:qFormat/><w:rPr><w:rFonts w:eastAsia="Microsoft YaHei"/><w:b/><w:color w:val="17365D"/><w:sz w:val="56"/><w:szCs w:val="56"/></w:rPr></w:style>
<w:style w:type="paragraph" w:styleId="Subtitle"><w:name w:val="Subtitle"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:qFormat/><w:rPr><w:rFonts w:eastAsia="Microsoft YaHei"/><w:color w:val="365F91"/><w:sz w:val="36"/><w:szCs w:val="36"/></w:rPr></w:style>
<w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:qFormat/><w:pPr><w:keepNext/><w:keepLines/><w:spacing w:before="320" w:after="140"/><w:outlineLvl w:val="0"/></w:pPr><w:rPr><w:rFonts w:eastAsia="Microsoft YaHei"/><w:b/><w:color w:val="17365D"/><w:sz w:val="32"/><w:szCs w:val="32"/></w:rPr></w:style>
<w:style w:type="paragraph" w:styleId="Heading2"><w:name w:val="heading 2"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:qFormat/><w:pPr><w:keepNext/><w:keepLines/><w:spacing w:before="240" w:after="100"/><w:outlineLvl w:val="1"/></w:pPr><w:rPr><w:rFonts w:eastAsia="Microsoft YaHei"/><w:b/><w:color w:val="1F4E79"/><w:sz w:val="27"/><w:szCs w:val="27"/></w:rPr></w:style>
<w:style w:type="paragraph" w:styleId="Heading3"><w:name w:val="heading 3"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:qFormat/><w:pPr><w:keepNext/><w:keepLines/><w:spacing w:before="180" w:after="80"/><w:outlineLvl w:val="2"/></w:pPr><w:rPr><w:rFonts w:eastAsia="Microsoft YaHei"/><w:b/><w:color w:val="2F5597"/><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr></w:style>
<w:style w:type="paragraph" w:styleId="Heading4"><w:name w:val="heading 4"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:qFormat/><w:pPr><w:keepNext/><w:spacing w:before="140" w:after="60"/><w:outlineLvl w:val="3"/></w:pPr><w:rPr><w:b/><w:color w:val="4472C4"/></w:rPr></w:style>
<w:style w:type="paragraph" w:styleId="ListParagraph"><w:name w:val="List Paragraph"/><w:basedOn w:val="Normal"/><w:qFormat/><w:pPr><w:ind w:left="360"/></w:pPr></w:style>
<w:style w:type="table" w:styleId="TableGrid"><w:name w:val="Table Grid"/><w:tblPr><w:tblBorders><w:top w:val="single" w:sz="4" w:color="B7C9E2"/><w:left w:val="single" w:sz="4" w:color="B7C9E2"/><w:bottom w:val="single" w:sz="4" w:color="B7C9E2"/><w:right w:val="single" w:sz="4" w:color="B7C9E2"/><w:insideH w:val="single" w:sz="4" w:color="D9E2F3"/><w:insideV w:val="single" w:sz="4" w:color="D9E2F3"/></w:tblBorders></w:tblPr></w:style>
</w:styles>"""
        output.parent.mkdir(parents=True, exist_ok=True)
        with zipfile.ZipFile(output, "w", zipfile.ZIP_DEFLATED) as package:
            package.writestr("[Content_Types].xml", content_types)
            package.writestr("_rels/.rels", package_rels)
            package.writestr("docProps/core.xml", core_xml)
            package.writestr("docProps/app.xml", app_xml)
            package.writestr("word/document.xml", document_xml)
            package.writestr("word/styles.xml", styles_xml)
            package.writestr("word/_rels/document.xml.rels", rels_xml)
            for source, media_name in self.media:
                package.write(source, f"word/media/{media_name}")


def main() -> None:
    spec_markdown = SPEC.read_text(encoding="utf-8")
    matrix_markdown = MATRIX.read_text(encoding="utf-8")
    with tempfile.TemporaryDirectory(prefix="opshub-docx-") as temp:
        temp_dir = Path(temp)
        diagrams = render_mermaid(extract_mermaid(spec_markdown), temp_dir)
        builder = DocxBuilder(temp_dir)
        builder.add_markdown(spec_markdown, SPEC.parent, diagrams, skip_first_h1=True)
        builder.parts.append(page_break())
        builder.parts.append(paragraph("附录 A：产品功能与验收矩阵", "Heading1", keep_next=True))
        builder.add_markdown(matrix_markdown, MATRIX.parent, [], skip_first_h1=True)
        builder.build(OUTPUT)
    print(f"created {OUTPUT}")


if __name__ == "__main__":
    main()

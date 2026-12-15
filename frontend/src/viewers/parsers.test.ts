import { describe, expect, it } from "vitest";
import { parseWorkbook } from "./parsers/workbook";
import { MAX_PPTX_SLIDES, parsePptx } from "./parsers/pptx";
import { buildCsv, buildPptx, buildXlsx, PNG_1X1, toArrayBuffer } from "./testFixtures";

describe("parseWorkbook", () => {
  it("parses every sheet of a real .xlsx buffer in order", async () => {
    const wb = await parseWorkbook(
      await buildXlsx({ Budget: [["Item", "Cost"], ["Pens", "3"]], Notes: [["Hello"]] }),
    );
    expect(wb.map((s) => s.name)).toEqual(["Budget", "Notes"]);
    expect(wb[0].rows).toEqual([["Item", "Cost"], ["Pens", "3"]]);
    expect(wb[1].rows).toEqual([["Hello"]]);
  });
  it("parses a .csv buffer into a single sheet", async () => {
    const wb = await parseWorkbook(buildCsv("a,b\n1,2\n"));
    expect(wb).toHaveLength(1);
    expect(wb[0].rows).toEqual([["a", "b"], ["1", "2"]]);
  });
  it("handles quoted CSV fields, escaped quotes, CRLF, BOM and blank lines", async () => {
    const wb = await parseWorkbook(buildCsv('\uFEFFname,note\r\n"Smith, J","say ""hi"""\r\n\r\nx,y'));
    expect(wb[0].rows).toEqual([["name", "note"], ["Smith, J", 'say "hi"'], ["x", "y"]]);
  });
  it("throws a clear error on an empty buffer", async () => {
    await expect(parseWorkbook(new ArrayBuffer(0))).rejects.toThrow(/workbook/i);
  });
  it("rejects binary garbage that is neither xlsx nor CSV text", async () => {
    await expect(parseWorkbook(toArrayBuffer(Uint8Array.from([0xff, 0xfe, 0xfd, 0x80])))).rejects.toThrow(/workbook/i);
  });
  it("rejects legacy .xls with an actionable message", async () => {
    const ole = Uint8Array.from([0xd0, 0xcf, 0x11, 0xe0, 0, 0, 0, 0]);
    await expect(parseWorkbook(toArrayBuffer(ole))).rejects.toThrow(/\.xls.*not supported/i);
  });
  it("rejects a corrupt zip that claims to be xlsx", async () => {
    await expect(parseWorkbook(toArrayBuffer(Uint8Array.from([0x50, 0x4b, 1, 2, 3])))).rejects.toThrow(/workbook/i);
  });
});

describe("parsePptx", () => {
  it("returns slides in numeric order with paragraph text", async () => {
    const slides = await parsePptx(
      await buildPptx(Array.from({ length: 11 }, (_, i) => ({ paragraphs: [`Title ${i + 1}`, "body"] }))),
    );
    expect(slides).toHaveLength(11);
    expect(slides[1].paragraphs).toEqual(["Title 2", "body"]);
    expect(slides[9].paragraphs[0]).toBe("Title 10");
    expect(slides[10].paragraphs[0]).toBe("Title 11");
  });
  it("resolves embedded media images to data URLs", async () => {
    const slides = await parsePptx(await buildPptx([{ paragraphs: ["x"], image: PNG_1X1 }, { paragraphs: ["y"] }]));
    expect(slides[0].images).toHaveLength(1);
    expect(slides[0].images[0]).toMatch(/^data:image\/png;base64,/);
    expect(slides[1].images).toEqual([]);
  });
  it("throws a clear error when the archive has no slides", async () => {
    await expect(parsePptx(await buildPptx([]))).rejects.toThrow(/slides/i);
  });
  it("rejects decks with more than the maximum slide count (zip-bomb guard)", async () => {
    const deck = await buildPptx(Array.from({ length: MAX_PPTX_SLIDES + 1 }, () => ({ paragraphs: ["x"] })));
    await expect(parsePptx(deck)).rejects.toThrow(/too many slides/i);
  });
  it("rejects decks whose cumulative uncompressed size exceeds the byte budget", async () => {
    const big = new Uint8Array(1024 * 1024).fill(65);
    const deck = await buildPptx([{ paragraphs: ["a"], image: big }, { paragraphs: ["b"], image: big }]);
    await expect(parsePptx(deck, { maxUncompressedBytes: 1024 * 1024 })).rejects.toThrow(/too large/i);
  });

  it("parses positioned shapes, text formatting, theme colors, tables, and only referenced pictures", async () => {
    const JSZip = (await import("jszip")).default;
    const zip = new JSZip();
    zip.file(
      "ppt/presentation.xml",
      `<?xml version="1.0"?>
      <p:presentation xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
        <p:sldIdLst><p:sldId id="256" r:id="rId1"/></p:sldIdLst>
        <p:sldSz cx="9144000" cy="5143500"/>
      </p:presentation>`,
    );
    zip.file(
      "ppt/_rels/presentation.xml.rels",
      `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
        <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slide" Target="slides/slide1.xml"/>
      </Relationships>`,
    );
    zip.file(
      "ppt/theme/theme1.xml",
      `<?xml version="1.0"?><a:theme xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">
        <a:themeElements><a:clrScheme name="Office">
          <a:dk1><a:srgbClr val="112233"/></a:dk1>
          <a:lt1><a:srgbClr val="FFFFFF"/></a:lt1>
          <a:accent1><a:srgbClr val="0EA5E9"/></a:accent1>
        </a:clrScheme></a:themeElements>
      </a:theme>`,
    );
    zip.file(
      "ppt/slides/slide1.xml",
      `<?xml version="1.0"?>
      <p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
        <p:cSld>
          <p:bg><p:bgPr><a:solidFill><a:srgbClr val="0F172A"/></a:solidFill></p:bgPr></p:bg>
          <p:spTree>
            <p:sp>
              <p:spPr>
                <a:xfrm><a:off x="914400" y="457200"/><a:ext cx="4572000" cy="914400"/></a:xfrm>
                <a:solidFill><a:schemeClr val="accent1"/></a:solidFill>
              </p:spPr>
              <p:txBody>
                <a:p><a:pPr algn="ctr"/><a:r><a:rPr sz="3200" b="1"><a:solidFill><a:srgbClr val="F8FAFC"/></a:solidFill></a:rPr><a:t>Hello Deck</a:t></a:r></a:p>
              </p:txBody>
            </p:sp>
            <p:pic>
              <p:blipFill><a:blip r:embed="rIdImg"/></p:blipFill>
              <p:spPr><a:xfrm><a:off x="914400" y="1828800"/><a:ext cx="1828800" cy="1828800"/></a:xfrm></p:spPr>
            </p:pic>
            <p:graphicFrame>
              <p:xfrm><a:off x="914400" y="3657600"/><a:ext cx="4572000" cy="914400"/></p:xfrm>
              <a:graphic><a:graphicData><a:tbl><a:tr><a:tc><a:txBody><a:p><a:r><a:t>Cell 1</a:t></a:r></a:p></a:txBody></a:tc></a:tr></a:tbl></a:graphicData></a:graphic>
            </p:graphicFrame>
          </p:spTree>
        </p:cSld>
      </p:sld>`,
    );
    zip.file("ppt/media/image1.png", PNG_1X1);
    zip.file("ppt/media/unused_palette.png", PNG_1X1);
    zip.file(
      "ppt/slides/_rels/slide1.xml.rels",
      `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
        <Relationship Id="rIdImg" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="../media/image1.png"/>
        <Relationship Id="rIdUnused" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="../media/unused_palette.png"/>
      </Relationships>`,
    );

    const slides = await parsePptx(toArrayBuffer(await zip.generateAsync({ type: "uint8array" })));
    expect(slides).toHaveLength(1);
    const s = slides[0];
    expect(s.width).toBe(960);
    expect(s.height).toBe(540);
    expect(s.backgroundColor).toBe("#0F172A");
    expect(s.elements).toHaveLength(3);
    expect(s.elements?.[0]).toMatchObject({
      kind: "shape",
      x: 10,
      fillColor: "#0EA5E9",
      paragraphs: [
        {
          align: "center",
          runs: [{ text: "Hello Deck", bold: true, fontSizePt: 32, color: "#F8FAFC" }],
        },
      ],
    });
    expect(s.elements?.[1]).toMatchObject({
      kind: "image",
      x: 10,
      w: 20,
    });
    // Unused palette image in .rels must NOT be included as a rendered image element
    expect(s.elements?.filter((el) => el.kind === "image")).toHaveLength(1);
    expect(s.elements?.[2]).toMatchObject({
      kind: "table",
      rows: [{ cells: [{ paragraphs: [{ runs: [{ text: "Cell 1" }] }] }] }],
    });
  });

  it("parses cxnSp arrow connectors, zero-height horizontal lines, preset arrow shapes, and layout/master text styles", async () => {
    const JSZip = (await import("jszip")).default;
    const zip = new JSZip();
    zip.file(
      "ppt/presentation.xml",
      `<?xml version="1.0"?>
      <p:presentation xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
        <p:sldIdLst><p:sldId id="256" r:id="rId1"/></p:sldIdLst>
        <p:sldSz cx="9144000" cy="5143500"/>
      </p:presentation>`,
    );
    zip.file(
      "ppt/_rels/presentation.xml.rels",
      `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
        <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slide" Target="slides/slide1.xml"/>
      </Relationships>`,
    );
    zip.file(
      "ppt/theme/theme1.xml",
      `<?xml version="1.0"?><a:theme xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">
        <a:themeElements>
          <a:clrScheme name="Office">
            <a:dk1><a:srgbClr val="111111"/></a:dk1>
            <a:lt1><a:srgbClr val="FFFFFF"/></a:lt1>
            <a:accent1><a:srgbClr val="2563EB"/></a:accent1>
          </a:clrScheme>
          <a:fontScheme name="Office">
            <a:majorFont><a:latin typeface="Calibri Light"/></a:majorFont>
            <a:minorFont><a:latin typeface="Calibri"/></a:minorFont>
          </a:fontScheme>
        </a:themeElements>
      </a:theme>`,
    );
    zip.file(
      "ppt/slideMasters/slideMaster1.xml",
      `<?xml version="1.0"?>
      <p:sldMaster xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">
        <p:cSld><p:spTree/></p:cSld>
        <p:txStyles>
          <p:titleStyle><a:lvl1pPr algn="ctr"><a:defRPr sz="4000" b="1"><a:solidFill><a:schemeClr val="accent1"/></a:solidFill><a:latin typeface="+mj-lt"/></a:defRPr></a:lvl1pPr></p:titleStyle>
        </p:txStyles>
      </p:sldMaster>`,
    );
    zip.file(
      "ppt/slideLayouts/slideLayout1.xml",
      `<?xml version="1.0"?>
      <p:sldLayout xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">
        <p:cSld><p:spTree>
          <p:sp>
            <p:nvSpPr><p:cNvPr id="2" name="Title 1"/><p:nvPr><p:ph type="title"/></p:nvPr></p:nvSpPr>
            <p:spPr><a:xfrm><a:off x="914400" y="457200"/><a:ext cx="7315200" cy="914400"/></a:xfrm></p:spPr>
          </p:sp>
        </p:spTree></p:cSld>
      </p:sldLayout>`,
    );
    zip.file(
      "ppt/slideLayouts/_rels/slideLayout1.xml.rels",
      `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
        <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slideMaster" Target="../slideMasters/slideMaster1.xml"/>
      </Relationships>`,
    );
    zip.file(
      "ppt/slides/_rels/slide1.xml.rels",
      `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
        <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slideLayout" Target="../slideLayouts/slideLayout1.xml"/>
      </Relationships>`,
    );
    zip.file(
      "ppt/slides/slide1.xml",
      `<?xml version="1.0"?>
      <p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">
        <p:cSld><p:spTree>
          <p:sp>
            <p:nvSpPr><p:cNvPr id="2" name="Title 1"/><p:nvPr><p:ph type="title"/></p:nvPr></p:nvSpPr>
            <p:spPr/>
            <p:txBody><a:p><a:r><a:t>Inherited Title</a:t></a:r></a:p></p:txBody>
          </p:sp>
          <p:cxnSp>
            <p:spPr>
              <a:xfrm><a:off x="914400" y="2571750"/><a:ext cx="2743200" cy="0"/></a:xfrm>
              <a:prstGeom prst="straightConnector1"/>
              <a:ln w="25400"><a:solidFill><a:srgbClr val="EF4444"/></a:solidFill><a:tailEnd type="triangle"/></a:ln>
            </p:spPr>
          </p:cxnSp>
          <p:sp>
            <p:spPr>
              <a:xfrm><a:off x="4572000" y="2000000"/><a:ext cx="1828800" cy="914400"/></a:xfrm>
              <a:prstGeom prst="rightArrow"/>
            </p:spPr>
            <p:style>
              <a:lnRef idx="1"><a:schemeClr val="dk1"/></a:lnRef>
              <a:fillRef idx="1"><a:schemeClr val="accent1"/></a:fillRef>
              <a:fontRef idx="minor"><a:schemeClr val="lt1"/></a:fontRef>
            </p:style>
            <p:txBody><a:p><a:r><a:t>Next</a:t></a:r></a:p></p:txBody>
          </p:sp>
        </p:spTree></p:cSld>
      </p:sld>`,
    );

    const slides = await parsePptx(toArrayBuffer(await zip.generateAsync({ type: "uint8array" })));
    expect(slides).toHaveLength(1);
    const els = slides[0].elements ?? [];
    expect(els).toHaveLength(3);
    expect(els[0]).toMatchObject({
      kind: "shape",
      x: 10,
      w: 80,
      paragraphs: [
        {
          align: "center",
          runs: [
            {
              text: "Inherited Title",
              bold: true,
              fontSizePt: 40,
              color: "#2563EB",
              fontFamily: "Calibri Light",
            },
          ],
        },
      ],
    });
    expect(els[1]).toMatchObject({
      kind: "connector",
      strokeColor: "#EF4444",
      tailEnd: "triangle",
    });
    expect(els[2]).toMatchObject({
      kind: "shape",
      shapeType: "rightArrow",
      fillColor: "#2563EB",
      paragraphs: [{ runs: [{ text: "Next", color: "#FFFFFF" }] }],
    });
  });
});

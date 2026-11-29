import { describe, expect, it } from "vitest";
import JSZip from "jszip";
import { renderDocxWithDocxPreview, sanitizeLinks } from "./docxEngine";
import { toArrayBuffer } from "../testFixtures";

describe("sanitizeLinks", () => {
  it("strips non-http(s)/mailto/anchor hrefs and keeps safe ones", () => {
    const c = document.createElement("div");
    c.innerHTML =
      '<a id="a" href="javascript:alert(1)">x</a><a id="b" href=" JavaScript:alert(1)">x</a>' +
      '<a id="c" href="data:text/html,hi">x</a><a id="d" href="https://e.com">x</a>' +
      '<a id="e" href="#bm">x</a><a id="f" href="mailto:a@b.c">x</a>';
    sanitizeLinks(c);
    const has = (id: string) => c.querySelector(`#${id}`)!.hasAttribute("href");
    expect([has("a"), has("b"), has("c"), has("d"), has("e"), has("f")]).toEqual([false, false, false, true, true, true]);
  });
});

describe("renderDocxWithDocxPreview hardening", () => {
  it("does not render altChunk HTML and drops unsafe hyperlinks", async () => {
    const zip = new JSZip();
    zip.file(
      "[Content_Types].xml",
      '<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Default Extension="html" ContentType="text/html"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>',
    );
    zip.file("_rels/.rels", '<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>');
    zip.file(
      "word/_rels/document.xml.rels",
      '<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">' +
        '<Relationship Id="rId5" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/aFChunk" Target="chunk.html"/>' +
        '<Relationship Id="rId6" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/hyperlink" Target="javascript:alert(1)" TargetMode="External"/></Relationships>',
    );
    zip.file("word/chunk.html", '<html><body><img id="evil" src="x" onerror="alert(1)"></body></html>');
    zip.file(
      "word/document.xml",
      '<?xml version="1.0"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body>' +
        '<w:p><w:hyperlink r:id="rId6"><w:r><w:t>click</w:t></w:r></w:hyperlink></w:p><w:altChunk r:id="rId5"/></w:body></w:document>',
    );
    const container = document.createElement("div");
    document.body.appendChild(container);
    await renderDocxWithDocxPreview(toArrayBuffer(await zip.generateAsync({ type: "uint8array" })), container);
    expect(container.querySelector("#evil")).toBeNull();
    expect(container.querySelector("iframe")).toBeNull();
    expect(container.textContent).toContain("click");
    expect(container.querySelector('a[href^="javascript" i]')).toBeNull();
  });
});

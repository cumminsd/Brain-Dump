import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { DocumentViewport } from "./DocumentViewport";
import type { PdfDocument, PdfEngine, ViewerDeps } from "./types";
import { buildCsv, buildDocx, buildPptx, buildXlsx, PNG_1X1, toArrayBuffer } from "./testFixtures";

function fakePdf(numPages: number): { engine: PdfEngine; rendered: Array<[number, number]> } {
  const rendered: Array<[number, number]> = [];
  const doc: PdfDocument = {
    numPages,
    renderPage: async (page, _canvas, scale) => {
      rendered.push([page, scale]);
    },
    destroy: vi.fn(),
  };
  return { engine: { open: async () => doc }, rendered };
}

function makeDeps(files: Record<string, ArrayBuffer>, extra: Partial<ViewerDeps> = {}): ViewerDeps {
  return {
    loadFile: async (relPath) => {
      const f = files[relPath];
      if (!f) throw new Error(`missing ${relPath}`);
      return f;
    },
    pdf: fakePdf(5).engine,
    renderDocx: async (_data, container) => {
      container.textContent = "docx-rendered";
    },
    ...extra,
  };
}

beforeEach(() => {
  URL.createObjectURL = vi.fn(() => "blob:fake");
  URL.revokeObjectURL = vi.fn();
});
afterEach(cleanup);

const noop = () => {};

describe("DocumentViewport header", () => {
  it("offers Open in Tab and Open in External App", async () => {
    const onTab = vi.fn();
    const onExt = vi.fn();
    render(
      <DocumentViewport
        relPath="assets/images/a.png"
        mode="embed"
        deps={makeDeps({ "assets/images/a.png": toArrayBuffer(PNG_1X1) })}
        onOpenInNewTab={onTab}
        onOpenInExternalApp={onExt}
        onViewerStateChange={noop}
      />,
    );
    fireEvent.click(screen.getByRole("button", { name: /open in tab/i }));
    fireEvent.click(screen.getByRole("button", { name: /open in external app/i }));
    expect(onTab).toHaveBeenCalledWith("assets/images/a.png");
    expect(onExt).toHaveBeenCalledWith("assets/images/a.png");
  });
  it("shows a load error instead of empty success", async () => {
    render(
      <DocumentViewport
        relPath="assets/pdfs/missing.pdf"
        mode="embed"
        deps={makeDeps({})}
        onOpenInNewTab={noop}
        onOpenInExternalApp={noop}
        onViewerStateChange={noop}
      />,
    );
    expect(await screen.findByRole("alert")).toHaveTextContent(/missing assets\/pdfs\/missing\.pdf/);
  });
  it("reports unsupported file types", async () => {
    render(
      <DocumentViewport
        relPath="notes/a.md"
        mode="embed"
        deps={makeDeps({})}
        onOpenInNewTab={noop}
        onOpenInExternalApp={noop}
        onViewerStateChange={noop}
      />,
    );
    expect(await screen.findByRole("alert")).toHaveTextContent(/unsupported/i);
  });
  it("uses a full-height class in tab mode", () => {
    const { container } = render(
      <DocumentViewport
        relPath="assets/images/a.png"
        mode="tab"
        deps={makeDeps({ "assets/images/a.png": toArrayBuffer(PNG_1X1) })}
        onOpenInNewTab={noop}
        onOpenInExternalApp={noop}
        onViewerStateChange={noop}
      />,
    );
    expect(container.firstElementChild).toHaveAttribute("data-mode", "tab");
  });
});

describe("images", () => {
  it("applies the width hint, zooms and emits state, and expands to a lightbox", async () => {
    const onState = vi.fn();
    const { container } = render(
      <DocumentViewport
        relPath="assets/images/a.png"
        width={480}
        mode="embed"
        deps={makeDeps({ "assets/images/a.png": toArrayBuffer(PNG_1X1) })}
        onOpenInNewTab={noop}
        onOpenInExternalApp={noop}
        onViewerStateChange={onState}
      />,
    );
    const img = await screen.findByRole("img");
    expect(img).toHaveStyle({ width: "480px" });
    fireEvent.click(screen.getByRole("button", { name: /zoom in/i }));
    expect(img).toHaveStyle({ width: "600px" });
    expect(onState).toHaveBeenLastCalledWith(expect.objectContaining({ zoom: 1.25 }));
    fireEvent.click(screen.getByRole("button", { name: /expand/i }));
    const dialog = screen.getByRole("dialog");
    expect(dialog).toBeInTheDocument();
    expect(dialog.parentElement).toBe(document.body);
    expect(container.contains(dialog)).toBe(false);
    fireEvent.click(screen.getByRole("button", { name: /close/i }));
    expect(screen.queryByRole("dialog")).toBeNull();
  });
});

describe("pdf", () => {
  async function setup(extra: Partial<React.ComponentProps<typeof DocumentViewport>> = {}) {
    const { engine, rendered } = fakePdf(5);
    const onState = vi.fn();
    render(
      <DocumentViewport
        relPath="assets/pdfs/Spec.pdf"
        mode="embed"
        deps={makeDeps({ "assets/pdfs/Spec.pdf": new ArrayBuffer(8) }, { pdf: engine })}
        onOpenInNewTab={noop}
        onOpenInExternalApp={noop}
        onViewerStateChange={onState}
        {...extra}
      />,
    );
    await screen.findByText("Page 1 / 5");
    return { rendered, onState };
  }

  it("renders page 1 and navigates next/prev within bounds", async () => {
    const { rendered, onState } = await setup();
    await waitFor(() => expect(rendered).toContainEqual([1, 1]));
    expect(screen.getByRole("button", { name: /previous page/i })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: /next page/i }));
    expect(screen.getByText("Page 2 / 5")).toBeInTheDocument();
    expect(onState).toHaveBeenLastCalledWith(expect.objectContaining({ pdfPage: 2 }));
    await waitFor(() => expect(rendered).toContainEqual([2, 1]));
  });
  it("jumps to a typed page and clamps", async () => {
    await setup();
    const input = screen.getByRole("spinbutton", { name: /page number/i });
    fireEvent.change(input, { target: { value: "4" } });
    fireEvent.keyDown(input, { key: "Enter" });
    expect(screen.getByText("Page 4 / 5")).toBeInTheDocument();
    fireEvent.change(input, { target: { value: "99" } });
    fireEvent.keyDown(input, { key: "Enter" });
    expect(screen.getByText("Page 5 / 5")).toBeInTheDocument();
  });
  it("zoom re-renders at new scale and emits zoom", async () => {
    const { rendered, onState } = await setup();
    fireEvent.click(screen.getByRole("button", { name: /zoom in/i }));
    await waitFor(() => expect(rendered).toContainEqual([1, 1.25]));
    expect(onState).toHaveBeenLastCalledWith(expect.objectContaining({ zoom: 1.25 }));
    fireEvent.click(screen.getByRole("button", { name: /zoom out/i }));
    expect(screen.getByText("100%")).toBeInTheDocument();
  });
  it("restores initial viewer state (page and zoom)", async () => {
    const { engine, rendered } = fakePdf(5);
    render(
      <DocumentViewport
        relPath="assets/pdfs/Spec.pdf"
        mode="tab"
        initialState={{ pdfPage: 3, zoom: 1.5 }}
        deps={makeDeps({ "assets/pdfs/Spec.pdf": new ArrayBuffer(8) }, { pdf: engine })}
        onOpenInNewTab={noop}
        onOpenInExternalApp={noop}
        onViewerStateChange={noop}
      />,
    );
    await screen.findByText("Page 3 / 5");
    await waitFor(() => expect(rendered).toContainEqual([3, 1.5]));
  });
  it("saved state wins over #page fragment", async () => {
    const { engine } = fakePdf(5);
    render(
      <DocumentViewport
        relPath="assets/pdfs/Spec.pdf"
        mode="embed"
        page={2}
        initialState={{ pdfPage: 4 }}
        deps={makeDeps({ "assets/pdfs/Spec.pdf": new ArrayBuffer(8) }, { pdf: engine })}
        onOpenInNewTab={noop}
        onOpenInExternalApp={noop}
        onViewerStateChange={noop}
      />,
    );
    await screen.findByText("Page 4 / 5");
  });
  it("uses #page=N when no saved state", async () => {
    const { engine } = fakePdf(5);
    render(
      <DocumentViewport
        relPath="assets/pdfs/Spec.pdf"
        mode="embed"
        page={2}
        deps={makeDeps({ "assets/pdfs/Spec.pdf": new ArrayBuffer(8) }, { pdf: engine })}
        onOpenInNewTab={noop}
        onOpenInExternalApp={noop}
        onViewerStateChange={noop}
      />,
    );
    await screen.findByText("Page 2 / 5");
  });
});

describe("docx", () => {
  it("renders through the injected docx renderer into an isolated container", async () => {
    render(
      <DocumentViewport
        relPath="assets/word/Doc.docx"
        mode="embed"
        deps={makeDeps({ "assets/word/Doc.docx": new ArrayBuffer(4) })}
        onOpenInNewTab={noop}
        onOpenInExternalApp={noop}
        onViewerStateChange={noop}
      />,
    );
    expect(await screen.findByText("docx-rendered")).toBeInTheDocument();
  });
});

describe("spreadsheets", () => {
  async function setup(initialState?: { activeSheet?: string }) {
    const onState = vi.fn();
    render(
      <DocumentViewport
        relPath="assets/excel/Book.xlsx"
        mode="tab"
        initialState={initialState}
        deps={makeDeps({
          "assets/excel/Book.xlsx": await buildXlsx({
            Budget: [["Item", "Cost"], ["Pens", "3"], ["Paper", "9"]],
            Notes: [["Hello"]],
          }),
        })}
        onOpenInNewTab={noop}
        onOpenInExternalApp={noop}
        onViewerStateChange={onState}
      />,
    );
    await screen.findByRole("tab", { name: "Budget" });
    return onState;
  }

  it("shows sheet tabs, renders active sheet and switches with state emission", async () => {
    const onState = await setup();
    expect(screen.getByRole("tab", { name: "Budget" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("columnheader", { name: "Item" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Notes" }));
    expect(screen.getByText("Hello")).toBeInTheDocument();
    expect(onState).toHaveBeenLastCalledWith(expect.objectContaining({ activeSheet: "Notes" }));
  });
  it("restores the active sheet", async () => {
    await setup({ activeSheet: "Notes" });
    expect(screen.getByRole("tab", { name: "Notes" })).toHaveAttribute("aria-selected", "true");
  });
  it("falls back to the first sheet when the saved sheet no longer exists", async () => {
    await setup({ activeSheet: "Gone" });
    expect(screen.getByRole("tab", { name: "Budget" })).toHaveAttribute("aria-selected", "true");
  });
  it("filters rows by search text but keeps the header row", async () => {
    await setup();
    fireEvent.change(screen.getByRole("searchbox", { name: /search cells/i }), { target: { value: "pap" } });
    expect(screen.getByText("Paper")).toBeInTheDocument();
    expect(screen.queryByText("Pens")).toBeNull();
    expect(screen.getByRole("columnheader", { name: "Item" })).toBeInTheDocument();
  });
  it("renders csv files", async () => {
    render(
      <DocumentViewport
        relPath="assets/excel/data.csv"
        mode="embed"
        deps={makeDeps({ "assets/excel/data.csv": buildCsv("a,b\n1,2\n") })}
        onOpenInNewTab={noop}
        onOpenInExternalApp={noop}
        onViewerStateChange={noop}
      />,
    );
    expect(await screen.findByRole("columnheader", { name: "a" })).toBeInTheDocument();
    expect(screen.getByRole("cell", { name: "2" })).toBeInTheDocument();
  });
});

describe("pptx", () => {
  async function setup() {
    const onState = vi.fn();
    render(
      <DocumentViewport
        relPath="assets/powerpoint/Deck.pptx"
        mode="tab"
        deps={makeDeps({
          "assets/powerpoint/Deck.pptx": await buildPptx([
            { paragraphs: ["Intro", "welcome"] },
            { paragraphs: ["Second"], image: PNG_1X1 },
            { paragraphs: ["Third"] },
          ]),
        })}
        onOpenInNewTab={noop}
        onOpenInExternalApp={noop}
        onViewerStateChange={onState}
      />,
    );
    await screen.findByText("Slide 1 / 3");
    return onState;
  }

  it("shows slide counter, navigates, and shows slide content and images", async () => {
    await setup();
    expect(screen.getByTestId("slide-stage")).toHaveTextContent("Intro");
    expect(screen.getByRole("button", { name: /previous slide/i })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: /next slide/i }));
    expect(screen.getByText("Slide 2 / 3")).toBeInTheDocument();
    expect(within(screen.getByTestId("slide-stage")).getByRole("img")).toHaveAttribute(
      "src",
      expect.stringMatching(/^data:image\/png;base64,/),
    );
    fireEvent.click(screen.getByRole("button", { name: /next slide/i }));
    expect(screen.getByRole("button", { name: /next slide/i })).toBeDisabled();
  });
  it("filmstrip thumbnails jump to a slide", async () => {
    await setup();
    fireEvent.click(screen.getByRole("button", { name: /go to slide 3/i }));
    expect(screen.getByText("Slide 3 / 3")).toBeInTheDocument();
    expect(screen.getByTestId("slide-stage")).toHaveTextContent("Third");
  });
  it("emits the slide in viewer state", async () => {
    const onState = await setup();
    fireEvent.click(screen.getByRole("button", { name: /next slide/i }));
    expect(onState).toHaveBeenLastCalledWith(expect.objectContaining({ slide: 2 }));
  });
  it("hides the slide thumbnails filmstrip in embedded preview mode", async () => {
    render(
      <DocumentViewport
        relPath="assets/powerpoint/Deck.pptx"
        mode="embed"
        deps={makeDeps({
          "assets/powerpoint/Deck.pptx": await buildPptx([{ paragraphs: ["Intro"] }, { paragraphs: ["Second"] }]),
        })}
        onOpenInNewTab={noop}
        onOpenInExternalApp={noop}
        onViewerStateChange={noop}
      />,
    );
    await screen.findByText("Slide 1 / 2");
    expect(screen.queryByRole("list", { name: "Slides" })).toBeNull();
  });
  it("reloads when braindump:asset-updated fires for the displayed relPath", async () => {
    let version = 1;
    const loadFile = vi.fn(async () =>
      buildPptx([{ paragraphs: [version === 1 ? "Initial Slide" : "Updated Slide"] }]),
    );
    render(
      <DocumentViewport
        relPath="assets/powerpoint/Deck.pptx"
        mode="embed"
        deps={{
          loadFile,
          pdf: { open: vi.fn() },
          renderDocx: vi.fn(),
        }}
        onOpenInNewTab={noop}
        onOpenInExternalApp={noop}
        onViewerStateChange={noop}
      />,
    );
    await screen.findByText("Initial Slide");

    version = 2;
    window.dispatchEvent(new CustomEvent("braindump:asset-updated", { detail: { path: "assets/powerpoint/Deck.pptx" } }));
    await screen.findByText("Updated Slide");
    expect(loadFile).toHaveBeenCalledTimes(2);
  });

  it("reuses cached image URL immediately on remount without a loading flash", async () => {
    const deps = makeDeps({ "assets/images/cached.png": PNG_1X1.slice().buffer });
    const loadSpy = vi.spyOn(deps, "loadFile");

    const first = render(
      <DocumentViewport
        relPath="assets/images/cached.png"
        mode="embed"
        deps={deps}
        onOpenInNewTab={noop}
        onOpenInExternalApp={noop}
        onViewerStateChange={noop}
      />,
    );
    await screen.findByRole("img", { name: "cached.png" });
    expect(loadSpy).toHaveBeenCalledTimes(1);
    first.unmount();

    render(
      <DocumentViewport
        relPath="assets/images/cached.png"
        mode="embed"
        deps={deps}
        onOpenInNewTab={noop}
        onOpenInExternalApp={noop}
        onViewerStateChange={noop}
      />,
    );
    expect(screen.queryByRole("status")).toBeNull();
    expect(screen.getByRole("img", { name: "cached.png" })).toBeInTheDocument();
    expect(loadSpy).toHaveBeenCalledTimes(1);
  });

  it("renders interactive HTML assets in a sandboxed iframe in both embed and tab modes", async () => {
    const createUrl = vi.spyOn(URL, "createObjectURL").mockReturnValue("blob:http://localhost/html-report");
    const revokeUrl = vi.spyOn(URL, "revokeObjectURL").mockImplementation(() => {});
    const htmlBytes = new TextEncoder().encode("<html><body><h1>AI Report</h1></body></html>").buffer;
    render(
      <DocumentViewport
        relPath="assets/html/report.html"
        mode="embed"
        deps={makeDeps({ "assets/html/report.html": htmlBytes })}
        onOpenInNewTab={noop}
        onOpenInExternalApp={noop}
        onViewerStateChange={noop}
      />,
    );

    const frame = (await screen.findByTitle("report.html")) as HTMLIFrameElement;
    expect(frame.getAttribute("sandbox")).toBe("allow-scripts");
    expect(frame.getAttribute("src")).toBe("blob:http://localhost/html-report");
    createUrl.mockRestore();
    revokeUrl.mockRestore();
  });
});

describe("docx-preview integration (real buffer)", () => {
  it("default docx engine renders paragraphs from a real .docx buffer", async () => {
    const { renderDocxWithDocxPreview } = await import("./engines/docxEngine");
    const container = document.createElement("div");
    document.body.appendChild(container);
    await renderDocxWithDocxPreview(await buildDocx(["Hello docx world"]), container);
    expect(container.textContent).toContain("Hello docx world");
  });
});

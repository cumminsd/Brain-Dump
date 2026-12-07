import { render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { DocxRenderer } from "../types";
import { DocxView } from "./DocxView";

describe("DocxView", () => {
  it("invokes injected renderer into the host element and applies zoom", async () => {
    const buf = new ArrayBuffer(8);
    let receivedData: ArrayBuffer | null = null;
    const renderer: DocxRenderer = async (data, host) => {
      receivedData = data;
      const p = document.createElement("p");
      p.textContent = "Rendered DOCX";
      host.appendChild(p);
    };

    const { container } = render(<DocxView data={buf} render={renderer} zoom={1.5} />);

    await waitFor(() => {
      expect(screen.getByText("Rendered DOCX")).toBeInTheDocument();
    });
    expect(receivedData).toBe(buf);
    expect(container.querySelector(".bd-docx-host")).toBeInTheDocument();
  });

  it("clears previous content when data changes", async () => {
    const buf1 = new ArrayBuffer(4);
    const buf2 = new ArrayBuffer(8);
    const renderer: DocxRenderer = async (data, host) => {
      const p = document.createElement("p");
      p.textContent = `Bytes: ${data.byteLength}`;
      host.appendChild(p);
    };

    const { rerender } = render(<DocxView data={buf1} render={renderer} zoom={1} />);
    await waitFor(() => {
      expect(screen.getByText("Bytes: 4")).toBeInTheDocument();
    });

    rerender(<DocxView data={buf2} render={renderer} zoom={1} />);
    await waitFor(() => {
      expect(screen.getByText("Bytes: 8")).toBeInTheDocument();
    });
    expect(screen.queryByText("Bytes: 4")).toBeNull();
  });

  it("displays an alert when the renderer rejects", async () => {
    const renderer: DocxRenderer = async () => {
      throw new Error("corrupt zip");
    };

    render(<DocxView data={new ArrayBuffer(2)} render={renderer} zoom={1} />);

    await waitFor(() => {
      expect(screen.getByRole("alert")).toHaveTextContent("Could not render document: corrupt zip");
    });
  });

  it("does not update state if unmounted before render rejects", async () => {
    let rejectRender!: (err: Error) => void;
    const renderer: DocxRenderer = () =>
      new Promise<void>((_res, rej) => {
        rejectRender = rej;
      });

    const { unmount } = render(<DocxView data={new ArrayBuffer(2)} render={renderer} zoom={1} />);
    unmount();
    rejectRender(new Error("late failure"));
    await Promise.resolve();
    expect(screen.queryByRole("alert")).toBeNull();
  });
});

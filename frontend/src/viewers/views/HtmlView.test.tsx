import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { HtmlView } from "./HtmlView";

describe("HtmlView", () => {
  it("renders interactive HTML via a blob URL inside a sandboxed iframe without same-origin access", () => {
    const createUrl = vi.spyOn(URL, "createObjectURL").mockReturnValue("blob:http://localhost/html-1");
    const revokeUrl = vi.spyOn(URL, "revokeObjectURL").mockImplementation(() => {});

    const { unmount } = render(
      <HtmlView html="<h1>Report</h1><script>window.x = 1;</script>" title="report.html" mode="embed" />,
    );

    const frame = screen.getByTitle("report.html") as HTMLIFrameElement;
    expect(frame.tagName).toBe("IFRAME");
    expect(frame.getAttribute("sandbox")).toBe("allow-scripts");
    expect(frame.getAttribute("src")).toBe("blob:http://localhost/html-1");
    expect(createUrl).toHaveBeenCalledTimes(1);

    unmount();
    expect(revokeUrl).toHaveBeenCalledWith("blob:http://localhost/html-1");
    createUrl.mockRestore();
    revokeUrl.mockRestore();
  });

  it("fills height in tab mode", () => {
    const createUrl = vi.spyOn(URL, "createObjectURL").mockReturnValue("blob:http://localhost/html-2");
    const revokeUrl = vi.spyOn(URL, "revokeObjectURL").mockImplementation(() => {});

    render(<HtmlView html="<p>Full tab</p>" title="tab.html" mode="tab" />);
    const frame = screen.getByTitle("tab.html") as HTMLIFrameElement;
    expect(frame.style.height).toBe("100%");

    createUrl.mockRestore();
    revokeUrl.mockRestore();
  });
});

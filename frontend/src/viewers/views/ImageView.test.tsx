import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ImageView, Lightbox } from "./ImageView";

describe("ImageView", () => {
  it("uses percentage width based on zoom when width hint is omitted", () => {
    render(<ImageView url="asset://diagram.png" alt="Diagram" zoom={1.5} />);

    const img = screen.getByRole("img", { name: "Diagram" });
    expect(img).toHaveAttribute("src", "asset://diagram.png");
    expect(img).toHaveStyle({ width: "150%" });
  });

  it("uses pixel width multiplied by zoom when width hint is provided", () => {
    render(<ImageView url="asset://photo.png" alt="Photo" zoom={0.5} width={400} />);

    const img = screen.getByRole("img", { name: "Photo" });
    expect(img).toHaveStyle({ width: "200px" });
  });
});

describe("Lightbox", () => {
  it("renders modal dialog in document.body, updates zoom, and calls onClose", () => {
    const onClose = vi.fn();
    render(
      <Lightbox
        url="asset://photo.png"
        alt="Photo"
        initialZoom={1}
        zoomIn={(z) => z + 0.25}
        zoomOut={(z) => Math.max(0.25, z - 0.25)}
        onClose={onClose}
      />,
    );

    const dialog = screen.getByRole("dialog", { name: "Photo expanded" });
    expect(dialog).toHaveAttribute("aria-modal", "true");
    expect(document.body.contains(dialog)).toBe(true);
    expect(screen.getByText("100%")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Lightbox zoom in" }));
    expect(screen.getByText("125%")).toBeInTheDocument();
    expect(screen.getByRole("img", { name: "Photo" })).toHaveStyle({ width: "125%" });

    fireEvent.click(screen.getByRole("button", { name: "Lightbox zoom out" }));
    expect(screen.getByText("100%")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});

import { fireEvent, render, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { Slide } from "../types";
import { SlideView } from "./SlideView";

describe("SlideView", () => {
  const slides: Slide[] = [
    {
      paragraphs: ["Intro Title", "First bullet", "Second bullet"],
      images: ["data:image/png;base64,AAA"],
    },
    {
      paragraphs: ["Second Slide"],
      images: [],
    },
  ];

  it("renders the active slide title, body paragraphs, images, and zoom", () => {
    render(<SlideView slides={slides} current={1} zoom={1.25} onSelect={() => undefined} />);

    const stage = screen.getByTestId("slide-stage");
    expect(stage).toHaveClass("bd-slide");
    expect(screen.getByRole("heading", { level: 2, name: "Intro Title" })).toBeInTheDocument();
    expect(screen.getByText("First bullet")).toBeInTheDocument();
    expect(screen.getByText("Second bullet")).toBeInTheDocument();
    const img = screen.getByRole("img", { name: "Slide 1 image 1" });
    expect(img).toHaveAttribute("src", "data:image/png;base64,AAA");
  });

  it("renders the filmstrip with aria-current on the active slide and calls onSelect", () => {
    const onSelect = vi.fn();
    render(<SlideView slides={slides} current={2} zoom={1} onSelect={onSelect} />);

    const slide1Btn = screen.getByRole("button", { name: "Go to slide 1" });
    const slide2Btn = screen.getByRole("button", { name: "Go to slide 2" });
    expect(slide1Btn).toHaveAttribute("aria-current", "false");
    expect(slide2Btn).toHaveAttribute("aria-current", "true");

    fireEvent.click(slide1Btn);
    expect(onSelect).toHaveBeenCalledWith(1);
  });

  it("omits heading when the active slide has no paragraphs", () => {
    render(
      <SlideView
        slides={[{ paragraphs: [], images: [] }]}
        current={1}
        zoom={1}
        onSelect={() => undefined}
      />,
    );

    expect(screen.queryByRole("heading")).toBeNull();
  });

  it("renders positioned canvas elements with background, shape fill, and formatted runs", () => {
    render(
      <SlideView
        slides={[
          {
            paragraphs: ["Canvas Title"],
            images: [],
            width: 960,
            height: 540,
            backgroundColor: "#0F172A",
            elements: [
              {
                kind: "shape",
                x: 10,
                y: 10,
                w: 80,
                h: 20,
                fillColor: "#1E293B",
                paragraphs: [
                  {
                    align: "center",
                    runs: [{ text: "Canvas Title", bold: true, fontSizePt: 24, color: "#F8FAFC" }],
                  },
                ],
              },
            ],
          },
        ]}
        current={1}
        zoom={1}
        onSelect={() => undefined}
      />,
    );

    const stage = screen.getByTestId("slide-stage");
    expect(stage).toHaveClass("bd-slide-canvas");
    expect(stage.style.backgroundColor).toBe("rgb(15, 23, 42)");
    expect(within(stage).getByText("Canvas Title")).toHaveStyle({ fontWeight: "700" });
  });

  it("renders connector arrows with SVG markers and preset arrow shapes", () => {
    render(
      <SlideView
        slides={[
          {
            paragraphs: ["Next"],
            images: [],
            width: 960,
            height: 540,
            elements: [
              {
                kind: "connector",
                x1: 96,
                y1: 270,
                x2: 384,
                y2: 270,
                strokeColor: "#EF4444",
                strokeWidth: 3,
                tailEnd: "triangle",
              },
              {
                kind: "shape",
                x: 50,
                y: 40,
                w: 20,
                h: 15,
                shapeType: "rightArrow",
                fillColor: "#2563EB",
                borderColor: "#111111",
                borderWidth: 1,
                paragraphs: [{ align: "center", runs: [{ text: "Next", color: "#FFFFFF" }] }],
              },
            ],
          },
        ]}
        current={1}
        zoom={1}
        onSelect={() => undefined}
      />,
    );

    const stage = screen.getByTestId("slide-stage");
    const lines = stage.querySelectorAll("line");
    expect(lines.length).toBeGreaterThanOrEqual(1);
    expect(stage.querySelector("marker")).not.toBeNull();
    expect(stage.querySelector("polygon")).not.toBeNull();
    expect(within(stage).getByText("Next")).toHaveStyle({ color: "rgb(255, 255, 255)" });
  });
});

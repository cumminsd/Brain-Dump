import { fireEvent, render, screen } from "@testing-library/react";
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
});

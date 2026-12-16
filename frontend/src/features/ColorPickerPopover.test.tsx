import { fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { ColorPickerPopover, hexToHsv, hexToRgb, hsvToHex, rgbToHex } from "./ColorPickerPopover";

describe("ColorPickerPopover", () => {
  it("converts between hex, HSV, and RGB accurately", () => {
    expect(hsvToHex(0, 1, 1)).toBe("#ff0000");
    expect(hsvToHex(120, 1, 1)).toBe("#00ff00");
    expect(hsvToHex(240, 1, 1)).toBe("#0000ff");
    expect(hexToHsv("#61afef")).toEqual({
      h: 207,
      s: expect.closeTo(0.594, 2),
      v: expect.closeTo(0.937, 2),
    });
    expect(hexToRgb("#61afef")).toEqual({ r: 97, g: 175, b: 239 });
    expect(rgbToHex(97, 175, 239)).toBe("#61afef");
  });

  it("does not overwrite partial hex input while typing a 6-digit hex code", () => {
    function ControlledHarness() {
      const [color, setColor] = useState("#61afef");
      return (
        <ColorPickerPopover
          ariaLabel="Custom link color"
          value={color}
          onChange={setColor}
        />
      );
    }

    render(<ControlledHarness />);
    fireEvent.click(screen.getByRole("button", { name: "Custom link color" }));

    const hexInput = screen.getByLabelText("Hex color") as HTMLInputElement;
    fireEvent.change(hexInput, { target: { value: "#abc" } });
    expect(hexInput.value).toBe("#abc");

    fireEvent.change(hexInput, { target: { value: "#abc123" } });
    expect(hexInput.value).toBe("#abc123");
  });

  it("supports switching between HEX and RGB modes and closes on Escape", () => {
    const onChange = vi.fn();
    render(
      <ColorPickerPopover
        ariaLabel="Custom link color"
        value="#61afef"
        onChange={onChange}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: "Custom link color" }));
    const popover = screen.getByRole("region", { name: "Color picker" });

    fireEvent.click(screen.getByRole("button", { name: "Switch color format" }));
    const rInput = screen.getByLabelText("Red") as HTMLInputElement;
    expect(rInput.value).toBe("97");

    fireEvent.change(rInput, { target: { value: "255" } });
    expect(onChange).toHaveBeenLastCalledWith("#ffafef");

    fireEvent.keyDown(popover, { key: "Escape" });
    expect(screen.queryByRole("region", { name: "Color picker" })).not.toBeInTheDocument();
  });
});

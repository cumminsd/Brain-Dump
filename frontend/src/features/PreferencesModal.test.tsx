import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { PreferencesModal, roundDateToMinutes } from "./PreferencesModal";

describe("PreferencesModal & roundDateToMinutes", () => {
  it("rounds dates to the nearest configured minute interval", () => {
    const d = new Date("2026-12-01T12:22:10.000Z");
    expect(roundDateToMinutes(d, 0).toISOString()).toBe("2026-12-01T12:22:10.000Z");
    expect(roundDateToMinutes(d, 10).toISOString()).toBe("2026-12-01T12:20:00.000Z");
    expect(roundDateToMinutes(d, 15).toISOString()).toBe("2026-12-01T12:15:00.000Z");
    expect(roundDateToMinutes(d, 30).toISOString()).toBe("2026-12-01T12:30:00.000Z");
    expect(roundDateToMinutes(d, 60).toISOString()).toBe("2026-12-01T12:00:00.000Z");
  });

  it("renders event time rounding and markdown line numbers preferences and invokes callbacks", () => {
    const onChangeRounding = vi.fn();
    const onToggleLineNumbers = vi.fn();
    const onClose = vi.fn();

    render(
      <PreferencesModal
        isOpen={true}
        eventTimeRounding={15}
        showLineNumbers={false}
        onChangeEventTimeRounding={onChangeRounding}
        onToggleLineNumbers={onToggleLineNumbers}
        onClose={onClose}
      />,
    );

    const dialog = screen.getByRole("dialog", { name: /Preferences/i });
    expect(dialog).toBeInTheDocument();

    const select = screen.getByLabelText(/Event start time rounding/i) as HTMLSelectElement;
    expect(select.value).toBe("15");
    fireEvent.change(select, { target: { value: "30" } });
    expect(onChangeRounding).toHaveBeenCalledWith(30);

    const checkbox = screen.getByLabelText(/Show editor line numbers/i) as HTMLInputElement;
    expect(checkbox.checked).toBe(false);
    fireEvent.click(checkbox);
    expect(onToggleLineNumbers).toHaveBeenCalledWith(true);

    fireEvent.click(screen.getByRole("button", { name: /Done/i }));
    expect(onClose).toHaveBeenCalled();
  });
});

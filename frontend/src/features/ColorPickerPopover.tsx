import { useEffect, useRef, useState } from "react";

export interface HSVColor {
  h: number; // 0..359
  s: number; // 0..1
  v: number; // 0..1
}

export interface RGBColor {
  r: number;
  g: number;
  b: number;
}

type ColorInputMode = "hex" | "rgb" | "hsl";

export function normalizeHexColor(raw: string): string | null {
  const trimmed = raw.trim().toLowerCase();
  if (/^#[0-9a-f]{6}$/.test(trimmed)) return trimmed;
  const short = /^#([0-9a-f])([0-9a-f])([0-9a-f])$/.exec(trimmed);
  if (short) {
    return `#${short[1]}${short[1]}${short[2]}${short[2]}${short[3]}${short[3]}`;
  }
  return null;
}

export function normalizeSixDigitHex(raw: string): string | null {
  const trimmed = raw.trim().toLowerCase();
  if (/^#[0-9a-f]{6}$/.test(trimmed)) return trimmed;
  if (/^[0-9a-f]{6}$/.test(trimmed)) return `#${trimmed}`;
  return null;
}

export function hexToRgb(hex: string): RGBColor {
  const norm = normalizeHexColor(hex) ?? "#61afef";
  return {
    r: parseInt(norm.slice(1, 3), 16),
    g: parseInt(norm.slice(3, 5), 16),
    b: parseInt(norm.slice(5, 7), 16),
  };
}

export function rgbToHex(r: number, g: number, b: number): string {
  const clamp = (n: number) =>
    Math.max(0, Math.min(255, Math.round(Number.isFinite(n) ? n : 0)))
      .toString(16)
      .padStart(2, "0");
  return `#${clamp(r)}${clamp(g)}${clamp(b)}`;
}

export function hexToHsv(hex: string): HSVColor {
  const { r: ri, g: gi, b: bi } = hexToRgb(hex);
  const r = ri / 255;
  const g = gi / 255;
  const b = bi / 255;

  const max = Math.max(r, g, b);
  const min = Math.min(r, g, b);
  const delta = max - min;

  let h = 0;
  if (delta > 0) {
    if (max === r) h = 60 * (((g - b) / delta) % 6);
    else if (max === g) h = 60 * ((b - r) / delta + 2);
    else h = 60 * ((r - g) / delta + 4);
  }
  if (h < 0) h += 360;
  const s = max === 0 ? 0 : delta / max;
  const v = max;
  return { h: Math.round(h) % 360, s, v };
}

export function hsvToHex(h: number, s: number, v: number): string {
  const hue = ((h % 360) + 360) % 360;
  const sat = Math.max(0, Math.min(1, s));
  const val = Math.max(0, Math.min(1, v));

  const c = val * sat;
  const x = c * (1 - Math.abs(((hue / 60) % 2) - 1));
  const m = val - c;

  let r1: number;
  let g1: number;
  let b1: number;
  if (hue < 60) [r1, g1, b1] = [c, x, 0];
  else if (hue < 120) [r1, g1, b1] = [x, c, 0];
  else if (hue < 180) [r1, g1, b1] = [0, c, x];
  else if (hue < 240) [r1, g1, b1] = [0, x, c];
  else if (hue < 300) [r1, g1, b1] = [x, 0, c];
  else [r1, g1, b1] = [c, 0, x];

  return rgbToHex((r1 + m) * 255, (g1 + m) * 255, (b1 + m) * 255);
}

function rgbToHsl(r: number, g: number, b: number): { h: number; s: number; l: number } {
  const rn = r / 255;
  const gn = g / 255;
  const bn = b / 255;
  const max = Math.max(rn, gn, bn);
  const min = Math.min(rn, gn, bn);
  const l = (max + min) / 2;
  const d = max - min;
  let h = 0;
  let s = 0;
  if (d > 0) {
    s = l > 0.5 ? d / (2 - max - min) : d / (max + min);
    if (max === rn) h = ((gn - bn) / d + (gn < bn ? 6 : 0)) * 60;
    else if (max === gn) h = ((bn - rn) / d + 2) * 60;
    else h = ((rn - gn) / d + 4) * 60;
  }
  return { h: Math.round(h) % 360, s: Math.round(s * 100), l: Math.round(l * 100) };
}

function hslToHex(h: number, sPct: number, lPct: number): string {
  const hue = ((h % 360) + 360) % 360;
  const s = Math.max(0, Math.min(100, sPct)) / 100;
  const l = Math.max(0, Math.min(100, lPct)) / 100;
  const c = (1 - Math.abs(2 * l - 1)) * s;
  const x = c * (1 - Math.abs(((hue / 60) % 2) - 1));
  const m = l - c / 2;
  let r1: number;
  let g1: number;
  let b1: number;
  if (hue < 60) [r1, g1, b1] = [c, x, 0];
  else if (hue < 120) [r1, g1, b1] = [x, c, 0];
  else if (hue < 180) [r1, g1, b1] = [0, c, x];
  else if (hue < 240) [r1, g1, b1] = [0, x, c];
  else if (hue < 300) [r1, g1, b1] = [x, 0, c];
  else [r1, g1, b1] = [c, 0, x];
  return rgbToHex((r1 + m) * 255, (g1 + m) * 255, (b1 + m) * 255);
}

export interface ColorPickerPopoverProps {
  ariaLabel: string;
  value: string;
  onChange: (nextHex: string) => void;
}

const INPUT_STYLE: React.CSSProperties = {
  width: "100%",
  minWidth: 0,
  background: "var(--bd-bg-input, #1e222a)",
  color: "var(--bd-text, #dcdfe4)",
  border: "1px solid var(--bd-border-strong, #3e4451)",
  borderRadius: "4px",
  padding: "4px 6px",
  fontSize: "12px",
  fontFamily: "monospace",
  textAlign: "center",
};

const LABEL_STYLE: React.CSSProperties = {
  fontSize: "10px",
  color: "var(--bd-text-muted, #9da5b4)",
  textAlign: "center",
  letterSpacing: "0.04em",
};

export function ColorPickerPopover({ ariaLabel, value, onChange }: ColorPickerPopoverProps) {
  const [open, setOpen] = useState(false);
  const [mode, setMode] = useState<ColorInputMode>("hex");
  const [hsv, setHsv] = useState<HSVColor>(() => hexToHsv(value));
  const [hexDraft, setHexDraft] = useState(() => normalizeHexColor(value) ?? value);
  const hexFocusedRef = useRef(false);
  const rootRef = useRef<HTMLDivElement | null>(null);
  const svBoxRef = useRef<HTMLDivElement | null>(null);
  const draggingRef = useRef(false);

  useEffect(() => {
    const norm = normalizeHexColor(value);
    if (norm) {
      setHsv(hexToHsv(norm));
      if (!hexFocusedRef.current) {
        setHexDraft(norm);
      }
    }
  }, [value]);

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (ev: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(ev.target as Node)) {
        setOpen(false);
      }
    };
    window.addEventListener("mousedown", onPointerDown);
    return () => window.removeEventListener("mousedown", onPointerDown);
  }, [open]);

  const applyHex = (hex: string) => {
    setHsv(hexToHsv(hex));
    setHexDraft(hex);
    onChange(hex);
  };

  const applyHsv = (next: HSVColor) => {
    setHsv(next);
    const hex = hsvToHex(next.h, next.s, next.v);
    setHexDraft(hex);
    onChange(hex);
  };

  const updateSvFromClient = (clientX: number, clientY: number) => {
    const box = svBoxRef.current;
    if (!box) return;
    const rect = box.getBoundingClientRect();
    if (rect.width <= 0 || rect.height <= 0) return;
    const s = Math.max(0, Math.min(1, (clientX - rect.left) / rect.width));
    const v = Math.max(0, Math.min(1, 1 - (clientY - rect.top) / rect.height));
    applyHsv({ ...hsv, s, v });
  };

  const hueColor = hsvToHex(hsv.h, 1, 1);
  const currentHex = normalizeHexColor(value) ?? hsvToHex(hsv.h, hsv.s, hsv.v);
  const rgb = hexToRgb(currentHex);
  const hsl = rgbToHsl(rgb.r, rgb.g, rgb.b);

  const cycleMode = () => {
    setMode((prev) => (prev === "hex" ? "rgb" : prev === "rgb" ? "hsl" : "hex"));
  };

  return (
    <div ref={rootRef} style={{ position: "relative", display: "inline-flex", alignItems: "center" }}>
      <button
        type="button"
        aria-label={ariaLabel}
        aria-expanded={open}
        title={`Custom color (${currentHex})`}
        onClick={() => setOpen((prev) => !prev)}
        style={{
          width: "28px",
          height: "24px",
          padding: "2px",
          border: "1px solid var(--bd-border-strong, #3e4451)",
          borderRadius: "4px",
          background: "var(--bd-bg-control, #2c313c)",
          cursor: "pointer",
          display: "inline-flex",
          alignItems: "center",
          justifyContent: "center",
        }}
      >
        <span
          style={{
            width: "100%",
            height: "100%",
            borderRadius: "2px",
            background: currentHex,
            display: "block",
          }}
        />
      </button>

      {open && (
        <div
          role="region"
          aria-label="Color picker"
          onKeyDown={(ev) => {
            if (ev.key === "Escape") {
              ev.stopPropagation();
              setOpen(false);
            }
          }}
          style={{
            position: "absolute",
            top: "30px",
            left: 0,
            zIndex: 50,
            width: "244px",
            borderRadius: "8px",
            background: "var(--bd-bg-panel, #21252b)",
            border: "1px solid var(--bd-border-strong, #3e4451)",
            boxShadow: "0 10px 28px rgba(0, 0, 0, 0.45)",
            overflow: "hidden",
            display: "flex",
            flexDirection: "column",
          }}
        >
          {/* 2D Saturation / Brightness canvas (matches Windows Chromium color picker) */}
          <div
            ref={svBoxRef}
            role="presentation"
            onPointerDown={(ev) => {
              draggingRef.current = true;
              ev.currentTarget.setPointerCapture?.(ev.pointerId);
              updateSvFromClient(ev.clientX, ev.clientY);
            }}
            onPointerMove={(ev) => {
              if (!draggingRef.current) return;
              updateSvFromClient(ev.clientX, ev.clientY);
            }}
            onPointerUp={() => {
              draggingRef.current = false;
            }}
            onPointerCancel={() => {
              draggingRef.current = false;
            }}
            style={{
              position: "relative",
              width: "100%",
              height: "148px",
              background: `linear-gradient(to top, #000000, transparent), linear-gradient(to right, #ffffff, ${hueColor})`,
              cursor: "crosshair",
              userSelect: "none",
              touchAction: "none",
            }}
          >
            <div
              style={{
                position: "absolute",
                left: `${hsv.s * 100}%`,
                top: `${(1 - hsv.v) * 100}%`,
                width: "12px",
                height: "12px",
                borderRadius: "50%",
                border: "2px solid #ffffff",
                boxShadow: "0 0 0 1px rgba(0, 0, 0, 0.7), inset 0 0 0 1px rgba(0, 0, 0, 0.25)",
                transform: "translate(-50%, -50%)",
                pointerEvents: "none",
              }}
            />
          </div>

          <div style={{ padding: "12px", display: "flex", flexDirection: "column", gap: "12px" }}>
            {/* Preview circle + Hue slider */}
            <div style={{ display: "flex", alignItems: "center", gap: "10px" }}>
              <span
                style={{
                  width: "26px",
                  height: "26px",
                  borderRadius: "50%",
                  border: "1px solid var(--bd-border-strong, #3e4451)",
                  background: currentHex,
                  flexShrink: 0,
                  boxShadow: "inset 0 0 0 1px rgba(255,255,255,0.12)",
                }}
              />
              <input
                type="range"
                aria-label="Hue"
                min={0}
                max={359}
                value={hsv.h}
                onChange={(ev) => applyHsv({ ...hsv, h: Number(ev.target.value) })}
                style={{
                  flex: 1,
                  height: "10px",
                  borderRadius: "999px",
                  background:
                    "linear-gradient(to right, #ff0000 0%, #ffff00 17%, #00ff00 33%, #00ffff 50%, #0000ff 67%, #ff00ff 83%, #ff0000 100%)",
                  cursor: "pointer",
                  accentColor: "#ffffff",
                }}
              />
            </div>

            {/* Numeric / Hex input row + format cycler */}
            <div style={{ display: "flex", alignItems: "flex-start", gap: "8px" }}>
              <div style={{ flex: 1, minWidth: 0 }}>
                {mode === "hex" && (
                  <div style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                    <input
                      type="text"
                      aria-label="Hex color"
                      value={hexDraft}
                      onFocus={() => {
                        hexFocusedRef.current = true;
                      }}
                      onChange={(ev) => {
                        const raw = ev.target.value;
                        setHexDraft(raw);
                        const full = normalizeSixDigitHex(raw);
                        if (full) {
                          setHsv(hexToHsv(full));
                          onChange(full);
                        }
                      }}
                      onBlur={() => {
                        hexFocusedRef.current = false;
                        const norm = normalizeHexColor(hexDraft);
                        if (norm) {
                          applyHex(norm);
                        } else {
                          setHexDraft(currentHex);
                        }
                      }}
                      onKeyDown={(ev) => {
                        if (ev.key === "Enter") {
                          const norm = normalizeHexColor(hexDraft);
                          if (norm) {
                            applyHex(norm);
                          }
                        }
                      }}
                      style={INPUT_STYLE}
                    />
                    <span style={LABEL_STYLE}>HEX</span>
                  </div>
                )}

                {mode === "rgb" && (
                  <div style={{ display: "grid", gridTemplateColumns: "1fr 1fr 1fr", gap: "6px" }}>
                    <div style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                      <input
                        type="number"
                        aria-label="Red"
                        min={0}
                        max={255}
                        value={rgb.r}
                        onChange={(ev) => applyHex(rgbToHex(Number(ev.target.value), rgb.g, rgb.b))}
                        style={INPUT_STYLE}
                      />
                      <span style={LABEL_STYLE}>R</span>
                    </div>
                    <div style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                      <input
                        type="number"
                        aria-label="Green"
                        min={0}
                        max={255}
                        value={rgb.g}
                        onChange={(ev) => applyHex(rgbToHex(rgb.r, Number(ev.target.value), rgb.b))}
                        style={INPUT_STYLE}
                      />
                      <span style={LABEL_STYLE}>G</span>
                    </div>
                    <div style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                      <input
                        type="number"
                        aria-label="Blue"
                        min={0}
                        max={255}
                        value={rgb.b}
                        onChange={(ev) => applyHex(rgbToHex(rgb.r, rgb.g, Number(ev.target.value)))}
                        style={INPUT_STYLE}
                      />
                      <span style={LABEL_STYLE}>B</span>
                    </div>
                  </div>
                )}

                {mode === "hsl" && (
                  <div style={{ display: "grid", gridTemplateColumns: "1fr 1fr 1fr", gap: "6px" }}>
                    <div style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                      <input
                        type="number"
                        aria-label="Hue degrees"
                        min={0}
                        max={359}
                        value={hsl.h}
                        onChange={(ev) => applyHex(hslToHex(Number(ev.target.value), hsl.s, hsl.l))}
                        style={INPUT_STYLE}
                      />
                      <span style={LABEL_STYLE}>H</span>
                    </div>
                    <div style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                      <input
                        type="number"
                        aria-label="Saturation percent"
                        min={0}
                        max={100}
                        value={hsl.s}
                        onChange={(ev) => applyHex(hslToHex(hsl.h, Number(ev.target.value), hsl.l))}
                        style={INPUT_STYLE}
                      />
                      <span style={LABEL_STYLE}>S</span>
                    </div>
                    <div style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                      <input
                        type="number"
                        aria-label="Lightness percent"
                        min={0}
                        max={100}
                        value={hsl.l}
                        onChange={(ev) => applyHex(hslToHex(hsl.h, hsl.s, Number(ev.target.value)))}
                        style={INPUT_STYLE}
                      />
                      <span style={LABEL_STYLE}>L</span>
                    </div>
                  </div>
                )}
              </div>

              <button
                type="button"
                aria-label="Switch color format"
                title={`Format: ${mode.toUpperCase()} (click to switch)`}
                onClick={cycleMode}
                style={{
                  background: "var(--bd-bg-control, #2c313c)",
                  color: "var(--bd-text-muted, #9da5b4)",
                  border: "1px solid var(--bd-border-strong, #3e4451)",
                  borderRadius: "4px",
                  padding: "4px 6px",
                  fontSize: "11px",
                  lineHeight: 1.2,
                  cursor: "pointer",
                  flexShrink: 0,
                }}
              >
                ⇅
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}

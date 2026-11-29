import { HIGHLIGHT_BACKGROUNDS, HIGHLIGHT_COLORS, type HighlightColor } from "./highlightExtension";

export interface HighlightToolbarProps {
  /** Color of the highlight under the selection, if any. */
  activeColor: HighlightColor | null;
  onApplyColor: (color: HighlightColor) => void;
  onRemove: () => void;
}

/**
 * Presentational color picker. `mousedown` is prevented so clicking a button
 * never steals focus or collapses the editor selection.
 */
export function HighlightToolbar({ activeColor, onApplyColor, onRemove }: HighlightToolbarProps) {
  return (
    <div
      role="toolbar"
      aria-label="Highlight Color"
      className="bd-highlight-toolbar"
      style={{
        position: "absolute",
        top: 4,
        right: 8,
        zIndex: 10,
        display: "flex",
        gap: 6,
        padding: 4,
        borderRadius: 8,
        background: "Canvas",
        color: "CanvasText",
        border: "1px solid rgba(127, 127, 127, 0.4)",
      }}
      onMouseDown={(e) => e.preventDefault()}
    >
      {HIGHLIGHT_COLORS.map((color) => (
        <button
          key={color}
          type="button"
          aria-label={`Highlight ${color}`}
          aria-pressed={activeColor === color}
          onClick={() => onApplyColor(color)}
          style={{
            width: 20,
            height: 20,
            borderRadius: "50%",
            border: activeColor === color ? "2px solid currentColor" : "1px solid rgba(127,127,127,0.5)",
            background: HIGHLIGHT_BACKGROUNDS[color],
            cursor: "pointer",
          }}
        />
      ))}
      <button type="button" aria-label="Remove highlight" onClick={onRemove}>
        ✕
      </button>
    </div>
  );
}

import { useEffect, useId, useRef, useState } from "react";
import type { ArrowEndType, Slide, SlideParagraph } from "../types";

export interface SlideViewProps {
  slides: Slide[];
  /** 1-based. */
  current: number;
  zoom: number;
  onSelect(slide: number): void;
  showFilmstrip?: boolean;
}

const PRESET_POLYGON_POINTS: Record<string, string> = {
  rightArrow: "0,22 65,22 65,0 100,50 65,100 65,78 0,78",
  leftArrow: "100,22 35,22 35,0 0,50 35,100 35,78 100,78",
  upArrow: "22,100 22,35 0,35 50,0 100,35 78,35 78,100",
  downArrow: "22,0 22,65 0,65 50,100 100,65 78,65 78,0",
  leftRightArrow: "0,50 22,10 22,30 78,30 78,10 100,50 78,90 78,70 22,70 22,90",
  upDownArrow: "50,0 90,22 70,22 70,78 90,78 50,100 10,78 30,78 30,22 10,22",
  notchedRightArrow: "0,22 65,22 65,0 100,50 65,100 65,78 0,78 15,50",
  chevron: "0,0 78,0 100,50 78,100 0,100 22,50",
  homePlate: "0,0 78,0 100,50 78,100 0,100",
  triangle: "50,0 100,100 0,100",
  rtTriangle: "0,0 100,100 0,100",
  diamond: "50,0 100,50 50,100 0,50",
  parallelogram: "18,0 100,0 82,100 0,100",
  trapezoid: "18,0 82,0 100,100 0,100",
  pentagon: "50,0 100,38 81,100 19,100 0,38",
  hexagon: "25,0 75,0 100,50 75,100 25,100 0,50",
  octagon: "29,0 71,0 100,29 100,71 71,100 29,100 0,71 0,29",
  star5: "50,0 61,35 98,35 68,57 79,91 50,70 21,91 32,57 2,35 39,35",
};

function dashArrayFor(style?: "solid" | "dash" | "dot" | "dashDot"): string | undefined {
  if (style === "dash") return "8 4";
  if (style === "dot") return "2 4";
  if (style === "dashDot") return "8 4 2 4";
  return undefined;
}

function renderArrowMarker(id: string, kind: ArrowEndType, color: string) {
  if (kind === "oval") {
    return (
      <marker key={id} id={id} viewBox="0 0 10 10" refX="5" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
        <circle cx="5" cy="5" r="4" fill={color} />
      </marker>
    );
  }
  if (kind === "diamond") {
    return (
      <marker key={id} id={id} viewBox="0 0 10 10" refX="5" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
        <polygon points="0,5 5,1 10,5 5,9" fill={color} />
      </marker>
    );
  }
  if (kind === "stealth") {
    return (
      <marker key={id} id={id} viewBox="0 0 10 10" refX="8" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
        <polygon points="0,1 10,5 0,9 2.5,5" fill={color} />
      </marker>
    );
  }
  if (kind === "arrow") {
    return (
      <marker key={id} id={id} viewBox="0 0 10 10" refX="8" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
        <polyline points="1,1 9,5 1,9" fill="none" stroke={color} strokeWidth="2" />
      </marker>
    );
  }
  return (
    <marker key={id} id={id} viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
      <polygon points="0,1 10,5 0,9" fill={color} />
    </marker>
  );
}

function renderParagraphs(paragraphs: SlideParagraph[]) {
  return paragraphs.map((p, pi) => (
    <div
      key={pi}
      style={{
        textAlign: p.align ?? "left",
        lineHeight: 1.25,
        marginTop: p.spaceBeforePt ? `${p.spaceBeforePt}pt` : undefined,
        marginBottom: p.spaceAfterPt ? `${p.spaceAfterPt}pt` : "0.25em",
        paddingLeft: p.level ? `${p.level * 1.25}em` : undefined,
        whiteSpace: "pre-wrap",
        wordBreak: "break-word",
      }}
    >
      {p.bullet && <span style={{ marginRight: "0.4em" }}>{p.bulletChar ?? "•"}</span>}
      {p.runs.map((r, ri) => {
        const decorations = [r.underline ? "underline" : "", r.strike ? "line-through" : ""]
          .filter(Boolean)
          .join(" ");
        return (
          <span
            key={ri}
            style={{
              fontWeight: r.bold ? 700 : 400,
              fontStyle: r.italic ? "italic" : "normal",
              textDecoration: decorations || undefined,
              fontSize: r.fontSizePt ? `${(r.fontSizePt * 96) / 72}px` : "18px",
              fontFamily: r.fontFamily,
              color: r.color ?? "#111827",
            }}
          >
            {r.text}
          </span>
        );
      })}
    </div>
  ));
}

export function SlideView({ slides, current, zoom, onSelect, showFilmstrip = true }: SlideViewProps) {
  const slide = slides[current - 1];
  const [title = "", ...rest] = slide.paragraphs;
  const areaRef = useRef<HTMLDivElement | null>(null);
  const [containerWidth, setContainerWidth] = useState(0);
  const markerPrefix = useId().replace(/:/g, "");

  useEffect(() => {
    const el = areaRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const update = () => setContainerWidth(el.clientWidth);
    update();
    const obs = new ResizeObserver(update);
    obs.observe(el);
    return () => obs.disconnect();
  }, []);

  const hasPositionedElements = Boolean(slide.elements && slide.elements.length > 0);
  const slideW = slide.width ?? 960;
  const slideH = slide.height ?? 540;
  const fitScale = containerWidth > 64 ? Math.min(1, (containerWidth - 32) / slideW) : 1;
  const totalScale = fitScale * zoom;

  return (
    <div className="bd-slides">
      <div ref={areaRef} className="bd-scroll bd-slide-area">
        {hasPositionedElements ? (
          <div
            style={{
              width: `${slideW * totalScale}px`,
              height: `${slideH * totalScale}px`,
              margin: "0 auto",
              flexShrink: 0,
            }}
          >
            <section
              data-testid="slide-stage"
              className="bd-slide bd-slide-canvas"
              style={{
                width: `${slideW}px`,
                height: `${slideH}px`,
                transform: `scale(${totalScale})`,
                transformOrigin: "top left",
                backgroundColor: slide.backgroundColor ?? "#FFFFFF",
                backgroundImage: slide.backgroundImage ? `url(${slide.backgroundImage})` : undefined,
                backgroundSize: "cover",
                backgroundPosition: "center",
              }}
            >
              {slide.elements!.map((el, idx) => {
                if (el.kind === "connector") {
                  const headId = el.headEnd && el.headEnd !== "none" ? `${markerPrefix}-h-${idx}` : undefined;
                  const tailId = el.tailEnd && el.tailEnd !== "none" ? `${markerPrefix}-t-${idx}` : undefined;
                  const dash = dashArrayFor(el.dashStyle);
                  return (
                    <svg
                      key={idx}
                      viewBox={`0 0 ${slideW} ${slideH}`}
                      style={{
                        position: "absolute",
                        inset: 0,
                        width: "100%",
                        height: "100%",
                        pointerEvents: "none",
                        overflow: "visible",
                      }}
                    >
                      {(headId || tailId) && (
                        <defs>
                          {headId && renderArrowMarker(headId, el.headEnd!, el.strokeColor)}
                          {tailId && renderArrowMarker(tailId, el.tailEnd!, el.strokeColor)}
                        </defs>
                      )}
                      {el.points && el.points.length >= 2 ? (
                        <polyline
                          points={el.points.map((pt) => `${pt.x},${pt.y}`).join(" ")}
                          fill="none"
                          stroke={el.strokeColor}
                          strokeWidth={el.strokeWidth}
                          strokeDasharray={dash}
                          markerStart={headId ? `url(#${headId})` : undefined}
                          markerEnd={tailId ? `url(#${tailId})` : undefined}
                        />
                      ) : (
                        <line
                          x1={el.x1}
                          y1={el.y1}
                          x2={el.x2}
                          y2={el.y2}
                          stroke={el.strokeColor}
                          strokeWidth={el.strokeWidth}
                          strokeDasharray={dash}
                          markerStart={headId ? `url(#${headId})` : undefined}
                          markerEnd={tailId ? `url(#${tailId})` : undefined}
                        />
                      )}
                    </svg>
                  );
                }
                const posStyle = {
                  position: "absolute" as const,
                  left: `${el.x}%`,
                  top: `${el.y}%`,
                  width: `${el.w}%`,
                  height: `${el.h}%`,
                  boxSizing: "border-box" as const,
                };
                if (el.kind === "image") {
                  return (
                    <img
                      key={idx}
                      src={el.src}
                      alt={el.alt ?? `Slide ${current} image ${idx + 1}`}
                      style={{ ...posStyle, objectFit: "contain" }}
                    />
                  );
                }
                if (el.kind === "table") {
                  return (
                    <div key={idx} style={{ ...posStyle, overflow: "hidden" }}>
                      <table className="bd-slide-table">
                        <tbody>
                          {el.rows.map((row, ri) => (
                            <tr key={ri}>
                              {row.cells.map((cell, ci) => (
                                <td
                                  key={ci}
                                  style={{
                                    backgroundColor: cell.fillColor,
                                  }}
                                >
                                  {renderParagraphs(cell.paragraphs)}
                                </td>
                              ))}
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  );
                }
                const polygonPoints = el.shapeType ? PRESET_POLYGON_POINTS[el.shapeType] : undefined;
                const transforms: string[] = [];
                if (el.rotationDeg) transforms.push(`rotate(${el.rotationDeg}deg)`);
                if (el.flipH) transforms.push("scaleX(-1)");
                if (el.flipV) transforms.push("scaleY(-1)");
                const pad = el.paddingPx
                  ? `${el.paddingPx.top}px ${el.paddingPx.right}px ${el.paddingPx.bottom}px ${el.paddingPx.left}px`
                  : "5px 10px";
                return (
                  <div
                    key={idx}
                    style={{
                      ...posStyle,
                      backgroundColor: polygonPoints ? undefined : el.fillColor,
                      backgroundImage: polygonPoints ? undefined : el.fillGradient,
                      border: !polygonPoints && el.borderColor ? `${el.borderWidth ?? 1}px solid ${el.borderColor}` : undefined,
                      borderRadius: polygonPoints ? undefined : el.borderRadius,
                      transform: transforms.length > 0 ? transforms.join(" ") : undefined,
                      padding: pad,
                      display: "flex",
                      flexDirection: "column",
                      justifyContent:
                        el.verticalAlign === "middle"
                          ? "center"
                          : el.verticalAlign === "bottom"
                            ? "flex-end"
                            : "flex-start",
                      whiteSpace: el.noWrap ? "nowrap" : undefined,
                      overflow: "hidden",
                    }}
                  >
                    {polygonPoints && (
                      <svg
                        viewBox="0 0 100 100"
                        preserveAspectRatio="none"
                        style={{
                          position: "absolute",
                          inset: 0,
                          width: "100%",
                          height: "100%",
                          pointerEvents: "none",
                        }}
                      >
                        <polygon
                          points={polygonPoints}
                          fill={el.fillColor ?? "none"}
                          stroke={el.borderColor ?? "none"}
                          strokeWidth={el.borderWidth ?? 1}
                          vectorEffect="non-scaling-stroke"
                        />
                      </svg>
                    )}
                    <div style={{ position: "relative", zIndex: 1 }}>{renderParagraphs(el.paragraphs)}</div>
                  </div>
                );
              })}
            </section>
          </div>
        ) : (
          <section data-testid="slide-stage" className="bd-slide" style={{ zoom }}>
            {title && <h2>{title}</h2>}
            {rest.map((text, i) => (
              <p key={i}>{text}</p>
            ))}
            {slide.images.map((src, i) => (
              <img key={i} src={src} alt={`Slide ${current} image ${i + 1}`} />
            ))}
          </section>
        )}
      </div>
      {showFilmstrip && (
        <ol className="bd-filmstrip" aria-label="Slides">
          {slides.map((s, i) => (
            <li key={i}>
              <button
                type="button"
                aria-label={`Go to slide ${i + 1}`}
                aria-current={i + 1 === current}
                onClick={() => onSelect(i + 1)}
              >
                <span>{i + 1}</span>
                <span className="bd-thumb-text">{s.paragraphs[0] ?? ""}</span>
              </button>
            </li>
          ))}
        </ol>
      )}
    </div>
  );
}

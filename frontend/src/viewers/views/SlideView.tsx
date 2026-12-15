import { useEffect, useRef, useState } from "react";
import type { Slide, SlideParagraph } from "../types";

export interface SlideViewProps {
  slides: Slide[];
  /** 1-based. */
  current: number;
  zoom: number;
  onSelect(slide: number): void;
  showFilmstrip?: boolean;
}

function renderParagraphs(paragraphs: SlideParagraph[]) {
  return paragraphs.map((p, pi) => (
    <div
      key={pi}
      style={{
        textAlign: p.align ?? "left",
        lineHeight: 1.25,
        marginBottom: "0.25em",
        whiteSpace: "pre-wrap",
        wordBreak: "break-word",
      }}
    >
      {p.bullet && <span style={{ marginRight: "0.4em" }}>•</span>}
      {p.runs.map((r, ri) => (
        <span
          key={ri}
          style={{
            fontWeight: r.bold ? 700 : 400,
            fontStyle: r.italic ? "italic" : "normal",
            textDecoration: r.underline ? "underline" : undefined,
            fontSize: r.fontSizePt ? `${(r.fontSizePt * 96) / 72}px` : "18px",
            color: r.color ?? "#111827",
          }}
        >
          {r.text}
        </span>
      ))}
    </div>
  ));
}

export function SlideView({ slides, current, zoom, onSelect, showFilmstrip = true }: SlideViewProps) {
  const slide = slides[current - 1];
  const [title = "", ...rest] = slide.paragraphs;
  const areaRef = useRef<HTMLDivElement | null>(null);
  const [containerWidth, setContainerWidth] = useState(0);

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
                return (
                  <div
                    key={idx}
                    style={{
                      ...posStyle,
                      backgroundColor: el.fillColor,
                      border: el.borderColor ? `${el.borderWidth ?? 1}px solid ${el.borderColor}` : undefined,
                      borderRadius: el.borderRadius,
                      padding: "6px 10px",
                      display: "flex",
                      flexDirection: "column",
                      justifyContent:
                        el.verticalAlign === "middle"
                          ? "center"
                          : el.verticalAlign === "bottom"
                            ? "flex-end"
                            : "flex-start",
                      overflow: "hidden",
                    }}
                  >
                    {renderParagraphs(el.paragraphs)}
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

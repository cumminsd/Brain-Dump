import type { Slide } from "../types";

export interface SlideViewProps {
  slides: Slide[];
  /** 1-based. */
  current: number;
  zoom: number;
  onSelect(slide: number): void;
}

export function SlideView({ slides, current, zoom, onSelect }: SlideViewProps) {
  const slide = slides[current - 1];
  const [title = "", ...rest] = slide.paragraphs;
  return (
    <div className="bd-slides">
      <div className="bd-scroll bd-slide-area">
        <section data-testid="slide-stage" className="bd-slide" style={{ zoom }}>
          {title && <h2>{title}</h2>}
          {rest.map((text, i) => (
            <p key={i}>{text}</p>
          ))}
          {slide.images.map((src, i) => (
            <img key={i} src={src} alt={`Slide ${current} image ${i + 1}`} />
          ))}
        </section>
      </div>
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
    </div>
  );
}

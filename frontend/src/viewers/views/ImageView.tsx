import { useState } from "react";
import { createPortal } from "react-dom";

export interface ImageViewProps {
  url: string;
  alt: string;
  zoom: number;
  /** Width hint in px from `![[img.png|480]]`. */
  width?: number;
}

const imageAspectRatioCache = new Map<string, string>();

export function ImageView({ url, alt, zoom, width }: ImageViewProps) {
  const cachedRatio = imageAspectRatioCache.get(url);
  const style: React.CSSProperties = {
    width: width === undefined ? `${zoom * 100}%` : `${width * zoom}px`,
    ...(cachedRatio ? { aspectRatio: cachedRatio } : {}),
  };
  return (
    <div className="bd-scroll">
      <img
        src={url}
        alt={alt}
        style={style}
        className="bd-image"
        onLoad={(ev) => {
          const img = ev.currentTarget;
          if (img.naturalWidth > 0 && img.naturalHeight > 0) {
            const ratio = `${img.naturalWidth} / ${img.naturalHeight}`;
            imageAspectRatioCache.set(url, ratio);
            if (!img.style.aspectRatio) {
              img.style.aspectRatio = ratio;
            }
          }
        }}
      />
    </div>
  );
}

export interface LightboxProps {
  url: string;
  alt: string;
  initialZoom: number;
  zoomIn(z: number): number;
  zoomOut(z: number): number;
  onClose(): void;
}

/** Full-window image overlay; panning is native scrolling of the overflow container. */
export function Lightbox({ url, alt, initialZoom, zoomIn, zoomOut, onClose }: LightboxProps) {
  const [zoom, setZoom] = useState(initialZoom);
  const dialog = (
    <div
      role="dialog"
      aria-modal="true"
      aria-label={`${alt} expanded`}
      className="bd-lightbox"
      style={{
        position: "fixed",
        inset: 0,
        zIndex: 10000,
        background: "rgba(17, 19, 23, 0.96)",
        display: "flex",
        flexDirection: "column",
      }}
    >
      <div className="bd-lightbox-bar">
        <button type="button" aria-label="Lightbox zoom out" onClick={() => setZoom(zoomOut)}>
          −
        </button>
        <span>{Math.round(zoom * 100)}%</span>
        <button type="button" aria-label="Lightbox zoom in" onClick={() => setZoom(zoomIn)}>
          +
        </button>
        <button type="button" aria-label="Close" onClick={onClose}>
          ✕
        </button>
      </div>
      <div className="bd-scroll bd-lightbox-body">
        <img src={url} alt={alt} style={{ width: `${zoom * 100}%` }} className="bd-image" />
      </div>
    </div>
  );
  return typeof document !== "undefined" ? createPortal(dialog, document.body) : dialog;
}

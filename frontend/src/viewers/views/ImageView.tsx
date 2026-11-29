import { useState } from "react";

export interface ImageViewProps {
  url: string;
  alt: string;
  zoom: number;
  /** Width hint in px from `![[img.png|480]]`. */
  width?: number;
}

export function ImageView({ url, alt, zoom, width }: ImageViewProps) {
  const style = { width: width === undefined ? `${zoom * 100}%` : `${width * zoom}px` };
  return (
    <div className="bd-scroll">
      <img src={url} alt={alt} style={style} className="bd-image" />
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
  return (
    <div role="dialog" aria-modal="true" aria-label={`${alt} expanded`} className="bd-lightbox">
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
}

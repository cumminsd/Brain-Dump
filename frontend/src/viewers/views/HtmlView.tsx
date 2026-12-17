import { useEffect, useState } from "react";
import type { ViewportMode } from "../types";

export interface HtmlViewProps {
  html?: string;
  srcUrl?: string | null;
  title: string;
  mode: ViewportMode;
}

export function HtmlView({ html = "", srcUrl, title, mode }: HtmlViewProps) {
  const [blobUrl, setBlobUrl] = useState<string | null>(null);

  useEffect(() => {
    if (srcUrl) {
      setBlobUrl(null);
      return undefined;
    }
    const url = URL.createObjectURL(new Blob([html], { type: "text/html;charset=utf-8" }));
    setBlobUrl(url);
    return () => {
      URL.revokeObjectURL(url);
    };
  }, [html, srcUrl]);

  const effectiveSrc = srcUrl ?? blobUrl;
  if (!effectiveSrc) {
    return null;
  }

  return (
    <iframe
      title={title}
      src={effectiveSrc}
      sandbox="allow-scripts"
      style={{
        width: "100%",
        height: mode === "tab" ? "100%" : "520px",
        minHeight: mode === "tab" ? "420px" : undefined,
        flex: mode === "tab" ? 1 : undefined,
        border: "none",
        display: "block",
        background: "#ffffff",
      }}
    />
  );
}

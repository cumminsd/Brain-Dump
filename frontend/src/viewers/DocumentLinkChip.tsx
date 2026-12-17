import { ThemeIcon, type AppIconName } from "../theme";
import { detectDocumentKind, fileNameOf } from "./documentTarget";
import type { DocumentKind } from "./types";
import "./viewers.css";

const ICONS: Record<DocumentKind, AppIconName> = {
  image: "fileImage",
  pdf: "filePdf",
  docx: "fileDoc",
  sheet: "fileSheet",
  pptx: "filePresentation",
  html: "sourceMode",
  unsupported: "paperclip",
};

export interface DocumentLinkChipProps {
  relPath: string;
  onOpenInNewTab(relPath: string): void;
  onOpenInExternalApp(relPath: string): void;
}

/** Link mode (`[[assets/pdfs/Spec.pdf]]`): compact chip, primary click opens a tab. */
export function DocumentLinkChip({ relPath, onOpenInNewTab, onOpenInExternalApp }: DocumentLinkChipProps) {
  const kind = detectDocumentKind(relPath);
  const name = fileNameOf(relPath);
  return (
    <span className="bd-chip">
      <button
        type="button"
        className="bd-chip-primary"
        aria-label={`Open ${name} in new tab`}
        onClick={() => onOpenInNewTab(relPath)}
      >
        <span data-testid="document-chip-icon" data-kind={kind} aria-hidden="true">
          <ThemeIcon name={ICONS[kind]} size={13} />
        </span>
        <span className="bd-chip-name">{name}</span>
      </button>
      <button
        type="button"
        className="bd-chip-secondary"
        aria-label={`Open ${name} in external app`}
        title="Open in external app"
        onClick={() => onOpenInExternalApp(relPath)}
      >
        <ThemeIcon name="undock" size={11} />
      </button>
    </span>
  );
}

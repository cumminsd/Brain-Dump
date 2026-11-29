import { useCallback, useEffect, useRef, useState } from "react";

const COPIED_RESET_MS = 1500;

export type CopyHandler = (text: string) => void | Promise<void>;

const clipboardCopy: CopyHandler = (text) => navigator.clipboard.writeText(text);

/** Copy-to-clipboard with transient "Copied" feedback; the writer is injectable. */
export function useCopy(onCopy: CopyHandler = clipboardCopy) {
  const [copied, setCopied] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);

  useEffect(() => () => clearTimeout(timer.current), []);

  const copy = useCallback(
    async (text: string) => {
      await onCopy(text);
      setCopied(true);
      clearTimeout(timer.current);
      timer.current = setTimeout(() => setCopied(false), COPIED_RESET_MS);
    },
    [onCopy],
  );

  return { copied, copy };
}

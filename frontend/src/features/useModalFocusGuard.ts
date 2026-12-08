import { useEffect } from "react";

const INPUT_SELECTOR =
  'input:not([disabled]):not([type="hidden"]), textarea:not([disabled]), select:not([disabled])';
const FALLBACK_SELECTOR =
  'button:not([disabled]), [href], [tabindex]:not([tabindex="-1"])';

export function focusDialogOnMount(dialog: HTMLElement): void {
  const active = document.activeElement;
  if (active instanceof HTMLElement && dialog.contains(active)) {
    return;
  }

  const target =
    dialog.querySelector<HTMLElement>(INPUT_SELECTOR) ??
    dialog.querySelector<HTMLElement>(FALLBACK_SELECTOR) ??
    dialog;

  if (target === dialog && dialog.getAttribute("tabindex") === null) {
    dialog.tabIndex = -1;
  }
  if (active instanceof HTMLElement && !dialog.contains(active)) {
    active.blur();
  }
  target.focus({ preventScroll: true });
  if (typeof window !== "undefined" && typeof window.requestAnimationFrame === "function") {
    window.requestAnimationFrame(() => {
      if (!document.body.contains(dialog)) return;
      const cur = document.activeElement;
      if (!cur || !dialog.contains(cur)) {
        target.focus({ preventScroll: true });
      }
    });
  }
}

function findDialogElements(node: Node): HTMLElement[] {
  if (!(node instanceof HTMLElement)) {
    return [];
  }
  const matches: HTMLElement[] = [];
  const role = node.getAttribute("role");
  if (role === "dialog" || role === "alertdialog") {
    matches.push(node);
  }
  node
    .querySelectorAll<HTMLElement>('[role="dialog"], [role="alertdialog"]')
    .forEach((el) => matches.push(el));
  return matches;
}

/**
 * Automatically moves focus out of background editors into newly opened modal dialogs.
 */
export function useModalFocusGuard(): void {
  useEffect(() => {
    if (typeof document === "undefined" || typeof MutationObserver === "undefined") {
      return;
    }
    const observer = new MutationObserver((mutations) => {
      for (const mutation of mutations) {
        for (const added of mutation.addedNodes) {
          const dialogs = findDialogElements(added);
          for (const dialog of dialogs) {
            focusDialogOnMount(dialog);
          }
        }
      }
    });
    observer.observe(document.body, { childList: true, subtree: true });
    return () => observer.disconnect();
  }, []);
}

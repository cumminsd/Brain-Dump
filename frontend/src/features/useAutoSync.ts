import { useCallback, useEffect, useRef } from "react";

export interface UseAutoSyncOptions {
  enabled: boolean;
  syncKey?: string;
  debounceMs?: number;
  intervalMs?: number;
  onSync: () => Promise<void>;
  onError?: (error: unknown) => void;
}

const DEFAULT_AUTO_SYNC_DEBOUNCE_MS = 5000;
const DEFAULT_AUTO_SYNC_INTERVAL_MS = 30_000;

/**
 * Coordinates immediate open/switch sync, debounced post-edit sync, and
 * 30s periodic background sync while preventing overlapping runs.
 */
export function useAutoSync({
  enabled,
  syncKey,
  debounceMs = DEFAULT_AUTO_SYNC_DEBOUNCE_MS,
  intervalMs = DEFAULT_AUTO_SYNC_INTERVAL_MS,
  onSync,
  onError,
}: UseAutoSyncOptions): { scheduleAutoSync: () => void } {
  const onSyncRef = useRef(onSync);
  onSyncRef.current = onSync;

  const onErrorRef = useRef(onError);
  onErrorRef.current = onError;

  const enabledRef = useRef(enabled);
  enabledRef.current = enabled;

  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const inFlightRef = useRef(false);

  const runSync = useCallback(async () => {
    if (!enabledRef.current || inFlightRef.current) {
      return;
    }
    inFlightRef.current = true;
    try {
      await onSyncRef.current();
    } catch (err) {
      console.warn("[useAutoSync] Background sync failed:", err);
      onErrorRef.current?.(err);
    } finally {
      inFlightRef.current = false;
    }
  }, []);

  const clearDebounce = useCallback(() => {
    if (timerRef.current !== null) {
      clearTimeout(timerRef.current);
      timerRef.current = null;
    }
  }, []);

  const scheduleAutoSync = useCallback(() => {
    clearDebounce();
    if (!enabledRef.current) {
      return;
    }
    timerRef.current = setTimeout(() => {
      timerRef.current = null;
      void runSync();
    }, debounceMs);
  }, [clearDebounce, debounceMs, runSync]);

  const lastSyncedKeyRef = useRef<string | undefined>(undefined);

  useEffect(() => {
    if (!enabled || !syncKey) {
      if (!syncKey) {
        lastSyncedKeyRef.current = undefined;
      }
      return;
    }
    if (lastSyncedKeyRef.current !== syncKey) {
      lastSyncedKeyRef.current = syncKey;
      void runSync();
    }
  }, [enabled, runSync, syncKey]);

  useEffect(() => {
    if (!enabled) {
      clearDebounce();
      return;
    }
    const intervalId = setInterval(() => {
      void runSync();
    }, intervalMs);

    return () => {
      clearInterval(intervalId);
      clearDebounce();
    };
  }, [clearDebounce, enabled, intervalMs, runSync]);

  return { scheduleAutoSync };
}

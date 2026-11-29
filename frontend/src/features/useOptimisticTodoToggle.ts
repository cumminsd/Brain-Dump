import { useCallback, useRef, useState } from "react";

export interface OptimisticTodoToggleResult {
  isCompleted: (todoId: string, serverCompleted: boolean) => boolean;
  toggleError: string | null;
  clearToggleError: () => void;
  handleToggle: (todoId: string, nextCompleted: boolean) => Promise<void>;
}

/**
 * Manages optimistic checkbox overrides per todoId using sequence tokens so
 * rapid double-toggles or parent callback re-renders never clobber in-flight state.
 */
export function useOptimisticTodoToggle(
  onToggleTodo?: (todoId: string, completed: boolean) => Promise<void> | void,
): OptimisticTodoToggleResult {
  const [overrides, setOverrides] = useState<Record<string, boolean>>({});
  const [toggleError, setToggleError] = useState<string | null>(null);
  const seqRef = useRef<Record<string, number>>({});

  const clearToggleError = useCallback(() => {
    setToggleError(null);
  }, []);

  const isCompleted = useCallback(
    (todoId: string, serverCompleted: boolean) => {
      return todoId in overrides ? overrides[todoId] : serverCompleted;
    },
    [overrides],
  );

  const handleToggle = useCallback(
    async (todoId: string, nextCompleted: boolean) => {
      if (!onToggleTodo) {
        return;
      }
      const nextSeq = (seqRef.current[todoId] ?? 0) + 1;
      seqRef.current[todoId] = nextSeq;

      setToggleError(null);
      setOverrides((prev) => ({ ...prev, [todoId]: nextCompleted }));
      try {
        await onToggleTodo(todoId, nextCompleted);
        if (seqRef.current[todoId] === nextSeq) {
          setOverrides((prev) => {
            if (!(todoId in prev)) {
              return prev;
            }
            const copy = { ...prev };
            delete copy[todoId];
            return copy;
          });
        }
      } catch (err) {
        if (seqRef.current[todoId] === nextSeq) {
          setOverrides((prev) => {
            const copy = { ...prev };
            delete copy[todoId];
            return copy;
          });
          setToggleError(err instanceof Error ? err.message : "Failed to update todo");
        }
      }
    },
    [onToggleTodo],
  );

  return { isCompleted, toggleError, clearToggleError, handleToggle };
}

const INTERNAL_PREFIX_RE = /^(?:recorder|transcriber|ai|events|updater|sync|bootstrap):\s*/i;

/**
 * Formats an error into a clear, actionable message for UI display while
 * preserving the underlying technical detail when no specific mapping applies.
 */
export function formatUserError(err: unknown, fallback = "An unexpected error occurred"): string {
  const raw =
    err instanceof Error
      ? err.message
      : typeof err === "string"
        ? err
        : "";
  const trimmed = raw.trim();
  if (!trimmed) {
    return fallback;
  }

  const lower = trimmed.toLowerCase();
  if (lower.includes("required secret not found")) {
    return "API key or secret is missing. Configure it in Preferences → AI.";
  }
  if (lower.includes("context deadline exceeded") || lower.includes("client.timeout")) {
    return "Request timed out. Check your connection or provider settings and try again.";
  }
  if (lower.includes("host is not allowed (loopback, private or link-local)")) {
    return "Blocked non-public endpoint URL for this cloud provider.";
  }
  if (lower.includes("events/ is protected")) {
    return "Events are stored in the protected events/ folder and cannot be moved manually.";
  }

  return trimmed.replace(INTERNAL_PREFIX_RE, "");
}

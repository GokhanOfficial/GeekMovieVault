/**
 * Tuned low-buffer, zero-stall hls.js configuration.
 *
 * Keeps forward buffer tightly bounded (~20s target, 35s hard ceiling, 30 MB cap)
 * and trims watched segments promptly (15s back buffer) while prefetching the
 * initial segment and retrying transient segment/stall errors automatically.
 */
export const HLS_CONFIG = {
  enableWorker: true,
  lowLatencyMode: false,
  maxBufferLength: 20,
  maxMaxBufferLength: 35,
  backBufferLength: 15,
  maxBufferSize: 30 * 1000 * 1000,
  startFragPrefetch: true,
  fragLoadingMaxRetry: 6,
  fragLoadingRetryDelay: 800,
  manifestLoadingMaxRetry: 4,
  levelLoadingMaxRetry: 4,
  nudgeMaxRetry: 8,
} as const

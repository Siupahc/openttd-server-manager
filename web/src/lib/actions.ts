/** UI actions shared by several views. */
import { formatLatency } from './format';
import { toasts } from './toasts.svelte';
import { ws } from './ws.svelte';

/** Sends a WebSocket ping and reports the outcome as a toast. */
export async function pingBackend(): Promise<void> {
  try {
    const latency = await ws.ping();
    toasts.success('Pong received', `Round trip: ${formatLatency(latency)}`);
  } catch (error) {
    toasts.error('Ping failed', error instanceof Error ? error.message : String(error));
  }
}

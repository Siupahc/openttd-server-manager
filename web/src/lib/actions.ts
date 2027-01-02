/** UI actions shared by several views. */
import { formatLatency } from './format';
import { t } from './i18n.svelte';
import { toasts } from './toasts.svelte';
import { ws } from './ws.svelte';

/** Sends a WebSocket ping and reports the outcome as a toast. */
export async function pingBackend(): Promise<void> {
  try {
    const latency = await ws.ping();
    toasts.success(t('Pong received'), t('Round trip: {latency}', { latency: formatLatency(latency) }));
  } catch (error) {
    toasts.error(t('Ping failed'), error instanceof Error ? error.message : String(error));
  }
}

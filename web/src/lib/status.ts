/** Presentation of runtime states, shared by badges and cards. The labels are translated. */
import type { ApiError, SystemInfo } from './api';
import { t } from './i18n.svelte';
import type { ConnectionState } from './ws.svelte';

export type Tone = 'ok' | 'info' | 'warn' | 'danger' | 'neutral';

export interface StatusView {
  label: string;
  tone: Tone;
}

export function connectionView(state: ConnectionState): StatusView {
  switch (state) {
    case 'connected':
      return { label: t('Live'), tone: 'ok' };
    case 'connecting':
      return { label: t('Connecting'), tone: 'warn' };
    case 'reconnecting':
      return { label: t('Reconnecting'), tone: 'warn' };
    case 'disconnected':
      return { label: t('Offline'), tone: 'danger' };
  }
}

export function openttdView(info: SystemInfo | null, error: ApiError | null): StatusView {
  if (error) return { label: t('Unknown'), tone: 'warn' };
  if (!info) return { label: t('Checking…'), tone: 'neutral' };
  return info.openttdAvailable
    ? { label: t('Available'), tone: 'ok' }
    : { label: t('Not found'), tone: 'danger' };
}

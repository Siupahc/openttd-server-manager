/** Presentation of runtime states, shared by badges and cards. */
import type { ApiError, SystemInfo } from './api';
import type { ConnectionState } from './ws.svelte';

export type Tone = 'ok' | 'info' | 'warn' | 'danger' | 'neutral';

export interface StatusView {
  label: string;
  tone: Tone;
}

export function connectionView(state: ConnectionState): StatusView {
  switch (state) {
    case 'connected':
      return { label: 'Live', tone: 'ok' };
    case 'connecting':
      return { label: 'Connecting', tone: 'warn' };
    case 'reconnecting':
      return { label: 'Reconnecting', tone: 'warn' };
    case 'disconnected':
      return { label: 'Offline', tone: 'danger' };
  }
}

export function openttdView(info: SystemInfo | null, error: ApiError | null): StatusView {
  if (error) return { label: 'Unknown', tone: 'warn' };
  if (!info) return { label: 'Checking…', tone: 'neutral' };
  return info.openttdAvailable
    ? { label: 'Available', tone: 'ok' }
    : { label: 'Not found', tone: 'danger' };
}

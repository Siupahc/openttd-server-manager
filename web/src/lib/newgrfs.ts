/** The NewGRF library and the rules of NewGRF files and parameters. */
import { listNewGRFs, type LibraryNewGRF } from './api';
import { t } from './i18n.svelte';
import { LiveResource } from './live.svelte';

export const MAX_NEWGRF_BYTES = 64 * 1024 * 1024;
/** Limits of OpenTTD. */
export const MAX_ACTIVE_NEWGRFS = 255;
const MAX_PARAMS = 128;
const MAX_PARAM_VALUE = 4_294_967_295;

export function libraryResource(): LiveResource<readonly LibraryNewGRF[]> {
  return new LiveResource<readonly LibraryNewGRF[]>({
    fetch: async () => {
      const { items } = await listNewGRFs();
      return (items ?? []).map((item) => ({ ...item, usedBy: item.usedBy ?? [] }));
    },
    // Which servers use a file changes with their configuration.
    events: ['newgrfs.changed', 'server.config_changed', 'server.deleted'],
  });
}

/** Identifies one NewGRF build, whatever the case of its hexadecimal parts. */
export function newGRFKey(grf: { grfid: string; md5: string }): string {
  return `${grf.grfid}-${grf.md5}`.toLowerCase();
}

export function isNewGRFFilename(filename: string): boolean {
  return /\.(grf|tar)$/i.test(filename);
}

export function formatParams(params: readonly number[]): string {
  return params.join(', ');
}

/** Reads integers separated by commas or blanks. The error is in the language of the UI. */
export function parseParams(text: string): { params: number[] } | { error: string } {
  const trimmed = text.trim();
  if (!trimmed) return { params: [] };
  const parts = trimmed.split(/\s*,\s*|\s+/);
  const params: number[] = [];
  for (const part of parts) {
    const value = Number(part);
    if (!/^\d+$/.test(part) || value > MAX_PARAM_VALUE) {
      return { error: t('Use whole numbers from 0 to {max}, separated by commas.', { max: MAX_PARAM_VALUE }) };
    }
    params.push(value);
  }
  return params.length > MAX_PARAMS
    ? { error: t('Use at most {max} parameters.', { max: MAX_PARAMS }) }
    : { params };
}

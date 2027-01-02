/**
 * Live list of one server's savegames: fetched once, then kept current by
 * `server.saves_changed`. Nothing is ever polled.
 */
import { untrack } from 'svelte';
import { listSaves, type SaveFile, type SaveKind } from './api';
import { errorMessage, isUnauthorized } from './errors';
import { utf8Length } from './format';
import { msg, t } from './i18n.svelte';
import { ws } from './ws.svelte';

export const MAX_UPLOAD_BYTES = 64 * 1024 * 1024;
const MAX_NAME_BYTES = 128;

export type SaveExtension = '.sav' | '.scn';

/** The labels are English: show them with `t()`. */
export const SAVE_KINDS: Record<SaveKind, { label: string; plural: string; classes: string }> = {
  manual: { label: msg('Manual'), plural: msg('Manual'), classes: '' },
  autosave: {
    label: msg('Autosave'),
    plural: msg('Autosave'),
    classes: '!tone-special',
  },
  scenario: {
    label: msg('Scenario'),
    plural: msg('Scenarios'),
    classes: '!tone-info',
  },
};

export function extensionOf(file: SaveFile): SaveExtension {
  return file.kind === 'scenario' ? '.scn' : '.sav';
}

/** Splits `name.SAV` into `name` and `.sav`; `null` for other extensions. */
export function splitSaveName(filename: string): { stem: string; extension: SaveExtension } | null {
  const extension = filename.slice(-4).toLowerCase();
  if (extension !== '.sav' && extension !== '.scn') return null;
  return { stem: filename.slice(0, -4), extension };
}

/**
 * Checks a filename without its extension. Mirrors the manager's rules, which
 * remain the authority. `console` adds those of names sent to OpenTTD.
 * The problem is returned in the language of the UI.
 */
export function checkSaveStem(stem: string, options: { console?: boolean } = {}): string | undefined {
  if (!stem) return t('A name is required.');
  if (/[/\\:";]/.test(stem)) return t('The name must not contain / \\ : " or ;');
  if (options.console && /['`$%]/.test(stem)) return t("The name must not contain ' ` $ or %");
  if (/\p{Cc}/u.test(stem)) return t('The name must not contain control characters.');
  if (stem.startsWith('.')) return t('The name must not start with a dot.');
  if (stem.trim() !== stem) return t('The name must not start or end with a space.');
  return utf8Length(stem) + 4 > MAX_NAME_BYTES
    ? t('Use at most {max} bytes.', { max: MAX_NAME_BYTES - 4 })
    : undefined;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function isSaveFile(value: unknown): value is SaveFile {
  return (
    isRecord(value) &&
    typeof value.path === 'string' &&
    typeof value.name === 'string' &&
    (value.kind === 'manual' || value.kind === 'autosave' || value.kind === 'scenario') &&
    typeof value.sizeBytes === 'number' &&
    typeof value.modifiedAt === 'string'
  );
}

export class SavesSession {
  readonly serverId: string;

  #files = $state.raw<readonly SaveFile[] | null>(null);
  #loading = $state(false);
  #error = $state<string | null>(null);
  /** Bumped by every load and push, so that only the latest wins. */
  #generation = 0;

  constructor(serverId: string) {
    this.serverId = serverId;
  }

  /** Newest first, `null` until the first answer. */
  get files(): readonly SaveFile[] | null {
    return this.#files;
  }

  get loading(): boolean {
    return this.#loading;
  }

  get error(): string | null {
    return this.#error;
  }

  /** Loads the list and follows its changes. Returns a cleanup function. */
  start(): () => void {
    return untrack(() => {
      const cleanups = [
        ws.on('server.saves_changed', ({ serverId, data }) => {
          if (serverId !== this.serverId || !isRecord(data) || !Array.isArray(data.saves)) return;
          this.#generation += 1;
          this.#files = data.saves.filter(isSaveFile);
          this.#loading = false;
          this.#error = null;
        }),
        // Changes may have been missed while the connection was down.
        ws.on('snapshot', () => void this.load()),
      ];
      void this.load();
      return () => {
        this.#generation += 1;
        for (const cleanup of cleanups) cleanup();
      };
    });
  }

  async load(): Promise<void> {
    const generation = ++this.#generation;
    this.#loading = true;
    try {
      const { saves } = await listSaves(this.serverId);
      if (generation !== this.#generation) return;
      this.#files = saves ?? [];
      this.#error = null;
    } catch (error) {
      if (generation !== this.#generation || isUnauthorized(error)) return;
      this.#error = errorMessage(error);
    } finally {
      if (generation === this.#generation) this.#loading = false;
    }
  }

  /** To be called after a change: without a live connection nothing is pushed. */
  changed(): void {
    if (!untrack(() => ws.isConnected)) void this.load();
  }
}

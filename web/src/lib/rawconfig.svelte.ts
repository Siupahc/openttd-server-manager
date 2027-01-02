/** State of the hand editor of one configuration file. */
import { untrack } from 'svelte';
import { ApiError, getRawConfig, putRawConfig, type RawConfigFileName } from './api';
import { errorMessage, isUnauthorized } from './errors';
import { utf8Length } from './format';
import { t } from './i18n.svelte';
import { servers } from './servers.svelte';
import { ws } from './ws.svelte';

/** Largest configuration file the manager accepts. */
export const MAX_RAW_BYTES = 512 * 1024;

export interface RawSaveError {
  /** Translated when the failure happened. */
  title: string;
  message: string;
}

/** A `<textarea>` only knows `\n`; comparing needs the same. */
function normalize(content: string): string {
  return content.replace(/\r\n?/g, '\n');
}

function describeFailure(error: unknown): RawSaveError {
  const status = error instanceof ApiError ? error.status : 0;
  const title =
    status === 400
      ? t('The file was rejected by validation')
      : status === 403
        ? t('This change is not allowed')
        : t('The file could not be saved');
  return { title, message: errorMessage(error) };
}

export class RawConfigSession {
  readonly serverId: string;
  readonly file: RawConfigFileName;

  #base = $state.raw<string | null>(null);
  #draft = $state.raw<string | null>(null);
  /** A newer content held back so that it does not clobber the edits. */
  #incoming = $state.raw<string | null>(null);
  #loading = $state(false);
  #loadError = $state<string | null>(null);
  #saving = $state(false);
  #saveError = $state.raw<RawSaveError | null>(null);

  readonly #text = $derived(this.#draft ?? this.#base ?? '');
  readonly #dirty = $derived(this.#draft !== null && this.#draft !== this.#base);
  readonly #bytes = $derived(utf8Length(this.#text));
  readonly #lines = $derived(this.#text === '' ? 0 : this.#text.replace(/\n$/, '').split('\n').length);

  #generation = 0;
  #recheck = false;

  constructor(serverId: string, file: RawConfigFileName) {
    this.serverId = serverId;
    this.file = file;
  }

  get loaded(): boolean {
    return this.#base !== null;
  }

  get text(): string {
    return this.#text;
  }

  get dirty(): boolean {
    return this.#dirty;
  }

  get bytes(): number {
    return this.#bytes;
  }

  get lines(): number {
    return this.#lines;
  }

  get outdated(): boolean {
    return this.#incoming !== null;
  }

  get loading(): boolean {
    return this.#loading;
  }

  get loadError(): string | null {
    return this.#loadError;
  }

  get saving(): boolean {
    return this.#saving;
  }

  get saveError(): RawSaveError | null {
    return this.#saveError;
  }

  /** Follows configuration changes. Returns a function that stops doing so. */
  start(): () => void {
    return untrack(() => {
      const cleanups = [
        ws.on('server.config_changed', ({ serverId }) => {
          if (serverId === this.serverId) void this.refresh();
        }),
        ws.on('snapshot', () => void this.refresh()),
      ];
      void this.refresh();
      return () => {
        this.#generation += 1;
        for (const cleanup of cleanups) cleanup();
      };
    });
  }

  async refresh(): Promise<void> {
    if (untrack(() => this.#saving)) {
      this.#recheck = true;
      return;
    }
    const generation = ++this.#generation;
    this.#loading = true;
    try {
      const content = normalize((await getRawConfig(this.serverId, this.file)).content);
      if (generation !== this.#generation) return;
      this.#loadError = null;
      untrack(() => {
        if (!this.#dirty || content === this.#draft) this.#adopt(content);
        else this.#incoming = content === this.#base ? null : content;
      });
    } catch (error) {
      if (generation !== this.#generation || isUnauthorized(error)) return;
      this.#loadError = errorMessage(error);
    } finally {
      if (generation === this.#generation) this.#loading = false;
    }
  }

  async reload(): Promise<void> {
    this.discard();
    await this.refresh();
  }

  edit(text: string): void {
    this.#draft = text;
  }

  discard(): void {
    untrack(() => {
      this.#draft = null;
      this.#saveError = null;
      if (this.#incoming !== null) this.#adopt(this.#incoming);
    });
  }

  /** Writes the edits. Resolves with `false` on failure, see {@link saveError}. */
  async save(): Promise<boolean> {
    const content = this.#draft;
    if (this.#saving || content === null || !this.#dirty || this.#bytes > MAX_RAW_BYTES) {
      return false;
    }
    this.#saving = true;
    this.#saveError = null;
    this.#generation += 1;
    this.#loading = false;
    const since = servers.mark();
    try {
      servers.upsert(await putRawConfig(this.serverId, this.file, content), since);
      this.#adopt(content);
      // The manager may have reformatted the file while writing it.
      this.#recheck = true;
      return true;
    } catch (error) {
      if (!isUnauthorized(error)) this.#saveError = describeFailure(error);
      return false;
    } finally {
      this.#saving = false;
      if (this.#recheck) {
        this.#recheck = false;
        void this.refresh();
      }
    }
  }

  #adopt(content: string): void {
    this.#base = content;
    this.#draft = null;
    this.#incoming = null;
  }
}

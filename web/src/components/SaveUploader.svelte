<script lang="ts">
  import CloudUpload from '@lucide/svelte/icons/cloud-upload';
  import { ApiError, uploadSave } from '../lib/api';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { formatBytes } from '../lib/format';
  import { t } from '../lib/i18n.svelte';
  import { checkSaveStem, MAX_UPLOAD_BYTES, splitSaveName } from '../lib/saves.svelte';
  import { toasts } from '../lib/toasts.svelte';
  import Alert from './Alert.svelte';
  import Card from './Card.svelte';

  interface Props {
    serverId: string;
    onuploaded: () => void;
  }

  let { serverId, onuploaded }: Props = $props();

  const id = $props.id();

  interface Failure {
    message: string;
    /** The file to send again, replacing the existing one. */
    conflict?: File;
  }

  let overwrite = $state(false);
  let dragging = $state(false);
  let upload = $state.raw<{ name: string; controller: AbortController } | null>(null);
  let percent = $state(0);
  let failure = $state.raw<Failure | null>(null);

  function reject(file: File): string | undefined {
    const parts = splitSaveName(file.name);
    if (!parts) return t('“{name}” is not a .sav savegame or .scn scenario.', { name: file.name });
    if (file.size > MAX_UPLOAD_BYTES) {
      return t('“{name}” is {size}; the limit is {limit}.', {
        name: file.name,
        size: formatBytes(file.size),
        limit: formatBytes(MAX_UPLOAD_BYTES),
      });
    }
    const problem = checkSaveStem(parts.stem);
    return problem ? t('“{name}” cannot be used: {problem}', { name: file.name, problem }) : undefined;
  }

  async function send(file: File, replace: boolean): Promise<void> {
    if (upload) return;
    const problem = reject(file);
    if (problem) {
      failure = { message: problem };
      return;
    }
    const controller = new AbortController();
    upload = { name: file.name, controller };
    percent = 0;
    failure = null;
    try {
      const saved = await uploadSave(serverId, file, {
        overwrite: replace,
        signal: controller.signal,
        onProgress: (value) => (percent = value),
      });
      toasts.success(t('Upload complete'), saved.path);
      onuploaded();
    } catch (error) {
      if (controller.signal.aborted) toasts.info(t('Upload cancelled'), file.name);
      else if (!isUnauthorized(error)) {
        const status = error instanceof ApiError ? error.status : 0;
        failure = {
          message: status === 413 ? t('“{name}” is too large.', { name: file.name }) : errorMessage(error),
          conflict: status === 409 && !replace ? file : undefined,
        };
      }
    } finally {
      upload = null;
    }
  }

  function receive(files: FileList | null | undefined): void {
    if (!files || files.length === 0 || upload) return;
    if (files.length > 1) {
      failure = { message: t('Upload one file at a time.') };
      return;
    }
    void send(files[0], overwrite);
  }

  function pick(event: Event & { currentTarget: HTMLInputElement }): void {
    receive(event.currentTarget.files);
    // Selecting the same file again must fire another change.
    event.currentTarget.value = '';
  }

  function carriesFiles(event: DragEvent): boolean {
    return event.dataTransfer?.types.includes('Files') ?? false;
  }

  function dragOver(event: DragEvent): void {
    if (!carriesFiles(event)) return;
    event.preventDefault();
    dragging = !upload;
  }

  function dragLeave(event: DragEvent & { currentTarget: HTMLElement }): void {
    const { relatedTarget } = event;
    if (relatedTarget instanceof Node && event.currentTarget.contains(relatedTarget)) return;
    dragging = false;
  }

  function drop(event: DragEvent): void {
    if (!carriesFiles(event)) return;
    event.preventDefault();
    dragging = false;
    receive(event.dataTransfer?.files);
  }
</script>

<Card
  title={t('Upload')}
  description={t('Savegames (.sav) and scenarios (.scn), up to {size}', { size: formatBytes(MAX_UPLOAD_BYTES) })}
>
  <div class="space-y-3 p-4 sm:p-5">
    {#if upload}
      <div class="space-y-2 rounded-lg border border-line-strong bg-canvas p-3">
        <div class="flex items-baseline justify-between gap-3 text-sm">
          <span class="min-w-0 truncate font-mono text-fg" title={upload.name}>{upload.name}</span>
          <span class="shrink-0 font-mono text-muted tabular-nums">{percent}%</span>
        </div>
        <div
          role="progressbar"
          aria-label={t('Uploading {name}', { name: upload.name })}
          aria-valuemin="0"
          aria-valuemax="100"
          aria-valuenow={percent}
          class="h-2 overflow-hidden rounded-pill bg-raised"
        >
          <div class="h-full rounded-pill bg-accent" style="width: {percent}%"></div>
        </div>
        <div class="flex items-center justify-between gap-3">
          <p class="text-xs text-subtle" role="status">
            {percent < 100 ? t('Uploading…') : t('Checking the file…')}
          </p>
          <button type="button" class="btn btn-secondary !px-2.5 !py-1 text-xs" onclick={() => upload?.controller.abort()}>
            {t('Cancel')}
          </button>
        </div>
      </div>
    {:else}
      <label
        class="flex cursor-pointer flex-col items-center gap-1 rounded-lg border border-dashed px-4 py-6 text-center transition-colors has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-accent-hi {dragging
          ? 'border-accent-hi bg-accent/10'
          : 'border-line-strong bg-canvas hover:border-line-hover'}"
        ondragenter={dragOver}
        ondragover={dragOver}
        ondragleave={dragLeave}
        ondrop={drop}
      >
        <CloudUpload class="size-6 {dragging ? 'text-accent-fg' : 'text-subtle'}" />
        <span class="text-sm font-medium text-fg">
          {dragging ? t('Drop to upload') : t('Drop a file here, or click to browse')}
        </span>
        <span class="text-xs text-subtle">{t('.sav or .scn')}</span>
        <input type="file" class="sr-only" accept=".sav,.scn" onchange={pick} />
      </label>
    {/if}

    <label for="{id}-overwrite" class="flex cursor-pointer items-center gap-2 text-sm text-fg-soft">
      <input id="{id}-overwrite" type="checkbox" class="checkbox" disabled={upload !== null} bind:checked={overwrite} />
      {t('Overwrite existing file')}
    </label>

    {#if failure}
      {@const conflict = failure.conflict}
      <Alert title={t('Upload rejected')}>
        <p>{failure.message}</p>
        {#if conflict}
          <button type="button" class="btn btn-secondary mt-2" onclick={() => send(conflict, true)}>
            {t('Overwrite and retry')}
          </button>
        {/if}
      </Alert>
    {/if}
  </div>
</Card>

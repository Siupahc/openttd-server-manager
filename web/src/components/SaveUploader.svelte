<script lang="ts">
  import CloudUpload from '@lucide/svelte/icons/cloud-upload';
  import { ApiError, uploadSave } from '../lib/api';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { formatBytes } from '../lib/format';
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
    if (!parts) return `“${file.name}” is not a .sav savegame or .scn scenario.`;
    if (file.size > MAX_UPLOAD_BYTES) {
      return `“${file.name}” is ${formatBytes(file.size)}; the limit is ${formatBytes(MAX_UPLOAD_BYTES)}.`;
    }
    const problem = checkSaveStem(parts.stem);
    return problem ? `“${file.name}” cannot be used: ${problem}` : undefined;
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
      toasts.success('Upload complete', saved.path);
      onuploaded();
    } catch (error) {
      if (controller.signal.aborted) toasts.info('Upload cancelled', file.name);
      else if (!isUnauthorized(error)) {
        const status = error instanceof ApiError ? error.status : 0;
        failure = {
          message: status === 413 ? `“${file.name}” is too large.` : errorMessage(error),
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
      failure = { message: 'Upload one file at a time.' };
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

<Card title="Upload" description="Savegames (.sav) and scenarios (.scn), up to {formatBytes(MAX_UPLOAD_BYTES)}">
  <div class="space-y-3 p-4 sm:p-5">
    {#if upload}
      <div class="space-y-2 rounded-lg border border-zinc-700 bg-zinc-950 p-3">
        <div class="flex items-baseline justify-between gap-3 text-sm">
          <span class="min-w-0 truncate font-mono text-zinc-200" title={upload.name}>{upload.name}</span>
          <span class="shrink-0 font-mono text-zinc-400 tabular-nums">{percent}%</span>
        </div>
        <div
          role="progressbar"
          aria-label="Uploading {upload.name}"
          aria-valuemin="0"
          aria-valuemax="100"
          aria-valuenow={percent}
          class="h-2 overflow-hidden rounded-full bg-zinc-800"
        >
          <div class="h-full rounded-full bg-emerald-500" style="width: {percent}%"></div>
        </div>
        <div class="flex items-center justify-between gap-3">
          <p class="text-xs text-zinc-500" role="status">
            {percent < 100 ? 'Uploading…' : 'Checking the file…'}
          </p>
          <button type="button" class="btn btn-secondary !px-2.5 !py-1 text-xs" onclick={() => upload?.controller.abort()}>
            Cancel
          </button>
        </div>
      </div>
    {:else}
      <label
        class="flex cursor-pointer flex-col items-center gap-1 rounded-lg border border-dashed px-4 py-6 text-center transition-colors has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-emerald-400 {dragging
          ? 'border-emerald-400 bg-emerald-500/10'
          : 'border-zinc-700 bg-zinc-950 hover:border-zinc-500'}"
        ondragenter={dragOver}
        ondragover={dragOver}
        ondragleave={dragLeave}
        ondrop={drop}
      >
        <CloudUpload class="size-6 {dragging ? 'text-emerald-300' : 'text-zinc-500'}" />
        <span class="text-sm font-medium text-zinc-200">
          {dragging ? 'Drop to upload' : 'Drop a file here, or click to browse'}
        </span>
        <span class="text-xs text-zinc-500">.sav or .scn</span>
        <input type="file" class="sr-only" accept=".sav,.scn" onchange={pick} />
      </label>
    {/if}

    <label for="{id}-overwrite" class="flex cursor-pointer items-center gap-2 text-sm text-zinc-300">
      <input id="{id}-overwrite" type="checkbox" class="checkbox" disabled={upload !== null} bind:checked={overwrite} />
      Overwrite existing file
    </label>

    {#if failure}
      {@const conflict = failure.conflict}
      <Alert title="Upload rejected">
        <p>{failure.message}</p>
        {#if conflict}
          <button type="button" class="btn btn-secondary mt-2" onclick={() => send(conflict, true)}>
            Overwrite and retry
          </button>
        {/if}
      </Alert>
    {/if}
  </div>
</Card>

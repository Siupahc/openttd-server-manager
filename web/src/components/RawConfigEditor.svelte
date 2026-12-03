<script lang="ts">
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import Save from '@lucide/svelte/icons/save';
  import { onMount, untrack } from 'svelte';
  import type { RawConfigFileName, ServerView } from '../lib/api';
  import { formatBytes } from '../lib/format';
  import { MAX_RAW_BYTES, RawConfigSession } from '../lib/rawconfig.svelte';
  import { isActive } from '../lib/server-meta';
  import { toasts } from '../lib/toasts.svelte';
  import Alert from './Alert.svelte';
  import Card from './Card.svelte';
  import OutdatedNotice from './OutdatedNotice.svelte';
  import PillGroup from './PillGroup.svelte';

  interface Props {
    /** The parent recreates this component when the server id changes. */
    server: ServerView;
    /** Reports whether there are unsaved edits. */
    ondirty: (dirty: boolean) => void;
  }

  let { server, ondirty }: Props = $props();

  const id = $props.id();

  const sessions: Record<RawConfigFileName, RawConfigSession> = untrack(() => ({
    'openttd.cfg': new RawConfigSession(server.id, 'openttd.cfg'),
    'private.cfg': new RawConfigSession(server.id, 'private.cfg'),
  }));
  const files: readonly RawConfigFileName[] = ['openttd.cfg', 'private.cfg'];

  let file = $state<RawConfigFileName>('openttd.cfg');
  let confirmingReload = $state(false);

  const session = $derived(sessions[file]);
  const tooLarge = $derived(session.bytes > MAX_RAW_BYTES);
  const pills = $derived(
    files.map((name) => ({
      value: name,
      label: name,
      marker: sessions[name].dirty
        ? 'unsaved edits'
        : server.runtime.pendingRestart.includes(`raw:${name}`)
          ? 'pending restart'
          : undefined,
    })),
  );

  onMount(() => {
    const cleanups = files.map((name) => sessions[name].start());
    return () => {
      for (const cleanup of cleanups) cleanup();
    };
  });

  $effect(() => ondirty(files.some((name) => sessions[name].dirty)));

  function select(next: RawConfigFileName): void {
    file = next;
    confirmingReload = false;
  }

  /** Reloading over edits takes a second click. */
  function reload(): void {
    if (session.dirty && !confirmingReload) {
      confirmingReload = true;
      return;
    }
    confirmingReload = false;
    void session.reload();
  }

  async function save(): Promise<void> {
    const target = session;
    confirmingReload = false;
    if (await target.save()) {
      toasts.success(
        `${target.file} saved`,
        isActive(server.runtime.state) ? 'Restart the server to apply it.' : undefined,
      );
    }
  }

  function shortcut(event: KeyboardEvent): void {
    if (event.key.toLowerCase() !== 's' || !(event.ctrlKey || event.metaKey)) return;
    event.preventDefault();
    void save();
  }
</script>

<div class="space-y-4">
  <div class="space-y-2">
    <PillGroup label="Configuration file" options={pills} value={file} onselect={select} mono />
    <p class="text-xs text-zinc-500">
      Passwords live in <code class="font-mono">secrets.cfg</code>, which is managed exclusively through
      the guided settings. Keys owned by the manager, such as ports and admin security, cannot be changed
      here.
    </p>
  </div>

  {#if isActive(server.runtime.state)}
    <Alert tone="warn">The server is active: edits made here only take effect after a restart.</Alert>
  {/if}

  {#if session.outdated}
    <OutdatedNotice title="{file} was updated elsewhere" onreload={() => session.reload()} />
  {/if}

  {#if session.loadError}
    <Alert title="Could not load {file}">
      {session.loadError}
      <button type="button" class="ml-2 underline underline-offset-2" onclick={() => session.refresh()}>
        Retry
      </button>
    </Alert>
  {/if}

  {#if session.saveError}
    <Alert title={session.saveError.title}>
      <p class="max-h-40 overflow-y-auto font-mono text-xs whitespace-pre-wrap">{session.saveError.message}</p>
    </Alert>
  {/if}

  <Card title={file} description="Raw INI, saved exactly as a whole file">
    {#snippet actions()}
      <button type="button" class="btn btn-secondary" disabled={session.loading || session.saving} onclick={reload}>
        <RefreshCw class="size-4 {session.loading ? 'animate-spin' : ''}" />
        {confirmingReload && session.dirty ? 'Discard edits and reload?' : 'Reload'}
      </button>
      <button
        type="button"
        class="btn btn-secondary"
        disabled={!session.dirty || session.saving}
        onclick={() => {
          confirmingReload = false;
          session.discard();
        }}
      >
        Discard
      </button>
      <button type="button" class="btn btn-primary" disabled={!session.dirty || session.saving || tooLarge} onclick={save}>
        {#if session.saving}
          <LoaderCircle class="size-4 animate-spin" />
          Saving…
        {:else}
          <Save class="size-4" />
          Save file
        {/if}
      </button>
    {/snippet}

    {#if session.loaded}
      <label for="{id}-content" class="sr-only">Content of {file}</label>
      {#key file}
        <textarea
          id="{id}-content"
          class="block h-[32rem] max-h-[70vh] min-h-64 w-full resize-y bg-zinc-950 px-4 py-3 font-mono text-xs leading-5 whitespace-pre text-zinc-200 focus-visible:-outline-offset-2 disabled:opacity-60"
          spellcheck="false"
          autocomplete="off"
          autocapitalize="off"
          wrap="off"
          aria-invalid={tooLarge}
          aria-describedby="{id}-size"
          disabled={session.saving}
          value={session.text}
          oninput={(event) => session.edit(event.currentTarget.value)}
          onkeydown={shortcut}
        ></textarea>
      {/key}
    {:else}
      <p class="flex items-center justify-center gap-2 py-16 text-sm text-zinc-500" role="status">
        {#if session.loading}
          <LoaderCircle class="size-4 animate-spin motion-reduce:animate-none" />
          Loading {file}…
        {:else}
          Not loaded.
        {/if}
      </p>
    {/if}

    <div
      id="{id}-size"
      class="flex flex-wrap items-center justify-between gap-2 border-t border-zinc-800 px-4 py-2 font-mono text-xs text-zinc-500 sm:px-5"
    >
      <span class="tabular-nums">{session.lines} lines</span>
      <span class="tabular-nums {tooLarge ? 'text-rose-300' : ''}">
        {formatBytes(session.bytes)} / {formatBytes(MAX_RAW_BYTES)}{tooLarge ? ' — too large' : ''}
      </span>
      <span role="status" class={session.dirty ? 'text-emerald-300' : ''}>
        {session.dirty ? 'Unsaved edits' : 'No changes'}
      </span>
    </div>
  </Card>
</div>

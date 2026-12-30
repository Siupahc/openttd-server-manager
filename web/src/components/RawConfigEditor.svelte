<script lang="ts">
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import Save from '@lucide/svelte/icons/save';
  import { onMount, untrack } from 'svelte';
  import type { RawConfigFileName, ServerView } from '../lib/api';
  import { formatBytes } from '../lib/format';
  import { rich, t, tn } from '../lib/i18n.svelte';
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
        ? t('unsaved edits')
        : server.runtime.pendingRestart.includes(`raw:${name}`)
          ? t('pending restart')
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
        t('{file} saved', { file: target.file }),
        isActive(server.runtime.state) ? t('Restart the server to apply it.') : undefined,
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
    <PillGroup label={t('Configuration file')} options={pills} value={file} onselect={select} mono />
    <p class="text-xs text-subtle">
      {#each rich(t('Passwords live in {file}, which is managed exclusively through the guided settings. Keys owned by the manager, such as ports and admin security, cannot be changed here.')) as part, index (index)}
        {#if part.slot === 'file'}<code class="font-mono">secrets.cfg</code>{:else}{part.text}{/if}
      {/each}
    </p>
  </div>

  {#if isActive(server.runtime.state)}
    <Alert tone="warn">{t('The server is active: edits made here only take effect after a restart.')}</Alert>
  {/if}

  {#if session.outdated}
    <OutdatedNotice title={t('{file} was updated elsewhere', { file })} onreload={() => session.reload()} />
  {/if}

  {#if session.loadError}
    <Alert title={t('Could not load {file}', { file })}>
      {session.loadError}
      <button type="button" class="ml-2 underline underline-offset-2" onclick={() => session.refresh()}>
        {t('Retry')}
      </button>
    </Alert>
  {/if}

  {#if session.saveError}
    <Alert title={session.saveError.title}>
      <p class="max-h-40 overflow-y-auto font-mono text-xs whitespace-pre-wrap">{session.saveError.message}</p>
    </Alert>
  {/if}

  <Card title={file} description={t('Raw INI, saved exactly as a whole file')}>
    {#snippet actions()}
      <button type="button" class="btn btn-secondary" disabled={session.loading || session.saving} onclick={reload}>
        <RefreshCw class="size-4 {session.loading ? 'animate-spin' : ''}" />
        {confirmingReload && session.dirty ? t('Discard edits and reload?') : t('Reload')}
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
        {t('Discard')}
      </button>
      <button type="button" class="btn btn-primary" disabled={!session.dirty || session.saving || tooLarge} onclick={save}>
        {#if session.saving}
          <LoaderCircle class="size-4 animate-spin" />
          {t('Saving…')}
        {:else}
          <Save class="size-4" />
          {t('Save file')}
        {/if}
      </button>
    {/snippet}

    {#if session.loaded}
      <label for="{id}-content" class="sr-only">{t('Content of {file}', { file })}</label>
      {#key file}
        <textarea
          id="{id}-content"
          class="block h-[32rem] max-h-[70vh] min-h-64 w-full resize-y bg-canvas px-4 py-3 font-mono text-xs leading-5 whitespace-pre text-fg focus-visible:-outline-offset-2 disabled:opacity-60"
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
      <p class="flex items-center justify-center gap-2 py-16 text-sm text-subtle" role="status">
        {#if session.loading}
          <LoaderCircle class="size-4 animate-spin motion-reduce:animate-none" />
          {t('Loading {file}…', { file })}
        {:else}
          {t('Not loaded.')}
        {/if}
      </p>
    {/if}

    <div
      id="{id}-size"
      class="flex flex-wrap items-center justify-between gap-2 border-t border-line px-4 py-2 font-mono text-xs text-subtle sm:px-5"
    >
      <span class="tabular-nums">{tn('{count} line', '{count} lines', session.lines)}</span>
      <span class="tabular-nums {tooLarge ? 'text-danger-fg' : ''}">
        {tooLarge
          ? t('{used} / {limit} — too large', { used: formatBytes(session.bytes), limit: formatBytes(MAX_RAW_BYTES) })
          : `${formatBytes(session.bytes)} / ${formatBytes(MAX_RAW_BYTES)}`}
      </span>
      <span role="status" class={session.dirty ? 'text-accent-fg' : ''}>
        {session.dirty ? t('Unsaved edits') : t('No changes')}
      </span>
    </div>
  </Card>
</div>

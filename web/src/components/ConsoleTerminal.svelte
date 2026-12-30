<script lang="ts">
  import ArrowDown from '@lucide/svelte/icons/arrow-down';
  import Eraser from '@lucide/svelte/icons/eraser';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import Search from '@lucide/svelte/icons/search';
  import SendHorizontal from '@lucide/svelte/icons/send-horizontal';
  import { onMount, tick, untrack } from 'svelte';
  import type { ServerView } from '../lib/api';
  import { ConsoleSession } from '../lib/console.svelte';
  import { formatDateTime, formatTime } from '../lib/format';
  import { rich, t } from '../lib/i18n.svelte';
  import { ws } from '../lib/ws.svelte';
  import Card from './Card.svelte';

  /** The parent recreates this component when the server id changes. */
  let { server }: { server: ServerView } = $props();

  const QUICK_COMMANDS = ['status', 'clients', 'server_info', 'pause', 'unpause'] as const;
  /** Distance from the bottom, in pixels, still considered "at the bottom". */
  const PIN_THRESHOLD = 32;

  /** OpenTTD prints routine startup debug output to stderr; do not style it as errors. */
  const DEBUG_STDERR = /^(?:\[[^\]]*\] )?dbg: \[/;

  const LINE_CLASSES: Record<string, string> = {
    command: 'font-semibold text-accent-fg',
    rcon: 'text-info-fg',
    console: 'text-fg',
    stdout: 'text-fg-soft',
    stderr: 'bg-danger/10 text-danger-fg',
    system: 'text-warn-fg/70 italic',
  };

  function lineClass(source: string, line: string): string {
    if (source === 'stderr' && DEBUG_STDERR.test(line)) return 'text-muted';
    return LINE_CLASSES[source] ?? 'text-fg-soft';
  }

  const session = untrack(() => new ConsoleSession(server.id));

  let filter = $state('');
  let command = $state('');
  let pinned = $state(true);
  let scroller = $state<HTMLDivElement>();
  let input = $state<HTMLInputElement>();

  const needle = $derived(filter.trim().toLowerCase());
  const visible = $derived(
    needle
      ? session.entries.filter((entry) => entry.line.toLowerCase().includes(needle))
      : session.entries,
  );

  const blocker = $derived.by((): string | null => {
    if (!ws.isConnected) return t('Waiting for the connection to the manager…');
    switch (server.runtime.state) {
      case 'stopped':
      case 'crashed':
        return t('The server is not running. Start it to send commands.');
      case 'starting':
        return t('The server is starting…');
      case 'stopping':
        return t('The server is stopping…');
      case 'running':
        return server.runtime.adminConnected ? null : t('Waiting for the Admin Port connection…');
    }
  });
  const canSend = $derived(blocker === null);
  const busy = $derived(session.pendingCommand !== null);

  onMount(() => session.start());

  $effect(() => {
    if (!ws.isConnected) session.connectionLost();
  });

  $effect(() => {
    void visible;
    if (pinned && scroller) scroller.scrollTop = scroller.scrollHeight;
  });

  /** Keeps the view pinned when the terminal itself is resized. */
  function stickOnResize(node: HTMLElement): () => void {
    const observer = new ResizeObserver(() => {
      if (pinned) node.scrollTop = node.scrollHeight;
    });
    observer.observe(node);
    return () => observer.disconnect();
  }

  function trackScroll(): void {
    if (!scroller) return;
    const distance = scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight;
    pinned = distance < PIN_THRESHOLD;
  }

  function scrollToBottom(): void {
    pinned = true;
    if (scroller) scroller.scrollTop = scroller.scrollHeight;
  }

  function submit(event: SubmitEvent): void {
    event.preventDefault();
    if (!canSend || !session.send(command)) return;
    command = '';
    scrollToBottom();
  }

  function runQuick(quick: string): void {
    if (session.send(quick)) scrollToBottom();
    input?.focus();
  }

  async function recall(event: KeyboardEvent): Promise<void> {
    if (event.key !== 'ArrowUp' && event.key !== 'ArrowDown') return;
    if (event.isComposing || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
    event.preventDefault();
    const recalled =
      event.key === 'ArrowUp' ? session.previousCommand(command) : session.nextCommand();
    if (recalled === null) return;
    command = recalled;
    await tick();
    input?.setSelectionRange(recalled.length, recalled.length);
  }
</script>

<Card title={t('Console')} description={t('Live output and remote commands')}>
  {#snippet actions()}
    <label class="relative">
      <span class="sr-only">{t('Filter console lines')}</span>
      <Search class="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-subtle" />
      <input
        type="search"
        class="input !w-40 !py-1 !pl-8 text-xs sm:!w-52"
        placeholder={t('Filter lines…')}
        bind:value={filter}
      />
    </label>
    <button
      type="button"
      class="btn btn-secondary !px-2.5 !py-1 text-xs"
      title={t('Clear this view; the server history is kept')}
      disabled={session.entries.length === 0}
      onclick={() => {
        session.clear();
        pinned = true;
      }}
    >
      <Eraser class="size-3.5" />
      {t('Clear')}
    </button>
  {/snippet}

  {#if session.historyStatus === 'error'}
    <div
      class="flex flex-wrap items-center justify-between gap-2 border-b border-warn/20 bg-warn/10 px-4 py-2 text-xs text-warn-fg"
      role="alert"
    >
      <span>{t('Could not load the history: {error}', { error: session.historyError ?? '' })}</span>
      <button type="button" class="underline underline-offset-2" onclick={() => session.loadHistory()}>
        {t('Retry')}
      </button>
    </div>
  {/if}

  <div class="relative bg-canvas">
    <!-- svelte-ignore a11y_no_noninteractive_tabindex (keyboard users need to scroll the log) -->
    <div
      bind:this={scroller}
      {@attach stickOnResize}
      onscroll={trackScroll}
      class="log-view overflow-y-auto py-2 font-mono text-xs leading-5"
      role="log"
      aria-label={t('Console output of {name}', { name: server.name })}
      aria-live="off"
      tabindex="0"
    >
      {#each visible as entry (entry.id)}
        <div class="flex gap-3 px-3 hover:bg-surface sm:px-4">
          <time
            class="shrink-0 text-subtle select-none"
            datetime={entry.timestamp}
            title={formatDateTime(entry.timestamp)}
          >
            {formatTime(entry.timestamp)}
          </time>
          <span
            class="min-w-0 flex-1 break-words whitespace-pre-wrap {lineClass(entry.source, entry.line)}"
            title={entry.source}>{entry.source === 'command' ? '> ' : ''}{entry.line}</span
          >
        </div>
      {:else}
        <p class="px-4 py-10 text-center font-sans text-sm text-subtle">
          {#if needle}
            {t('No line matches the filter.')}
          {:else if session.historyStatus === 'loading'}
            {t('Loading history…')}
          {:else}
            {t('No output yet.')}
          {/if}
        </p>
      {/each}
    </div>

    {#if !pinned}
      <button
        type="button"
        class="btn btn-secondary absolute bottom-3 left-1/2 -translate-x-1/2 !rounded-pill !bg-raised text-xs shadow-lg shadow-black/50"
        onclick={scrollToBottom}
      >
        <ArrowDown class="size-3.5" />
        {t('Scroll to bottom')}
      </button>
    {/if}
  </div>

  <div class="space-y-2 border-t border-line p-3 sm:px-4">
    {#if canSend}
      <div class="flex flex-wrap items-center gap-1.5">
        <span class="mr-1 text-xs text-subtle">{t('Quick commands')}</span>
        {#each QUICK_COMMANDS as quick (quick)}
          <button
            type="button"
            class="badge font-mono hover:border-accent/50 hover:text-accent-fg disabled:opacity-50"
            disabled={busy}
            onclick={() => runQuick(quick)}
          >
            {quick}
          </button>
        {/each}
      </div>
    {/if}

    <form class="flex items-center gap-2" onsubmit={submit}>
      <label class="relative min-w-0 flex-1">
        <span class="sr-only">{t('Console command')}</span>
        <span class="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 font-mono text-sm text-accent-fg">
          &gt;
        </span>
        <input
          bind:this={input}
          type="text"
          class="input !pl-7 font-mono"
          placeholder={blocker ?? t('Type a console command…')}
          autocomplete="off"
          autocapitalize="off"
          spellcheck="false"
          disabled={!canSend}
          bind:value={command}
          onkeydown={recall}
          oninput={() => session.resetCursor()}
        />
      </label>
      <button type="submit" class="btn btn-primary !py-2" disabled={!canSend || busy || !command.trim()}>
        {#if busy}
          <LoaderCircle class="size-4 animate-spin" />
        {:else}
          <SendHorizontal class="size-4" />
        {/if}
        <span class="sr-only sm:not-sr-only">{t('Send')}</span>
      </button>
    </form>

    {#if session.commandError}
      <p class="flex items-start justify-between gap-3 text-xs text-danger-fg" role="alert">
        <span class="min-w-0 break-words">{session.commandError}</span>
        <button type="button" class="shrink-0 text-subtle hover:text-fg" onclick={() => session.dismissError()}>
          {t('Dismiss')}
        </button>
      </p>
    {:else}
      <p class="text-xs text-subtle" role="status">
        {#if session.pendingCommand}
          {#each rich(t('Running {command}…')) as part, index (index)}
            {#if part.slot === 'command'}<code class="font-mono text-fg-soft">{session.pendingCommand}</code>{:else}{part.text}{/if}
          {/each}
        {:else}
          {blocker ?? t('Use ↑ and ↓ to browse previous commands.')}
        {/if}
      </p>
    {/if}
  </div>
</Card>

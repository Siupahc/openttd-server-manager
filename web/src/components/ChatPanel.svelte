<script lang="ts">
  import ArrowDown from '@lucide/svelte/icons/arrow-down';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import MessagesSquare from '@lucide/svelte/icons/messages-square';
  import SendHorizontal from '@lucide/svelte/icons/send-horizontal';
  import type { ChatMessage, SendChatRequest, ServerView } from '../lib/api';
  import { MAX_CHAT_BYTES, type ChatSession } from '../lib/chat.svelte';
  import { affiliation, companyName, companyNumber, JOINING_ID, SPECTATOR_ID } from '../lib/companies';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { formatDateTime, formatTime, utf8Length } from '../lib/format';
  import { gameBlocker } from '../lib/server-meta';
  import { ws } from '../lib/ws.svelte';
  import Card from './Card.svelte';
  import CompanySwatch from './CompanySwatch.svelte';

  interface Props {
    server: ServerView;
    /** Owned by the page, which also counts unread messages while this is hidden. */
    session: ChatSession;
  }

  let { server, session }: Props = $props();

  type Scope = NonNullable<SendChatRequest['scope']>;

  /** Distance from the bottom, in pixels, still considered "at the bottom". */
  const PIN_THRESHOLD = 48;

  const id = $props.id();

  let scope = $state<Scope>('broadcast');
  let companyTarget = $state<number | null>(null);
  /** The name is kept so that a reused client id never receives a whisper. */
  let playerTarget = $state.raw<{ clientId: number; name: string } | null>(null);
  let draft = $state('');
  let busy = $state(false);
  let failure = $state<string | null>(null);
  let pinned = $state(true);
  let scroller = $state<HTMLDivElement>();
  let input = $state<HTMLInputElement>();

  const messages = $derived(session.messages ?? []);
  const players = $derived(server.runtime.players);
  const companies = $derived(server.runtime.companies);
  const blocker = $derived(
    ws.isConnected ? gameBlocker(server) : 'Waiting for the connection to the manager…',
  );

  const company = $derived(companies.find((candidate) => candidate.id === companyTarget));
  const targetOnline = $derived(
    playerTarget !== null && isOnline(playerTarget.clientId, playerTarget.name),
  );
  const targetProblem = $derived.by((): string | null => {
    if (scope === 'company') {
      if (!company) return 'Choose a company.';
      return company.playerCount === 0 ? 'Nobody is in this company, so nobody will read it.' : null;
    }
    if (scope === 'client') {
      if (!playerTarget) return 'Choose a player.';
      return targetOnline ? null : `${playerTarget.name} is no longer connected.`;
    }
    return null;
  });
  const targetReady = $derived(
    scope === 'broadcast' || (scope === 'company' ? company !== undefined : targetOnline),
  );

  const bytes = $derived(utf8Length(draft.trim()));
  const tooLong = $derived(bytes > MAX_CHAT_BYTES);
  const canSend = $derived(
    blocker === null && !busy && targetReady && draft.trim() !== '' && !tooLong,
  );

  function isOnline(clientId: number, name: string): boolean {
    return players.some((player) => player.clientId === clientId && player.name === name);
  }

  $effect(() => {
    void messages;
    if (pinned && scroller) scroller.scrollTop = scroller.scrollHeight;
  });

  /** Also restores the position when the tab is shown again. */
  function stickOnResize(node: HTMLElement): () => void {
    const observer = new ResizeObserver(() => {
      if (pinned) node.scrollTop = node.scrollHeight;
    });
    observer.observe(node);
    return () => observer.disconnect();
  }

  function trackScroll(): void {
    if (!scroller || scroller.clientHeight === 0) return;
    const distance = scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight;
    pinned = distance < PIN_THRESHOLD;
  }

  function jumpToLatest(): void {
    pinned = true;
    if (scroller) scroller.scrollTop = scroller.scrollHeight;
  }

  function whisper(clientId: number, name: string): void {
    scope = 'client';
    playerTarget = { clientId, name };
    failure = null;
    input?.focus();
  }

  function choosePlayer(value: string): void {
    const player = players.find((candidate) => String(candidate.clientId) === value);
    playerTarget = player ? { clientId: player.clientId, name: player.name } : null;
    failure = null;
  }

  async function submit(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    if (!canSend) return;
    const sent = draft;
    const request: SendChatRequest = {
      scope,
      targetId:
        scope === 'company' ? company?.id : scope === 'client' ? playerTarget?.clientId : undefined,
      message: sent.trim(),
    };
    busy = true;
    failure = null;
    try {
      await session.send(request);
      // Keep what was typed while the message was on its way.
      if (draft === sent) draft = '';
      jumpToLatest();
    } catch (error) {
      if (!isUnauthorized(error)) failure = errorMessage(error);
    } finally {
      busy = false;
    }
  }

  function senderColour(message: ChatMessage): number | null {
    if (message.companyId === undefined) return null;
    return affiliation(message.companyId, companies).colour;
  }

  function senderCompany(message: ChatMessage): string {
    const { companyId } = message;
    if (companyId === undefined || companyId === JOINING_ID) return '';
    return affiliation(companyId, companies).label;
  }

  function scopeView(message: ChatMessage): { label: string; classes: string } {
    switch (message.scope) {
      case 'broadcast':
        return { label: 'All', classes: '' };
      case 'company': {
        const target = message.targetId;
        const fallback =
          target === undefined
            ? 'unknown'
            : target === SPECTATOR_ID
              ? 'Spectators'
              : `Company ${companyNumber(target)}`;
        return {
          label: `Team: ${message.targetName || fallback}`,
          classes: '!border-sky-500/30 !bg-sky-500/10 !text-sky-300',
        };
      }
      case 'client':
        return {
          label: `Whisper → ${message.targetName || `client #${message.targetId ?? '?'}`}`,
          classes: '!border-violet-500/30 !bg-violet-500/10 !text-violet-300',
        };
      case 'server':
        return { label: 'Server notice', classes: '' };
    }
  }
</script>

<Card title="Chat" description="In-game chat, live in both directions">
  {#if session.error}
    <div
      class="flex flex-wrap items-center justify-between gap-2 border-b border-amber-500/20 bg-amber-500/10 px-4 py-2 text-xs text-amber-200"
      role="alert"
    >
      <span>Could not load the chat history: {session.error}</span>
      <button type="button" class="underline underline-offset-2" onclick={() => session.load()}>
        Retry
      </button>
    </div>
  {/if}

  <div class="relative bg-zinc-950">
    <!-- svelte-ignore a11y_no_noninteractive_tabindex (keyboard users need to scroll the chat) -->
    <div
      bind:this={scroller}
      {@attach stickOnResize}
      onscroll={trackScroll}
      class="h-96 overflow-y-auto py-2 text-sm sm:h-128"
      role="log"
      aria-label="Chat of {server.name}"
      tabindex="0"
    >
      {#each messages as message (message.id)}
        {@const to = scopeView(message)}
        <div
          class="flex gap-3 border-l-2 px-3 py-1 hover:bg-zinc-900 sm:px-4 {message.senderType === 'admin'
            ? 'border-emerald-500/60'
            : 'border-transparent'}"
        >
          <time
            class="shrink-0 pt-0.5 font-mono text-xs text-zinc-600 select-none"
            datetime={message.timestamp}
            title={formatDateTime(message.timestamp)}
          >
            {formatTime(message.timestamp)}
          </time>
          <div class="min-w-0 flex-1">
            <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
              {#if message.senderType === 'admin'}
                <span class="badge !border-emerald-500/30 !bg-emerald-500/10 !text-emerald-300">Admin</span>
                <span class="min-w-0 font-medium break-all text-emerald-200">{message.senderName}</span>
              {:else if message.senderType === 'player'}
                <span class="inline-flex min-w-0 items-center gap-1.5">
                  <CompanySwatch colour={senderColour(message)} />
                  {#if message.clientId !== undefined && isOnline(message.clientId, message.senderName)}
                    <button
                      type="button"
                      class="min-w-0 font-medium break-all text-zinc-100 underline-offset-2 hover:text-violet-300 hover:underline"
                      title="Whisper to {message.senderName}"
                      onclick={() => whisper(message.clientId ?? 0, message.senderName)}
                    >
                      {message.senderName}
                    </button>
                  {:else}
                    <span class="min-w-0 font-medium break-all text-zinc-100">{message.senderName}</span>
                  {/if}
                </span>
                {#if senderCompany(message)}
                  <span class="max-w-48 truncate text-xs text-zinc-500">{senderCompany(message)}</span>
                {/if}
              {:else}
                <span class="badge !text-zinc-400">System</span>
              {/if}
              <span class="badge max-w-full !whitespace-normal break-all {to.classes}">{to.label}</span>
            </div>
            <p
              class="break-words whitespace-pre-wrap {message.senderType === 'system'
                ? 'text-zinc-400 italic'
                : 'text-zinc-200'}"
            >
              {message.message}
            </p>
          </div>
        </div>
      {:else}
        <div class="px-4 py-12 text-center text-sm text-zinc-600">
          {#if session.messages === null && session.loading}
            <LoaderCircle class="mx-auto mb-2 size-6 animate-spin motion-reduce:animate-none" />
            Loading the chat…
          {:else}
            <MessagesSquare class="mx-auto mb-2 size-6 text-zinc-700" />
            No message yet.
          {/if}
        </div>
      {/each}
    </div>

    {#if !pinned}
      <button
        type="button"
        class="btn btn-secondary absolute bottom-3 left-1/2 -translate-x-1/2 !rounded-full !bg-zinc-800 text-xs shadow-lg shadow-black/50"
        onclick={jumpToLatest}
      >
        <ArrowDown class="size-3.5" />
        Jump to latest
      </button>
    {/if}
  </div>

  <div class="space-y-2 border-t border-zinc-800 p-3 sm:px-4">
    {#if blocker}
      <p
        class="rounded-lg border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-xs text-amber-200"
        role="status"
      >
        {blocker} Messages cannot be sent or received right now.
      </p>
    {/if}

    <form class="space-y-2" onsubmit={submit}>
      <div class="flex flex-wrap items-center gap-2">
        <label for="{id}-scope" class="text-xs text-zinc-500">To</label>
        <select
          id="{id}-scope"
          class="input !w-auto !py-1 text-xs"
          disabled={blocker !== null}
          bind:value={scope}
          onchange={() => (failure = null)}
        >
          <option value="broadcast">Broadcast (All)</option>
          <option value="company">Company</option>
          <option value="client">Player (Whisper)</option>
        </select>

        {#if scope === 'company'}
          <select
            class="input !w-auto max-w-full !py-1 text-xs"
            aria-label="Company to write to"
            disabled={blocker !== null}
            bind:value={companyTarget}
            onchange={() => (failure = null)}
          >
            <option value={null} disabled>
              {companies.length === 0 ? 'No active company' : 'Choose a company…'}
            </option>
            {#each companies as candidate (candidate.id)}
              <option value={candidate.id}>
                {companyNumber(candidate.id)}
                {companyName(candidate, candidate.id)} ({candidate.playerCount} online)
              </option>
            {/each}
          </select>
        {:else if scope === 'client'}
          <select
            class="input !w-auto max-w-full !py-1 text-xs"
            aria-label="Player to whisper to"
            disabled={blocker !== null}
            value={playerTarget ? String(playerTarget.clientId) : ''}
            onchange={(event) => choosePlayer(event.currentTarget.value)}
          >
            <option value="" disabled>
              {players.length === 0 ? 'No player online' : 'Choose a player…'}
            </option>
            {#if playerTarget && !targetOnline}
              <option value={String(playerTarget.clientId)} disabled>{playerTarget.name} (left)</option>
            {/if}
            {#each players as player (player.clientId)}
              <option value={String(player.clientId)}>{player.name} (#{player.clientId})</option>
            {/each}
          </select>
        {/if}

        {#if blocker === null && targetProblem}
          <span class="text-xs text-amber-300">{targetProblem}</span>
        {/if}
      </div>

      <div class="flex items-center gap-2">
        <label class="min-w-0 flex-1">
          <span class="sr-only">Chat message</span>
          <input
            bind:this={input}
            type="text"
            class="input"
            placeholder={blocker ?? 'Write a message…'}
            maxlength={MAX_CHAT_BYTES}
            autocomplete="off"
            aria-invalid={tooLong}
            aria-describedby="{id}-help"
            disabled={blocker !== null}
            bind:value={draft}
            oninput={() => (failure = null)}
          />
        </label>
        <button type="submit" class="btn btn-primary !py-2" disabled={!canSend}>
          {#if busy}
            <LoaderCircle class="size-4 animate-spin" />
          {:else}
            <SendHorizontal class="size-4" />
          {/if}
          <span class="sr-only sm:not-sr-only">Send</span>
        </button>
      </div>
    </form>

    <div id="{id}-help" class="flex flex-wrap items-start justify-between gap-x-3 text-xs">
      {#if failure}
        <p class="min-w-0 flex-1 break-words text-rose-300" role="alert">{failure}</p>
      {:else}
        <p class="min-w-0 flex-1 text-zinc-500">
          Click a player's name to whisper. Team chat between players stays private to their company.
        </p>
      {/if}
      <span class="font-mono tabular-nums {tooLong ? 'text-rose-300' : 'text-zinc-600'}">
        {bytes} / {MAX_CHAT_BYTES} bytes
      </span>
    </div>
  </div>
</Card>

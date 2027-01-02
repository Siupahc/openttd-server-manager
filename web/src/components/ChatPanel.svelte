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
  import { t } from '../lib/i18n.svelte';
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
    ws.isConnected ? gameBlocker(server) : t('Waiting for the connection to the manager…'),
  );

  const company = $derived(companies.find((candidate) => candidate.id === companyTarget));
  const targetOnline = $derived(
    playerTarget !== null && isOnline(playerTarget.clientId, playerTarget.name),
  );
  const targetProblem = $derived.by((): string | null => {
    if (scope === 'company') {
      if (!company) return t('Choose a company.');
      return company.playerCount === 0 ? t('Nobody is in this company, so nobody will read it.') : null;
    }
    if (scope === 'client') {
      if (!playerTarget) return t('Choose a player.');
      return targetOnline ? null : t('{name} is no longer connected.', { name: playerTarget.name });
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
        // Not 'All': other views use that text for filters, which Czech words differently.
        return { label: t('Everyone'), classes: '' };
      case 'company': {
        const target = message.targetId;
        if (!message.targetName && target === undefined) {
          return { label: t('Team: unknown'), classes: '!tone-info' };
        }
        const fallback =
          target === SPECTATOR_ID
            ? t('Spectators')
            : t('Company {number}', { number: companyNumber(target ?? 0) });
        return {
          label: t('Team: {name}', { name: message.targetName || fallback }),
          classes: '!tone-info',
        };
      }
      case 'client':
        return {
          label: t('Whisper → {name}', {
            name: message.targetName || t('client #{id}', { id: message.targetId ?? '?' }),
          }),
          classes: '!tone-special',
        };
      case 'server':
        return { label: t('Server notice'), classes: '' };
    }
  }
</script>

<Card title={t('Chat')} description={t('In-game chat, live in both directions')}>
  {#if session.error}
    <div
      class="flex flex-wrap items-center justify-between gap-2 border-b border-warn/20 bg-warn/10 px-4 py-2 text-xs text-warn-fg"
      role="alert"
    >
      <span>{t('Could not load the chat history: {error}', { error: session.error })}</span>
      <button type="button" class="underline underline-offset-2" onclick={() => session.load()}>
        {t('Retry')}
      </button>
    </div>
  {/if}

  <div class="relative bg-canvas">
    <!-- svelte-ignore a11y_no_noninteractive_tabindex (keyboard users need to scroll the chat) -->
    <div
      bind:this={scroller}
      {@attach stickOnResize}
      onscroll={trackScroll}
      class="log-view overflow-y-auto py-2 text-sm"
      role="log"
      aria-label={t('Chat of {name}', { name: server.name })}
      tabindex="0"
    >
      {#each messages as message (message.id)}
        {@const to = scopeView(message)}
        <div
          class="flex gap-3 border-l-2 px-3 py-1 hover:bg-surface sm:px-4 {message.senderType === 'admin'
            ? 'border-accent/60'
            : 'border-transparent'}"
        >
          <time
            class="shrink-0 pt-0.5 font-mono text-xs text-subtle select-none"
            datetime={message.timestamp}
            title={formatDateTime(message.timestamp)}
          >
            {formatTime(message.timestamp)}
          </time>
          <div class="min-w-0 flex-1">
            <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
              {#if message.senderType === 'admin'}
                <span class="badge !border-accent/30 !bg-accent/10 !text-accent-fg">{t('Admin')}</span>
                <span class="min-w-0 font-medium break-all text-accent-fg">{message.senderName}</span>
              {:else if message.senderType === 'player'}
                <span class="inline-flex min-w-0 items-center gap-1.5">
                  <CompanySwatch colour={senderColour(message)} />
                  {#if message.clientId !== undefined && isOnline(message.clientId, message.senderName)}
                    <button
                      type="button"
                      class="min-w-0 font-medium break-all text-fg-strong underline-offset-2 hover:text-special-fg hover:underline"
                      title={t('Whisper to {name}', { name: message.senderName })}
                      onclick={() => whisper(message.clientId ?? 0, message.senderName)}
                    >
                      {message.senderName}
                    </button>
                  {:else}
                    <span class="min-w-0 font-medium break-all text-fg-strong">{message.senderName}</span>
                  {/if}
                </span>
                {#if senderCompany(message)}
                  <span class="max-w-48 truncate text-xs text-subtle">{senderCompany(message)}</span>
                {/if}
              {:else}
                <span class="badge !text-muted">{t('System')}</span>
              {/if}
              <span class="badge max-w-full !whitespace-normal break-all {to.classes}">{to.label}</span>
            </div>
            <p
              class="break-words whitespace-pre-wrap {message.senderType === 'system'
                ? 'text-muted italic'
                : 'text-fg'}"
            >
              {message.message}
            </p>
          </div>
        </div>
      {:else}
        <div class="px-4 py-12 text-center text-sm text-subtle">
          {#if session.messages === null && session.loading}
            <LoaderCircle class="mx-auto mb-2 size-6 animate-spin motion-reduce:animate-none" />
            {t('Loading the chat…')}
          {:else}
            <MessagesSquare class="mx-auto mb-2 size-6 text-faint" />
            {t('No message yet.')}
          {/if}
        </div>
      {/each}
    </div>

    {#if !pinned}
      <button
        type="button"
        class="btn btn-secondary absolute bottom-3 left-1/2 -translate-x-1/2 !rounded-pill !bg-raised text-xs shadow-lg shadow-black/50"
        onclick={jumpToLatest}
      >
        <ArrowDown class="size-3.5" />
        {t('Jump to latest')}
      </button>
    {/if}
  </div>

  <div class="space-y-2 border-t border-line p-3 sm:px-4">
    {#if blocker}
      <p
        class="rounded-lg border border-warn/30 bg-warn/10 px-3 py-2 text-xs text-warn-fg"
        role="status"
      >
        {blocker} {t('Messages cannot be sent or received right now.')}
      </p>
    {/if}

    <form class="space-y-2" onsubmit={submit}>
      <div class="flex flex-wrap items-center gap-2">
        <label for="{id}-scope" class="text-xs text-subtle">{t('To')}</label>
        <select
          id="{id}-scope"
          class="input !w-auto !py-1 text-xs"
          disabled={blocker !== null}
          bind:value={scope}
          onchange={() => (failure = null)}
        >
          <option value="broadcast">{t('Broadcast (All)')}</option>
          <option value="company">{t('Company')}</option>
          <option value="client">{t('Player (Whisper)')}</option>
        </select>

        {#if scope === 'company'}
          <select
            class="input !w-auto max-w-full !py-1 text-xs"
            aria-label={t('Company to write to')}
            disabled={blocker !== null}
            bind:value={companyTarget}
            onchange={() => (failure = null)}
          >
            <option value={null} disabled>
              {companies.length === 0 ? t('No active company') : t('Choose a company…')}
            </option>
            {#each companies as candidate (candidate.id)}
              <option value={candidate.id}>
                {t('{company} ({count} online)', {
                  company: `${companyNumber(candidate.id)} ${companyName(candidate, candidate.id)}`,
                  count: candidate.playerCount,
                })}
              </option>
            {/each}
          </select>
        {:else if scope === 'client'}
          <select
            class="input !w-auto max-w-full !py-1 text-xs"
            aria-label={t('Player to whisper to')}
            disabled={blocker !== null}
            value={playerTarget ? String(playerTarget.clientId) : ''}
            onchange={(event) => choosePlayer(event.currentTarget.value)}
          >
            <option value="" disabled>
              {players.length === 0 ? t('No player online') : t('Choose a player…')}
            </option>
            {#if playerTarget && !targetOnline}
              <option value={String(playerTarget.clientId)} disabled>{t('{name} (left)', { name: playerTarget.name })}</option>
            {/if}
            {#each players as player (player.clientId)}
              <option value={String(player.clientId)}>{player.name} (#{player.clientId})</option>
            {/each}
          </select>
        {/if}

        {#if blocker === null && targetProblem}
          <span class="text-xs text-warn-fg">{targetProblem}</span>
        {/if}
      </div>

      <div class="flex items-center gap-2">
        <label class="min-w-0 flex-1">
          <span class="sr-only">{t('Chat message')}</span>
          <input
            bind:this={input}
            type="text"
            class="input"
            placeholder={blocker ?? t('Write a message…')}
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
          <span class="sr-only sm:not-sr-only">{t('Send')}</span>
        </button>
      </div>
    </form>

    <div id="{id}-help" class="flex flex-wrap items-start justify-between gap-x-3 text-xs">
      {#if failure}
        <p class="min-w-0 flex-1 break-words text-danger-fg" role="alert">{failure}</p>
      {:else}
        <p class="min-w-0 flex-1 text-subtle">
          {t("Click a player's name to whisper. Team chat between players stays private to their company.")}
        </p>
      {/if}
      <span class="font-mono tabular-nums {tooLong ? 'text-danger-fg' : 'text-subtle'}">
        {t('{used} / {limit} bytes', { used: bytes, limit: MAX_CHAT_BYTES })}
      </span>
    </div>
  </div>
</Card>

<script lang="ts">
  import ArrowDownLeft from '@lucide/svelte/icons/arrow-down-left';
  import ArrowUpRight from '@lucide/svelte/icons/arrow-up-right';
  import Dot from '@lucide/svelte/icons/dot';
  import Trash2 from '@lucide/svelte/icons/trash-2';
  import Zap from '@lucide/svelte/icons/zap';
  import { pingBackend } from '../lib/actions';
  import { formatClock } from '../lib/format';
  import { msg, t, tn } from '../lib/i18n.svelte';
  import type { IconComponent } from '../lib/icons';
  import { EVENT_LOG_LIMIT, ws, type LogDirection } from '../lib/ws.svelte';
  import Card from './Card.svelte';

  type Filter = 'all' | LogDirection;

  const filters: { value: Filter; label: string }[] = [
    { value: 'all', label: msg('All') },
    { value: 'in', label: msg('Received') },
    { value: 'out', label: msg('Sent') },
    { value: 'local', label: msg('Client') },
  ];

  const directions: Record<LogDirection, { icon: IconComponent; color: string; label: string }> = {
    in: { icon: ArrowDownLeft, color: 'text-ok-fg', label: msg('Received') },
    out: { icon: ArrowUpRight, color: 'text-info-fg', label: msg('Sent') },
    local: { icon: Dot, color: 'text-warn-fg', label: msg('Client') },
  };

  let filter = $state<Filter>('all');
  const visible = $derived(
    filter === 'all' ? ws.events : ws.events.filter((entry) => entry.direction === filter),
  );
</script>

<Card
  title={t('Live event inspector')}
  description={t('Traffic on {path}, newest first. The last {count} entries are kept.', {
    path: '/api/ws',
    count: EVENT_LOG_LIMIT,
  })}
>
  {#snippet actions()}
    <button type="button" class="btn btn-primary" disabled={!ws.isConnected} onclick={pingBackend}>
      <Zap class="size-4" />
      {t('Send ping')}
    </button>
    <button
      type="button"
      class="btn btn-secondary"
      disabled={ws.events.length === 0}
      onclick={() => ws.clearEvents()}
    >
      <Trash2 class="size-4" />
      {t('Clear')}
    </button>
  {/snippet}

  <div class="flex flex-wrap items-center gap-1 border-b border-line px-4 py-2 sm:px-5">
    {#each filters as option (option.value)}
      <button
        type="button"
        aria-pressed={filter === option.value}
        class="rounded-md px-2.5 py-1 text-xs font-medium {filter === option.value
          ? 'bg-raised text-fg-strong'
          : 'text-subtle hover:text-fg'}"
        onclick={() => (filter = option.value)}
      >
        {t(option.label)}
      </button>
    {/each}
    <span class="ml-auto font-mono text-xs text-subtle">{tn('{count} shown', '{count} shown', visible.length)}</span>
  </div>

  {#if visible.length === 0}
    <p class="px-5 py-10 text-center text-sm text-subtle">{t('No events to show yet.')}</p>
  {:else}
    <ul class="max-h-112 divide-y divide-line/70 overflow-y-auto">
      {#each visible as entry (entry.id)}
        {@const direction = directions[entry.direction]}
        <li>
          <details class="group">
            <summary
              class="flex items-center gap-3 px-4 py-2 font-mono text-xs hover:bg-raised/40 sm:px-5"
            >
              <span class={direction.color} title={t(direction.label)}>
                <direction.icon class="size-4" />
                <span class="sr-only">{t(direction.label)}</span>
              </span>
              <time class="shrink-0 text-subtle">{formatClock(entry.at)}</time>
              <span class="min-w-0 truncate font-medium text-fg">{entry.type}</span>
              {#if entry.serverId}
                <span class="truncate rounded border border-line-strong px-1.5 text-muted">
                  {entry.serverId}
                </span>
              {/if}
              <span class="ml-auto shrink-0 text-subtle group-open:hidden">{t('show')}</span>
              <span class="ml-auto hidden shrink-0 text-subtle group-open:inline">{t('hide')}</span>
            </summary>
            <pre
              class="overflow-x-auto border-t border-line/70 bg-canvas px-4 py-3 font-mono text-xs text-fg-soft sm:px-5">{JSON.stringify(
                entry.body,
                null,
                2,
              )}</pre>
          </details>
        </li>
      {/each}
    </ul>
  {/if}
</Card>

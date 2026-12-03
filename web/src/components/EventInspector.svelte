<script lang="ts">
  import ArrowDownLeft from '@lucide/svelte/icons/arrow-down-left';
  import ArrowUpRight from '@lucide/svelte/icons/arrow-up-right';
  import Dot from '@lucide/svelte/icons/dot';
  import Trash2 from '@lucide/svelte/icons/trash-2';
  import Zap from '@lucide/svelte/icons/zap';
  import { pingBackend } from '../lib/actions';
  import { formatClock } from '../lib/format';
  import type { IconComponent } from '../lib/icons';
  import { EVENT_LOG_LIMIT, ws, type LogDirection } from '../lib/ws.svelte';
  import Card from './Card.svelte';

  type Filter = 'all' | LogDirection;

  const filters: { value: Filter; label: string }[] = [
    { value: 'all', label: 'All' },
    { value: 'in', label: 'Received' },
    { value: 'out', label: 'Sent' },
    { value: 'local', label: 'Client' },
  ];

  const directions: Record<LogDirection, { icon: IconComponent; color: string; label: string }> = {
    in: { icon: ArrowDownLeft, color: 'text-emerald-400', label: 'Received' },
    out: { icon: ArrowUpRight, color: 'text-sky-400', label: 'Sent' },
    local: { icon: Dot, color: 'text-amber-400', label: 'Client' },
  };

  let filter = $state<Filter>('all');
  const visible = $derived(
    filter === 'all' ? ws.events : ws.events.filter((entry) => entry.direction === filter),
  );
</script>

<Card
  title="Live event inspector"
  description="Traffic on /api/ws, newest first. The last {EVENT_LOG_LIMIT} entries are kept."
>
  {#snippet actions()}
    <button type="button" class="btn btn-primary" disabled={!ws.isConnected} onclick={pingBackend}>
      <Zap class="size-4" />
      Send ping
    </button>
    <button
      type="button"
      class="btn btn-secondary"
      disabled={ws.events.length === 0}
      onclick={() => ws.clearEvents()}
    >
      <Trash2 class="size-4" />
      Clear
    </button>
  {/snippet}

  <div class="flex flex-wrap items-center gap-1 border-b border-zinc-800 px-4 py-2 sm:px-5">
    {#each filters as option (option.value)}
      <button
        type="button"
        aria-pressed={filter === option.value}
        class="rounded-md px-2.5 py-1 text-xs font-medium {filter === option.value
          ? 'bg-zinc-800 text-zinc-100'
          : 'text-zinc-500 hover:text-zinc-200'}"
        onclick={() => (filter = option.value)}
      >
        {option.label}
      </button>
    {/each}
    <span class="ml-auto font-mono text-xs text-zinc-500">{visible.length} shown</span>
  </div>

  {#if visible.length === 0}
    <p class="px-5 py-10 text-center text-sm text-zinc-500">No events to show yet.</p>
  {:else}
    <ul class="max-h-112 divide-y divide-zinc-800/70 overflow-y-auto">
      {#each visible as entry (entry.id)}
        {@const direction = directions[entry.direction]}
        <li>
          <details class="group">
            <summary
              class="flex items-center gap-3 px-4 py-2 font-mono text-xs hover:bg-zinc-800/40 sm:px-5"
            >
              <span class={direction.color} title={direction.label}>
                <direction.icon class="size-4" />
                <span class="sr-only">{direction.label}</span>
              </span>
              <time class="shrink-0 text-zinc-500">{formatClock(entry.at)}</time>
              <span class="min-w-0 truncate font-medium text-zinc-200">{entry.type}</span>
              {#if entry.serverId}
                <span class="truncate rounded border border-zinc-700 px-1.5 text-zinc-400">
                  {entry.serverId}
                </span>
              {/if}
              <span class="ml-auto shrink-0 text-zinc-600 group-open:hidden">show</span>
              <span class="ml-auto hidden shrink-0 text-zinc-600 group-open:inline">hide</span>
            </summary>
            <pre
              class="overflow-x-auto border-t border-zinc-800/70 bg-zinc-950 px-4 py-3 font-mono text-xs text-zinc-300 sm:px-5">{JSON.stringify(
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

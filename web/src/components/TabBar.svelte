<script lang="ts" generics="T extends string">
  import type { IconComponent } from '../lib/icons';

  interface Tab {
    value: T;
    label: string;
    icon: IconComponent;
    /** A count shown on the tab; hidden when zero. */
    badge?: number;
    badgeLabel?: string;
    /** `warn` (default) needs attention, `new` is unread, `neutral` merely counts. */
    badgeTone?: 'warn' | 'new' | 'neutral';
  }

  const BADGE_CLASSES: Record<NonNullable<Tab['badgeTone']>, string> = {
    warn: 'border-amber-500/40 bg-amber-500/15 text-amber-300',
    new: 'border-emerald-400/60 bg-emerald-500/25 text-emerald-200',
    neutral: 'border-zinc-700 bg-zinc-800 text-zinc-300',
  };

  interface Props {
    label: string;
    /** Tabs are `<idPrefix>-tab-<value>`, their panels `<idPrefix>-panel-<value>`. */
    idPrefix: string;
    tabs: readonly Tab[];
    value: T;
    onselect: (value: T) => void;
  }

  let { label, idPrefix, tabs, value, onselect }: Props = $props();

  let list = $state<HTMLDivElement>();

  // On narrow screens the selected tab may be scrolled out of the bar. Only the
  // bar is scrolled, never the page.
  $effect(() => {
    const tab = document.getElementById(`${idPrefix}-tab-${value}`);
    if (!list || !tab) return;
    const bar = list.getBoundingClientRect();
    const box = tab.getBoundingClientRect();
    if (box.left < bar.left) list.scrollLeft -= bar.left - box.left;
    else if (box.right > bar.right) list.scrollLeft += box.right - bar.right;
  });

  /** Arrow keys move between tabs, as the ARIA tabs pattern expects. */
  function navigate(event: KeyboardEvent, index: number): void {
    const targets: Record<string, number> = {
      ArrowLeft: (index - 1 + tabs.length) % tabs.length,
      ArrowRight: (index + 1) % tabs.length,
      Home: 0,
      End: tabs.length - 1,
    };
    const next = tabs[targets[event.key] ?? -1];
    if (!next || event.altKey || event.ctrlKey || event.metaKey) return;
    event.preventDefault();
    onselect(next.value);
    document.getElementById(`${idPrefix}-tab-${next.value}`)?.focus();
  }
</script>

<div
  bind:this={list}
  role="tablist"
  aria-label={label}
  class="flex gap-1 overflow-x-auto shadow-[inset_0_-1px_0_var(--color-zinc-800)]"
>
  {#each tabs as tab, index (tab.value)}
    {@const selected = tab.value === value}
    <button
      id="{idPrefix}-tab-{tab.value}"
      type="button"
      role="tab"
      aria-selected={selected}
      aria-controls="{idPrefix}-panel-{tab.value}"
      tabindex={selected ? 0 : -1}
      class="inline-flex shrink-0 items-center gap-2 border-b-2 px-3 py-2.5 sm:px-4 text-sm font-medium transition-colors focus-visible:-outline-offset-2 {selected
        ? 'border-emerald-400 text-zinc-50'
        : 'border-transparent text-zinc-400 hover:border-zinc-700 hover:text-zinc-100'}"
      onclick={() => onselect(tab.value)}
      onkeydown={(event) => navigate(event, index)}
    >
      <tab.icon class="size-4" />
      {tab.label}
      {#if tab.badge}
        <span
          class="rounded-full border px-1.5 font-mono text-xs tabular-nums {BADGE_CLASSES[
            tab.badgeTone ?? 'warn'
          ]}"
          title={tab.badgeLabel}
        >
          {tab.badge}<span class="sr-only"> {tab.badgeLabel}</span>
        </span>
      {/if}
    </button>
  {/each}
</div>

<script lang="ts" generics="T extends string">
  import type { IconComponent } from '../lib/icons';

  interface Tab {
    value: T;
    label: string;
    icon: IconComponent;
    /** Count of items needing attention; hidden when zero. */
    badge?: number;
    badgeLabel?: string;
  }

  interface Props {
    label: string;
    /** Tabs are `<idPrefix>-tab-<value>`, their panels `<idPrefix>-panel-<value>`. */
    idPrefix: string;
    tabs: readonly Tab[];
    value: T;
    onselect: (value: T) => void;
  }

  let { label, idPrefix, tabs, value, onselect }: Props = $props();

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
          class="rounded-full border border-amber-500/40 bg-amber-500/15 px-1.5 font-mono text-xs text-amber-300 tabular-nums"
          title={tab.badgeLabel}
        >
          {tab.badge}<span class="sr-only"> {tab.badgeLabel}</span>
        </span>
      {/if}
    </button>
  {/each}
</div>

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
    warn: 'border-warn/40 bg-warn/15 text-warn-fg',
    new: 'border-accent-hi/60 bg-accent/25 text-accent-fg',
    neutral: 'border-line-strong bg-raised text-fg-soft',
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
    // Back and forward change the tab too: the focus follows it within the bar.
    if (list.contains(document.activeElement)) tab.focus({ preventScroll: true });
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
  class="relative flex gap-1 overflow-x-auto shadow-[inset_0_-1px_0_var(--color-line)]"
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
      class="tab"
      onclick={() => onselect(tab.value)}
      onkeydown={(event) => navigate(event, index)}
    >
      <tab.icon class="size-4" />
      {tab.label}
      {#if tab.badge}
        <span
          class="rounded-pill border px-1.5 font-mono text-xs tabular-nums {BADGE_CLASSES[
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

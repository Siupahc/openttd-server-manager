<script lang="ts">
  import Menu from '@lucide/svelte/icons/menu';
  import { t } from '../lib/i18n.svelte';
  import ConnectionBadge from './ConnectionBadge.svelte';
  import RuntimeBadge from './RuntimeBadge.svelte';

  interface Props {
    /** Translated by the caller. */
    title: string;
    menuOpen: boolean;
    onmenu: () => void;
  }

  let { title, menuOpen, onmenu }: Props = $props();
</script>

<header
  class="sticky top-0 z-20 flex min-h-16 flex-wrap items-center gap-x-3 gap-y-2 border-b border-line bg-canvas/85 px-4 py-2 backdrop-blur sm:px-6"
>
  <button
    type="button"
    class="-ml-1 rounded-md p-1.5 text-muted hover:bg-raised hover:text-fg-strong lg:hidden"
    aria-label={t('Open navigation')}
    aria-controls="sidebar"
    aria-expanded={menuOpen}
    onclick={onmenu}
  >
    <Menu class="size-5" />
  </button>

  <h1 id="page-title" tabindex="-1" {title} class="title min-w-0 outline-none flex-1 truncate text-base font-semibold text-fg-strong sm:text-lg signal:font-extrabold signal:sm:text-2xl pixel:font-bold pixel:sm:text-2xl">{title}</h1>

  <div class="flex items-center gap-2">
    <ConnectionBadge />
    <div class="hidden sm:block">
      <RuntimeBadge />
    </div>
  </div>
</header>

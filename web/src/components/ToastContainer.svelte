<script lang="ts">
  import CircleAlert from '@lucide/svelte/icons/circle-alert';
  import CircleCheck from '@lucide/svelte/icons/circle-check';
  import Info from '@lucide/svelte/icons/info';
  import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
  import X from '@lucide/svelte/icons/x';
  import { fly } from 'svelte/transition';
  import { t } from '../lib/i18n.svelte';
  import type { IconComponent } from '../lib/icons';
  import { toasts, type ToastKind } from '../lib/toasts.svelte';

  const styles: Record<ToastKind, { icon: IconComponent; border: string; color: string }> = {
    success: { icon: CircleCheck, border: 'border-ok/40', color: 'text-ok-fg' },
    error: { icon: CircleAlert, border: 'border-danger/40', color: 'text-danger-fg' },
    warning: { icon: TriangleAlert, border: 'border-warn/40', color: 'text-warn-fg' },
    info: { icon: Info, border: 'border-line-hover', color: 'text-fg-soft' },
  };
</script>

<div
  class="pointer-events-none fixed inset-x-4 bottom-4 z-50 flex flex-col items-end gap-2 sm:left-auto sm:w-80"
  aria-live="polite"
>
  {#each toasts.items as toast (toast.id)}
    {@const style = styles[toast.kind]}
    <div
      transition:fly={{ y: 12, duration: 180 }}
      class="pointer-events-auto flex w-full items-start gap-3 rounded-lg border bg-surface p-3 shadow-xl shadow-black/40 {style.border}"
    >
      <style.icon class="mt-0.5 size-4.5 shrink-0 {style.color}" />
      <div class="min-w-0 flex-1">
        <p class="text-sm font-medium text-fg-strong">{toast.title}</p>
        {#if toast.message}
          <p class="text-xs break-words text-muted">{toast.message}</p>
        {/if}
      </div>
      <button
        type="button"
        class="rounded p-0.5 text-subtle hover:text-fg-strong"
        aria-label={t('Dismiss notification')}
        onclick={() => toasts.dismiss(toast.id)}
      >
        <X class="size-4" />
      </button>
    </div>
  {/each}
</div>

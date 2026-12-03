<script lang="ts">
  import CircleAlert from '@lucide/svelte/icons/circle-alert';
  import CircleCheck from '@lucide/svelte/icons/circle-check';
  import Info from '@lucide/svelte/icons/info';
  import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
  import X from '@lucide/svelte/icons/x';
  import { fly } from 'svelte/transition';
  import type { IconComponent } from '../lib/icons';
  import { toasts, type ToastKind } from '../lib/toasts.svelte';

  const styles: Record<ToastKind, { icon: IconComponent; border: string; color: string }> = {
    success: { icon: CircleCheck, border: 'border-emerald-500/40', color: 'text-emerald-400' },
    error: { icon: CircleAlert, border: 'border-rose-500/40', color: 'text-rose-400' },
    warning: { icon: TriangleAlert, border: 'border-amber-500/40', color: 'text-amber-400' },
    info: { icon: Info, border: 'border-zinc-600', color: 'text-zinc-300' },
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
      class="pointer-events-auto flex w-full items-start gap-3 rounded-lg border bg-zinc-900 p-3 shadow-xl shadow-black/40 {style.border}"
    >
      <style.icon class="mt-0.5 size-4.5 shrink-0 {style.color}" />
      <div class="min-w-0 flex-1">
        <p class="text-sm font-medium text-zinc-100">{toast.title}</p>
        {#if toast.message}
          <p class="text-xs break-words text-zinc-400">{toast.message}</p>
        {/if}
      </div>
      <button
        type="button"
        class="rounded p-0.5 text-zinc-500 hover:text-zinc-100"
        aria-label="Dismiss notification"
        onclick={() => toasts.dismiss(toast.id)}
      >
        <X class="size-4" />
      </button>
    </div>
  {/each}
</div>

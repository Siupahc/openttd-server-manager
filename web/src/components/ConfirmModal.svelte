<script lang="ts">
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
  import type { Snippet } from 'svelte';

  interface Props {
    title: string;
    confirmLabel: string;
    busy?: boolean;
    confirmDisabled?: boolean;
    onconfirm: () => void;
    oncancel: () => void;
    children: Snippet;
  }

  let {
    title,
    confirmLabel,
    busy = false,
    confirmDisabled = false,
    onconfirm,
    oncancel,
    children,
  }: Props = $props();

  const id = $props.id();

  /** A native modal dialog brings focus trapping and an inert background. */
  function showModal(dialog: HTMLDialogElement): () => void {
    dialog.showModal();
    return () => dialog.close();
  }
</script>

<dialog
  {@attach showModal}
  aria-labelledby="{id}-title"
  class="m-auto w-[calc(100%-2rem)] max-w-md rounded-2xl border border-zinc-700 bg-zinc-900 p-0 text-zinc-200 shadow-2xl backdrop:bg-black/70"
  oncancel={(event) => {
    event.preventDefault();
    if (!busy) oncancel();
  }}
  onclose={oncancel}
>
  <div class="space-y-4 p-5">
    <div class="flex items-start gap-3">
      <TriangleAlert class="mt-0.5 size-5 shrink-0 text-rose-400" />
      <h2 id="{id}-title" class="min-w-0 text-base font-semibold break-words text-zinc-50">{title}</h2>
    </div>
    <div class="space-y-3 text-sm text-zinc-400">{@render children()}</div>
  </div>
  <div class="flex flex-wrap justify-end gap-2 border-t border-zinc-800 px-5 py-3">
    <button type="button" class="btn btn-secondary" disabled={busy} onclick={oncancel}>Cancel</button>
    <button
      type="button"
      class="btn btn-danger"
      disabled={busy || confirmDisabled}
      onclick={onconfirm}
    >
      {#if busy}
        <LoaderCircle class="size-4 animate-spin" />
      {/if}
      {confirmLabel}
    </button>
  </div>
</dialog>

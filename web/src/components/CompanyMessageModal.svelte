<script lang="ts">
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import MessageSquare from '@lucide/svelte/icons/message-square';
  import SendHorizontal from '@lucide/svelte/icons/send-horizontal';
  import { MAX_CHAT_BYTES } from '../lib/chat.svelte';
  import { showModal } from '../lib/dialog';
  import { utf8Length } from '../lib/format';
  import { t, tn } from '../lib/i18n.svelte';

  interface Props {
    title: string;
    /** How many players of the company will read it. */
    online: number;
    busy?: boolean;
    onsend: (message: string) => void;
    oncancel: () => void;
  }

  let { title, online, busy = false, onsend, oncancel }: Props = $props();

  const id = $props.id();

  let draft = $state('');

  const message = $derived(draft.trim());
  const bytes = $derived(utf8Length(message));
  const tooLong = $derived(bytes > MAX_CHAT_BYTES);
  const canSend = $derived(!busy && message !== '' && !tooLong);

  function submit(event: SubmitEvent): void {
    event.preventDefault();
    if (canSend) onsend(message);
  }
</script>

<dialog
  {@attach showModal}
  aria-labelledby="{id}-title"
  class="m-auto w-[calc(100%-2rem)] max-w-md surface p-0 text-fg signal:shadow-2xl backdrop:bg-black/70"
  oncancel={(event) => {
    event.preventDefault();
    if (!busy) oncancel();
  }}
  onclose={oncancel}
>
  <form onsubmit={submit}>
    <div class="space-y-4 p-5">
      <div class="flex items-start gap-3">
        <MessageSquare class="mt-0.5 size-5 shrink-0 text-accent-fg" />
        <h2 id="{id}-title" class="min-w-0 text-base title font-semibold break-words text-fg-strong">{title}</h2>
      </div>
      <div class="space-y-2 text-sm text-muted">
        <label class="block space-y-1.5">
          <span class="label">{t('Message')}</span>
          <textarea
            class="input min-h-24 resize-y"
            rows="4"
            placeholder={t('Write a message to the company…')}
            autocomplete="off"
            maxlength={MAX_CHAT_BYTES}
            aria-invalid={tooLong}
            disabled={busy}
            bind:value={draft}
            onkeydown={(event) => {
              if (event.key === 'Enter' && (event.ctrlKey || event.metaKey)) {
                event.preventDefault();
                event.currentTarget.form?.requestSubmit();
              }
            }}
          ></textarea>
        </label>
        <div class="flex flex-wrap items-start justify-between gap-x-3 text-xs">
          {#if online === 0}
            <p class="min-w-0 flex-1 text-warn-fg">{t('Nobody is in this company, so nobody will read it.')}</p>
          {:else}
            <p class="min-w-0 flex-1 text-subtle">
              {tn(
                'Shown in the company chat to {count} online player.',
                'Shown in the company chat to {count} online players.',
                online,
              )}
            </p>
          {/if}
          <span class="font-mono tabular-nums {tooLong ? 'text-danger-fg' : 'text-subtle'}">
            {t('{used} / {limit} bytes', { used: bytes, limit: MAX_CHAT_BYTES })}
          </span>
        </div>
      </div>
    </div>
    <div class="flex flex-wrap justify-end gap-2 border-t border-line px-5 py-3">
      <button type="button" class="btn btn-secondary" disabled={busy} onclick={oncancel}>{t('Cancel')}</button>
      <button type="submit" class="btn btn-primary" disabled={!canSend}>
        {#if busy}
          <LoaderCircle class="size-4 animate-spin motion-reduce:animate-none" />
        {:else}
          <SendHorizontal class="size-4" />
        {/if}
        {t('Send message')}
      </button>
    </div>
  </form>
</dialog>

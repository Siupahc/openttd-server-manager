<script lang="ts">
  import Check from '@lucide/svelte/icons/check';
  import Share2 from '@lucide/svelte/icons/share-2';
  import { onDestroy } from 'svelte';
  import type { ServerView } from '../lib/api';
  import { copyText } from '../lib/clipboard';
  import { t } from '../lib/i18n.svelte';
  import { formatConnectAddress, formatInviteText } from '../lib/invite';
  import { toasts } from '../lib/toasts.svelte';

  let { server }: { server: ServerView } = $props();

  let copied = $state(false);
  let timer: ReturnType<typeof setTimeout> | undefined;

  onDestroy(() => clearTimeout(timer));

  async function copy(): Promise<void> {
    const { origin, hostname } = window.location;
    const text = formatInviteText(server, origin, hostname);
    if (!(await copyText(text))) {
      toasts.error(t('Could not copy the invite'), t('Select the text of the server and copy it by hand.'));
      return;
    }
    toasts.success(t('Invite copied'), formatConnectAddress(server.publicHost, server.gamePort, hostname));
    copied = true;
    clearTimeout(timer);
    timer = setTimeout(() => (copied = false), 1_500);
  }
</script>

<button
  type="button"
  class="btn btn-secondary"
  title={t('Copy the address, version and status link, ready to paste into a chat')}
  onclick={copy}
>
  {#if copied}
    <Check class="size-4 text-ok-fg" />
  {:else}
    <Share2 class="size-4" />
  {/if}
  {t('Copy invite')}
</button>

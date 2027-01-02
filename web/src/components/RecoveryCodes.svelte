<script lang="ts">
  import Copy from '@lucide/svelte/icons/copy';
  import Download from '@lucide/svelte/icons/download';
  import { copyText } from '../lib/clipboard';
  import { t } from '../lib/i18n.svelte';
  import { toasts } from '../lib/toasts.svelte';

  interface Props {
    codes: string[];
    ondone: () => void;
  }

  /** New recovery codes, shown this one time. */
  let { codes, ondone }: Props = $props();

  const id = $props.id();
  let saved = $state(false);

  async function copy(): Promise<void> {
    if (await copyText(codes.join('\n'))) toasts.success(t('Recovery codes copied'));
    else toasts.error(t('Could not copy'), t('Select the codes and copy them by hand.'));
  }

  function download(): void {
    const text = [
      t('OpenTTD Server Manager recovery codes'),
      window.location.origin,
      t('Each code works once.'),
      '',
      ...codes,
      '',
    ].join('\n');
    const url = URL.createObjectURL(new Blob([text], { type: 'text/plain' }));
    const anchor = document.createElement('a');
    anchor.href = url;
    anchor.download = 'openttd-manager-recovery-codes.txt';
    anchor.click();
    URL.revokeObjectURL(url);
  }
</script>

<div class="space-y-3">
  <div>
    <h3 class="text-sm font-semibold text-fg-strong">{t('Save your recovery codes')}</h3>
    <p class="mt-1 text-sm text-muted">
      {t(
        'Each one signs you in once if you lose your device. They are not shown again, so keep them somewhere safe, away from that device.',
      )}
    </p>
  </div>

  <ul class="sunken grid grid-cols-[repeat(auto-fill,minmax(13rem,1fr))] gap-x-6 gap-y-1 rounded-lg p-3 font-mono text-sm text-fg">
    {#each codes as code (code)}
      <li class="whitespace-nowrap">{code}</li>
    {/each}
  </ul>

  <div class="flex flex-wrap gap-2">
    <button type="button" class="btn btn-secondary" onclick={copy}>
      <Copy class="size-4" />
      {t('Copy')}
    </button>
    <button type="button" class="btn btn-secondary" onclick={download}>
      <Download class="size-4" />
      {t('Download')}
    </button>
  </div>

  <label for="{id}-saved" class="flex items-center gap-2 text-sm text-fg">
    <input id="{id}-saved" type="checkbox" class="checkbox" bind:checked={saved} />
    {t('I saved these codes')}
  </label>

  <button type="button" class="btn btn-primary" disabled={!saved} onclick={ondone}>{t('Done')}</button>
</div>

<script lang="ts">
  import ShieldAlert from '@lucide/svelte/icons/shield-alert';
  import X from '@lucide/svelte/icons/x';
  import { auth } from '../lib/auth.svelte';
  import { t } from '../lib/i18n.svelte';
  import { link } from '../lib/router.svelte';

  const DISMISSED_KEY = 'ottd.two-factor.dismissed';

  function readDismissed(): boolean {
    try {
      return localStorage.getItem(DISMISSED_KEY) === '1';
    } catch {
      return false;
    }
  }

  let dismissed = $state(readDismissed());

  function dismiss(): void {
    dismissed = true;
    try {
      localStorage.setItem(DISMISSED_KEY, '1');
    } catch {
      // The banner then comes back after a reload.
    }
  }
</script>

{#if auth.user && !auth.user.twoFactorEnabled && !dismissed}
  <div role="status" class="tone-warn flex items-start gap-3 rounded-xl border p-3 text-sm">
    <ShieldAlert class="mt-0.5 size-4.5 shrink-0" />
    <div class="flex min-w-0 flex-1 flex-wrap items-center gap-x-4 gap-y-2">
      <p class="min-w-0">
        {t('Your account is protected by a password only. Add a code from your phone to keep others out.')}
      </p>
      <a href="/system" use:link class="btn btn-secondary !py-1">{t('Set up two-factor')}</a>
    </div>
    <button
      type="button"
      class="rounded-md p-1 text-muted hover:bg-raised hover:text-fg-strong"
      aria-label={t('Dismiss the two-factor notice')}
      title={t('Dismiss')}
      onclick={dismiss}
    >
      <X class="size-4" />
    </button>
  </div>
{/if}

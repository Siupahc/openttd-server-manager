<script lang="ts">
  import KeyRound from '@lucide/svelte/icons/key-round';
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import ShieldCheck from '@lucide/svelte/icons/shield-check';
  import ShieldOff from '@lucide/svelte/icons/shield-off';
  import { onMount } from 'svelte';
  import { disableTwoFactor, getTwoFactorStatus, regenerateRecoveryCodes } from '../lib/api';
  import { auth } from '../lib/auth.svelte';
  import { errorMessage, isUnauthorized } from '../lib/errors';
  import { rich, t, tn } from '../lib/i18n.svelte';
  import { router } from '../lib/router.svelte';
  import { toasts } from '../lib/toasts.svelte';
  import Alert from './Alert.svelte';
  import Card from './Card.svelte';
  import CodeInput from './CodeInput.svelte';
  import FormField from './FormField.svelte';
  import PasswordInput from './PasswordInput.svelte';
  import RecoveryCodes from './RecoveryCodes.svelte';
  import StatusPill from './StatusPill.svelte';
  import TwoFactorSetup from './TwoFactorSetup.svelte';

  type Mode = 'overview' | 'enable' | 'disable' | 'regenerate';

  /** Below this many recovery codes, new ones are suggested. */
  const FEW_CODES = 3;

  const id = $props.id();

  let mode = $state<Mode>('overview');
  let codesLeft = $state<number | null>(null);
  let password = $state('');
  let code = $state('');
  let recovery = $state(false);
  let newCodes = $state.raw<string[] | null>(null);
  let busy = $state(false);
  let failure = $state<string | null>(null);

  const enabled = $derived(auth.user?.twoFactorEnabled ?? false);
  const codesLeftParts = $derived(
    codesLeft === null
      ? []
      : rich(
          // The first text stays on the line of `tn(`: the translations test reads it there.
          tn('You have <strong>{count}</strong> unused recovery code.',
            'You have <strong>{count}</strong> unused recovery codes.',
            codesLeft,
          ),
        ),
  );

  $effect(() => router.guard(() => newCodes !== null));

  onMount(() => void refresh());

  async function refresh(): Promise<void> {
    try {
      const status = await getTwoFactorStatus();
      codesLeft = status.recoveryCodesLeft;
      auth.setTwoFactor(status.enabled);
    } catch {
      // Only the number of recovery codes is missing then.
      codesLeft = null;
    }
  }

  function open(next: Mode): void {
    mode = next;
    password = '';
    code = '';
    recovery = false;
    newCodes = null;
    failure = null;
  }

  function finish(): void {
    open('overview');
    void refresh();
  }

  async function confirm(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    if (busy) return;
    failure = null;
    if (!password || !code.trim()) {
      failure = t('Enter your password and a code.');
      return;
    }
    busy = true;
    try {
      if (mode === 'disable') {
        await disableTwoFactor(password, code);
        auth.setTwoFactor(false);
        toasts.success(t('Two-factor authentication turned off'));
        finish();
      } else {
        newCodes = await regenerateRecoveryCodes(password, code);
        password = '';
      }
    } catch (error) {
      if (!isUnauthorized(error)) failure = errorMessage(error);
      code = '';
    } finally {
      busy = false;
    }
  }
</script>

<Card title={t('Two-factor authentication')} description={t('A code from your phone, on top of your password')}>
  {#snippet actions()}
    <StatusPill tone={enabled ? 'ok' : 'warn'} label={enabled ? t('On') : t('Off')} />
  {/snippet}

  <div class="p-4 sm:p-5">
    {#if mode === 'enable'}
      <TwoFactorSetup
        oncancel={finish}
        ondone={() => {
          toasts.success(t('Two-factor authentication turned on'));
          finish();
        }}
      />
    {:else if newCodes}
      <RecoveryCodes codes={newCodes} ondone={finish} />
    {:else if mode !== 'overview'}
      <form class="max-w-md space-y-4" novalidate onsubmit={confirm}>
        <p class="text-sm text-muted">
          {#if mode === 'disable'}
            {t('Your password alone will be enough to sign in, and your recovery codes stop working.')}
          {:else}
            {t('You get ten new recovery codes, and the ones you have stop working.')}
          {/if}
        </p>
        {#if failure}
          <Alert>{failure}</Alert>
        {/if}
        <FormField id="{id}-password" label={t('Password')}>
          <PasswordInput
            id="{id}-password"
            autocomplete="current-password"
            required
            disabled={busy}
            bind:value={password}
          />
        </FormField>
        <CodeInput id="{id}-code" bind:value={code} bind:recovery switchable disabled={busy} />
        <div class="flex flex-wrap gap-2">
          <button type="submit" class="btn {mode === 'disable' ? 'btn-danger' : 'btn-primary'}" disabled={busy}>
            {#if busy}
              <LoaderCircle class="size-4 animate-spin" />
            {/if}
            {mode === 'disable' ? t('Turn off') : t('Generate new codes')}
          </button>
          <button type="button" class="btn btn-secondary" disabled={busy} onclick={() => open('overview')}>
            {t('Cancel')}
          </button>
        </div>
      </form>
    {:else if enabled}
      <div class="space-y-4">
        <p class="text-sm text-muted">
          {t('Signing in takes your password and a code from your authenticator app.')}
          {#if codesLeft !== null}
            {#each codesLeftParts as part, index (index)}
              {#if part.slot === 'strong'}<strong class="text-fg">{part.text}</strong>
              {:else}{part.text}{/if}
            {/each}
          {/if}
        </p>
        {#if codesLeft !== null && codesLeft < FEW_CODES}
          <Alert tone="warn">
            {t('Generate new recovery codes before you run out: they are how you get back in without your device.')}
          </Alert>
        {/if}
        <div class="flex flex-wrap gap-2">
          <button type="button" class="btn btn-secondary" onclick={() => open('regenerate')}>
            <KeyRound class="size-4" />
            {t('New recovery codes')}
          </button>
          <button type="button" class="btn btn-danger" onclick={() => open('disable')}>
            <ShieldOff class="size-4" />
            {t('Turn off')}
          </button>
        </div>
      </div>
    {:else}
      <div class="flex flex-wrap items-center justify-between gap-4">
        <p class="max-w-2xl min-w-0 text-sm text-muted">
          {t(
            'This account controls every server. With an authenticator app, a leaked or guessed password is not enough to take it over.',
          )}
        </p>
        <button type="button" class="btn btn-primary" onclick={() => open('enable')}>
          <ShieldCheck class="size-4" />
          {t('Turn on')}
        </button>
      </div>
    {/if}
  </div>
</Card>

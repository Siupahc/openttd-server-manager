<script lang="ts">
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import { onMount, untrack } from 'svelte';
  import { ApiError, enableTwoFactor, prepareTwoFactor, type TwoFactorSetup } from '../lib/api';
  import { auth } from '../lib/auth.svelte';
  import { errorMessage } from '../lib/errors';
  import { t } from '../lib/i18n.svelte';
  import { router } from '../lib/router.svelte';
  import Alert from './Alert.svelte';
  import CodeInput from './CodeInput.svelte';
  import FormField from './FormField.svelte';
  import PasswordInput from './PasswordInput.svelte';
  import QrCode from './QrCode.svelte';
  import RecoveryCodes from './RecoveryCodes.svelte';

  interface Props {
    /** The password, if it was entered just before. It is asked for otherwise. */
    knownPassword?: string;
    /** Translated by the caller; “Cancel” if left out. */
    cancelLabel?: string;
    oncancel: () => void;
    /** Called once it is enabled and the recovery codes are saved. */
    ondone: () => void;
  }

  /** Turns two-factor authentication on: password, QR code, recovery codes. */
  let { knownPassword = '', cancelLabel, oncancel, ondone }: Props = $props();

  const id = $props.id();

  let password = $state(untrack(() => knownPassword));
  let setup = $state.raw<TwoFactorSetup | null>(null);
  let code = $state('');
  let codes = $state.raw<string[] | null>(null);
  let busy = $state(false);
  let failure = $state<string | null>(null);

  /** The key as apps display it, in groups of four. */
  const groupedSecret = $derived(setup?.secret.match(/.{1,4}/g)?.join(' ') ?? '');

  $effect(() => router.guard(() => codes !== null));

  onMount(() => {
    if (password) void prepare();
  });

  async function prepare(): Promise<void> {
    if (busy) return;
    failure = null;
    if (!password) {
      failure = t('Enter your password.');
      return;
    }
    busy = true;
    try {
      setup = await prepareTwoFactor(password);
      password = '';
    } catch (error) {
      failure = errorMessage(error);
    } finally {
      busy = false;
    }
  }

  async function enable(): Promise<void> {
    if (busy) return;
    failure = null;
    if (!code.trim()) {
      failure = t('Enter the code your app shows.');
      return;
    }
    busy = true;
    try {
      codes = await enableTwoFactor(code);
      auth.setTwoFactor(true);
    } catch (error) {
      if (error instanceof ApiError && (error.status === 429 || error.status === 409)) {
        // The manager has dropped the key, or another tab replaced it.
        setup = null;
        failure = t('This key is no longer valid. Remove it from your app and start again.');
      } else {
        failure = errorMessage(error);
      }
      code = '';
    } finally {
      busy = false;
    }
  }

  function submit(event: SubmitEvent): void {
    event.preventDefault();
    void (setup ? enable() : prepare());
  }
</script>

{#if codes}
  <RecoveryCodes {codes} {ondone} />
{:else}
  <form class="space-y-4" novalidate onsubmit={submit}>
    {#if failure}
      <Alert>{failure}</Alert>
    {/if}

    {#if setup}
      <div class="flex flex-wrap items-start gap-4">
        <QrCode value={setup.uri} label={t('QR code for your authenticator app')} />
        <div class="min-w-0 flex-1 basis-56 space-y-3 text-sm text-muted">
          <p>
            {t(
              'Scan this with an authenticator app, such as Google Authenticator, Authy, Aegis or a password manager.',
            )}
          </p>
          <div>
            <p>{t('Cannot scan it? Enter this key, as a time-based one:')}</p>
            <code class="sunken mt-1 block rounded-lg p-2 font-mono text-xs break-words text-fg select-all">{groupedSecret}</code>
          </div>
        </div>
      </div>
      <CodeInput id="{id}-code" bind:value={code} disabled={busy} autofocus />
    {:else}
      <FormField id="{id}-password" label={t('Password')} hint={t('Confirm that it is you.')}>
        <PasswordInput
          id="{id}-password"
          autocomplete="current-password"
          required
          disabled={busy}
          bind:value={password}
        />
      </FormField>
    {/if}

    <div class="flex flex-wrap gap-2">
      <button type="submit" class="btn btn-primary" disabled={busy}>
        {#if busy}
          <LoaderCircle class="size-4 animate-spin" />
        {/if}
        {setup ? t('Turn on') : t('Continue')}
      </button>
      <button type="button" class="btn btn-secondary" disabled={busy} onclick={oncancel}>
        {cancelLabel ?? t('Cancel')}
      </button>
    </div>
  </form>
{/if}

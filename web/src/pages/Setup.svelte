<script lang="ts">
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import ShieldCheck from '@lucide/svelte/icons/shield-check';
  import Alert from '../components/Alert.svelte';
  import AuthLayout from '../components/AuthLayout.svelte';
  import FormField from '../components/FormField.svelte';
  import PasswordInput from '../components/PasswordInput.svelte';
  import TwoFactorSetup from '../components/TwoFactorSetup.svelte';
  import { ApiError } from '../lib/api';
  import { auth } from '../lib/auth.svelte';
  import { utf8Length } from '../lib/format';
  import { t } from '../lib/i18n.svelte';

  /** The account comes first, then the offer to protect it better. */
  type Step = 'account' | 'offer' | 'two-factor';

  type Field = 'token' | 'username' | 'password' | 'confirm';

  const USERNAME_PATTERN = /^[A-Za-z0-9._-]+$/;

  let step = $state<Step>('account');
  let setupToken = $state('');
  let username = $state('');
  let password = $state('');
  let confirm = $state('');
  let submitting = $state(false);
  let submitted = $state(false);
  let failure = $state<string | null>(null);
  let touched = $state<Partial<Record<Field, boolean>>>({});

  const errors = $derived.by((): Partial<Record<Field, string>> => {
    const result: Partial<Record<Field, string>> = {};
    if (auth.setupTokenRequired && setupToken.trim() === '') {
      result.token = t('Enter the one-time setup token from the container logs.');
    }
    const name = username.trim();
    if (name.length < 3 || name.length > 64) result.username = t('Use 3 to 64 characters.');
    else if (!USERNAME_PATTERN.test(name)) {
      result.username = t('Only letters, digits, “.”, “_” and “-” are allowed.');
    }
    if (password.length < 8) result.password = t('Use at least 8 characters.');
    else if (utf8Length(password) > 128) result.password = t('Use at most 128 bytes.');
    if (confirm !== password) result.confirm = t('The passwords do not match.');
    return result;
  });

  function shown(field: Field): string | undefined {
    return submitted || touched[field] ? errors[field] : undefined;
  }

  async function submit(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    submitted = true;
    failure = null;
    const invalid = Object.keys(errors)[0];
    if (invalid) {
      document.getElementById(`setup-${invalid}`)?.focus();
      return;
    }
    submitting = true;
    try {
      await auth.setup({
        username: username.trim(),
        password,
        setupToken: auth.setupTokenRequired ? setupToken.trim() : undefined,
      });
      step = 'offer';
    } catch (error) {
      failure = error instanceof ApiError ? error.message : String(error);
    } finally {
      submitting = false;
    }
  }
</script>

{#if step === 'account'}
  <AuthLayout
    title={t('Create admin account')}
    description={t('This account controls every server on this manager.')}
  >
    <form class="space-y-3" novalidate onsubmit={submit}>
      {#if failure}
        <Alert>{failure}</Alert>
      {/if}

      {#if auth.setupTokenRequired}
        <FormField
          id="setup-token"
          label={t('Setup token')}
          hint={t('Printed in the manager startup logs ({command}).', {
            command: 'docker compose logs openttd-manager',
          })}
          error={shown('token')}
        >
          <!-- svelte-ignore a11y_autofocus -->
          <input
            id="setup-token"
            class="input font-mono"
            autocomplete="one-time-code"
            autocapitalize="off"
            spellcheck="false"
            required
            autofocus
            placeholder={t('Paste the one-time token from logs')}
            aria-invalid={shown('token') !== undefined}
            aria-describedby="setup-token-help"
            bind:value={setupToken}
            onblur={() => (touched.token = setupToken !== '')}
          />
        </FormField>
      {/if}

      <FormField
        id="setup-username"
        label={t('Username')}
        hint={t('3–64 characters: letters, digits, . _ -')}
        error={shown('username')}
      >
        <!-- svelte-ignore a11y_autofocus -->
        <input
          id="setup-username"
          class="input"
          autocomplete="username"
          autocapitalize="off"
          spellcheck="false"
          required
          autofocus={!auth.setupTokenRequired}
          aria-invalid={shown('username') !== undefined}
          aria-describedby="setup-username-help"
          bind:value={username}
          onblur={() => (touched.username = username !== '')}
        />
      </FormField>

      <FormField
        id="setup-password"
        label={t('Password')}
        hint={t('At least 8 characters.')}
        error={shown('password')}
      >
        <PasswordInput
          id="setup-password"
          autocomplete="new-password"
          required
          invalid={shown('password') !== undefined}
          bind:value={password}
          onblur={() => (touched.password = password !== '')}
        />
      </FormField>

      <FormField id="setup-confirm" label={t('Confirm password')} error={shown('confirm')}>
        <PasswordInput
          id="setup-confirm"
          autocomplete="new-password"
          required
          invalid={shown('confirm') !== undefined}
          bind:value={confirm}
          onblur={() => (touched.confirm = confirm !== '')}
        />
      </FormField>

      <button type="submit" class="btn btn-primary w-full !py-2" disabled={submitting}>
        {#if submitting}
          <LoaderCircle class="size-4 animate-spin" />
          {t('Creating account…')}
        {:else}
          {t('Create account')}
        {/if}
      </button>
    </form>
  </AuthLayout>
{:else}
  <AuthLayout
    title={t('Protect your account')}
    description={t('Two-factor authentication asks for a code from your phone when you sign in.')}
  >
    {#if step === 'offer'}
      <div class="space-y-3">
        <p class="text-sm text-muted">
          {t(
            'This account controls every server. With an authenticator app, a leaked or guessed password is not enough to take it over.',
          )}
          {t('It takes a minute.')}
        </p>
        <button type="button" class="btn btn-primary w-full !py-2" onclick={() => (step = 'two-factor')}>
          <ShieldCheck class="size-4" />
          {t('Set up two-factor')}
        </button>
        <button type="button" class="btn btn-secondary w-full !py-2" onclick={() => auth.finishSetup()}>
          {t('Skip for now')}
        </button>
      </div>
    {:else}
      <TwoFactorSetup
        knownPassword={password}
        cancelLabel={t('Skip for now')}
        oncancel={() => auth.finishSetup()}
        ondone={() => auth.finishSetup()}
      />
    {/if}
  </AuthLayout>
{/if}

<script lang="ts">
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import Alert from '../components/Alert.svelte';
  import AuthLayout from '../components/AuthLayout.svelte';
  import CodeInput from '../components/CodeInput.svelte';
  import FormField from '../components/FormField.svelte';
  import PasswordInput from '../components/PasswordInput.svelte';
  import { ApiError } from '../lib/api';
  import { auth } from '../lib/auth.svelte';
  import { t } from '../lib/i18n.svelte';

  let username = $state('');
  let password = $state('');
  let code = $state('');
  let recovery = $state(false);
  /** Whether the password was right and the account wants a code too. */
  let codeRequired = $state(false);
  let submitting = $state(false);
  let failure = $state<string | null>(null);

  function describe(error: unknown): string {
    if (!(error instanceof ApiError)) return String(error);
    if (error.code === 'INVALID_CREDENTIALS') return t('Invalid username or password.');
    return error.message;
  }

  function back(): void {
    codeRequired = false;
    recovery = false;
    code = '';
    password = '';
    failure = null;
  }

  async function submit(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    if (submitting) return;
    failure = null;
    if (!username.trim() || !password) {
      failure = t('Enter your username and password.');
      return;
    }
    if (codeRequired && !code.trim()) {
      failure = t('Enter the code.');
      return;
    }
    submitting = true;
    try {
      await auth.login({ username: username.trim(), password, code: codeRequired ? code : undefined });
    } catch (error) {
      if (!codeRequired && error instanceof ApiError && error.code === 'TWO_FACTOR_REQUIRED') {
        codeRequired = true;
      } else {
        failure = describe(error);
        code = '';
      }
    } finally {
      submitting = false;
    }
  }
</script>

<AuthLayout
  title={codeRequired ? t('Two-factor authentication') : t('Sign in')}
  description={codeRequired
    ? t('One more step to sign in as {username}.', { username: username.trim() })
    : t('Manage your OpenTTD dedicated servers.')}
>
  <form class="space-y-3" novalidate onsubmit={submit}>
    {#if failure}
      <Alert>{failure}</Alert>
    {:else if auth.notice}
      <Alert tone="warn">{auth.notice}</Alert>
    {/if}

    {#if codeRequired}
      <CodeInput id="login-code" bind:value={code} bind:recovery switchable autofocus />
    {:else}
      <FormField id="login-username" label={t('Username')}>
        <!-- svelte-ignore a11y_autofocus -->
        <input
          id="login-username"
          class="input"
          autocomplete="username"
          autocapitalize="off"
          spellcheck="false"
          required
          autofocus
          bind:value={username}
        />
      </FormField>

      <FormField id="login-password" label={t('Password')}>
        <PasswordInput
          id="login-password"
          autocomplete="current-password"
          required
          bind:value={password}
        />
      </FormField>
    {/if}

    <button type="submit" class="btn btn-primary w-full !py-2" disabled={submitting || auth.signingOut}>
      {#if submitting}
        <LoaderCircle class="size-4 animate-spin" />
        {t('Signing in…')}
      {:else}
        {t('Sign in')}
      {/if}
    </button>
    {#if codeRequired}
      <button type="button" class="btn btn-secondary w-full !py-2" disabled={submitting} onclick={back}>
        {t('Back')}
      </button>
    {/if}
  </form>
</AuthLayout>

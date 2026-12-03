<script lang="ts">
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import Alert from '../components/Alert.svelte';
  import AuthLayout from '../components/AuthLayout.svelte';
  import FormField from '../components/FormField.svelte';
  import PasswordInput from '../components/PasswordInput.svelte';
  import { ApiError } from '../lib/api';
  import { auth } from '../lib/auth.svelte';

  let username = $state('');
  let password = $state('');
  let submitting = $state(false);
  let failure = $state<string | null>(null);

  function describe(error: unknown): string {
    if (!(error instanceof ApiError)) return String(error);
    if (error.status === 429) {
      return 'Too many sign-in attempts. Wait a few minutes before trying again.';
    }
    if (error.status === 401) return 'Invalid username or password.';
    return error.message;
  }

  async function submit(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    failure = null;
    if (!username.trim() || !password) {
      failure = 'Enter your username and password.';
      return;
    }
    submitting = true;
    try {
      await auth.login({ username: username.trim(), password });
    } catch (error) {
      failure = describe(error);
    } finally {
      submitting = false;
    }
  }
</script>

<AuthLayout title="Sign in" description="Manage your OpenTTD dedicated servers.">
  <form class="space-y-3" novalidate onsubmit={submit}>
    {#if failure}
      <Alert>{failure}</Alert>
    {:else if auth.notice}
      <Alert tone="warn">{auth.notice}</Alert>
    {/if}

    <FormField id="login-username" label="Username">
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

    <FormField id="login-password" label="Password">
      <PasswordInput
        id="login-password"
        autocomplete="current-password"
        required
        bind:value={password}
      />
    </FormField>

    <button type="submit" class="btn btn-primary w-full !py-2" disabled={submitting || auth.signingOut}>
      {#if submitting}
        <LoaderCircle class="size-4 animate-spin" />
        Signing in…
      {:else}
        Sign in
      {/if}
    </button>
  </form>
</AuthLayout>

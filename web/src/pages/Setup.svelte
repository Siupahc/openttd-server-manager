<script lang="ts">
  import LoaderCircle from '@lucide/svelte/icons/loader-circle';
  import Alert from '../components/Alert.svelte';
  import AuthLayout from '../components/AuthLayout.svelte';
  import FormField from '../components/FormField.svelte';
  import PasswordInput from '../components/PasswordInput.svelte';
  import { ApiError } from '../lib/api';
  import { auth } from '../lib/auth.svelte';
  import { utf8Length } from '../lib/format';

  type Field = 'token' | 'username' | 'password' | 'confirm';

  const USERNAME_PATTERN = /^[A-Za-z0-9._-]+$/;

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
      result.token = 'Enter the one-time setup token from the container logs.';
    }
    const name = username.trim();
    if (name.length < 3 || name.length > 64) result.username = 'Use 3 to 64 characters.';
    else if (!USERNAME_PATTERN.test(name)) {
      result.username = 'Only letters, digits, “.”, “_” and “-” are allowed.';
    }
    if (password.length < 8) result.password = 'Use at least 8 characters.';
    else if (utf8Length(password) > 128) result.password = 'Use at most 128 bytes.';
    if (confirm !== password) result.confirm = 'The passwords do not match.';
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
    } catch (error) {
      failure = error instanceof ApiError ? error.message : String(error);
    } finally {
      submitting = false;
    }
  }
</script>

<AuthLayout
  title="Create admin account"
  description="This account controls every server on this manager."
>
  <form class="space-y-3" novalidate onsubmit={submit}>
    {#if failure}
      <Alert>{failure}</Alert>
    {/if}

    {#if auth.setupTokenRequired}
      <FormField
        id="setup-token"
        label="Setup token"
        hint="Printed in the manager startup logs (docker compose logs openttd-manager)."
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
          placeholder="Paste the one-time token from logs"
          aria-invalid={shown('token') !== undefined}
          aria-describedby="setup-token-help"
          bind:value={setupToken}
          onblur={() => (touched.token = setupToken !== '')}
        />
      </FormField>
    {/if}

    <FormField
      id="setup-username"
      label="Username"
      hint="3–64 characters: letters, digits, . _ -"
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

    <FormField id="setup-password" label="Password" hint="At least 8 characters." error={shown('password')}>
      <PasswordInput
        id="setup-password"
        autocomplete="new-password"
        required
        invalid={shown('password') !== undefined}
        bind:value={password}
        onblur={() => (touched.password = password !== '')}
      />
    </FormField>

    <FormField id="setup-confirm" label="Confirm password" error={shown('confirm')}>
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
        Creating account…
      {:else}
        Create account
      {/if}
    </button>
  </form>
</AuthLayout>

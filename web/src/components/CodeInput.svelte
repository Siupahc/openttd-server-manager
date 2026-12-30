<script lang="ts">
  import { t } from '../lib/i18n.svelte';
  import FormField from './FormField.svelte';

  interface Props {
    id: string;
    value: string;
    /** Whether a recovery code is entered instead of one of the app. */
    recovery?: boolean;
    /** Whether to offer switching between the two. */
    switchable?: boolean;
    disabled?: boolean;
    autofocus?: boolean;
  }

  /** The second factor: a 6-digit code of an authenticator app, or a recovery code. */
  let {
    id,
    value = $bindable(),
    recovery = $bindable(false),
    switchable = false,
    disabled = false,
    autofocus = false,
  }: Props = $props();

  function toggle(): void {
    recovery = !recovery;
    value = '';
    document.getElementById(id)?.focus();
  }
</script>

<div>
  <FormField
    {id}
    label={recovery ? t('Recovery code') : t('Authentication code')}
    hint={recovery
      ? t('One of the codes you saved. Each works once.')
      : t('The 6-digit code your authenticator app shows.')}
  >
    <!-- svelte-ignore a11y_autofocus -->
    <input
      {id}
      class="input font-mono"
      autocomplete={recovery ? 'off' : 'one-time-code'}
      inputmode={recovery ? 'text' : 'numeric'}
      autocapitalize={recovery ? 'characters' : 'off'}
      spellcheck="false"
      placeholder={recovery ? 'XXXX-XXXX-XXXX-XXXX' : '123456'}
      maxlength={recovery ? 32 : 10}
      required
      {disabled}
      {autofocus}
      aria-describedby="{id}-help"
      bind:value
    />
  </FormField>
  {#if switchable}
    <button
      type="button"
      class="mt-1 text-xs text-info-fg underline underline-offset-2"
      {disabled}
      onclick={toggle}
    >
      {recovery ? t('Use the authenticator app') : t('Lost your device? Use a recovery code')}
    </button>
  {/if}
</div>

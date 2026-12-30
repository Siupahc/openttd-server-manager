<script lang="ts">
  import Eye from '@lucide/svelte/icons/eye';
  import EyeOff from '@lucide/svelte/icons/eye-off';
  import { t } from '../lib/i18n.svelte';

  interface Props {
    id: string;
    value: string;
    autocomplete: 'current-password' | 'new-password' | 'off';
    invalid?: boolean;
    required?: boolean;
    placeholder?: string;
    disabled?: boolean;
    onblur?: () => void;
  }

  let {
    id,
    value = $bindable(),
    autocomplete,
    invalid = false,
    required,
    placeholder,
    disabled = false,
    onblur,
  }: Props = $props();

  let visible = $state(false);
</script>

<div class="relative">
  <input
    {id}
    type={visible ? 'text' : 'password'}
    class="input pr-10"
    {autocomplete}
    {required}
    {placeholder}
    {disabled}
    {onblur}
    spellcheck="false"
    autocapitalize="off"
    aria-invalid={invalid}
    aria-describedby="{id}-help"
    bind:value
  />
  <button
    type="button"
    class="absolute inset-y-0 right-0 flex items-center px-3 text-subtle hover:text-fg"
    aria-label={visible ? t('Hide password') : t('Show password')}
    aria-pressed={visible}
    onclick={() => (visible = !visible)}
  >
    {#if visible}
      <EyeOff class="size-4" />
    {:else}
      <Eye class="size-4" />
    {/if}
  </button>
</div>

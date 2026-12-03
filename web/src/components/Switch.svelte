<script lang="ts">
  interface Props {
    checked: boolean;
    onchange: (checked: boolean) => void;
    id?: string;
    /** Id of the element naming the switch. */
    labelledby: string;
    describedby?: string;
    disabled?: boolean;
  }

  let { checked, onchange, id, labelledby, describedby, disabled = false }: Props = $props();
</script>

<button
  {id}
  type="button"
  role="switch"
  aria-checked={checked}
  aria-labelledby={labelledby}
  aria-describedby={describedby}
  {disabled}
  class="inline-flex h-6 w-11 shrink-0 items-center rounded-full border px-0.5 transition-colors disabled:cursor-not-allowed disabled:opacity-50 {checked
    ? 'border-emerald-400/60 bg-emerald-600'
    : 'border-zinc-600 bg-zinc-800'}"
  onclick={() => onchange(!checked)}
>
  <span
    class="size-4.5 rounded-full shadow transition-transform motion-reduce:transition-none {checked
      ? 'translate-x-5 bg-white'
      : 'translate-x-0 bg-zinc-400'}"
  ></span>
</button>

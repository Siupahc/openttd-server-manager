<script lang="ts">
  import logoUrl from '../assets/logo.png';

  let { class: className = 'size-9' }: { class?: string } = $props();
</script>

<img src={logoUrl} alt="" aria-hidden="true" class={className} />

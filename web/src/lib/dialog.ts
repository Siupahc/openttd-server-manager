import { tick } from 'svelte';

/** The page heading, which receives the focus when nothing better can. */
export function focusPageTitle(): void {
  document.getElementById('page-title')?.focus({ preventScroll: true });
}

/**
 * Attachment opening a `<dialog>` as a modal, with its focus trap and inert
 * background. Closing it gives the focus back to the control that opened it.
 */
export function showModal(dialog: HTMLDialogElement): () => void {
  const opener = document.activeElement;
  dialog.showModal();
  return () => {
    dialog.close();
    // The opener may be disabled until the DOM has settled, or be gone for good.
    void tick().then(() => {
      if (document.activeElement && document.activeElement !== document.body) return;
      if (opener instanceof HTMLElement && opener.isConnected && !opener.matches(':disabled')) opener.focus();
      else focusPageTitle();
    });
  };
}

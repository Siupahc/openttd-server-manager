/** Turning thrown values into what the UI shows. */
import { ApiError } from './api';
import { msg, t } from './i18n.svelte';

/**
 * Messages the manager answers with that are the same every time. Its other
 * messages name what went wrong in detail and stay in English.
 */
export const MANAGER_MESSAGES: readonly string[] = [
  msg('invalid username or password'),
  msg('authentication required'),
  msg('Wrong password.'),
  msg('Too many attempts. Wait a minute before trying again.'),
  msg('Too many wrong codes. Wait a few minutes, or use a recovery code.'),
  msg('too many setup attempts, try again later'),
  msg('invalid setup token; check the manager startup logs for the one-time setup token'),
  msg('an account is already configured'),
  msg('two-factor code required'),
  msg('internal server error'),
  msg('request body is too large'),
  msg('resource not found'),
  msg('server not found'),
  msg('server is not running'),
  msg('admin connection unavailable'),
  msg('the release server could not be reached'),
  msg('the BaNaNaS content service failed or could not be reached'),
];

export function errorMessage(error: unknown): string {
  // A message without a translation, which is most of the manager's, is returned as it is.
  return t(error instanceof Error ? error.message : String(error));
}

/** An expired session already sends the user back to the sign in page. */
export function isUnauthorized(error: unknown): boolean {
  return error instanceof ApiError && error.status === 401;
}

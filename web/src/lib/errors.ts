/** Turning thrown values into what the UI shows. */
import { ApiError } from './api';

export function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

/** An expired session already sends the user back to the sign in page. */
export function isUnauthorized(error: unknown): boolean {
  return error instanceof ApiError && error.status === 401;
}

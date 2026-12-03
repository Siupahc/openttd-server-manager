/** Server changes whose result feeds the live store. */
import { updateServer, type ServerView, type UpdateServerRequest } from './api';
import { servers } from './servers.svelte';

export async function saveMetadata(id: string, request: UpdateServerRequest): Promise<ServerView> {
  const since = servers.mark();
  const server = await updateServer(id, request);
  servers.upsert(server, since);
  return server;
}

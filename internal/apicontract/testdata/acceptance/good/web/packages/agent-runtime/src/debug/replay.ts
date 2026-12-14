declare function apiFetch(url: string, init?: { method?: string }): Promise<unknown>;

export async function replayDebugSession() {
  return apiFetch('/api/debug/replay', { method: 'POST' });
}

declare function apiFetch(url: string, init?: { method?: string }): Promise<{ json(): Promise<unknown> }>;
declare function buildAgentUrl(path: string): string;

export interface Session {
  id: string;
}

export async function getSession(id: string): Promise<Session> {
  const url = buildAgentUrl(`/api/sessions/${id}`);
  const res = await apiFetch(url, { method: 'GET' });
  return (await res.json()) as Session;
}

export async function undeclaredCall() {
  return apiFetch('/api/does-not-exist', { method: 'DELETE' });
}

export async function unauthorizedDebugCall() {
  return apiFetch('/api/debug/replay', { method: 'POST' });
}

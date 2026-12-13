declare function apiFetch(url: string, init?: { method?: string }): Promise<{ json(): Promise<unknown> }>;
declare function buildAgentUrl(path: string): string;
declare function parseSession(raw: unknown): Session;

export interface Session {
  id: string;
}

export async function getSession(id: string): Promise<Session> {
  const url = buildAgentUrl(`/api/sessions/${id}`);
  const res = await apiFetch(url, { method: 'GET' });
  return parseSession(await res.json());
}

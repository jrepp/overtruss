interface Session {
  id: string;
}

function parseSession(raw: unknown): Session {
  if (typeof raw !== "object" || raw === null || !("id" in raw)) {
    throw new Error("invalid session");
  }
  return raw as Session;
}

export async function getSession(res: Response): Promise<Session> {
  const raw = (await res.json()) as unknown;
  return parseSession(raw);
}

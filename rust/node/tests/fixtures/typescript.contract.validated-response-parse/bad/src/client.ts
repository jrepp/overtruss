interface Session {
  id: string;
}

export async function getSession(res: Response): Promise<Session> {
  return (await res.json()) as Session;
}

export function send({ to, subject, body, cc }: { to: string; subject: string; body: string; cc: string }) {}
export const retry = (fn, tries, ...rest) => fn(tries, rest);
export type Sig = (a: number, b: number, c: number, d: number) => void;

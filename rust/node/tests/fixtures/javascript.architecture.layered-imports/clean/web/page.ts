export type Page = { title: string };
export const fetchPage = async () => (await fetch('/page')).json();

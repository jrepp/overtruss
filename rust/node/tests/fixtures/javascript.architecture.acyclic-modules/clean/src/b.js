export const b = async () => (await import('./a.js')).a;

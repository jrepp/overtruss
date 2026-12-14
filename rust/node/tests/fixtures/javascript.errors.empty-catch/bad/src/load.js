export function load(text) {
  try {
    return JSON.parse(text);
  } catch {}
  try {
    return JSON.parse(text.trim());
  } catch (error) {
    // ignore
  }
  return null;
}

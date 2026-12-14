export function load(text, log) {
  try {
    return JSON.parse(text);
  } catch (error) {
    log(error);
  }
  return null;
}

export async function bypassFrontDoor() {
  return fetch('/api/sessions', { method: 'GET' });
}

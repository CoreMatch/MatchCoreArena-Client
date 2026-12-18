// Go owns authorization and retries. Discard results queued by a previous UI session.
let generation = 0;
let connected = false;

export function setConnected(value: boolean) {
  generation++;
  connected = value;
}

export async function authFetch<T>(call: () => Promise<T>): Promise<T> {
  const start = generation;
  if (!connected) throw new Error('SamuelClient disconnected');
  const value = await call();
  if (generation !== start) throw new Error('SamuelClient disconnected');
  return value;
}

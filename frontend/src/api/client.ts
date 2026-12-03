// G36-C2: thin typed fetch client over the FastAPI surface. The types come
// from the generated schema (regen with `npm run gen-api` whenever the API
// changes); helpers are added per surface as the module split lands (C3/C4),
// never speculatively. First-party API: bodies are validated by the backend
// contract owner, not re-validated client-side.
import type { paths } from "./schema";

type ErrorEnvelope = { error?: { code?: string; message?: string } };

async function jsonFetch<T>(path: string, init?: RequestInit): Promise<T> {
  const resp = await fetch(path, init ?? {});
  if (!resp.ok) {
    const body = (await resp.json().catch(() => ({}))) as ErrorEnvelope;
    const err = new Error(body?.error?.message ?? `HTTP ${resp.status} for ${path}`);
    throw Object.assign(err, { status: resp.status });
  }
  return (await resp.json()) as T;
}

// concrete aliases per surface: paths[...]["get"]["responses"][200] keeps the
// helper decoupled from FastAPI's auto-derived operation ids.
export type ConfigPayload =
  paths["/api/config"]["get"]["responses"][200]["content"]["application/json"];
export type RoomsPayload =
  paths["/api/rooms"]["get"]["responses"][200]["content"]["application/json"];
export type MessagesPayload =
  paths["/api/messages"]["get"]["responses"][200]["content"]["application/json"];

export function loadConfig(): Promise<ConfigPayload> {
  return jsonFetch("/api/config");
}

export function loadRooms(): Promise<RoomsPayload> {
  return jsonFetch("/api/rooms");
}

export function loadMessages(): Promise<MessagesPayload> {
  return jsonFetch("/api/messages");
}

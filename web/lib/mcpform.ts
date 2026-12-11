import type { McpInput } from './types';

/** One variable of a command server. `saved` is true when its value is already kept, encrypted. */
export interface EnvRow {
  id: number;
  name: string;
  value: string;
  saved: boolean;
}

/** The arguments the form's box holds, one per line; blank lines are dropped. */
export function parseArgs(text: string): string[] {
  return text
    .split('\n')
    .map((l) => l.trim())
    .filter(Boolean);
}

/** Names used on more than one row. */
export function duplicateNames(rows: EnvRow[]): string[] {
  const seen = new Set<string>();
  const dup = new Set<string>();
  for (const r of rows) {
    const n = r.name.trim();
    if (!n) continue;
    if (seen.has(n)) dup.add(n);
    seen.add(n);
  }
  return [...dup];
}

/**
 * The variables to send. A row left out is dropped on the server; a saved row with an empty value
 * is sent empty, which keeps what is saved.
 */
export function envToSend(rows: EnvRow[]): Record<string, string> {
  const out: Record<string, string> = {};
  for (const r of rows) {
    const name = r.name.trim();
    if (!name) continue;
    if (r.value !== '' || r.saved) out[name] = r.value;
  }
  return out;
}

export function commandInput(command: string, argsText: string, rows: EnvRow[]): McpInput {
  return { type: 'stdio', command: command.trim(), args: parseArgs(argsText), env: envToSend(rows) };
}

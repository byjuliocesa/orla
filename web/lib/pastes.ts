/** A long text pasted into the prompt: the box shows a short token, the agent gets the text. */
export interface Paste {
  id: number;
  text: string;
}

/** Pastes of at least this many lines, or this many characters, become a token. */
export const PASTE_LINES = 6;
export const PASTE_CHARS = 1000;

export const lineCount = (text: string) => text.replace(/\n+$/, '').split('\n').length;

export const shouldCollapse = (text: string) => lineCount(text) >= PASTE_LINES || text.length >= PASTE_CHARS;

/** [Pasted text #1 +12 lines]: the extra lines, as Claude Code writes it. */
export const tokenOf = (p: Paste) => {
  const more = lineCount(p.text) - 1;
  return `[Pasted text #${p.id}${more > 0 ? ` +${more} ${more === 1 ? 'line' : 'lines'}` : ''}]`;
};

export const nextId = (pastes: Paste[]) => pastes.reduce((m, p) => Math.max(m, p.id), 0) + 1;

/** The pastes whose token is still in the prompt: deleting the token drops the paste. */
export const inPrompt = (prompt: string, pastes: Paste[]) => pastes.filter((p) => prompt.includes(tokenOf(p)));

/** The prompt as the agent gets it: every token replaced by its whole text. */
export function expandPastes(prompt: string, pastes: Paste[]): string {
  let out = prompt;
  // split/join, not replace: the pasted text may hold $& and the like.
  for (const p of pastes) out = out.split(tokenOf(p)).join(p.text);
  return out;
}

/** A secret's name as it is saved: typed in any case, kept in capitals. */
export const secretName = (typed: string): string => typed.trim().toUpperCase();

/** Why a name cannot be saved, or '' when it can. */
export function nameProblem(typed: string, taken: string[]): string {
  const name = secretName(typed);
  if (!name) return 'Name it.';
  if (!/^[A-Z_][A-Z0-9_]*$/.test(name)) return 'Only A-Z, 0-9 and _, not starting with a digit.';
  if (taken.includes(name)) return `${name} already exists.`;
  return '';
}

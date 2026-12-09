import { useState } from 'react';
import { lineCount, tokenOf, type Paste } from '@/lib/pastes';
import { ChevronRight, Cross } from './Icons';
import { Tooltip } from './Tooltip';

/**
 * The long texts pasted into the prompt, above it: each a chip that opens to show the text and
 * has a button to remove it. The prompt holds the token; the agent gets the text.
 */
export function PasteTray({ pastes, remove }: { pastes: Paste[]; remove: (id: number) => void }) {
  const [open, setOpen] = useState<number | null>(null);
  if (pastes.length === 0) return null;
  return (
    <ul className="paste-tray" aria-label="Pasted texts">
      {pastes.map((p) => {
        const lines = lineCount(p.text);
        const shown = open === p.id;
        return (
          <li key={p.id} className="paste" data-open={shown || undefined}>
            <div className="paste-chip">
              <Tooltip label={shown ? 'Fold the text' : 'Show the text'} side="top">
                <button type="button" className="paste-open" aria-expanded={shown} aria-label={`${tokenOf(p)}, ${shown ? 'fold' : 'show'} the text`} onClick={() => setOpen(shown ? null : p.id)}>
                  <ChevronRight />
                  <span className="paste-name">Pasted text #{p.id}</span>
                  <span className="paste-meta">{lines === 1 ? '1 line' : `${lines} lines`}</span>
                </button>
              </Tooltip>
              <Tooltip label="Remove" side="top">
                <button type="button" className="paste-remove" aria-label={`Remove pasted text #${p.id}`} onClick={() => remove(p.id)}>
                  <Cross />
                </button>
              </Tooltip>
            </div>
            {shown && <pre className="paste-text">{p.text}</pre>}
          </li>
        );
      })}
    </ul>
  );
}

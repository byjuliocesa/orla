import { useCallback, useEffect, useState } from 'react';
import { api } from './api';

// The models the account can use, as Claude Code lists them. A family ("opus") runs its newest
// version; a version ("claude-opus-5-5") stays what it is.

export interface Model {
  id: string;
  name: string;
  /** The version a family runs now. */
  resolved?: string;
}
export interface ModelList {
  families: Model[];
  versions: Model[];
  /** The Claude Code that gave the list, and a release of it newer than that one. */
  cli?: string;
  newer?: string;
  /** Claude Code did not answer: this is the list Orla carries. */
  reserve?: boolean;
}

const LONG = '[1m]';
const plain = (id: string) => id.replace(LONG, '');
const title = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

export const isVersion = (id: string) => !/^[a-z]+$/.test(plain(id));

/** opus, of either opus or claude-opus-5-5. */
export function familyOf(id: string): string | undefined {
  return isVersion(id) ? /^claude-([a-z]+)-\d/.exec(id)?.[1] : plain(id);
}

/** 5.5, of claude-opus-5-5; an id of another shape, whole. */
export function versionOf(id = ''): string {
  const m = /^claude-[a-z]+-(\d+)(?:-(\d{1,2}))?(?:-\d{8})?$/.exec(plain(id));
  return m ? `${m[1]}${m[2] ? `.${m[2]}` : ''}${id.endsWith(LONG) ? ' 1M' : ''}` : id;
}

export const familyTitle = (m: Model) => title(plain(m.id));

/** What a model is called on screen: a family with the version it runs, a version by its name. */
export function modelLabel(id: string, list?: ModelList | null): string {
  const family = list?.families.find((m) => m.id === id);
  if (family) return `${familyTitle(family)} ${versionOf(family.resolved)}`.trim();
  const listed = list?.versions.find((m) => m.id === id);
  if (listed) return listed.name;
  if (!isVersion(id)) return familyTitle({ id, name: id });
  const name = familyOf(id);
  return name && versionOf(id) !== id ? `${title(name)} ${versionOf(id)}` : id;
}

const KEPT = 'orla.models';

function kept(): ModelList | null {
  try {
    const l = JSON.parse(localStorage.getItem(KEPT) ?? 'null') as ModelList | null;
    return Array.isArray(l?.families) && Array.isArray(l?.versions) ? l : null;
  } catch {
    return null;
  }
}

export interface Models {
  /** Null until the first answer. */
  list: ModelList | null;
  failed: boolean;
  asking: boolean;
  /** Asks Orla; now makes it ask Claude Code again. */
  load: (now?: boolean) => void;
}

/** The list, starting from the last one this browser saw, so the names are there at once. */
export function useModels(): Models {
  const [list, setList] = useState(kept);
  const [failed, setFailed] = useState(false);
  const [asking, setAsking] = useState(false);
  const load = useCallback((now?: boolean) => {
    setAsking(true);
    api
      .models(now)
      .then(
        (l) => {
          setList(l);
          setFailed(false);
          try {
            localStorage.setItem(KEPT, JSON.stringify(l));
          } catch {}
        },
        () => setFailed(true),
      )
      .finally(() => setAsking(false));
  }, []);
  useEffect(() => load(), [load]);
  return { list, failed, asking, load };
}

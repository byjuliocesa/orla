import { useCallback, useEffect, useRef, useState } from 'react';
import { api, Unauthorized } from './api';

/** What a restart of Orla cuts. */
export interface Activity {
  id: string;
  kind: 'run' | 'terminal';
}

export interface UpdateStatus {
  /** The version running; empty in a build from source, which gets no updates. */
  current: string;
  /** On disk already, waiting for a restart. */
  installed?: string;
  latest?: string;
  /** The release's page on GitHub. */
  notes?: string;
  available: boolean;
  state: 'idle' | 'downloading' | 'restarting';
  /** Orla runs as a systemd user service, so it can restart itself. */
  restarts: boolean;
  unit?: string;
  error?: string;
  running: Activity[];
}

/** What the owner loses by restarting now, or nothing. */
export function interruption(running: Activity[]): string {
  const runs = running.filter((a) => a.kind === 'run').length;
  const terminals = running.length - runs;
  const out: string[] = [];
  if (runs) out.push(runs === 1 ? '1 run stops and goes on by itself after the restart.' : `${runs} runs stop and go on by themselves after the restart.`);
  if (terminals) out.push(terminals === 1 ? '1 terminal closes, with what is running in it.' : `${terminals} terminals close, with what is running in them.`);
  return out.join(' ');
}

const HOUR = 3_600_000;
// The service has 30 seconds to stop and starts right after.
const RETURN = 90_000;

export interface Update {
  status: UpdateStatus | null;
  /** The restart took longer than it should. */
  lost: boolean;
  checking: boolean;
  check: () => Promise<void>;
  refresh: () => Promise<UpdateStatus>;
  apply: (interrupt: string[]) => Promise<void>;
}

/** Follows the update: asks hourly, every second while one is going, and reloads into the new version. */
export function useUpdate(): Update {
  const [status, setStatus] = useState<UpdateStatus | null>(null);
  const [checking, setChecking] = useState(false);
  const [lost, setLost] = useState(false);
  const restartingFrom = useRef<string | null>(null);

  const take = useCallback((s: UpdateStatus) => {
    if (restartingFrom.current !== null && s.current !== restartingFrom.current) {
      location.reload();
      return s;
    }
    restartingFrom.current = s.state === 'restarting' ? s.current : null;
    setStatus(s);
    return s;
  }, []);
  const refresh = useCallback(() => api.update().then(take), [take]);

  useEffect(() => {
    const load = () => void api.update('cached').then(take, () => {});
    // What is known shows before GitHub answers.
    void refresh().then(load, () => {});
    const t = window.setInterval(load, HOUR);
    return () => window.clearInterval(t);
  }, [refresh, take]);

  const state = status?.state ?? 'idle';
  useEffect(() => {
    if (state === 'idle') return;
    const since = Date.now();
    setLost(false);
    const t = window.setInterval(() => {
      refresh().catch((e) => {
        if (e instanceof Unauthorized) location.reload();
      });
      if (state === 'restarting' && Date.now() - since > RETURN) setLost(true);
    }, 1000);
    return () => window.clearInterval(t);
  }, [state, refresh]);

  const check = useCallback(async () => {
    setChecking(true);
    try {
      take(await api.update('now'));
    } finally {
      setChecking(false);
    }
  }, [take]);
  const apply = useCallback(async (interrupt: string[]) => void take(await api.applyUpdate(interrupt)), [take]);

  return { status, lost, checking, check, refresh, apply };
}

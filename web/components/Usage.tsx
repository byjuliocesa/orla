import { useCallback, useEffect, useRef, useState } from 'react';
import { api, type PlanLimits } from '@/lib/api';
import type { AccountList } from '@/lib/types';
import { Check, UserIcon } from './Icons';
import { toast } from './Toast';
import { Tooltip } from './Tooltip';

export const NAMES: Record<string, string> = { five_hour: '5-hour limit', seven_day: 'Weekly · all models', seven_day_opus: 'Weekly · Opus', seven_day_sonnet: 'Weekly · Sonnet' };
const ORDER = ['five_hour', 'seven_day', 'seven_day_opus', 'seven_day_sonnet'];

// The windows beside the send button, with the short label each carries there.
const SHOWN: Record<string, string> = { five_hour: '5h', seven_day: '7d' };

export const percent = (used: number) => Math.round(used * 100);
export const tone = (used: number) => (percent(used) >= 90 ? 'fail' : percent(used) >= 75 ? 'wait' : 'ok');

export function resets(at: number | undefined, name: string): string {
  if (!at) return '';
  const d = new Date(at * 1000);
  const time = d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
  return name === 'five_hour' ? `Resets at ${time}` : `Resets ${d.toLocaleDateString([], { weekday: 'short' })} ${time}`;
}

/**
 * How much of the plan is used, as Claude Code last reported it: a ring and a percentage for the
 * 5-hour and the weekly windows, and on a click every window with its reset. Only runs report it,
 * so it is as of the last run. With more than one account, the panel also picks the one to run on.
 */
export function UsageRing({ refreshKey, account = '', onPick }: { refreshKey?: unknown; account?: string; onPick: (id: string) => Promise<void> }) {
  const [list, setList] = useState<AccountList | null>(null);
  const [picking, setPicking] = useState(false);
  const [plan, setPlan] = useState<PlanLimits | null>(null);
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);

  const load = useCallback(() => {
    api.limits(account).then(setPlan, () => {});
  }, [account]);
  useEffect(load, [load, refreshKey, open]);
  useEffect(() => {
    const t = setInterval(load, 60_000);
    return () => clearInterval(t);
  }, [load]);

  useEffect(() => void api.accounts().then(setList, () => {}), [open]);

  useEffect(() => {
    if (!open) return;
    const away = (e: PointerEvent) => !root.current?.contains(e.target as Node) && setOpen(false);
    const esc = (e: KeyboardEvent) => e.key === 'Escape' && setOpen(false);
    addEventListener('pointerdown', away);
    addEventListener('keydown', esc);
    return () => {
      removeEventListener('pointerdown', away);
      removeEventListener('keydown', esc);
    };
  }, [open]);

  const windows = Object.entries(plan?.limits ?? {}).sort(([a], [b]) => ORDER.indexOf(a) - ORDER.indexOf(b));
  const accounts = (list?.accounts.length ?? 0) > 1 ? list!.accounts : [];
  if (windows.length === 0 && accounts.length === 0) return null;
  const inUse = accounts.find((a) => a.current);
  const pick = async (id: string) => {
    if (id === account || picking) return;
    setPicking(true);
    try {
      await onPick(id);
    } catch (err) {
      toast(err instanceof Error ? err.message : 'The change did not reach Orla.');
    } finally {
      setPicking(false);
    }
  };
  const main = windows.filter(([name]) => name in SHOWN);
  const shown = main.length > 0 ? main : windows.slice(0, 1);
  const r = 7;
  const c = 2 * Math.PI * r;

  return (
    <div className="usage" ref={root}>
      <Tooltip
        side="top"
        off={open}
        label={
          <span className="usage-tip">
            {shown.length === 0 && 'Account'}
            {shown.map(([name, w]) => (
              <span key={name} className="usage-tip-row">
                <span>
                  {NAMES[name] ?? name.replace(/_/g, ' ')}: {percent(w.used)}%
                </span>
                <span className="usage-tip-dim">{resets(w.resets_at, name)}</span>
              </span>
            ))}
          </span>
        }
      >
        <button
          type="button"
          className="usage-ring"
          aria-label={shown.length === 0 ? 'Account' : `Plan usage: ${shown.map(([name, w]) => `${NAMES[name] ?? name.replace(/_/g, ' ')} ${percent(w.used)}%`).join(', ')}`}
          aria-expanded={open}
          onClick={() => setOpen(!open)}
        >
          {shown.length === 0 && <UserIcon />}
          {shown.map(([name, w]) => (
            <span key={name} className="usage-window" data-tone={tone(w.used)}>
              <svg viewBox="0 0 18 18" width="16" height="16" aria-hidden="true">
                <circle cx="9" cy="9" r={r} className="usage-track" />
                <circle cx="9" cy="9" r={r} className="usage-fill" strokeDasharray={`${(c * Math.min(1, w.used)).toFixed(2)} ${c.toFixed(2)}`} />
              </svg>
              {SHOWN[name] && <span className="usage-label">{SHOWN[name]}</span>}
              <span className="usage-pct">{percent(w.used)}%</span>
            </span>
          ))}
        </button>
      </Tooltip>
      {open && (
        <div className="usage-pop" role="dialog" aria-label="Plan usage limits">
          <div className="usage-head">
            <span>{windows.length ? 'Plan usage limits' : 'No usage reported yet'}</span>
          </div>
          {windows.map(([name, w]) => (
            <div key={name} className="usage-row" data-tone={tone(w.used)}>
              <div className="usage-line">
                <span>{NAMES[name] ?? name.replace(/_/g, ' ')}</span>
                <span className="usage-dim">
                  {resets(w.resets_at, name)} <b>{percent(w.used)}%</b>
                </span>
              </div>
              <span className="usage-bar">
                <span style={{ transform: `scaleX(${Math.min(1, w.used)})` }} />
              </span>
            </div>
          ))}
          {plan?.at && windows.length > 0 && <p className="usage-note">As of {new Date(plan.at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}</p>}
          {accounts.length > 0 && (
            <div className="usage-accounts" role="radiogroup" aria-label="Account of this session">
              <span aria-hidden="true">Account of this session</span>
              {[{ id: '', name: `In use: ${inUse?.name ?? ''}`, signed_in: true }, ...accounts].map((a) => (
                <button key={a.id} type="button" role="radio" className="usage-account" aria-checked={a.id === account} disabled={picking || !a.signed_in} onClick={() => void pick(a.id)}>
                  <UserIcon />
                  <span className="usage-account-name">{a.name}</span>
                  {!a.signed_in && <span className="usage-dim">Signed out</span>}
                  {a.id === account && <Check />}
                </button>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  );
}

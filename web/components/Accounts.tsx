import '@/styles/sync.css';
import '@/styles/secrets.css';
import '@/styles/accounts.css';
import { useEffect, useRef, useState, type FormEvent } from 'react';
import { api } from '@/lib/api';
import type { Account, AccountList } from '@/lib/types';
import { ask } from './ConfirmDialog';
import { ArrowRight, Check, Cross, KeyIcon, Pencil, Plus, Spinner, SwapIcon, SyncIcon, Trash, UserIcon } from './Icons';
import { SeaDialog } from './SeaDialog';
import { toast } from './Toast';
import { Tooltip } from './Tooltip';
import { percent, resets, tone } from './Usage';

const said = (err: unknown, fallback: string) => (err instanceof Error && err.message ? err.message : fallback);

const WINDOWS = [
  ['five_hour', '5-hour'],
  ['seven_day', 'Weekly'],
] as const;

type Editing = { kind: 'add' } | { kind: 'again' | 'rename'; account: Account };

/** The Claude Code accounts of this machine: which one is in use, how much of each plan is used. */
export function AccountsSection() {
  const [list, setList] = useState<AccountList | null>(null);
  const [failed, setFailed] = useState(false);
  const [checking, setChecking] = useState(false);
  const [busy, setBusy] = useState<string | null>(null);
  const [editing, setEditing] = useState<Editing | null>(null);
  // An answer that took long must not undo a change made while it was on its way.
  const turn = useRef(0);

  const check = async (age: 'cached' | 'now') => {
    const mine = ++turn.current;
    setChecking(true);
    try {
      const l = await api.accounts(age);
      if (mine === turn.current) setList(l);
    } catch (err) {
      if (age === 'now') toast(said(err, 'Orla could not check the usage.'));
    } finally {
      setChecking(false);
    }
  };
  useEffect(() => {
    api.accounts().then(
      (l) => {
        setList((old) => old ?? l);
        void check('cached');
      },
      () => setFailed(true),
    );
  }, []);

  const act = async (id: string, change: () => Promise<AccountList>, fallback: string) => {
    if (busy) return;
    setBusy(id);
    turn.current++;
    try {
      setList(await change());
    } catch (err) {
      toast(said(err, fallback));
    } finally {
      setBusy(null);
    }
  };

  const remove = async (a: Account) => {
    const body = `${a.email ?? 'It'} is signed out here, and its sessions follow the account in use.`;
    if (!(await ask({ title: `Remove ${a.name}?`, body, confirm: 'Remove', danger: true }))) return;
    await act(a.id, () => api.removeAccount(a.id), 'Orla could not remove it.');
  };

  return (
    <section className="st-section" aria-labelledby="st-accounts">
      <div className="ac-head">
        <h2 id="st-accounts">Accounts</h2>
        <Tooltip label="Check the usage" side="top">
          <button type="button" className="icon-btn st-update-check" data-busy={checking || undefined} disabled={checking || !list} aria-label="Check the usage" onClick={() => void check('now')}>
            <SyncIcon />
          </button>
        </Tooltip>
        <button type="button" className="btn" disabled={!list} onClick={() => setEditing({ kind: 'add' })}>
          <Plus />
          Add
        </button>
      </div>
      <p className="st-lead">Claude Code logins, kept on this machine only. Sessions run on the one in use, unless they pick their own.</p>
      {failed && (
        <p className="st-update-error" role="alert">
          Orla could not read the accounts.
        </p>
      )}
      <ul className="ac-list" aria-busy={!list && !failed}>
        {!list && !failed && <li className="ac-row ac-skeleton" />}
        {list?.accounts.map((a) => (
          <li key={a.id} className="ac-row" data-current={a.current || undefined}>
            <span className="ac-icon" aria-hidden="true">
              <UserIcon />
            </span>
            <span className="ac-who">
              <span className="ac-name">{a.name}</span>
              <span className="ac-mail">{a.email ?? (a.signed_in ? '' : 'Signed out')}</span>
            </span>
            <span className="ac-acts">
              {!a.signed_in && !a.machine ? (
                <button type="button" className="btn" disabled={busy !== null} onClick={() => setEditing({ kind: 'again', account: a })}>
                  <KeyIcon />
                  Sign in
                </button>
              ) : a.current ? (
                <span className="ac-used">
                  <Check />
                  In use
                </span>
              ) : (
                <button type="button" className="btn" disabled={busy !== null || !a.signed_in} aria-label={`Use ${a.name}`} onClick={() => void act(a.id, () => api.useAccount(a.id), 'Orla could not switch.')}>
                  {busy === a.id ? <Spinner /> : <SwapIcon />}
                  Use
                </button>
              )}
              <button type="button" className="icon-btn" aria-label={`Rename ${a.name}`} disabled={busy !== null} onClick={() => setEditing({ kind: 'rename', account: a })}>
                <Pencil />
              </button>
              {!a.machine && (
                <button type="button" className="icon-btn" aria-label={`Remove ${a.name}`} disabled={busy !== null} onClick={() => void remove(a)}>
                  <Trash />
                </button>
              )}
            </span>
            {a.signed_in && <Bars account={a} />}
          </li>
        ))}
      </ul>
      {list && (
        <button
          type="button"
          role="switch"
          aria-checked={list.auto_switch}
          aria-describedby="ac-auto-hint"
          aria-label="Switch at the limit"
          className="se-toggle ac-auto"
          disabled={busy !== null}
          onClick={() => void act('auto', () => api.autoSwitch(!list.auto_switch), 'The change did not reach Orla.')}
        >
          <span className="ac-who">
            <span className="ac-name">Switch at the limit</span>
            <span className="ac-mail" id="ac-auto-hint">
              When the account in use hits its limit, the message goes on in the one with the most room. Sessions with an account of their own stay on it.
            </span>
          </span>
          <span className="se-switch" aria-hidden="true" />
        </button>
      )}
      <AccountDialog editing={editing} onClose={() => setEditing(null)} onSaved={(l) => {
        turn.current++;
        setList(l);
      }} />
    </section>
  );
}

function Bars({ account: a }: { account: Account }) {
  return (
    <span className="ac-bars">
      {WINDOWS.map(([key, label]) => {
        const w = a.limits?.[key];
        return (
          <span key={key} className="usage-row" data-tone={w ? tone(w.used) : undefined}>
            <span className="usage-line">
              <span>{label}</span>
              <span className="usage-dim">
                {w ? resets(w.resets_at, key) : 'Not reported'} {w && <b>{percent(w.used)}%</b>}
              </span>
            </span>
            <span className="usage-bar" aria-hidden="true">
              <span style={{ transform: `scaleX(${Math.min(1, w?.used ?? 0)})` }} />
            </span>
          </span>
        );
      })}
    </span>
  );
}

function AccountDialog({ editing, onClose, onSaved }: { editing: Editing | null; onClose: () => void; onSaved: (l: AccountList) => void }) {
  const [busy, setBusy] = useState(false);
  // The form stays on the card while it leaves.
  const last = useRef<Editing | null>(null);
  if (editing) last.current = editing;
  const e = last.current;
  return (
    <SeaDialog open={editing !== null} onClose={onClose} busy={busy} labelledBy="ac-title" className="mc-dialog">
      {e?.kind === 'rename' ? (
        <RenameForm account={e.account} busy={busy} setBusy={setBusy} onClose={onClose} onSaved={onSaved} />
      ) : (
        e && <SignInForm again={e.kind === 'again' ? e.account : undefined} open={editing !== null} busy={busy} setBusy={setBusy} onClose={onClose} onSaved={onSaved} />
      )}
    </SeaDialog>
  );
}

interface FormProps {
  busy: boolean;
  setBusy: (b: boolean) => void;
  onClose: () => void;
  onSaved: (l: AccountList) => void;
}

const Head = ({ title, busy, onClose }: { title: string; busy: boolean; onClose: () => void }) => (
  <header className="mc-head">
    <h2 id="ac-title">{title}</h2>
    <button type="button" className="icon-btn" onClick={onClose} disabled={busy} aria-label="Close">
      <Cross />
    </button>
  </header>
);

/** The dialog shows itself a beat after its form is drawn, so the focus waits for it. */
function useFirstFocus() {
  const ref = useRef<HTMLInputElement>(null);
  useEffect(() => {
    const t = setTimeout(() => ref.current?.focus(), 80);
    return () => clearTimeout(t);
  }, []);
  return ref;
}

function RenameForm({ account, busy, setBusy, onClose, onSaved }: FormProps & { account: Account }) {
  const [name, setName] = useState(account.name);
  const nameRef = useFirstFocus();
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy || !name.trim()) return;
    setBusy(true);
    try {
      onSaved(await api.renameAccount(account.id, name));
      onClose();
    } catch (err) {
      toast(said(err, 'Orla could not rename it.'));
    } finally {
      setBusy(false);
    }
  };
  return (
    <form className="mc-form" onSubmit={(e) => void submit(e)}>
      <Head title="Rename the account" busy={busy} onClose={onClose} />
      <div className="mc-field">
        <label className="sy-label" htmlFor="ac-name">
          Name
        </label>
        <input ref={nameRef} id="ac-name" className="sy-input" value={name} maxLength={40} autoComplete="off" disabled={busy} onChange={(e) => setName(e.target.value)} />
      </div>
      <footer className="mc-foot">
        <span className="mc-acts">
          <button type="submit" className="btn btn-primary" disabled={busy || !name.trim()}>
            <Check />
            Save
          </button>
        </span>
      </footer>
    </form>
  );
}

/** Signs in to one more account: its page opens in a new tab, and the code it shows comes back here. */
function SignInForm({ again, open, busy, setBusy, onClose, onSaved }: FormProps & { again?: Account; open: boolean }) {
  const [name, setName] = useState('');
  const nameRef = useFirstFocus();
  const [login, setLogin] = useState<{ login: string; page: string } | null>(null);
  const [code, setCode] = useState('');
  const [problem, setProblem] = useState('');
  const codeRef = useRef<HTMLInputElement>(null);

  // Once the box is there and no longer disabled.
  useEffect(() => {
    if (login && !busy) codeRef.current?.focus();
  }, [login, busy]);

  // Closed halfway, the login that waits for its code ends.
  const waiting = useRef<string | null>(null);
  waiting.current = login?.login ?? null;
  const drop = () => {
    if (waiting.current) void api.cancelAccountLogin(waiting.current).catch(() => {});
    waiting.current = null;
  };
  useEffect(() => {
    if (!open) drop();
  }, [open]);
  useEffect(() => drop, []);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy || (login && !code.trim())) return;
    setProblem('');
    // Opened now, in the click: a tab opened after the wait is blocked as a pop-up.
    const tab = login ? null : window.open('', '_blank');
    setBusy(true);
    try {
      if (login) {
        const l = await api.finishAccountLogin(login.login, code.trim(), name);
        setLogin(null);
        onSaved(l);
        onClose();
      } else {
        const l = await api.startAccountLogin(again?.id);
        if (tab) tab.location.href = l.page;
        setLogin(l);
        setCode('');
      }
    } catch (err) {
      tab?.close();
      // A refused code ends the sign-in; the next try starts over with a new page.
      setLogin(null);
      setProblem(said(err, 'The sign-in failed.'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <form className="mc-form" onSubmit={(e) => void submit(e)} aria-busy={busy}>
      <Head title={again ? `Sign in to ${again.name}` : 'Add an account'} busy={busy} onClose={onClose} />
      {!again && (
        <div className="mc-field">
          <label className="sy-label" htmlFor="ac-name">
            Name
            <span className="mc-opt">optional</span>
          </label>
          <input ref={nameRef} id="ac-name" className="sy-input" value={name} maxLength={40} placeholder="Personal" autoComplete="off" disabled={busy} onChange={(e) => setName(e.target.value)} />
        </div>
      )}
      {login ? (
        <div className="mc-field">
          <label className="sy-label" htmlFor="ac-code">
            Code from the{' '}
            <a href={login.page} target="_blank" rel="noreferrer">
              sign-in page
            </a>
          </label>
          <input ref={codeRef} id="ac-code" className="sy-input" value={code} spellCheck={false} autoComplete="off" disabled={busy} onChange={(e) => setCode(e.target.value)} />
        </div>
      ) : (
        <p className="ac-note">The page signs in the account your browser has open. For another one, sign out there first or use a private window.</p>
      )}
      {problem && (
        <p className="mc-err ac-problem" role="alert">
          {problem}
        </p>
      )}
      <footer className="mc-foot">
        <span className="mc-acts">
          <button type="submit" className="btn btn-primary" disabled={busy || (!!login && !code.trim())}>
            {busy ? <Spinner /> : login ? <Check /> : <ArrowRight />}
            {login ? (again ? 'Sign in' : 'Add') : 'Open the sign-in page'}
          </button>
        </span>
      </footer>
    </form>
  );
}

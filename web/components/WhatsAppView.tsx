import '@/styles/sync.css';
import '@/styles/new-chat.css';
import { type KeyboardEvent, useEffect, useRef, useState } from 'react';
import { api } from '@/lib/api';
import type { Session } from '@/lib/types';
import { ask } from './ConfirmDialog';
import { ChatIcon, Check, ChevronRight, Copy, LogOut } from './Icons';
import { toast } from './Toast';

export interface WhatsAppStatus {
  owner: string;
  session: string;
  others?: string;
  connected: boolean;
  phone?: string;
  note?: string;
}

const fail = (err: unknown, fallback: string) => {
  const m = err instanceof Error ? err.message : '';
  toast(m ? m.charAt(0).toUpperCase() + m.slice(1) + '.' : fallback);
};

/** +55 71 99402-1625, from digits; anything that is not a Brazilian number stays as typed. */
export function phoneLabel(d: string): string {
  const m = /^55(\d{2})(\d{4,5})(\d{4})$/.exec(d.replace(/\D/g, ''));
  return m ? `+55 ${m[1]} ${m[2]}-${m[3]}` : d ? `+${d.replace(/\D/g, '')}` : '';
}

/**
 * WhatsApp: a number of the agent's own, linked as a device. The owner's messages run in the
 * session picked here and get its answer back; sessions and automations reach the owner through
 * it. Nobody else's messages do anything.
 */
export function WhatsAppView() {
  const [st, setSt] = useState<WhatsAppStatus | null>(null);
  const [code, setCode] = useState('');

  const load = () =>
    api.whatsapp().then(
      (s) => {
        setSt(s);
        if (s.phone) setCode('');
      },
      (err) => fail(err, 'Orla could not read WhatsApp.'),
    );
  useEffect(() => {
    void load();
  }, []);
  // While a code waits to be typed on the phone, watch for the link to come up.
  useEffect(() => {
    if (!code) return;
    const t = setInterval(() => void load(), 3000);
    return () => clearInterval(t);
  }, [code]);

  if (!st) return <div className="au-wrap" role="status" aria-label="Reading WhatsApp" />;

  return (
    <div className="au-wrap">
      <div className="au-col sy-col wa-col">
        {st.phone ? <Linked st={st} onUnlinked={setSt} /> : <PairForm code={code} onCode={setCode} note={st.note} />}
        <OwnerForm st={st} onSaved={setSt} />
      </div>
    </div>
  );
}

function PairForm({ code, onCode, note }: { code: string; onCode: (c: string) => void; note?: string }) {
  const [phone, setPhone] = useState('');
  const [busy, setBusy] = useState(false);
  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    try {
      onCode((await api.pairWhatsApp(phone)).code);
    } catch (err) {
      fail(err, 'Orla could not start the pairing.');
    } finally {
      setBusy(false);
    }
  };
  const copy = () => navigator.clipboard?.writeText(code).then(() => toast('Code copied.', 'ok'), () => {});
  return (
    <form className="sy-connect wa-card" onSubmit={(e) => void submit(e)} noValidate aria-busy={busy}>
      <fieldset className="sy-fieldset" disabled={busy}>
        <div className="sy-intro">
          <h2>Link the agent’s number</h2>
          <p>A WhatsApp number of the agent’s own, not yours. It joins as a linked device, the way WhatsApp Web does.</p>
        </div>
        <label className="sy-label" htmlFor="wa-phone">
          Agent’s number, with country and area code
        </label>
        <div className="sy-field">
          <input
            id="wa-phone"
            className="sy-input mc-mono"
            value={phone}
            onChange={(e) => setPhone(e.target.value)}
            placeholder="55 71 99999-9999"
            inputMode="tel"
            autoComplete="off"
            spellCheck={false}
          />
          <button type="submit" className="btn btn-primary" disabled={busy || phone.replace(/\D/g, '').length < 10}>
            {busy ? 'Asking…' : code ? 'New code' : 'Get a code'}
          </button>
        </div>
        {code && (
          <div className="wa-code" role="status">
            <button type="button" className="wa-code-value" onClick={() => void copy()} aria-label={`Pairing code ${code}, copy`}>
              <span className="mc-mono">{code.slice(0, 4)}</span>
              <span className="mc-mono">{code.slice(4)}</span>
              <Copy />
            </button>
            <ol className="wa-steps">
              <li>On the agent’s phone, open WhatsApp › Linked devices › Link a device.</li>
              <li>Tap “Link with phone number instead” and type this code.</li>
              <li>This page turns to connected on its own.</li>
            </ol>
          </div>
        )}
        {note && <p className="au-note mc-note">{note}</p>}
      </fieldset>
    </form>
  );
}

function Linked({ st, onUnlinked }: { st: WhatsAppStatus; onUnlinked: (s: WhatsAppStatus) => void }) {
  const unlink = async () => {
    const ok = await ask({
      title: 'Unlink the agent’s number?',
      body: 'Orla stops reading and sending on WhatsApp until the number is linked again. The phone keeps its account.',
      confirm: 'Unlink',
      danger: true,
    });
    if (!ok) return;
    try {
      onUnlinked(await api.logoutWhatsApp());
    } catch (err) {
      fail(err, 'Orla could not unlink the number.');
    }
  };
  return (
    <section className="au-section">
      <div className="sy-head">
        <h3>Agent’s number</h3>
      </div>
      <ul className="au-list">
        <li className="au-row sy-row">
          <div className="au-main">
            <span className="au-name au-name-static">
              <span className="au-text">
                <span className="au-title mc-mono">{phoneLabel(st.phone ?? '')}</span>
                <span className="au-desc">{st.note || (st.connected ? 'Linked and online' : 'Linked, reconnecting')}</span>
              </span>
            </span>
            <span className="sy-side">
              <span className="sy-meta">
                <span className="wa-state" data-on={st.connected || undefined}>
                  <i aria-hidden="true" />
                  {st.connected ? 'Connected' : 'Offline'}
                </span>
              </span>
              <span className="sy-acts">
                <button type="button" className="fl-act fl-act-delete wa-unlink" onClick={() => void unlink()}>
                  <LogOut />
                  Unlink
                </button>
              </span>
            </span>
          </div>
        </li>
      </ul>
    </section>
  );
}

function OwnerForm({ st, onSaved }: { st: WhatsAppStatus; onSaved: (s: WhatsAppStatus) => void }) {
  const [owner, setOwner] = useState(st.owner);
  const [target, setTarget] = useState(st.session);
  const [others, setOthers] = useState(st.others ?? '');
  const [sessions, setSessions] = useState<Session[]>([]);
  const [busy, setBusy] = useState<'' | 'save' | 'test'>('');
  useEffect(() => {
    api.sessions().then((list) => setSessions(list.filter((x) => !x.archived)), () => {});
  }, []);
  const dirty = owner.replace(/\D/g, '') !== st.owner.replace(/\D/g, '') || target !== st.session || others !== (st.others ?? '');
  const saved = !dirty && !!st.owner && !!st.session;

  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy('save');
    try {
      onSaved(await api.setWhatsApp({ owner: owner.replace(/\D/g, ''), session: target, others }));
      toast('Saved. Your messages now go to that session.', 'ok');
    } catch (err) {
      fail(err, 'Orla could not save.');
    } finally {
      setBusy('');
    }
  };
  const test = async () => {
    setBusy('test');
    try {
      await api.sendWhatsApp('Orla is linked. You will hear from me here only about what needs you.');
      toast('Sent. Check your WhatsApp.', 'ok');
    } catch (err) {
      fail(err, 'Orla could not send.');
    } finally {
      setBusy('');
    }
  };

  return (
    <form className="sy-connect wa-card" onSubmit={(e) => void save(e)} noValidate aria-busy={!!busy}>
      <fieldset className="sy-fieldset" disabled={!!busy}>
        <div className="sy-intro">
          <h2>Who it talks to</h2>
          <p>Your messages run in the session below, and its answer comes back to you. Messages from anyone else reach a session as news, never as orders.</p>
        </div>
        <label className="sy-label" htmlFor="wa-owner">
          Your number
        </label>
        <input
          id="wa-owner"
          className="sy-input mc-mono"
          value={owner}
          onChange={(e) => setOwner(e.target.value)}
          placeholder="55 71 99999-9999"
          inputMode="tel"
          autoComplete="off"
          spellCheck={false}
        />
        <span className="sy-label" id="wa-session-label">
          Session your messages go to
        </span>
        <SessionPicker sessions={sessions} value={target} onChange={setTarget} labelledBy="wa-session-label" id="wa-pick-value" />
        <span className="sy-label" id="wa-others-label">
          Session other people’s messages go to
        </span>
        <SessionPicker
          sessions={sessions}
          value={others}
          onChange={setOthers}
          labelledBy="wa-others-label"
          id="wa-others-value"
          empty="Same session as yours"
        />
        <div className="wa-actions">
          <button type="button" className="btn wa-test" onClick={() => void test()} disabled={!!busy || dirty || !st.phone || !st.owner}>
            <ChatIcon />
            {busy === 'test' ? 'Sending…' : 'Send a test'}
          </button>
          <button type="submit" className="btn btn-primary" disabled={!!busy || !dirty || owner.replace(/\D/g, '').length < 10 || !target}>
            {busy === 'save' ? 'Saving…' : saved ? (
              <>
                <Check />
                Saved
              </>
            ) : (
              'Save'
            )}
          </button>
        </div>
      </fieldset>
    </form>
  );
}

/** The sessions as Orla's own menu, the one the prompt's model and mode pickers open. */
function SessionPicker({
  sessions,
  value,
  onChange,
  labelledBy,
  id,
  empty,
}: {
  sessions: Session[];
  value: string;
  onChange: (id: string) => void;
  labelledBy: string;
  id: string;
  /** Offered first, to leave the choice unset; without it the picker requires a session. */
  empty?: string;
}) {
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const current = sessions.find((x) => x.id === value);
  useEffect(() => {
    if (!open) return;
    const items = Array.from(root.current?.querySelectorAll<HTMLElement>('[role="menuitemradio"]') ?? []);
    setTimeout(() => (items.find((x) => x.getAttribute('aria-checked') === 'true') ?? items[0])?.focus(), 0);
    const away = (e: PointerEvent) => !(e.target as HTMLElement).closest('.wa-picker') && setOpen(false);
    addEventListener('pointerdown', away);
    return () => removeEventListener('pointerdown', away);
  }, [open]);
  const onKey = (e: KeyboardEvent) => {
    const items = Array.from(root.current?.querySelectorAll<HTMLElement>('[role="menuitemradio"]') ?? []);
    const i = items.indexOf(document.activeElement as HTMLElement);
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      items[(i + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length]?.focus();
    } else if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      setOpen(false);
    }
  };
  return (
    <div className="nc-anchor wa-picker">
      <button type="button" className="sy-input wa-pick" aria-haspopup="menu" aria-expanded={open} aria-labelledby={`${labelledBy} ${id}`} onClick={() => setOpen(!open)}>
        <span id={id} className="wa-pick-label" data-empty={!current || undefined}>
          {current ? current.title || current.id : (empty ?? 'Pick a session')}
        </span>
        <span className="nc-pill-chev" aria-hidden="true">
          <ChevronRight />
        </span>
      </button>
      {open && (
        <div className="nc-menu-wrap wa-menu-wrap" onKeyDown={onKey}>
          <div ref={root} className="nc-menu wa-menu" role="menu" aria-label="Sessions">
            {sessions.length === 0 && <p className="nc-sub-note">No sessions yet.</p>}
            {empty && (
              <button
                type="button"
                role="menuitemradio"
                aria-checked={!value}
                className="nc-item"
                onPointerEnter={(e) => e.currentTarget.focus()}
                onClick={() => {
                  onChange('');
                  setOpen(false);
                }}
              >
                <span className="nc-item-text">
                  <span className="nc-item-name">{empty}</span>
                </span>
                {!value && <Check />}
              </button>
            )}
            {sessions.map((x, i) => (
              <button
                key={x.id}
                type="button"
                role="menuitemradio"
                aria-checked={x.id === value}
                className="nc-item"
                style={{ animationDelay: `${Math.min(i, 10) * 18}ms` }}
                onPointerEnter={(e) => e.currentTarget.focus()}
                onClick={() => {
                  onChange(x.id);
                  setOpen(false);
                }}
              >
                <span className="nc-item-text">
                  <span className="nc-item-name">{x.title || x.id}</span>
                </span>
                {x.id === value && <Check />}
              </button>
            ))}
          </div>
        </div>
      )}
    </div>
  );
}

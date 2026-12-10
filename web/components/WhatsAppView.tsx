import '@/styles/sync.css';
import '@/styles/new-chat.css';
import { type KeyboardEvent, useEffect, useRef, useState } from 'react';
import { api } from '@/lib/api';
import type { Session } from '@/lib/types';
import { ChatIcon, Check, ChevronRight } from './Icons';
import { toast } from './Toast';

export interface WhatsAppStatus {
  session: string;
  others?: string;
  /** comms-hub answers and its WhatsApp is up. */
  connected: boolean;
  /** comms-hub's address; empty when Orla has none. */
  hub?: string;
  note?: string;
}

const fail = (err: unknown, fallback: string) => {
  const m = err instanceof Error ? err.message : '';
  toast(m ? m.charAt(0).toUpperCase() + m.slice(1) + '.' : fallback);
};

/**
 * WhatsApp, through comms-hub: the hub owns the connection and the owner's number, and delivers
 * to Orla what is meant for it. The owner's messages run in the session picked here and get its
 * answer back; sessions and automations reach the owner through the hub. Other people's messages
 * reach a session as news, never as orders.
 */
export function WhatsAppView() {
  const [st, setSt] = useState<WhatsAppStatus | null>(null);

  const load = () =>
    api.whatsapp().then(
      (s) => setSt(s),
      (err) => fail(err, 'Orla could not read WhatsApp.'),
    );
  useEffect(() => {
    void load();
    const t = setInterval(() => document.visibilityState === 'visible' && void load(), 10000);
    return () => clearInterval(t);
  }, []);

  if (!st) return <div className="au-wrap" role="status" aria-label="Reading WhatsApp" />;

  return (
    <div className="au-wrap">
      <div className="au-col sy-col wa-col">
        <HubState st={st} />
        <OwnerForm st={st} onSaved={setSt} />
      </div>
    </div>
  );
}

function HubState({ st }: { st: WhatsAppStatus }) {
  return (
    <section className="au-section">
      <div className="sy-head">
        <h3>comms-hub</h3>
      </div>
      <ul className="au-list">
        <li className="au-row sy-row">
          <div className="au-main">
            <span className="au-name au-name-static">
              <span className="au-text">
                <span className="au-title mc-mono">{st.hub || 'Not set up'}</span>
                <span className="au-desc">
                  {st.connected
                    ? 'The hub owns the WhatsApp connection and the owner’s number. It delivers here what you send with [Orla] or as a reply to Orla.'
                    : st.note || 'The hub does not answer.'}
                </span>
              </span>
            </span>
            <span className="sy-side">
              <span className="sy-meta">
                <span className="wa-state" data-on={st.connected || undefined}>
                  <i aria-hidden="true" />
                  {st.connected ? 'Connected' : 'Offline'}
                </span>
              </span>
            </span>
          </div>
        </li>
      </ul>
    </section>
  );
}

function OwnerForm({ st, onSaved }: { st: WhatsAppStatus; onSaved: (s: WhatsAppStatus) => void }) {
  const [target, setTarget] = useState(st.session);
  const [others, setOthers] = useState(st.others ?? '');
  const [sessions, setSessions] = useState<Session[]>([]);
  const [busy, setBusy] = useState<'' | 'save' | 'test'>('');
  useEffect(() => {
    api.sessions().then((list) => setSessions(list.filter((x) => !x.archived)), () => {});
  }, []);
  const dirty = target !== st.session || others !== (st.others ?? '');
  const saved = !dirty && !!st.session;

  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy('save');
    try {
      onSaved(await api.setWhatsApp({ session: target, others }));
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
      await api.sendWhatsApp('Orla is talking through comms-hub. You will hear from me here only about what needs you.');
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
          <p>Your messages to Orla run in the session below, and its answer comes back to you. A reply to a message a session sent runs in that session. Messages from anyone else reach a session as news, never as orders.</p>
        </div>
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
          <button type="button" className="btn wa-test" onClick={() => void test()} disabled={!!busy || dirty || !st.connected}>
            <ChatIcon />
            {busy === 'test' ? 'Sending…' : 'Send a test'}
          </button>
          <button type="submit" className="btn btn-primary" disabled={!!busy || !dirty || !target}>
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

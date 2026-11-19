import '@/styles/sync.css';
import { useEffect, useState } from 'react';
import { api } from '@/lib/api';
import type { Session } from '@/lib/types';
import { ask } from './ConfirmDialog';
import { Check, LogOut, Send } from './Icons';
import { toast } from './Toast';

export interface WhatsAppStatus {
  owner: string;
  session: string;
  connected: boolean;
  phone?: string;
  note?: string;
}

const fail = (err: unknown, fallback: string) => {
  const m = err instanceof Error ? err.message : '';
  toast(m ? m.charAt(0).toUpperCase() + m.slice(1) + '.' : fallback);
};

/**
 * WhatsApp: a number of the agent's own, linked as a device. The owner's messages run in the
 * session picked here and get its answer back; sessions and automations reach the owner through
 * it. Nobody else's messages do anything.
 */
export function WhatsAppView() {
  const [st, setSt] = useState<WhatsAppStatus | null>(null);
  const [sessions, setSessions] = useState<Session[]>([]);
  const [owner, setOwner] = useState('');
  const [target, setTarget] = useState('');
  const [phone, setPhone] = useState('');
  const [code, setCode] = useState('');
  const [busy, setBusy] = useState(false);

  const load = () =>
    api.whatsapp().then((s) => {
      setSt(s);
      setOwner((o) => o || s.owner);
      setTarget((t) => t || s.session);
      if (s.connected) setCode('');
    }, (err) => fail(err, 'Orla could not read WhatsApp.'));

  useEffect(() => {
    void load();
    api.sessions().then((list) => setSessions(list.filter((x) => !x.archived)), () => {});
  }, []);
  // While a code waits to be typed on the phone, watch for the link to come up.
  useEffect(() => {
    if (!code) return;
    const t = setInterval(() => void load(), 3000);
    return () => clearInterval(t);
  }, [code]);

  const run = async (f: () => Promise<void>, fallback: string) => {
    setBusy(true);
    try {
      await f();
    } catch (err) {
      fail(err, fallback);
    } finally {
      setBusy(false);
    }
  };
  const pair = () =>
    run(async () => {
      setCode((await api.pairWhatsApp(phone)).code);
    }, 'Orla could not start the pairing.');
  const save = () =>
    run(async () => {
      setSt(await api.setWhatsApp({ owner, session: target }));
      toast('Saved.', 'info');
    }, 'Orla could not save.');
  const test = () =>
    run(async () => {
      await api.sendWhatsApp('Orla is connected. You will get here only what needs you.');
      toast('Sent.', 'info');
    }, 'Orla could not send.');
  const unlink = async () => {
    const ok = await ask({ title: 'Unlink the number?', body: 'The agent stops reading and sending on WhatsApp until it is paired again.', confirm: 'Unlink', danger: true });
    if (ok) await run(async () => setSt(await api.logoutWhatsApp()), 'Orla could not unlink.');
  };

  if (!st) return <div className="au-wrap" role="status" aria-label="Reading WhatsApp" />;

  return (
    <div className="au-wrap">
      <div className="au-col sy-col">
        <section className="au-section">
          <div className="sy-head">
            <h3>Agent’s number</h3>
            {st.phone && (
              <button type="button" className="fl-act" onClick={() => void unlink()} disabled={busy}>
                <LogOut />
                Unlink
              </button>
            )}
          </div>
          {st.phone ? (
            <p className="au-note mc-note">
              {st.connected ? <Check /> : null} +{st.phone} · {st.connected ? 'connected' : 'not connected'}
              {st.note ? ` · ${st.note}` : ''}
            </p>
          ) : (
            <fieldset className="sy-fieldset" disabled={busy}>
              <label className="sy-label" htmlFor="wa-phone">
                The agent’s own number, with country and area code
              </label>
              <input id="wa-phone" className="sy-input mc-mono" value={phone} onChange={(e) => setPhone(e.target.value)} placeholder="5571900000000" inputMode="tel" autoComplete="off" />
              <button type="button" className="btn btn-primary" onClick={() => void pair()} disabled={!phone.trim()}>
                Get a pairing code
              </button>
              {code && (
                <p className="au-note mc-note" role="status">
                  On that phone: WhatsApp › Linked devices › Link a device › Link with phone number instead, and type <b className="mc-mono">{code}</b>.
                </p>
              )}
              {st.note && <p className="au-note mc-note">{st.note}</p>}
            </fieldset>
          )}
        </section>

        <section className="au-section">
          <div className="sy-head">
            <h3>Who it talks to</h3>
          </div>
          <fieldset className="sy-fieldset" disabled={busy}>
            <label className="sy-label" htmlFor="wa-owner">
              Your number. Only your messages run, and only you get messages.
            </label>
            <input id="wa-owner" className="sy-input mc-mono" value={owner} onChange={(e) => setOwner(e.target.value)} placeholder="5571900000000" inputMode="tel" autoComplete="off" />
            <label className="sy-label" htmlFor="wa-session">
              Session your messages go to
            </label>
            <select id="wa-session" className="sy-input" value={target} onChange={(e) => setTarget(e.target.value)}>
              <option value="">Pick a session</option>
              {sessions.map((x) => (
                <option key={x.id} value={x.id}>
                  {x.title || x.id}
                </option>
              ))}
            </select>
            <span className="sy-acts">
              <button type="button" className="btn btn-primary" onClick={() => void save()}>
                Save
              </button>
              <button type="button" className="fl-act" onClick={() => void test()} disabled={!st.connected || !st.owner}>
                <Send />
                Send a test
              </button>
            </span>
          </fieldset>
        </section>
      </div>
    </div>
  );
}

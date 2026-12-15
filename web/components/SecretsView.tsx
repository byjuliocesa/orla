import '@/styles/sync.css';
import '@/styles/secrets.css';
import { Fragment, useEffect, useRef, useState } from 'react';
import { api } from '@/lib/api';
import { sessionName } from '@/lib/format';
import { nameProblem, secretName } from '@/lib/secretform';
import type { Secret, SecretList, Session } from '@/lib/types';
import { ask } from './ConfirmDialog';
import { EmptyState } from './EmptyState';
import { Check, Cross, KeyIcon, Pencil, Plus, TimelineIcon, Trash } from './Icons';
import { SeaDialog } from './SeaDialog';
import { toast } from './Toast';
import { Tooltip } from './Tooltip';

const sentence = (err: unknown, fallback: string) => {
  const m = err instanceof Error ? err.message : '';
  return m ? `${m.charAt(0).toUpperCase()}${m.slice(1).replace(/\.$/, '')}.` : fallback;
};

// A dialog gives the focus back as it finishes closing, unless what opened it is gone: a row
// deleted, or the empty page's button. Then the focus goes to the first of these still there.
const focusAfterDialog = (...ids: string[]) =>
  setTimeout(() => {
    const at = document.activeElement;
    if (at && at !== document.body) return;
    for (const id of ids) {
      const el = document.getElementById(id);
      if (el) return el.focus();
    }
  }, 420);

function useSecrets() {
  const [list, setList] = useState<SecretList | null>(null);
  useEffect(() => {
    let stale = false;
    api.secrets().then(
      (r) => !stale && setList(r),
      (err) => {
        if (stale) return;
        toast(sentence(err, 'Orla could not read the secrets.'));
        setList({ secrets: [], locked: false });
      },
    );
    return () => {
      stale = true;
    };
  }, []);
  return [list, setList] as const;
}

/**
 * Secrets: tokens kept sealed in the library. Nothing receives one until a session turns it on;
 * a saved value is never shown again.
 */
export function SecretsView({ sessions, openSession }: { sessions: Session[]; openSession: (id: string) => void }) {
  const [list, setList] = useSecrets();
  const [editing, setEditing] = useState<string | null>(null); // a name, or '' for a new one
  const [open, setOpen] = useState<string | null>(null);

  const remove = async (s: Secret, used: number) => {
    const body = `${used ? `In use by ${used === 1 ? '1 session' : `${used} sessions`}. ` : ''}It leaves every machine.`;
    if (!(await ask({ title: `Delete ${s.name}?`, body, confirm: 'Delete', danger: true }))) return;
    const at = list!.secrets.findIndex((x) => x.name === s.name);
    try {
      const next = await api.removeSecret(s.name);
      setList(next);
      const near = next.secrets[Math.min(at, next.secrets.length - 1)];
      focusAfterDialog(near ? `se-del-${near.name}` : 'se-add');
    } catch (err) {
      toast(sentence(err, 'Orla could not delete it.'));
    }
  };

  if (!list) return <div className="au-wrap" role="status" aria-label="Reading the secrets" />;
  return (
    <>
      <SecretDialog editing={editing} list={list} onClose={() => setEditing(null)} onSaved={setList} />
      {list.secrets.length === 0 ? (
        <NoSecrets onAdd={() => setEditing('')} />
      ) : (
        <div className="au-wrap">
          <div className="au-col">
            <section className="au-section" aria-label="Secrets">
              <div className="se-head">
                {list.locked && <Locked />}
                <button type="button" id="se-add" className="fl-act se-new" onClick={() => setEditing('')} disabled={list.locked}>
                  <Plus />
                  Add
                </button>
              </div>
              <ul className="au-list">
                {list.secrets.map((s) => {
                  const by = sessions.filter((x) => x.secrets?.includes(s.name));
                  const shown = open === s.name && by.length > 0;
                  const count = by.length === 1 ? '1 session' : `${by.length} sessions`;
                  return (
                    <li key={s.name} className="au-row se-row" data-open={shown || undefined}>
                      <div className="se-main">
                        <span className="se-key" aria-hidden="true">
                          <KeyIcon />
                        </span>
                        <Name name={s.name} />
                        {!s.ready && !list.locked && <NoValue />}
                        {by.length > 0 ? (
                          <Tooltip label={count} side="top">
                            <button type="button" className="se-used" aria-expanded={shown} aria-label={`${s.name}: ${count}`} onClick={() => setOpen(shown ? null : s.name)}>
                              <TimelineIcon />
                              <span className="num">{by.length}</span>
                            </button>
                          </Tooltip>
                        ) : (
                          <span className="se-used" data-none aria-label="No session">
                            <TimelineIcon />
                            <span className="num">0</span>
                          </span>
                        )}
                        <span className="se-acts">
                          <button type="button" className="icon-btn" disabled={list.locked} onClick={() => setEditing(s.name)} aria-label={`Edit ${s.name}`}>
                            <Pencil />
                          </button>
                          <button type="button" id={`se-del-${s.name}`} className="icon-btn se-del" disabled={list.locked} onClick={() => void remove(s, by.length)} aria-label={`Delete ${s.name}`}>
                            <Trash />
                          </button>
                        </span>
                      </div>
                      {shown && (
                        <ul className="se-by">
                          {by.map((x) => (
                            <li key={x.id}>
                              <button
                                type="button"
                                className="fl-act"
                                onClick={() => {
                                  // It opens on its own Secrets tab, where this one is turned off.
                                  try {
                                    localStorage.setItem(`orla.tab.${x.id}`, 'secrets');
                                  } catch {}
                                  openSession(x.id);
                                }}
                              >
                                <span>{sessionName(x)}</span>
                              </button>
                            </li>
                          ))}
                        </ul>
                      )}
                    </li>
                  );
                })}
              </ul>
            </section>
          </div>
        </div>
      )}
    </>
  );
}

/** Which secrets this session receives, from its next message on. All off until turned on. */
export function SessionSecrets({ session, onChanged }: { session: Session; onChanged: () => void }) {
  const [list, setList] = useSecrets();
  const [adding, setAdding] = useState(false);
  // What the session has, as Orla last said, and as the owner wants it: the two differ while a
  // change is on its way, when the list that reloads by itself must not undo it.
  const saved = useRef<string[]>(session.secrets ?? []);
  const want = useRef(new Set(saved.current));
  const sending = useRef(0);
  const [on, setOn] = useState(want.current);
  const settle = () => {
    if (sending.current) return;
    want.current = new Set(saved.current);
    setOn(want.current);
  };
  useEffect(() => {
    if (!sending.current) saved.current = session.secrets ?? [];
    settle();
  }, [session.secrets]);

  // Changes go one at a time, each with the whole list, so the last one sent is the last kept.
  const line = useRef<Promise<void>>(Promise.resolve());
  const toggle = (name: string) => {
    const next = new Set(want.current);
    if (next.has(name)) next.delete(name);
    else next.add(name);
    want.current = next;
    setOn(next);
    sending.current++;
    line.current = line.current.then(async () => {
      try {
        saved.current = (await api.updateSession(session.id, { secrets: [...next].sort() })).secrets ?? [];
        if (session.active_run) toast('Applies from the next message.', 'info');
      } catch (err) {
        toast(sentence(err, 'The change did not reach Orla.'));
      }
      sending.current--;
      settle();
      onChanged();
    });
  };

  if (!list) return <div className="au-wrap" role="status" aria-label="Reading the secrets" />;
  return (
    <>
      <SecretDialog editing={adding ? '' : null} list={list} onClose={() => setAdding(false)} onSaved={setList} />
      {list.secrets.length === 0 ? (
        <NoSecrets onAdd={() => setAdding(true)} />
      ) : (
        <div className="au-wrap">
          <div className="au-col">
            <section className="au-section" aria-label="Secrets this session receives">
              {list.locked && (
                <div className="se-head">
                  <Locked />
                </div>
              )}
              <ul className="au-list">
                {list.secrets.map((s) => (
                  <li key={s.name}>
                    <button type="button" id={`se-on-${s.name}`} role="switch" aria-checked={on.has(s.name)} aria-label={s.name} className="se-toggle" onClick={() => toggle(s.name)}>
                      <span className="se-key" aria-hidden="true">
                        <KeyIcon />
                      </span>
                      <Name name={s.name} />
                      {!s.ready && !list.locked && <NoValue />}
                      <span className="se-switch" aria-hidden="true" />
                    </button>
                  </li>
                ))}
              </ul>
            </section>
          </div>
        </div>
      )}
    </>
  );
}

/** A long name breaks after an underscore, never inside a word while it can. */
const Name = ({ name }: { name: string }) => (
  <span className="se-name">
    {name.split(/(?<=_)/).map((part, i) => (
      <Fragment key={i}>
        {part}
        <wbr />
      </Fragment>
    ))}
  </span>
);
const Locked = () => (
  <Tooltip label="Opens once a machine that can read them syncs" side="bottom">
    <span className="se-note" tabIndex={0}>
      Waiting for its key
      <span className="visually-hidden">: opens once a machine that can read them syncs</span>
    </span>
  </Tooltip>
);
const NoValue = () => <span className="se-note">No value</span>;

/** No secret yet: a key over the values it keeps covered. */
function NoSecrets({ onAdd }: { onAdd: () => void }) {
  return (
    <EmptyState
      title="No secrets yet"
      art={
        <span className="se-art" aria-hidden="true">
          <KeyIcon />
          <span>
            <i />
            <i />
            <i />
            <i />
            <i />
            <i />
          </span>
        </span>
      }
      action={
        <button type="button" id="se-add" className="btn btn-primary" onClick={onAdd}>
          <Plus />
          Add secret
        </button>
      }
    />
  );
}

/** Adds a secret, or replaces the value of one. */
function SecretDialog({ editing, list, onClose, onSaved }: { editing: string | null; list: SecretList; onClose: () => void; onSaved: (l: SecretList) => void }) {
  const [busy, setBusy] = useState(false);
  return (
    <SeaDialog open={editing !== null} onClose={onClose} busy={busy} labelledBy="se-title" className="mc-dialog">
      {editing !== null && (
        <SecretForm
          key={editing}
          name={editing}
          taken={list.secrets.map((s) => s.name)}
          needsValue={!list.secrets.some((s) => s.name === editing && s.ready)}
          busy={busy}
          onCancel={onClose}
          onSave={async (name, value) => {
            setBusy(true);
            try {
              onSaved(await api.saveSecret(name, value));
              onClose();
              focusAfterDialog(`se-on-${name}`, 'se-add');
              return '';
            } catch (err) {
              return sentence(err, 'Orla could not save it.');
            } finally {
              setBusy(false);
            }
          }}
        />
      )}
    </SeaDialog>
  );
}

function SecretForm({ name: editing, taken, needsValue, busy, onSave, onCancel }: { name: string; taken: string[]; needsValue: boolean; busy: boolean; onSave: (name: string, value: string) => Promise<string>; onCancel: () => void }) {
  const [name, setName] = useState(editing);
  const [value, setValue] = useState('');
  const [tried, setTried] = useState(false); // mistakes wait for the first Save
  const [failed, setFailed] = useState('');
  const nameBox = useRef<HTMLInputElement>(null);
  const valueBox = useRef<HTMLInputElement>(null);
  const nameBad = editing ? '' : nameProblem(name, taken);
  const valueBad = needsValue && !value.trim() ? 'Paste its value.' : '';

  // The dialog shows itself a beat after the form is drawn, so the focus waits for it.
  useEffect(() => {
    const t = setTimeout(() => (nameBox.current ?? valueBox.current)?.focus(), 80);
    return () => clearTimeout(t);
  }, []);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (busy) return;
    setTried(true);
    setFailed('');
    if (nameBad) return nameBox.current?.focus();
    if (valueBad) return valueBox.current?.focus();
    const problem = await onSave(secretName(name), value);
    if (!problem) return;
    setFailed(problem);
    // The fields were disabled while saving, which drops the focus.
    setTimeout(() => valueBox.current?.focus(), 0);
  };

  return (
    <form className="mc-form" onSubmit={(e) => void submit(e)} aria-busy={busy} noValidate>
      <header className="mc-head">
        <h2 id="se-title" className="se-title">
          {editing ? <span className="mc-mono">{editing}</span> : 'Add a secret'}
        </h2>
        <button type="button" className="icon-btn" onClick={onCancel} disabled={busy} aria-label="Close">
          <Cross />
        </button>
      </header>
      <fieldset className="sy-fieldset" disabled={busy}>
        {!editing && (
          <div className="mc-field">
            <label className="sy-label" htmlFor="se-f-name">
              Name
            </label>
            <input
              ref={nameBox}
              id="se-f-name"
              className="sy-input mc-mono se-caps"
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="CLOUDFLARE_API_TOKEN"
              spellCheck={false}
              autoComplete="off"
              autoCapitalize="characters"
              aria-invalid={(tried && !!nameBad) || undefined}
              aria-describedby={tried && nameBad ? 'se-f-name-err' : undefined}
            />
            {tried && nameBad && (
              <p className="mc-err" id="se-f-name-err" role="alert">
                {nameBad}
              </p>
            )}
          </div>
        )}
        <div className="mc-field">
          <label className="sy-label" htmlFor="se-f-value">
            Value
          </label>
          <input
            ref={valueBox}
            id="se-f-value"
            className="sy-input mc-mono"
            type="password"
            value={value}
            onChange={(e) => setValue(e.target.value)}
            placeholder={needsValue ? undefined : 'Saved · empty keeps it'}
            autoComplete="off"
            aria-invalid={(tried && !!valueBad) || undefined}
            aria-describedby={(tried && valueBad) || failed ? 'se-f-value-err' : undefined}
          />
          {((tried && valueBad) || failed) && (
            <p className="mc-err" id="se-f-value-err" role="alert">
              {(tried && valueBad) || failed}
            </p>
          )}
        </div>
        <footer className="mc-foot">
          <span className="mc-acts">
            <button type="button" className="btn" onClick={onCancel}>
              Cancel
            </button>
            <button type="submit" className="btn btn-primary">
              <Check />
              {busy ? 'Saving…' : 'Save'}
            </button>
          </span>
        </footer>
      </fieldset>
    </form>
  );
}

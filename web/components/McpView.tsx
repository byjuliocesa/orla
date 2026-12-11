import '@/styles/sync.css';
import { useEffect, useLayoutEffect, useRef, useState, type CSSProperties, type KeyboardEvent } from 'react';
import { api } from '@/lib/api';
import { commandInput, duplicateNames, type EnvRow } from '@/lib/mcpform';
import type { McpInput, McpList, McpServer, McpView as Server } from '@/lib/types';
import { ask } from './ConfirmDialog';
import { EmptyState } from './EmptyState';
import { SeaDialog } from './SeaDialog';
import { Check, Cross, LinkIcon, Pencil, Plus, TerminalIcon, Trash } from './Icons';
import { toast } from './Toast';

const STATE: Record<Server['state'], string> = {
  ready: 'Ready',
  locked: 'Waiting for its key',
  taken: 'Name in use',
  error: 'Failed',
};

const fail = (err: unknown, fallback: string) => {
  const m = err instanceof Error ? err.message : '';
  toast(m ? m.charAt(0).toUpperCase() + m.slice(1) + '.' : fallback);
};

/**
 * MCP: the servers every session's agent can reach, kept in the library so they travel. Their
 * keys travel encrypted to this machine's SSH key; Orla sets each one up in Claude.
 */
export function McpView() {
  const [list, setList] = useState<McpList | null>(null);
  const [editing, setEditing] = useState<string | null>(null); // a name, or '' for a new one
  const [busy, setBusy] = useState<string | null>(null);
  // What each server answered when asked for its tools; undefined while asking.
  const [checks, setChecks] = useState<Record<string, { ok: boolean; tools: number; error?: string } | undefined>>({});
  const check = (name: string) => {
    setChecks((c) => ({ ...c, [name]: undefined }));
    api.checkMcp(name).then(
      (r) => setChecks((c) => ({ ...c, [name]: r })),
      (err) => setChecks((c) => ({ ...c, [name]: { ok: false, tools: 0, error: err instanceof Error ? err.message : 'Orla could not ask it.' } })),
    );
  };
  // Each ready server is asked once per visit, and again after it is saved.
  const asked = useRef(new Set<string>());
  useEffect(() => {
    for (const s of list?.servers ?? []) {
      if (s.state !== 'ready' || asked.current.has(s.name)) continue;
      asked.current.add(s.name);
      check(s.name);
    }
  }, [list]);

  const load = () =>
    api.mcp().then(setList, (err) => {
      fail(err, 'Orla could not read the MCP servers.');
      setList({ servers: [], outside: [], locked: false });
    });
  useEffect(() => {
    void load();
  }, []);

  const act = async (key: string, f: () => Promise<McpList>) => {
    setBusy(key);
    try {
      setList(await f());
      return true;
    } catch (err) {
      fail(err, 'Orla could not change the server.');
      return false;
    } finally {
      setBusy(null);
    }
  };

  const remove = async (s: Server) => {
    const ok = await ask({ title: `Remove ${s.name}?`, body: 'It leaves the library and Claude, on every machine.', confirm: 'Remove', danger: true });
    if (ok) await act(s.name, () => api.removeMcp(s.name));
  };

  if (!list) return <div className="au-wrap" role="status" aria-label="Reading the MCP servers" />;
  const editingServer = list.servers.find((s) => s.name === editing);
  const dialog = (
    <SeaDialog open={editing !== null} onClose={() => setEditing(null)} busy={busy !== null && busy === (editing ?? '')} labelledBy="mc-title" className="mc-dialog">
      {editing !== null && (
        <McpForm
          key={editing}
          server={editingServer}
          busy={busy === editing}
          onCancel={() => setEditing(null)}
          onSave={async (name, x) => {
            if (await act(editing, () => api.saveMcp(name, x))) {
              setEditing(null);
              asked.current.delete(name);
            }
          }}
        />
      )}
    </SeaDialog>
  );

  if (list.servers.length === 0 && list.outside.length === 0)
    return (
      <>
      {dialog}
      <EmptyState
        title="No MCP servers yet"
        art={
          <span className="mc-art" aria-hidden="true">
            <span className="mc-art-agent" />
            <span className="mc-art-wire" />
            <span className="mc-art-tools">
              <i />
              <i />
              <i />
            </span>
          </span>
        }
        action={
          <button type="button" className="btn btn-primary" onClick={() => setEditing('')}>
            <Plus />
            Add server
          </button>
        }
      >
        Tools the agent reaches, like GitHub or Linear. Their keys travel encrypted to your other machines.
      </EmptyState>
      </>
    );

  return (
    <div className="au-wrap">
      {dialog}
      <div className="au-col sy-col">
        <section className="au-section">
          <div className="sy-head">
            <h3>In the library</h3>
            <button type="button" className="fl-act" onClick={() => setEditing('')}>
              <Plus />
              Add
            </button>
          </div>
          {list.locked && <p className="au-note mc-note">This machine cannot read the keys yet. They open once another machine that can syncs.</p>}
          {list.servers.length === 0 ? (
            <p className="au-note sy-empty">None yet. Add one, or move in one Claude already has.</p>
          ) : (
            <ul className="au-list">
              {list.servers.map((s) => (
                  <li key={s.name} className="au-row sy-row">
                    <div className="au-main">
                      <span className="au-name au-name-static">
                        <span className="au-text">
                          <span className="au-title">{s.name}</span>
                          <span className="au-desc mc-where">{where(s)}</span>
                        </span>
                      </span>
                      <span className="sy-side">
                        <span className="sy-meta">
                          <McpState s={s} check={checks[s.name]} />
                        </span>
                        <span className="sy-acts">
                          <button type="button" className="fl-act" disabled={!!busy || list.locked} onClick={() => setEditing(s.name)} aria-label={`Edit ${s.name}`}>
                            <Pencil />
                          </button>
                          <button type="button" className="fl-act" disabled={!!busy} onClick={() => void remove(s)} aria-label={`Remove ${s.name}`}>
                            <Trash />
                          </button>
                        </span>
                      </span>
                    </div>
                  </li>
                ))}
            </ul>
          )}
        </section>

        {list.outside.length > 0 && (
          <section className="au-section">
            <div className="sy-head">
              <h3>Only in Claude</h3>
            </div>
            <ul className="au-list">
              {list.outside.map((s) => (
                <li key={s.name} className="au-row sy-row">
                  <div className="au-main">
                    <span className="au-name au-name-static">
                      <span className="au-text">
                        <span className="au-title">{s.name}</span>
                        <span className="au-desc mc-where">{where(s)}</span>
                      </span>
                    </span>
                    <span className="sy-side">
                      <span className="sy-meta" />
                      <span className="sy-acts">
                        <button type="button" className="fl-act" disabled={!!busy} onClick={() => void act(s.name, () => api.adoptMcp(s.name))}>
                          {busy === s.name ? 'Moving…' : 'Move in'}
                        </button>
                      </span>
                    </span>
                  </div>
                </li>
              ))}
            </ul>
          </section>
        )}
      </div>
    </div>
  );
}

/** How a server stands: its tool count once it answered, or why it did not. */
function McpState({ s, check }: { s: Server; check?: { ok: boolean; tools: number; error?: string } }) {
  if (s.state !== 'ready') {
    return (
      <span className="mc-state" data-state={s.state} title={s.error || (s.state === 'taken' ? `Claude already has a server named ${s.name}, set up outside Orla.` : undefined)}>
        {STATE[s.state]}
      </span>
    );
  }
  if (!check) return <span className="mc-state">Checking…</span>;
  if (check.ok)
    return (
      <span className="mc-state" data-state="ok">
        {check.tools === 1 ? '1 tool' : `${check.tools} tools`}
      </span>
    );
  if (check.error === 'SSE servers are not checked') return <span className="mc-state">{STATE.ready}</span>;
  return (
    <span className="mc-state" data-state="error" title={check.error}>
      {check.error ? check.error.charAt(0).toUpperCase() + check.error.slice(1) : 'Failed'}
    </span>
  );
}

function where(s: McpServer): string {
  return s.type === 'stdio' ? [s.command, ...(s.args ?? [])].join(' ') : (s.url ?? '');
}

type Kind = 'url' | 'command';
const KINDS: { id: Kind; label: string }[] = [
  { id: 'url', label: 'URL' },
  { id: 'command', label: 'Command' },
];
const SECRET = 'Saved · empty keeps it';

/**
 * One server, by URL (one header key) or by command (arguments and variables). The two ways are
 * tabs, as in the attach window. A saved value is never shown; leaving it empty keeps it.
 */
function McpForm({ server, busy, onSave, onCancel }: { server?: Server; busy: boolean; onSave: (name: string, s: McpInput) => Promise<unknown>; onCancel: () => void }) {
  const [kind, setKind] = useState<Kind>(server?.type === 'stdio' ? 'command' : 'url');
  const [name, setName] = useState(server?.name ?? '');
  const [url, setUrl] = useState(server?.type === 'stdio' ? '' : (server?.url ?? ''));
  const [urlSeen, setUrlSeen] = useState(false); // the URL's error waits until the box has been left
  const savedHeaders = server && server.type !== 'stdio' ? (server.headers ?? []) : [];
  const [keyName, setKeyName] = useState(savedHeaders[0] ?? 'Authorization');
  const [value, setValue] = useState('');
  const [command, setCommand] = useState(server?.type === 'stdio' ? (server.command ?? '') : '');
  const [argsText, setArgsText] = useState(server?.type === 'stdio' ? (server.args ?? []).join('\n') : '');
  const nextId = useRef(0);
  const [rows, setRows] = useState<EnvRow[]>(() =>
    server?.type === 'stdio' ? (server.env ?? []).map((n) => ({ id: nextId.current++, name: n, value: '', saved: true })) : [],
  );
  const tabs = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const [ink, setInk] = useState<CSSProperties>({ opacity: 0 });
  const id = server ? `mc-${server.name}` : 'mc-new';
  const dups = duplicateNames(rows);
  const urlBad = !!url.trim() && !/^https?:\/\//i.test(url.trim());
  const ready = !!name.trim() && (kind === 'url' ? !!url.trim() && !urlBad : !!command.trim() && dups.length === 0);

  // The dialog shows itself a beat after the form is drawn, so focus waits for it: on the name, or
  // on the first field when editing.
  const form = useRef<HTMLFormElement>(null);
  useEffect(() => {
    const t = setTimeout(() => form.current?.querySelector<HTMLElement>(server ? '.mc-panel input' : 'input')?.focus(), 80);
    return () => clearTimeout(t);
  }, []); // eslint-disable-line react-hooks/exhaustive-deps

  // The line under the tabs slides to the one in front.
  useLayoutEffect(() => {
    const el = tabs.current?.querySelector<HTMLElement>('[aria-selected="true"]');
    if (!el) return;
    const transform = `translateX(${el.offsetLeft}px)`;
    setInk((old) => (old.width === el.offsetWidth && old.transform === transform ? old : { transform, width: el.offsetWidth, opacity: 1 }));
  });

  // Arrows move between the tabs, as in every tab list; the one reached is the one shown.
  const onTabKey = (e: KeyboardEvent) => {
    const i = KINDS.findIndex((k) => k.id === kind);
    const to = e.key === 'ArrowRight' ? i + 1 : e.key === 'ArrowLeft' ? i - 1 : e.key === 'Home' ? 0 : e.key === 'End' ? KINDS.length - 1 : null;
    if (to === null) return;
    e.preventDefault();
    const next = KINDS[(to + KINDS.length) % KINDS.length]!;
    setKind(next.id);
    setTimeout(() => tabs.current?.querySelector<HTMLElement>(`#${id}-tab-${next.id}`)?.focus(), 0);
  };

  const setRow = (rid: number, patch: Partial<EnvRow>) => setRows((r) => r.map((x) => (x.id === rid ? { ...x, ...patch } : x)));
  const addRow = () => {
    setRows((r) => [...r, { id: nextId.current++, name: '', value: '', saved: false }]);
    // The new row's name box takes the focus once it is drawn.
    requestAnimationFrame(() => {
      const names = list.current?.querySelectorAll<HTMLInputElement>('input[data-field="name"]');
      names?.[names.length - 1]?.focus();
    });
  };
  const removeRow = (rid: number) => {
    const at = rows.findIndex((r) => r.id === rid);
    setRows((r) => r.filter((x) => x.id !== rid));
    // Focus stays in the list: on the row that took its place, or on Add when none is left.
    requestAnimationFrame(() => {
      const names = list.current?.querySelectorAll<HTMLInputElement>('input[data-field="name"]');
      if (names && names.length) names[Math.min(at, names.length - 1)]?.focus();
      else document.getElementById(`${id}-add`)?.focus();
    });
  };

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    setUrlSeen(true);
    if (!ready) return;
    if (kind === 'command') {
      void onSave(name.trim(), commandInput(command, argsText, rows));
      return;
    }
    // Other saved keys go back empty, which keeps them.
    const keys: Record<string, string> = Object.fromEntries(savedHeaders.map((k) => [k, '']));
    const k = keyName.trim();
    // A bare token in Authorization is a bearer token; one with its scheme ("Basic …") is kept.
    const v = value.trim();
    if (k && (v || savedHeaders.includes(k))) keys[k] = k.toLowerCase() === 'authorization' && v && !/\s/.test(v) ? `Bearer ${v}` : v;
    void onSave(name.trim(), { type: server?.type === 'sse' ? 'sse' : 'http', url: url.trim(), headers: keys });
  };

  return (
    <form ref={form} className="mc-form" onSubmit={submit} aria-busy={busy}>
      <header className="mc-head">
        <h2 id="mc-title">{server ? `Edit ${server.name}` : 'Add an MCP server'}</h2>
        <button type="button" className="icon-btn" onClick={onCancel} disabled={busy} aria-label="Close">
          <Cross />
        </button>
      </header>
      <fieldset className="sy-fieldset" disabled={busy}>
        {!server && (
          <div className="mc-field">
            <label className="sy-label" htmlFor={`${id}-name`}>
              Name
            </label>
            <input id={`${id}-name`} className="sy-input" value={name} onChange={(e) => setName(e.target.value)} placeholder="github" spellCheck={false} autoComplete="off" />
          </div>
        )}

        <div className="head-tabs mc-tabs" role="tablist" aria-label="How the server is reached" ref={tabs} onKeyDown={onTabKey}>
          <span className="head-tab-ink" style={ink} aria-hidden="true" />
          {KINDS.map((k) => (
            <button
              key={k.id}
              id={`${id}-tab-${k.id}`}
              type="button"
              role="tab"
              className="head-tab"
              aria-selected={kind === k.id}
              aria-controls={`${id}-panel`}
              tabIndex={kind === k.id ? 0 : -1}
              onClick={() => setKind(k.id)}
            >
              {k.id === 'url' ? <LinkIcon /> : <TerminalIcon />}
              {k.label}
            </button>
          ))}
        </div>

        <div id={`${id}-panel`} role="tabpanel" aria-labelledby={`${id}-tab-${kind}`} className="mc-panel" key={kind}>
          {kind === 'url' ? (
            <>
              <div className="mc-field">
                <label className="sy-label" htmlFor={`${id}-url`}>
                  URL
                </label>
                <input
                  id={`${id}-url`}
                  className="sy-input mc-mono"
                  value={url}
                  onChange={(e) => setUrl(e.target.value)}
                  onBlur={() => setUrlSeen(true)}
                  placeholder="https://example.com/mcp"
                  spellCheck={false}
                  autoComplete="off"
                  aria-invalid={(urlSeen && urlBad) || undefined}
                  aria-describedby={urlSeen && urlBad ? `${id}-url-err` : `${id}-url-help`}
                 
                />
                {urlSeen && urlBad ? (
                  <p className="mc-err" id={`${id}-url-err`} role="alert">
                    The URL starts with https:// or http://.
                  </p>
                ) : (
                  <p className="mc-help" id={`${id}-url-help`}>
                    The address of the server's MCP endpoint.
                  </p>
                )}
              </div>
              <div className="mc-field">
                <span className="sy-label" id={`${id}-hdr`}>
                  Header <span className="mc-opt">optional</span>
                </span>
                <div className="mc-key" role="group" aria-labelledby={`${id}-hdr`}>
                  <input className="sy-input mc-mono" value={keyName} onChange={(e) => setKeyName(e.target.value)} aria-label="Header name" spellCheck={false} autoComplete="off" />
                  <input
                    className="sy-input mc-mono"
                    type="password"
                    value={value}
                    onChange={(e) => setValue(e.target.value)}
                    aria-label="Header value"
                    placeholder={savedHeaders.includes(keyName.trim()) ? SECRET : 'Token'}
                    autoComplete="off"
                  />
                </div>
                <p className="mc-help">A bare token under Authorization is sent as a Bearer token. The value is stored encrypted and never shown again.</p>
              </div>
            </>
          ) : (
            <>
              <div className="mc-field">
                <label className="sy-label" htmlFor={`${id}-cmd`}>
                  Command
                </label>
                <input id={`${id}-cmd`} className="sy-input mc-mono" value={command} onChange={(e) => setCommand(e.target.value)} placeholder="npx" spellCheck={false} autoComplete="off" aria-describedby={`${id}-cmd-help`} />
                <p className="mc-help" id={`${id}-cmd-help`}>
                  Orla runs it on this machine and talks to it over stdio.
                </p>
              </div>
              <div className="mc-field">
                <label className="sy-label" htmlFor={`${id}-args`}>
                  Arguments
                </label>
                <textarea
                  id={`${id}-args`}
                  className="sy-input mc-mono mc-args"
                  value={argsText}
                  onChange={(e) => setArgsText(e.target.value)}
                  placeholder={'my-mcp-server@latest\nstdio'}
                  rows={3}
                  spellCheck={false}
                  autoComplete="off"
                  aria-describedby={`${id}-args-help`}
                />
                <p className="mc-help" id={`${id}-args-help`}>
                  One per line.
                </p>
              </div>
              <div className="mc-field">
                <span className="sy-label" id={`${id}-env`}>
                  Environment variables <span className="mc-opt">optional</span>
                </span>
                <div className="mc-env" role="group" aria-labelledby={`${id}-env`} ref={list}>
                  {rows.length > 0 && (
                    <div className="mc-env-cols" aria-hidden="true">
                      <span>Name</span>
                      <span>Value</span>
                      <span />
                    </div>
                  )}
                  {rows.map((r, n) => (
                    <div key={r.id} className="mc-env-row">
                      <input
                        className="sy-input mc-mono"
                        data-field="name"
                        value={r.name}
                        onChange={(e) => setRow(r.id, { name: e.target.value })}
                        aria-label={`Variable ${n + 1} name`}
                        aria-invalid={dups.includes(r.name.trim()) || undefined}
                        aria-describedby={dups.length > 0 ? `${id}-dup` : undefined}
                        placeholder="API_TOKEN"
                        spellCheck={false}
                        autoComplete="off"
                      />
                      <input
                        className="sy-input mc-mono"
                        type="password"
                        value={r.value}
                        onChange={(e) => setRow(r.id, { value: e.target.value })}
                        aria-label={`Variable ${n + 1} value`}
                        placeholder={r.saved ? SECRET : 'Value'}
                        autoComplete="off"
                      />
                      <button type="button" className="icon-btn mc-env-del" onClick={() => removeRow(r.id)} aria-label={`Remove variable ${r.name.trim() || n + 1}`}>
                        <Trash />
                      </button>
                    </div>
                  ))}
                </div>
                {dups.length > 0 && (
                  <p className="mc-err" id={`${id}-dup`} role="alert">
                    {dups.join(', ')} appears more than once.
                  </p>
                )}
                <button type="button" id={`${id}-add`} className="fl-act mc-add" onClick={addRow}>
                  <Plus />
                  Add variable
                </button>
              </div>
            </>
          )}
        </div>

        <footer className="mc-foot">
          <span className="mc-hint">
            <kbd>Esc</kbd> closes
          </span>
          <span className="mc-acts">
            <button type="button" className="btn" onClick={onCancel}>
              Cancel
            </button>
            <button type="submit" className="btn btn-primary" disabled={!ready}>
              <Check />
              {busy ? 'Saving…' : 'Save'}
            </button>
          </span>
        </footer>
      </fieldset>
    </form>
  );
}

import '@/styles/sync.css';
import { useEffect, useRef, useState } from 'react';
import { api } from '@/lib/api';
import { commandInput, duplicateNames, type EnvRow } from '@/lib/mcpform';
import type { McpInput, McpList, McpServer, McpView as Server } from '@/lib/types';
import { ask } from './ConfirmDialog';
import { EmptyState } from './EmptyState';
import { SeaDialog } from './SeaDialog';
import { Pencil, Plus, Trash } from './Icons';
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

/**
 * One server, by URL (one header key) or by command (arguments and variables). A saved value is
 * never shown; leaving it empty keeps it.
 */
function McpForm({ server, busy, onSave, onCancel }: { server?: Server; busy: boolean; onSave: (name: string, s: McpInput) => Promise<unknown>; onCancel: () => void }) {
  const [kind, setKind] = useState<Kind>(server?.type === 'stdio' ? 'command' : 'url');
  const [name, setName] = useState(server?.name ?? '');
  const [url, setUrl] = useState(server?.type === 'stdio' ? '' : (server?.url ?? ''));
  const savedHeaders = server && server.type !== 'stdio' ? (server.headers ?? []) : [];
  const [keyName, setKeyName] = useState(savedHeaders[0] ?? 'Authorization');
  const [value, setValue] = useState('');
  const [command, setCommand] = useState(server?.type === 'stdio' ? (server.command ?? '') : '');
  const [argsText, setArgsText] = useState(server?.type === 'stdio' ? (server.args ?? []).join('\n') : '');
  const nextId = useRef(0);
  const [rows, setRows] = useState<EnvRow[]>(() =>
    server?.type === 'stdio' ? (server.env ?? []).map((n) => ({ id: nextId.current++, name: n, value: '', saved: true })) : [],
  );
  const group = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const id = server ? `mc-${server.name}` : 'mc-new';
  const dups = duplicateNames(rows);
  const ready = !!name.trim() && (kind === 'url' ? !!url.trim() : !!command.trim() && dups.length === 0);

  // A radio group: arrows move the choice, as in a native one.
  const onKind = (e: React.KeyboardEvent) => {
    const step = e.key === 'ArrowRight' || e.key === 'ArrowDown' ? 1 : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? -1 : 0;
    if (!step) return;
    e.preventDefault();
    const next = KINDS[(KINDS.findIndex((k) => k.id === kind) + step + KINDS.length) % KINDS.length]!.id;
    setKind(next);
    group.current?.querySelector<HTMLElement>(`[data-value="${next}"]`)?.focus();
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
      else list.current?.parentElement?.querySelector<HTMLElement>('[data-add]')?.focus();
    });
  };

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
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
    <form className="mc-form" onSubmit={submit} aria-busy={busy}>
      <h2 id="mc-title">{server ? `Edit ${server.name}` : 'Add an MCP server'}</h2>
      <fieldset className="sy-fieldset" disabled={busy}>
        {!server && (
          <>
            <label className="sy-label" htmlFor={`${id}-name`}>
              Name
            </label>
            <input id={`${id}-name`} className="sy-input" value={name} onChange={(e) => setName(e.target.value)} placeholder="github" spellCheck={false} autoComplete="off" autoFocus />
          </>
        )}
        <span className="sy-label" id={`${id}-kind`}>
          Type
        </span>
        <div ref={group} className="mc-kinds" role="radiogroup" aria-labelledby={`${id}-kind`} onKeyDown={onKind}>
          {KINDS.map((k) => (
            <button key={k.id} type="button" role="radio" aria-checked={kind === k.id} tabIndex={kind === k.id ? 0 : -1} data-value={k.id} className="mc-kind" onClick={() => setKind(k.id)}>
              {k.label}
            </button>
          ))}
        </div>

        {kind === 'url' ? (
          <>
            <label className="sy-label" htmlFor={`${id}-url`}>
              URL
            </label>
            <input id={`${id}-url`} className="sy-input mc-mono" value={url} onChange={(e) => setUrl(e.target.value)} placeholder="https://example.com/mcp" spellCheck={false} autoComplete="off" autoFocus={!!server} />
            <span className="sy-label">Header</span>
            <div className="mc-key">
              <input className="sy-input mc-mono" value={keyName} onChange={(e) => setKeyName(e.target.value)} aria-label="Header name" spellCheck={false} autoComplete="off" />
              <input
                className="sy-input mc-mono"
                type="password"
                value={value}
                onChange={(e) => setValue(e.target.value)}
                aria-label="Header value"
                placeholder={savedHeaders.includes(keyName.trim()) ? 'Saved · empty keeps it' : 'Token'}
                autoComplete="off"
              />
            </div>
          </>
        ) : (
          <>
            <label className="sy-label" htmlFor={`${id}-cmd`}>
              Command
            </label>
            <input id={`${id}-cmd`} className="sy-input mc-mono" value={command} onChange={(e) => setCommand(e.target.value)} placeholder="npx" spellCheck={false} autoComplete="off" autoFocus={!!server} />
            <label className="sy-label" htmlFor={`${id}-args`}>
              Arguments, one per line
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
            />
            <span className="sy-label" id={`${id}-env`}>
              Environment variables
            </span>
            <div ref={list} className="mc-env" role="group" aria-labelledby={`${id}-env`}>
              {rows.map((r, n) => (
                <div key={r.id} className="mc-env-row">
                  <input
                    className="sy-input mc-mono"
                    data-field="name"
                    value={r.name}
                    onChange={(e) => setRow(r.id, { name: e.target.value })}
                    aria-label={`Variable ${n + 1} name`}
                    aria-invalid={dups.includes(r.name.trim()) || undefined}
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
                    placeholder={r.saved ? 'Saved · empty keeps it' : 'Value'}
                    autoComplete="off"
                  />
                  <button type="button" className="fl-act fl-act-delete" onClick={() => removeRow(r.id)} aria-label={`Remove variable ${r.name.trim() || n + 1}`}>
                    <Trash />
                  </button>
                </div>
              ))}
            </div>
            {dups.length > 0 && (
              <p className="au-note mc-dup" role="alert">
                {dups.join(', ')} appears more than once.
              </p>
            )}
            <button type="button" className="fl-act mc-add" data-add onClick={addRow}>
              <Plus />
              Add variable
            </button>
          </>
        )}
        <div className="mc-acts">
          <button type="button" className="btn" onClick={onCancel}>
            Cancel
          </button>
          <button type="submit" className="btn btn-primary" disabled={!ready}>
            {busy ? 'Saving…' : 'Save'}
          </button>
        </div>
      </fieldset>
    </form>
  );
}

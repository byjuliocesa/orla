import '@/styles/automations.css';
import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { api } from '@/lib/api';
import { layout } from '@/lib/flowlayout';
import { type Pending, worst } from '@/lib/pending';
import type { Flow, Session } from '@/lib/types';
import { AutomationsView } from './AutomationsView';
import { ask } from './ConfirmDialog';
import { Archive, ArrowLeft, Bolt, BracesIcon, ChevronRight, Copy, Books, FlowIcon, KeyIcon, PuzzleIcon, ChatIcon, Trash } from './Icons';
import { FlowEmpty } from './FlowView';
import { EnvView } from './EnvView';
import { McpView } from './McpView';
import { SecretsView } from './SecretsView';
import { WhatsAppView } from './WhatsAppView';
import { PendingDot } from './Sidebar';
import { Tooltip } from './Tooltip';
import { SyncChip, SyncView, useLibrary } from './SyncView';
import { toast } from './Toast';

type Tab = 'skills' | 'flows' | 'automations' | 'mcp' | 'envs' | 'secrets' | 'whatsapp';
const TAB_KEY = 'orla.library.tab';

/**
 * The Library: everything the owner keeps for every session. Flows, which sessions choose to
 * follow, and automations, which run with a session or on their own.
 */
export function LibraryView({ sessions, pending, onBack, openSession }: { sessions: Session[]; pending: Pending[]; onBack: () => void; openSession: (id: string) => void }) {
  const [tab, setTabState] = useState<Tab>(() => {
    try {
      const t = localStorage.getItem(TAB_KEY);
      return t === 'flows' || t === 'automations' || t === 'mcp' || t === 'envs' || t === 'secrets' || t === 'whatsapp' ? t : 'skills';
    } catch {
      return 'skills';
    }
  });
  const setTab = (t: Tab) => {
    setTabState(t);
    try {
      localStorage.setItem(TAB_KEY, t);
    } catch {}
  };
  const [lib, setLib, reloadLib] = useLibrary();
  const order: Tab[] = ['skills', 'flows', 'automations', 'mcp', 'envs', 'secrets', 'whatsapp'];
  const [from, setFrom] = useState<'left' | 'right'>('left');
  const pick = (t: Tab) => {
    setFrom(order.indexOf(t) >= order.indexOf(tab) ? 'right' : 'left');
    setTab(t);
  };
  // Where the tabs do not all fit, the row scrolls: the one in front is always in view.
  const tabsRef = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    tabsRef.current?.querySelector('.head-tab[aria-pressed="true"]')?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  }, [tab]);
  return (
    <div className="lib">
      <header className="lib-headbar">
        <div className="lib-top">
          <button className="icon-btn lib-back" onClick={onBack} aria-label="Back">
            <ArrowLeft />
          </button>
          <h1 className="lib-h1">Library</h1>
        </div>
        <div className="head-main">
          <div className="head-tabs" role="group" aria-label="Show" ref={tabsRef}>
            <button className="head-tab" aria-pressed={tab === 'skills'} onClick={() => pick('skills')}>
              <Books />
              Skills
            </button>
            <button className="head-tab" aria-pressed={tab === 'flows'} onClick={() => pick('flows')}>
              <FlowIcon />
              Flows
            </button>
            <button className="head-tab" aria-pressed={tab === 'automations'} onClick={() => pick('automations')}>
              <Bolt />
              Automations
            </button>
            <button className="head-tab" aria-pressed={tab === 'mcp'} onClick={() => pick('mcp')}>
              <PuzzleIcon />
              MCP
            </button>
            <button className="head-tab" aria-pressed={tab === 'envs'} onClick={() => pick('envs')}>
              <BracesIcon />
              Environments
            </button>
            <button className="head-tab" aria-pressed={tab === 'secrets'} onClick={() => pick('secrets')}>
              <KeyIcon />
              Secrets
            </button>
            {(() => {
              const items = pending.filter((p) => p.tab === 'whatsapp');
              const btn = (
                <button className="head-tab" data-icon="chat" aria-pressed={tab === 'whatsapp'} onClick={() => pick('whatsapp')}>
                  <ChatIcon />
                  WhatsApp
                  {items.length > 0 && <PendingDot level={worst(items)!.level} />}
                  {items.length > 0 && <span className="visually-hidden">, {items.map((p) => p.reason).join('; ')}</span>}
                </button>
              );
              return items.length > 0 ? (
                <Tooltip side="bottom" label={items.map((p) => p.reason).join(' · ')}>
                  {btn}
                </Tooltip>
              ) : (
                btn
              );
            })()}
          </div>
          {lib && <SyncChip st={lib} setSt={setLib} onConnect={() => pick('skills')} />}
        </div>
      </header>
      <div className="tab-stage" key={tab} data-from={from}>
        {tab === 'flows' ? (
          <FlowLibrary sessions={sessions} />
        ) : tab === 'automations' ? (
          <AutomationsView sessions={sessions} />
        ) : tab === 'mcp' ? (
          <McpView />
        ) : tab === 'envs' ? (
          <EnvView />
        ) : tab === 'secrets' ? (
          <SecretsView sessions={sessions} openSession={openSession} />
        ) : tab === 'whatsapp' ? (
          <WhatsAppView />
        ) : (
          <SyncView st={lib} setSt={setLib} reload={reloadLib} openSession={openSession} />
        )}
      </div>
    </div>
  );
}

function FlowLibrary({ sessions }: { sessions: Session[] }) {
  const [flows, setFlows] = useState<Flow[] | null>(null);
  const [archived, setArchived] = useState<Flow[]>([]);
  const [open, setOpen] = useState<string | null>(null);
  const [tick, setTick] = useState(0);
  useEffect(() => {
    let stale = false;
    api.flows('').then((r) => !stale && setFlows(r.flows), () => !stale && setFlows([]));
    api.archivedFlows().then((r) => !stale && setArchived(r.flows), () => {});
    return () => {
      stale = true;
    };
  }, [tick]);

  const act = async (action: 'archive' | 'restore' | 'delete' | 'duplicate', f: Flow) => {
    if (action === 'delete' && !(await ask({ title: `Delete ${f.title}?`, body: `${f.title} is removed for good. Archive it instead to keep it.`, confirm: 'Delete', danger: true }))) return;
    if (action === 'archive' && !(await ask({ title: `Archive ${f.title}?`, body: 'No session follows it any more; it waits in the archive.', confirm: 'Archive', danger: false }))) return;
    try {
      await api.flowAction(action, f.name, undefined, '');
      toast(`${f.title} ${{ archive: 'archived', restore: 'restored', delete: 'deleted', duplicate: 'duplicated' }[action]}.`, 'info');
    } catch (err) {
      toast(err instanceof Error ? err.message : 'Orla could not change the flow.');
    }
    setTick((t) => t + 1);
  };

  if (!flows) return <div className="au-wrap" role="status" aria-label="Reading the flows" />;
  if (flows.length === 0 && archived.length === 0)
    return (
      <div className="au-wrap au-empty-wrap">
        <FlowEmpty text="The steps the AI follows for a kind of task. Create one from a session’s Flow tab." />
      </div>
    );
  const followers = (f: Flow) => sessions.filter((s) => s.flows?.includes(f.name));

  return (
    <div className="au-wrap">
      <div className="au-col">
        <div className="au-head">
          <div>
            <h2>Flows</h2>
            <p>How each kind of task is done. A session follows the ones it picks, in its Flow tab.</p>
          </div>
        </div>
        {flows.length === 0 ? (
          <p className="au-note">No flows yet. Create one from a session’s Flow tab, or with /newflow.</p>
        ) : (
          <ul className="au-list">
            {flows.map((f) => {
              const by = followers(f);
              const lay = layout(f);
              return (
                <li key={f.name} className="au-row" data-open={open === f.name || undefined}>
                  <div className="au-main">
                    <button type="button" className="au-name" aria-expanded={open === f.name} onClick={() => setOpen(open === f.name ? null : f.name)}>
                      <ChevronRight />
                      <span className="au-text">
                        <span className="au-title">{f.title}</span>
                        <span className="au-desc">{f.description}</span>
                      </span>
                    </button>
                    <span className="au-trigger num">{f.steps.length === 1 ? "1 step" : `${f.steps.length} steps`}</span>
                    <span className="au-count">{by.length === 0 ? 'No session' : by.length === 1 ? '1 session' : `${by.length} sessions`}</span>
                  </div>
                  {open === f.name && (
                    <div className="au-detail">
                      <ol className="lib-steps">
                        {f.steps.map((s) => (
                          <li key={s.id} data-side={(lay.cells.get(s.id)?.col ?? 0) > 0 || undefined}>
                            <span className="lib-step">{s.title}</span>
                            {s.branches.map((b, i) => (
                              <span key={i} className="lib-branch">
                                ↳ {f.steps.find((x) => x.id === b.to)?.title ?? b.to}
                                {b.when ? ` ${b.when}` : ''}
                              </span>
                            ))}
                          </li>
                        ))}
                      </ol>
                      {by.length > 0 && <p className="au-note">Followed in {by.map((s) => s.title || s.cwd).join(', ')}.</p>}
                      <div className="fl-actions">
                        <button type="button" className="fl-act" onClick={() => void act('duplicate', f)}>
                          <Copy />
                          Duplicate
                        </button>
                        <button type="button" className="fl-act fl-act-archive" onClick={() => void act('archive', f)}>
                          <Archive />
                          Archive
                        </button>
                        <button type="button" className="fl-act fl-act-delete" onClick={() => void act('delete', f)}>
                          <Trash />
                          Delete
                        </button>
                      </div>
                    </div>
                  )}
                </li>
              );
            })}
          </ul>
        )}
        {archived.length > 0 && (
          <section className="au-section">
            <h3>Archived</h3>
            <ul className="au-list">
              {archived.map((f) => (
                <li key={f.name} className="au-row">
                  <div className="au-main">
                    <span className="au-name au-name-static">
                      <span className="au-text">
                        <span className="au-title">{f.title}</span>
                        <span className="au-desc">{f.steps.length} steps</span>
                      </span>
                    </span>
                    <button type="button" className="fl-restore" onClick={() => void act('restore', f)}>
                      Restore
                    </button>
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

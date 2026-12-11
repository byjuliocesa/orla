import '@/styles/chat.css';
import '@/styles/sync.css';
import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent } from 'react';
import { Check, Cross, FileIcon, ImageIcon, Spinner, VideoIcon } from './Icons';
import { ext, guessType, kindOf, size, type Attachment } from './Attachments';
import { SeaDialog } from './SeaDialog';

// The window Ctrl+U and the + button open: pick or drop files, see what is attached, remove it.
// It is a modal, so it never sits on the text being written, and Esc gives the keyboard back.

type Tab = 'files' | 'photos';
const TABS: { id: Tab; label: string }[] = [
  { id: 'files', label: 'Files' },
  { id: 'photos', label: 'Photos' },
];

const isMedia = (f: File) => /^(image|video)\//.test(f.type || guessType(f.name));

export function AttachDialog({
  open,
  items,
  add,
  remove,
  onClose,
  onClosed,
}: {
  open: boolean;
  items: Attachment[];
  add: (files: Iterable<File>) => void;
  remove: (key: string) => void;
  onClose: () => void;
  /** After the window has left: where the keyboard goes back to. */
  onClosed: () => void;
}) {
  const [tab, setTab] = useState<Tab>('files');
  const [over, setOver] = useState(false);
  const [note, setNote] = useState('');
  const input = useRef<HTMLInputElement>(null);
  const drop = useRef<HTMLButtonElement>(null);
  const list = useRef<HTMLUListElement>(null);
  const tabs = useRef<HTMLDivElement>(null);
  const [ink, setInk] = useState<React.CSSProperties>({ opacity: 0 });

  // The line under the tabs slides to the one in front.
  useLayoutEffect(() => {
    const el = tabs.current?.querySelector<HTMLElement>('[aria-selected="true"]');
    if (!el) return;
    const transform = `translateX(${el.offsetLeft}px)`;
    setInk((old) => (old.width === el.offsetWidth && old.transform === transform ? old : { transform, width: el.offsetWidth, opacity: 1 }));
  });

  // The dialog shows itself a beat after it is asked for, so focus waits for it: on the drop area,
  // where Enter browses at once.
  useEffect(() => {
    if (!open) return;
    const t = setTimeout(() => drop.current?.focus(), 80);
    return () => clearTimeout(t);
  }, [open]);

  const photos = tab === 'photos';
  const take = (files: FileList | File[]) => {
    const all = Array.from(files);
    const ok = photos ? all.filter(isMedia) : all;
    setNote(ok.length < all.length ? 'Photos takes images and videos only. Use Files for the rest.' : '');
    if (ok.length) add(ok);
  };

  const pick = (t: Tab) => {
    setTab(t);
    setNote('');
  };
  // Arrows move between the tabs, as in every tab list; the one reached is the one shown.
  const onTabKey = (e: KeyboardEvent) => {
    const i = TABS.findIndex((t) => t.id === tab);
    const to = e.key === 'ArrowRight' ? i + 1 : e.key === 'ArrowLeft' ? i - 1 : e.key === 'Home' ? 0 : e.key === 'End' ? TABS.length - 1 : null;
    if (to === null) return;
    e.preventDefault();
    const next = TABS[(to + TABS.length) % TABS.length]!;
    pick(next.id);
    setTimeout(() => tabs.current?.querySelector<HTMLElement>(`#ad-tab-${next.id}`)?.focus(), 0);
  };

  const drop1 = (key: string) => {
    remove(key);
    // Focus lands on what is next to the one removed, never nowhere.
    setTimeout(() => (list.current?.querySelector<HTMLElement>('.ad-remove') ?? drop.current)?.focus(), 0);
  };

  const done = items.filter((a) => a.upload).length;

  return (
    <SeaDialog open={open} onClose={onClose} onClosed={onClosed} labelledBy="ad-title" className="ad-dialog">
      <div
        className="ad"
        onKeyDown={(e) => {
          // Ctrl+U, here, browses for what the tab in front takes.
          if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'u') {
            e.preventDefault();
            e.stopPropagation();
            input.current?.click();
          }
        }}
        onPaste={(e) => {
          if (e.clipboardData.files.length === 0) return;
          e.preventDefault();
          take(e.clipboardData.files);
        }}
      >
        <header className="ad-head">
          <h2 id="ad-title">Add files or photos</h2>
          <button type="button" className="icon-btn" onClick={onClose} aria-label="Close">
            <Cross />
          </button>
        </header>

        <div className="head-tabs ad-tabs" role="tablist" aria-label="What to add" ref={tabs} onKeyDown={onTabKey}>
          <span className="head-tab-ink" style={ink} aria-hidden="true" />
          {TABS.map((t) => (
            <button
              key={t.id}
              id={`ad-tab-${t.id}`}
              type="button"
              role="tab"
              className="head-tab"
              aria-selected={tab === t.id}
              aria-controls="ad-panel"
              tabIndex={tab === t.id ? 0 : -1}
              onClick={() => pick(t.id)}
            >
              {t.id === 'files' ? <FileIcon /> : <ImageIcon />}
              {t.label}
            </button>
          ))}
        </div>

        <div id="ad-panel" role="tabpanel" aria-labelledby={`ad-tab-${tab}`} className="ad-panel" key={tab}>
          <input
            ref={input}
            type="file"
            multiple
            hidden
            accept={photos ? 'image/*,video/*' : undefined}
            onChange={(e) => {
              if (e.target.files) take(e.target.files);
              e.target.value = '';
              drop.current?.focus();
            }}
          />
          <button
            ref={drop}
            type="button"
            className="ad-drop"
            data-over={over || undefined}
            onClick={() => input.current?.click()}
            onDragOver={(e) => {
              if (!e.dataTransfer.types.includes('Files')) return;
              e.preventDefault();
              setOver(true);
            }}
            onDragLeave={(e) => !e.currentTarget.contains(e.relatedTarget as Node) && setOver(false)}
            onDrop={(e) => {
              setOver(false);
              if (!e.dataTransfer.files.length) return;
              e.preventDefault();
              take(e.dataTransfer.files);
            }}
          >
            <span className="ad-drop-icon">{photos ? <ImageIcon /> : <FileIcon />}</span>
            <span className="ad-drop-title">{over ? 'Drop to attach' : photos ? 'Drop photos or videos here' : 'Drop files here'}</span>
            <span className="ad-drop-sub">
              Or press <kbd>Enter</kbd> to browse
            </span>
          </button>
          <p className="ad-note" role="status">
            {note}
          </p>
        </div>

        <section className="ad-attached" aria-label="Attached">
          {items.length === 0 ? (
            <p className="ad-empty">Nothing attached yet. Pasting a screenshot works here too.</p>
          ) : (
            <>
              <h3 className="ad-count">
                Attached <span className="num">{items.length}</span>
              </h3>
              <ul className="ad-list" ref={list}>
                {items.map((a) => {
                  const kind = kindOf(a);
                  const state = a.error ? 'error' : a.upload ? 'done' : 'up';
                  return (
                    <li key={a.key} className="ad-row" data-state={state}>
                      <span className="ad-thumb">
                        {kind === 'image' && a.upload ? <img src={`/v1/uploads/${a.upload.id}`} alt="" /> : kind === 'video' ? <VideoIcon /> : <FileIcon />}
                      </span>
                      <span className="ad-text">
                        <span className="ad-name">{a.name}</span>
                        <span className="ad-meta">
                          {a.error ? `Failed: ${a.error}` : !a.upload ? `Uploading ${Math.round(a.progress * 100)}%` : `${ext(a.name)} · ${size(a.size)}`}
                        </span>
                      </span>
                      {state === 'up' && <Spinner />}
                      <button type="button" className="icon-btn ad-remove" onClick={() => drop1(a.key)} aria-label={`Remove ${a.name}`}>
                        <Cross />
                      </button>
                    </li>
                  );
                })}
              </ul>
            </>
          )}
        </section>

        <footer className="ad-foot">
          <span className="ad-hint">
            <kbd>Esc</kbd> back to the prompt
          </span>
          <button type="button" className="btn btn-primary" onClick={onClose}>
            <Check />
            {done > 0 ? `Done, ${done} attached` : 'Done'}
          </button>
        </footer>
      </div>
    </SeaDialog>
  );
}

import { interruption, type Update } from '@/lib/update';
import { ask } from './ConfirmDialog';
import { ArrowRight, Check, Download, Spinner, SyncIcon, TerminalIcon, Waiting } from './Icons';
import { toast } from './Toast';
import { Tooltip } from './Tooltip';

const failed = (e: unknown) => toast(e instanceof Error ? e.message : 'Orla did not answer. Try again.');

/** The version installed, the newer one when there is one, and the button that moves to it. */
export function UpdateRow({ update }: { update: Update }) {
  const { status: s, lost, checking } = update;
  if (!s) return <div className="st-update" aria-busy="true" />;

  const busy = s.state !== 'idle';
  const ready = !busy && !!s.installed && !s.available;
  const next = s.available ? s.latest : s.installed;

  const go = async () => {
    try {
      // Read again: runs may have started since the page opened.
      const now = await update.refresh();
      const cut = now.restarts ? now.running : [];
      if (cut.length) {
        const ok = await ask({
          title: ready ? 'Restart Orla now?' : `Update to ${next}?`,
          body: interruption(cut),
          confirm: ready ? 'Restart' : 'Update',
          danger: cut.some((a) => a.kind === 'terminal'),
        });
        if (!ok) return;
      }
      await update.apply(cut.map((a) => a.id));
    } catch (e) {
      failed(e);
    }
  };

  let note = null;
  if (!s.current) note = [<TerminalIcon key="i" />, 'Built from source, no updates'];
  else if (s.state === 'downloading') note = [<Spinner key="i" />, 'Downloading'];
  else if (s.state === 'restarting') note = [<Spinner key="i" />, 'Restarting'];
  else if (ready) note = [<Waiting key="i" />, s.restarts ? 'Waiting to restart' : 'Installed. Restart Orla to use it'];
  else if (!s.available && s.latest) note = [<Check key="i" />, 'Latest'];

  const error = lost ? `Orla did not come back. See why with: journalctl --user -u ${s.unit}` : s.error;
  return (
    <>
      <div className="st-update">
        <span className="st-update-tags">
          <span>{s.current || 'dev'}</span>
          {next && (
            <>
              <ArrowRight />
              {s.notes ? (
                <Tooltip label="Release notes" side="top">
                  <a href={s.notes} target="_blank" rel="noreferrer" aria-label={`${next}, release notes`}>
                    {next}
                  </a>
                </Tooltip>
              ) : (
                <span>{next}</span>
              )}
            </>
          )}
        </span>
        <span className="st-update-note" data-ok={!busy && !ready && s.current ? '' : undefined} data-wait={ready || undefined} role="status">
          {note}
        </span>
        {!busy && !ready && s.current && (
          <Tooltip label="Check for updates" side="top">
            <button type="button" className="icon-btn st-update-check" data-busy={checking || undefined} disabled={checking} aria-label="Check for updates" onClick={() => void update.check().catch(failed)}>
              <SyncIcon />
            </button>
          </Tooltip>
        )}
        {!busy && (s.available || (ready && s.restarts)) && (
          <button type="button" className="btn btn-primary" onClick={() => void go()}>
            {ready ? <SyncIcon /> : <Download />}
            {ready ? 'Restart' : 'Update'}
          </button>
        )}
      </div>
      {error && (
        <p className="st-update-error" role="alert">
          {error}
        </p>
      )}
    </>
  );
}

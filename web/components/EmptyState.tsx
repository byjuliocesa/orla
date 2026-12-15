/** The Library's empty tab: a short title, one line on what goes there if the title does not say it, and the way to add it. */
export function EmptyState({ title, children, action, art }: { title: string; children?: React.ReactNode; action?: React.ReactNode; art?: React.ReactNode }) {
  return (
    <div className="au-wrap au-empty-wrap">
      <div className="au-empty">
        {art ?? (
          <span className="au-empty-art" aria-hidden="true">
            <i />
            <i />
            <i />
          </span>
        )}
        <h2>{title}</h2>
        {children && <p>{children}</p>}
        {action}
      </div>
    </div>
  );
}

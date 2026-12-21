import '@/styles/settings.css';
import { type KeyboardEvent, useEffect, useRef, useState } from 'react';
import { readTheme, saveTheme, THEMES, type Ground, type Theme } from '@/lib/theme';
import type { Update } from '@/lib/update';
import { AccountsSection } from './Accounts';
import { ArrowLeft, Check } from './Icons';
import { UpdateRow } from './UpdateRow';

const NAMES: Record<Theme, { name: string; hint: string }> = {
  blue: { name: 'Night blue', hint: 'The sea at night. The default.' },
  black: { name: 'Black', hint: 'Neutral greys, no tint.' },
  white: { name: 'White', hint: 'Dark text on a light ground, for daylight.' },
  system: { name: 'System', hint: 'This device’s mode: White in light, Black in dark.' },
};

/** The version of this Orla, the accounts its sessions run on, and the ground this browser draws it on. */
export function SettingsView({ onBack, update }: { onBack: () => void; update: Update }) {
  return (
    <div className="lib st">
      <header className="lib-headbar">
        <div className="lib-top">
          <button className="icon-btn lib-back" onClick={onBack} aria-label="Back">
            <ArrowLeft />
          </button>
          <h1 className="lib-h1">Settings</h1>
        </div>
      </header>
      <div className="st-scroll">
        <div className="st-col">
          <section className="st-section" aria-labelledby="st-version">
            <h2 id="st-version">Version</h2>
            <UpdateRow update={update} />
          </section>
          <AccountsSection />
          <section className="st-section" aria-labelledby="st-theme">
            <h2 id="st-theme">Theme</h2>
            <p className="st-lead">The ground of every screen, the login included. Kept in this browser.</p>
            <ThemePicker />
          </section>
        </div>
      </div>
    </div>
  );
}

function ThemePicker() {
  const [theme, setTheme] = useState<Theme>(readTheme);
  const group = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const on = (e: Event) => setTheme((e as CustomEvent<Theme>).detail);
    addEventListener('orla-theme', on);
    return () => removeEventListener('orla-theme', on);
  }, []);
  const pick = (t: Theme) => {
    setTheme(t);
    saveTheme(t);
  };
  // A radio group: arrows move the choice, as in a native one.
  const onKey = (e: KeyboardEvent) => {
    const step = e.key === 'ArrowRight' || e.key === 'ArrowDown' ? 1 : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? -1 : 0;
    if (!step) return;
    e.preventDefault();
    const next = THEMES[(THEMES.indexOf(theme) + step + THEMES.length) % THEMES.length] ?? theme;
    pick(next);
    group.current?.querySelector<HTMLElement>(`[data-value="${next}"]`)?.focus();
  };
  return (
    <div ref={group} className="st-themes" role="radiogroup" aria-labelledby="st-theme" onKeyDown={onKey}>
      {THEMES.map((t) => (
        <button
          key={t}
          type="button"
          role="radio"
          aria-checked={theme === t}
          tabIndex={theme === t ? 0 : -1}
          data-value={t}
          className="st-theme"
          onClick={() => pick(t)}
        >
          {t === 'system' ? (
            <span className="st-split">
              <Preview ground="white" />
              <Preview ground="black" />
            </span>
          ) : (
            <Preview ground={t} />
          )}
          <span className="st-theme-foot">
            <span className="st-theme-text">
              <span className="st-theme-name">{NAMES[t].name}</span>
              <span className="st-theme-hint">{NAMES[t].hint}</span>
            </span>
            <span className="st-theme-mark" aria-hidden="true">
              {theme === t && <Check />}
            </span>
          </span>
        </button>
      ))}
    </div>
  );
}

/** A small Orla in that ground's own tokens: the sidebar, a prompt, an answer and the composer. */
function Preview({ ground }: { ground: Ground }) {
  return (
    <span className="st-preview" data-theme={ground} aria-hidden="true">
      <span className="st-pv-side">
        <i className="st-pv-logo" />
        <i />
        <i className="st-pv-on" />
        <i />
      </span>
      <span className="st-pv-main">
        <i className="st-pv-prompt" />
        <i className="st-pv-line" />
        <i className="st-pv-line st-pv-short" />
        <i className="st-pv-ok" />
        <span className="st-pv-box">
          <i className="st-pv-send" />
        </span>
      </span>
    </span>
  );
}

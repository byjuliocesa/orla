import { describe, expect, it } from 'vitest';
import { commandInput, duplicateNames, envToSend, parseArgs, type EnvRow } from './mcpform';

const row = (id: number, name: string, value: string, saved = false): EnvRow => ({ id, name, value, saved });

describe('parseArgs', () => {
  it('takes one argument per line and drops blank ones', () => {
    expect(parseArgs('tool@latest\n\n  stdio  \n')).toEqual(['tool@latest', 'stdio']);
  });
  it('keeps spaces inside an argument', () => {
    expect(parseArgs('--name=a b')).toEqual(['--name=a b']);
  });
});

describe('envToSend', () => {
  it('sends new values and skips empty new rows', () => {
    expect(envToSend([row(1, 'API_URL', 'https://x.example'), row(2, '', ''), row(3, 'EMPTY', '')])).toEqual({ API_URL: 'https://x.example' });
  });
  it('sends a saved row empty so the saved value stays', () => {
    expect(envToSend([row(1, 'API_TOKEN', '', true)])).toEqual({ API_TOKEN: '' });
  });
  it('drops a variable whose row was removed', () => {
    expect(envToSend([row(1, 'A', 'x')])).not.toHaveProperty('B');
  });
});

describe('duplicateNames', () => {
  it('names a variable used twice', () => {
    expect(duplicateNames([row(1, 'A', 'x'), row(2, ' A ', 'y'), row(3, 'B', 'z')])).toEqual(['A']);
  });
});

describe('commandInput', () => {
  it('builds a stdio server', () => {
    expect(commandInput(' npx ', 'tool@latest\nstdio', [row(1, 'TOKEN', 't')])).toEqual({
      type: 'stdio',
      command: 'npx',
      args: ['tool@latest', 'stdio'],
      env: { TOKEN: 't' },
    });
  });
});

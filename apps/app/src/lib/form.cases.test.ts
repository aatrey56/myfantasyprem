/**
 * The form cases shared with the Go server (server/internal/statuspage,
 * statuspage_test.go runs the same file). A rule change here fails there
 * until both sides agree, so the mocks and the server cannot drift.
 */
import cases from '../../../../server/internal/statuspage/testdata/form_cases.json';
import { form, formAsOf, formGameweek } from './form';

/** The window's end unless a case sets one (the file's _about). */
const DEFAULT_AS_OF = Date.parse('2026-11-30T20:00:00Z');

describe('shared form cases: formGameweek', () => {
  it.each(cases.gameweek.map((c) => [c.name, c] as const))('%s', (_, c) => {
    expect(formGameweek(c.current, c.currentFinished)).toBe(c.want);
  });
});

describe('shared form cases: formAsOf', () => {
  it.each(cases.asOf.map((c) => [c.name, c] as const))('%s', (_, c) => {
    expect(formAsOf(c.fixtures, c.formGameweek)).toBe(c.want === null ? null : Date.parse(c.want));
  });
});

describe('shared form cases: form', () => {
  it.each(cases.form.map((c) => [c.name, c] as const))('%s', (_, c) => {
    const asOf = 'asOf' in c && c.asOf ? Date.parse(c.asOf) : DEFAULT_AS_OF;
    expect(form(c.matches, asOf)).toBe(c.want);
  });
});

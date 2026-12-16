import { describe, it, expect, vi } from 'vitest';
import { readFileSync } from 'node:fs';
import { extractJiraTicket } from '../get-fixedversion.js';

vi.mock('../jira-api.js', () => ({
  getIssue: vi.fn()
}));

// Shared with jira-linter (Go) and release-bot.yaml (shell).
const sharedCases = JSON.parse(
  readFileSync(new URL('../../../../testdata/ticket-detection-cases.json', import.meta.url), 'utf8')
).cases;

describe('extractJiraTicket (shared ticket detection cases)', () => {
  it('has cases', () => {
    expect(sharedCases.length).toBeGreaterThan(0);
  });

  for (const { input, expected, note } of sharedCases) {
    it(`${input} -> ${expected} (${note})`, () => {
      expect(extractJiraTicket(input)).toBe(expected);
    });
  }
});

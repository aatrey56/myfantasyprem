import { readFileSync } from 'node:fs';
import { join } from 'node:path';

import { hideBootSplash } from './boot-splash';
import { APP_NAME } from '@/constants/app';

describe('the web boot screen', () => {
  const html = readFileSync(join(__dirname, '../../public/index.html'), 'utf8');

  it('is in index.html outside #root, with a spinner and no inline script (CSP)', () => {
    expect(html).toMatch(/<div id="root"><\/div>\s*<div id="boot-splash"/);
    expect(html).toContain('class="spinner"');
    expect(html).not.toMatch(/<script/);
  });

  it('gives way to the noscript message and offers a reload hint after 20s', () => {
    expect(html).toMatch(
      /<noscript\s*><style>\s*#boot-splash\s*\{\s*display:\s*none;?\s*\}\s*<\/style><\/noscript\s*>/,
    );
    expect(html).toContain('Taking too long? Reload the page');
    expect(html).toMatch(/animation: boot-hint [\d.]+s ease 20s forwards/);
  });

  it('names the app as brand.json does (Expo fills %WEB_TITLE% in <title> only)', () => {
    expect(html).toContain(`<span>${APP_NAME}</span>`);
  });

  it('is removed by the app', () => {
    const remove = jest.fn();
    const getElementById = jest.fn(() => ({ remove }) as unknown as HTMLElement);
    hideBootSplash({ getElementById });
    expect(getElementById).toHaveBeenCalledWith('boot-splash');
    expect(remove).toHaveBeenCalled();
    // Already gone (or native): nothing to do.
    expect(() => hideBootSplash({ getElementById: () => null })).not.toThrow();
    expect(() => hideBootSplash(undefined)).not.toThrow();
  });
});

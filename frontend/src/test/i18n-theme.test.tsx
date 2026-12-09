import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { I18nProvider } from '../i18n/I18nProvider';
import { useI18n } from '../i18n/context';
import { enMessages } from '../i18n/en';
import { zhMessages } from '../i18n/zh';
import { ThemeModeProvider } from '../theme/ThemeModeProvider';
import { useThemeMode } from '../theme/context';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { ThemeLangControls } from '../components/ThemeLangControls';

function Probe() {
  const { locale, t } = useI18n();
  const { mode, resolvedMode } = useThemeMode();
  return (
    <div>
      <span data-testid="locale">{locale}</span>
      <span data-testid="title">{t('nav.pools')}</span>
      <span data-testid="theme-mode">{mode}</span>
      <span data-testid="resolved-mode">{resolvedMode}</span>
      <ThemeLangControls />
    </div>
  );
}

function renderProbe() {
  return render(
    <I18nProvider>
      <ThemeModeProvider>
        <Probe />
      </ThemeModeProvider>
    </I18nProvider>,
  );
}

describe('i18n and theme mode providers', () => {
  it('auto-detects Simplified Chinese from zh-CN browser locale and switches live to English', async () => {
    vi.spyOn(window.navigator, 'language', 'get').mockReturnValue('zh-CN');
    const user = userEvent.setup();
    renderProbe();

    expect(screen.getByTestId('locale')).toHaveTextContent('zh');
    expect(screen.getByTestId('title')).toHaveTextContent(zhMessages['nav.pools']);

    await user.click(screen.getByRole('button', { name: zhMessages['lang.en'] }));
    expect(screen.getByTestId('locale')).toHaveTextContent('en');
    expect(screen.getByTestId('title')).toHaveTextContent('Storage Pools');
    expect(window.localStorage.getItem('octopus.locale')).toBe('en');
  });

  it('defaults to English for en-US browser locale and switches theme modes', async () => {
    vi.spyOn(window.navigator, 'language', 'get').mockReturnValue('en-US');
    const user = userEvent.setup();
    renderProbe();

    expect(screen.getByTestId('locale')).toHaveTextContent('en');
    expect(screen.getByTestId('theme-mode')).toHaveTextContent('system');
    expect(screen.getByTestId('resolved-mode')).toHaveTextContent('light');

    await user.click(screen.getByRole('button', { name: 'Dark' }));
    expect(screen.getByTestId('theme-mode')).toHaveTextContent('dark');
    expect(screen.getByTestId('resolved-mode')).toHaveTextContent('dark');
    expect(window.localStorage.getItem('octopus.theme')).toBe('dark');

    await user.click(screen.getByRole('button', { name: 'Light' }));
    expect(screen.getByTestId('theme-mode')).toHaveTextContent('light');
    expect(screen.getByTestId('resolved-mode')).toHaveTextContent('light');
  });

  it('retains ConfirmDialog text snapshot while closing with cleared props', () => {
    vi.spyOn(window.navigator, 'language', 'get').mockReturnValue('en-US');
    const { rerender } = render(
      <I18nProvider>
        <ThemeModeProvider>
          <ConfirmDialog
            open
            title='Delete File "pve/vm-101.vma.zst"?'
            description="Soft-delete removes the file."
            confirmLabel="Delete"
            onCancel={() => undefined}
            onConfirm={() => undefined}
          />
        </ThemeModeProvider>
      </I18nProvider>,
    );

    expect(screen.getByText('Delete File "pve/vm-101.vma.zst"?')).toBeInTheDocument();

    rerender(
      <I18nProvider>
        <ThemeModeProvider>
          <ConfirmDialog
            open={false}
            title='Delete Folder ""?'
            description="Folder text that should not flash"
            confirmLabel="Delete"
            onCancel={() => undefined}
            onConfirm={() => undefined}
          />
        </ThemeModeProvider>
      </I18nProvider>,
    );

    expect(screen.queryByText('Delete Folder ""?')).not.toBeInTheDocument();
    expect(screen.queryByText('Folder text that should not flash')).not.toBeInTheDocument();
  });

  it('contains no double quotes in English or Chinese i18n catalogs', () => {
    const doubleQuotePattern = /["“”]/;
    for (const value of Object.values(enMessages)) {
      expect(value).not.toMatch(doubleQuotePattern);
    }
    for (const value of Object.values(zhMessages)) {
      expect(value).not.toMatch(doubleQuotePattern);
    }
  });
});

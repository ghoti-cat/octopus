import Dialog from '@mui/material/Dialog';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { I18nProvider } from '../i18n/I18nProvider';
import { translate, useI18n } from '../i18n/context';
import { enMessages, type TranslationKey } from '../i18n/en';
import { zhMessages } from '../i18n/zh';
import { ThemeModeProvider } from '../theme/ThemeModeProvider';
import { useThemeMode } from '../theme/context';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { MonoBadge } from '../components/MonoBadge';
import { ThemeLangControls } from '../components/ThemeLangControls';
import { formatLogAction, formatStageLabel, formatStrategyLabel } from '../utils/labels';

function Probe() {
  const { locale, t } = useI18n();
  const { mode, resolvedMode } = useThemeMode();
  return (
    <div>
      <span data-testid="locale">{locale}</span>
      <span data-testid="title">{t('nav.pools')}</span>
      <span data-testid="planning-stage">{formatStageLabel(t, 'planning')}</span>
      <span data-testid="waiting-hw-stage">{formatStageLabel(t, 'waiting_hardware')}</span>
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
    expect(screen.getByTestId('planning-stage')).toHaveTextContent('正在规划重整');
    expect(screen.getByTestId('waiting-hw-stage')).toHaveTextContent('等待硬件就绪');

    await user.click(screen.getByRole('button', { name: zhMessages['lang.en'] }));
    expect(screen.getByTestId('locale')).toHaveTextContent('en');
    expect(screen.getByTestId('title')).toHaveTextContent('Storage Pools');
    expect(screen.getByTestId('planning-stage')).toHaveTextContent('Planning Reorganization');
    expect(screen.getByTestId('waiting-hw-stage')).toHaveTextContent('Waiting for Hardware');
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

    expect(screen.getByText('Delete File "pve/vm-101.vma.zst"?')).toBeInTheDocument();
    expect(screen.getByText('Soft-delete removes the file.')).toBeInTheDocument();
  });

  it('keeps language toggle buttons single-line (nowrap) for narrow mobile viewports', () => {
    vi.spyOn(window.navigator, 'language', 'get').mockReturnValue('zh-CN');
    renderProbe();

    const zhBtn = screen.getByRole('button', { name: zhMessages['lang.zh'] });
    const enBtn = screen.getByRole('button', { name: zhMessages['lang.en'] });
    expect(window.getComputedStyle(zhBtn).whiteSpace).toBe('nowrap');
    expect(window.getComputedStyle(enBtn).whiteSpace).toBe('nowrap');
  });

  it('translates all backend log actions, stages, and strategies in both locales with matching placeholders', () => {
    const enT = (key: TranslationKey, vars?: Record<string, string | number>) =>
      translate('en', key, vars);
    const zhT = (key: TranslationKey, vars?: Record<string, string | number>) =>
      translate('zh', key, vars);

    const actions = [
      'pool.create',
      'pool.update',
      'pool.delete',
      'pool.add_tapes',
      'pool.remove_tape',
      'pool.reorganize',
      'file.upload',
      'file.update_metadata',
      'upload.abort',
      'file.restore',
      'file.delete',
      'file.batch_delete',
      'folder.delete',
      'hardware.sync',
      'hardware.load',
      'hardware.unload',
      'tape.scan',
      'tape.update_status',
      'tape.delete',
      'task.cancel',
      'task.archive',
      'task.restore',
      'task.scan_tape',
      'task.reorganize_pool',
      'task.load_tape',
      'task.unload_tape',
      'task.sync_hardware',
      'key.create',
      'key.delete',
    ];
    for (const action of actions) {
      expect(formatLogAction(enT, action)).not.toBe(action);
      expect(formatLogAction(zhT, action)).not.toBe(action);
    }
    expect(formatLogAction(enT, 'file.update_metadata')).toBe('Update File Metadata');
    expect(formatLogAction(zhT, 'file.update_metadata')).toBe('更新文件元数据');

    const stages = [
      'queued',
      'planning',
      'verifying',
      'waiting_hardware',
      'loading_tape',
      'unloading_tape',
      'syncing_hardware',
      'evicting_oldest',
      'writing',
      'reading',
      'scanning',
      'zero_io_reclaim',
      'staging_to_disk',
      'writing_from_staging',
      'streaming_drive_to_drive',
      'reordering_pool',
      'nothing_to_do',
      'completed',
      'cancelled',
      'failed',
    ];
    for (const stage of stages) {
      expect(formatStageLabel(enT, stage)).not.toBe(stage);
      expect(formatStageLabel(zhT, stage)).not.toBe(stage);
    }

    const strategies = [
      'none',
      'zero_io_reclaim',
      'append_to_writable',
      'pack_to_blank',
      'stage_min_source',
    ];
    for (const strategy of strategies) {
      expect(formatStrategyLabel(enT, strategy)).not.toBe(strategy);
      expect(formatStrategyLabel(zhT, strategy)).not.toBe(strategy);
    }

    const placeholders = (text: string) =>
      [...text.matchAll(/\{\{(\w+)\}\}/g)].map((m) => m[1]).sort();
    for (const key of Object.keys(enMessages) as TranslationKey[]) {
      expect(enMessages[key].trim().length).toBeGreaterThan(0);
      expect(zhMessages[key].trim().length).toBeGreaterThan(0);
      expect(placeholders(zhMessages[key])).toEqual(placeholders(enMessages[key]));
    }
  });

  it('copies text via fallback execCommand inside dialogs on non-secure HTTP origins', async () => {
    vi.spyOn(window.navigator, 'language', 'get').mockReturnValue('en-US');
    const originalClipboard = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    const originalExecCommand = document.execCommand;
    let copiedSelection = '';
    let copiedInsideDialog = false;

    Object.defineProperty(navigator, 'clipboard', {
      value: undefined,
      configurable: true,
    });
    document.execCommand = vi.fn((cmd: string) => {
      if (cmd !== 'copy') return false;
      const active = document.activeElement;
      if (active instanceof HTMLTextAreaElement) {
        copiedSelection = active.value.slice(
          active.selectionStart ?? 0,
          active.selectionEnd ?? active.value.length,
        );
        copiedInsideDialog = Boolean(active.closest('[role="dialog"]'));
        return true;
      }
      return false;
    });

    try {
      render(
        <I18nProvider>
          <ThemeModeProvider>
            <Dialog open>
              <MonoBadge value="oct_http_secret_key" copyable />
            </Dialog>
          </ThemeModeProvider>
        </I18nProvider>,
      );

      const copyBtn = screen.getByRole('button', { name: 'Copy' });
      act(() => {
        copyBtn.focus();
        fireEvent.click(copyBtn);
      });

      await waitFor(() => {
        expect(copiedSelection).toBe('oct_http_secret_key');
      });
      expect(copiedInsideDialog).toBe(true);
      expect(document.execCommand).toHaveBeenCalledWith('copy');
      expect(copyBtn.querySelector('[data-testid="CheckIcon"]')).not.toBeNull();
    } finally {
      if (originalClipboard) {
        Object.defineProperty(navigator, 'clipboard', originalClipboard);
      }
      document.execCommand = originalExecCommand;
    }
  });
});

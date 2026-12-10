import { useCallback, useState } from 'react';
import { triggerTaskDownload } from '../api/client';
import { errorMessage } from './format';

export function useTaskDownload() {
  const [downloadError, setDownloadError] = useState<string | null>(null);

  const clearDownloadError = useCallback(() => setDownloadError(null), []);

  const downloadTask = useCallback((taskId: string) => {
    setDownloadError(null);
    triggerTaskDownload(taskId).catch((err: unknown) => {
      setDownloadError(errorMessage(err));
    });
  }, []);

  return { downloadError, clearDownloadError, downloadTask };
}

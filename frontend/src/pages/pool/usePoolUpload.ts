import { useCallback, useEffect, useRef, useState } from 'react';
import { uploadPoolFile, type UploadHandle, type UploadProgress } from '../../api/client';
import type { Task } from '../../api/types';
import { useI18n } from '../../i18n/context';
import { useBlockNavigation } from '../../navigation/context';
import { isAbortedError, localizedErrorMessage } from '../../utils/labels';

interface UploadQueueEntry {
  file: File;
  objectKey: string;
}

interface ActivePoolUpload {
  name: string;
  objectKey: string;
  index: number;
  total: number;
  progress: UploadProgress;
}

interface CompletedPoolUpload {
  objectKey: string;
  task: Task;
}

export function usePoolUpload(poolName: string) {
  const { t } = useI18n();
  const [activeUpload, setActiveUpload] = useState<ActivePoolUpload | null>(null);
  const [uploadError, setUploadError] = useState<string | null>(null);
  const handleRef = useRef<UploadHandle | null>(null);
  const cancelledRef = useRef(false);

  const uploading = Boolean(activeUpload);
  useBlockNavigation(uploading);

  useEffect(
    () => () => {
      cancelledRef.current = true;
      handleRef.current?.abort();
    },
    [],
  );

  const clearUploadError = useCallback(() => {
    setUploadError(null);
  }, []);

  const cancelUpload = useCallback(() => {
    cancelledRef.current = true;
    handleRef.current?.abort();
  }, []);

  const uploadFiles = useCallback(
    async (
      entries: UploadQueueEntry[],
      onItemUploaded?: (completed: CompletedPoolUpload) => void,
    ): Promise<CompletedPoolUpload[]> => {
      if (entries.length === 0 || handleRef.current) return [];
      cancelledRef.current = false;
      setUploadError(null);

      const completed: CompletedPoolUpload[] = [];
      for (let i = 0; i < entries.length; i += 1) {
        const entry = entries[i];
        if (!entry || cancelledRef.current) break;

        setActiveUpload({
          name: entry.file.name,
          objectKey: entry.objectKey,
          index: i + 1,
          total: entries.length,
          progress: { loaded: 0, total: entry.file.size, speedBps: 0 },
        });

        const handle = uploadPoolFile(poolName, entry.objectKey, entry.file, (progress) => {
          setActiveUpload((prev) => (prev ? { ...prev, progress } : prev));
        });
        handleRef.current = handle;

        try {
          const res = await handle.promise;
          const item = { objectKey: entry.objectKey, task: res.task };
          completed.push(item);
          onItemUploaded?.(item);
        } catch (err: unknown) {
          if (!isAbortedError(err)) {
            setUploadError(localizedErrorMessage(err, t));
          }
          break;
        } finally {
          handleRef.current = null;
        }
      }

      setActiveUpload(null);
      return completed;
    },
    [poolName, t],
  );

  return {
    uploading,
    activeUpload,
    uploadError,
    clearUploadError,
    cancelUpload,
    uploadFiles,
  };
}

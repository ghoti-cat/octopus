import { useCallback, useEffect, useMemo, useState } from 'react';
import type { FileRecord, FolderEntry } from '../../api/types';

export interface FileSelectionModel {
  selectedPrefixSet: ReadonlySet<string>;
  selectedFileSet: ReadonlySet<string>;
  visibleFileIds: string[];
  visiblePrefixes: string[];
  selectedCount: number;
  allSelected: boolean;
  someSelected: boolean;
  hasSelectable: boolean;
  toggleAll: () => void;
  toggleFolder: (folderPrefix: string) => void;
  toggleFile: (fileId: string) => void;
  removeFile: (fileId: string) => void;
  removeFolder: (folderPrefix: string) => void;
  clearSelection: () => void;
}

export function useFileSelection(
  folders: FolderEntry[],
  files: FileRecord[],
  scopeKey: string,
): FileSelectionModel {
  const [selectedFileIds, setSelectedFileIds] = useState<string[]>([]);
  const [selectedPrefixes, setSelectedPrefixes] = useState<string[]>([]);

  useEffect(() => {
    setSelectedFileIds([]);
    setSelectedPrefixes([]);
  }, [scopeKey]);

  const selectableFileIds = useMemo(
    () => files.filter((f) => f.status === 'stored').map((f) => f.id),
    [files],
  );
  const selectablePrefixes = useMemo(() => folders.map((f) => f.prefix), [folders]);
  const totalSelectable = selectableFileIds.length + selectablePrefixes.length;

  const selectedFileSet = useMemo(() => new Set(selectedFileIds), [selectedFileIds]);
  const selectedPrefixSet = useMemo(() => new Set(selectedPrefixes), [selectedPrefixes]);

  const visibleFileIds = useMemo(
    () => selectableFileIds.filter((id) => selectedFileSet.has(id)),
    [selectableFileIds, selectedFileSet],
  );
  const visiblePrefixes = useMemo(
    () => selectablePrefixes.filter((p) => selectedPrefixSet.has(p)),
    [selectablePrefixes, selectedPrefixSet],
  );

  const selectedCount = visibleFileIds.length + visiblePrefixes.length;
  const allSelected = totalSelectable > 0 && selectedCount === totalSelectable;
  const someSelected = selectedCount > 0 && selectedCount < totalSelectable;

  const clearSelection = useCallback(() => {
    setSelectedFileIds([]);
    setSelectedPrefixes([]);
  }, []);

  const toggleAll = useCallback(() => {
    if (allSelected) {
      setSelectedFileIds([]);
      setSelectedPrefixes([]);
      return;
    }
    setSelectedFileIds(selectableFileIds);
    setSelectedPrefixes(selectablePrefixes);
  }, [allSelected, selectableFileIds, selectablePrefixes]);

  const toggleFile = useCallback((fileId: string) => {
    setSelectedFileIds((prev) =>
      prev.includes(fileId) ? prev.filter((id) => id !== fileId) : [...prev, fileId],
    );
  }, []);

  const toggleFolder = useCallback((folderPrefix: string) => {
    setSelectedPrefixes((prev) =>
      prev.includes(folderPrefix)
        ? prev.filter((p) => p !== folderPrefix)
        : [...prev, folderPrefix],
    );
  }, []);

  const removeFile = useCallback((fileId: string) => {
    setSelectedFileIds((prev) => prev.filter((id) => id !== fileId));
  }, []);

  const removeFolder = useCallback((folderPrefix: string) => {
    setSelectedPrefixes((prev) => prev.filter((p) => p !== folderPrefix));
  }, []);

  return {
    selectedPrefixSet,
    selectedFileSet,
    visibleFileIds,
    visiblePrefixes,
    selectedCount,
    allSelected,
    someSelected,
    hasSelectable: totalSelectable > 0,
    toggleAll,
    toggleFolder,
    toggleFile,
    removeFile,
    removeFolder,
    clearSelection,
  };
}

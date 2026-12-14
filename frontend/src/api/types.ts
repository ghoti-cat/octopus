export type KeyRole = 'full_access' | 'pool_scoped';

export interface APIKeyPermission {
  pool_id: string;
  pool_name: string;
  can_read: boolean;
  can_write: boolean;
}

export interface AuthMe {
  id: string;
  name: string;
  key_prefix: string;
  role: KeyRole;
  permissions: APIKeyPermission[];
  created_at: string;
}

export interface Pool {
  id: string;
  name: string;
  description: string;
  compression: boolean;
  auto_evict_oldest: boolean;
  created_at: string;
  updated_at: string;
  tape_count: number;
  file_count: number;
  total_capacity_bytes: number;
  used_bytes: number;
  live_bytes: number;
  logical_live_bytes?: number;
  dead_bytes: number;
}

export type TapeStatus = 'blank' | 'writable' | 'full' | 'damaged' | 'offline';
export type TapeLocationType = 'slot' | 'drive' | 'import_export' | 'offline';

export interface TapeSegment {
  kind: 'live' | 'reclaimable';
  bytes: number;
}

export interface Tape {
  volume_tag: string;
  pool_id: string;
  pool_name: string;
  pool_seq: number;
  media_type: string;
  status: TapeStatus;
  capacity_bytes: number;
  used_bytes: number;
  live_bytes: number;
  logical_live_bytes?: number;
  dead_bytes: number;
  segments?: TapeSegment[];
  next_file_number: number;
  location_type: TapeLocationType;
  location_address: number;
  available: boolean;
  last_seen_at: string | null;
  updated_at: string;
}

export interface DriveState {
  id: string;
  changer_address: number;
  device: string;
  supported_media: string[];
  loaded: boolean;
  volume_tag: string;
  source_slot: number;
  busy: boolean;
  task_id: string;
}

export interface SlotState {
  address: number;
  full: boolean;
  import_export: boolean;
  volume_tag: string;
  media_type: string;
  unsupported: boolean;
  reason?: string;
  capacity_bytes: number;
}

export interface StagingStats {
  path: string;
  free_bytes: number;
  total_bytes: number;
  staged_bytes: number;
}

export interface TapeCounts {
  total: number;
  usable: number;
  assigned: number;
  idle: number;
  unsupported: number;
  offline: number;
}

export type TaskType =
  | 'archive'
  | 'restore'
  | 'scan_tape'
  | 'reorganize_pool'
  | 'load_tape'
  | 'unload_tape'
  | 'sync_hardware';
export type TaskStatus = 'queued' | 'running' | 'succeeded' | 'failed' | 'cancelled';

export interface Task {
  id: string;
  type: TaskType;
  pool_id?: string;
  pool_name?: string;
  file_id?: string;
  object_key?: string;
  target_volume_tag?: string;
  target_slot?: number;
  status: TaskStatus;
  stage: string;
  progress_bytes: number;
  total_bytes: number;
  speed_bps: number;
  drive_id?: string;
  volume_tag?: string;
  download_ready?: boolean;
  download_expires_at?: string | null;
  error_message?: string;
  created_at: string;
  started_at?: string | null;
  finished_at?: string | null;
  updated_at: string;
}

export interface OverviewResponse {
  pools: Pool[];
  drives: DriveState[];
  active_task_count: number;
  recent_tasks: Task[];
  staging: StagingStats;
  tape_counts: TapeCounts;
}

export interface PoolDetailResponse {
  pool: Pool;
  tapes: Tape[];
}

export type FileStatus = 'staging' | 'archiving' | 'stored' | 'deleted' | 'evicted' | 'failed';

export interface FileFragment {
  id: number;
  file_id: string;
  fragment_index: number;
  volume_tag: string;
  tape_file_number: number;
  fragment_offset: number;
  size_bytes: number;
  compressed_size_bytes?: number;
  compression_measured: boolean;
  fragment_sha256: string;
  created_at: string;
}

export interface FileRecord {
  id: string;
  pool_id: string;
  pool_name: string;
  object_key: string;
  size_bytes: number;
  stored_size_bytes?: number;
  compression_measured: boolean;
  sha256: string;
  content_type: string;
  compression: boolean;
  status: FileStatus;
  available: boolean;
  unavailable_reason: string;
  missing_volumes: string[];
  fragment_count: number;
  volume_tags: string[];
  fragments?: FileFragment[];
  created_at: string;
  stored_at?: string | null;
  deleted_at?: string | null;
}

export interface FolderEntry {
  prefix: string;
  name: string;
  file_count: number;
  total_bytes: number;
}

export interface FileListResponse {
  prefix: string;
  folders: FolderEntry[];
  files: FileRecord[];
  total: number;
}

export interface TapeImpactResponse {
  volume_tag: string;
  affected_files: FileRecord[];
  requires_confirm: boolean;
}

export interface ReorganizePlan {
  pool_id: string;
  pool_name: string;
  can_reorganize: boolean;
  strategy: string;
  zero_io_tapes: string[];
  source_tapes: string[];
  target_tapes: string[];
  estimated_bytes_to_move: number;
  estimated_bytes_reclaimed: number;
  blank_tapes_freed: number;
  proposed_pool_seq: string[];
}

export interface ReorganizeResponse {
  task: Task;
  plan: ReorganizePlan;
}

export interface UploadResponse {
  task: Task;
  file: FileRecord;
}

export interface MultipartUpload {
  id: string;
  pool_id: string;
  pool_name: string;
  object_key: string;
  content_type: string;
  part_count: number;
  uploaded_bytes: number;
  created_at: string;
  updated_at: string;
  expires_at: string;
}

export interface MultipartPart {
  part_number: number;
  size_bytes: number;
  etag: string;
  uploaded_at: string;
}

export interface HardwareResponse {
  driver: string;
  changer_device: string;
  drives: DriveState[];
  slots: SlotState[];
  tapes: Tape[];
}

export interface APIKey {
  id: string;
  name: string;
  key_prefix: string;
  role: KeyRole;
  permissions: APIKeyPermission[];
  last_used_at?: string | null;
  created_at: string;
}

export interface CreateAPIKeyRequest {
  name: string;
  role: KeyRole;
  permissions: Array<{
    pool_id: string;
    can_read: boolean;
    can_write: boolean;
  }>;
}

export interface CreateAPIKeyResponse {
  key: APIKey;
  raw_key: string;
}

export interface OperationLog {
  id: number;
  actor_id: string;
  actor_name: string;
  action: string;
  target_type: string;
  target_id: string;
  status: string;
  detail: string;
  created_at: string;
}

export interface APIErrorBody {
  error?: {
    code?: string;
    message?: string;
  };
}

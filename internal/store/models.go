package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/ghoti-cat/octopus/internal/tape"
)

// Sentinel errors returned (wrapped) by Store methods.
var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("conflict")
	ErrInvalid  = errors.New("invalid argument")
	// ErrNoEvictableTape wraps ErrConflict when FIFO eviction cannot free a
	// tape; the eviction transaction is rolled back.
	ErrNoEvictableTape = fmt.Errorf("%w: no evictable tape", ErrConflict)
)

// FragmentOverheadBytes is the on-tape header block written before each
// fragment payload; it is added to tapes.used_bytes for every written fragment.
const FragmentOverheadBytes = tape.HeaderSize

// Tape lifecycle statuses. TapeStatusOffline is never stored: it is reported
// in Tape.Status while the cartridge is absent from the library and not damaged.
const (
	TapeStatusBlank    = "blank"
	TapeStatusWritable = "writable"
	TapeStatusFull     = "full"
	TapeStatusDamaged  = "damaged"
	TapeStatusOffline  = "offline"
)

// Tape location types.
const (
	LocationSlot         = "slot"
	LocationDrive        = "drive"
	LocationImportExport = "import_export"
	LocationOffline      = "offline"
)

// File statuses.
const (
	FileStatusStaging   = "staging"
	FileStatusArchiving = "archiving"
	FileStatusStored    = "stored"
	FileStatusDeleted   = "deleted"
	FileStatusEvicted   = "evicted"
	FileStatusFailed    = "failed"
)

// File unavailability reasons.
const (
	ReasonMissingTape      = "missing_tape"
	ReasonDamagedTape      = "damaged_tape"
	ReasonMissingFragments = "missing_fragments"
	ReasonNotStored        = "not_stored"
)

// Task types.
const (
	TaskTypeArchive        = "archive"
	TaskTypeRestore        = "restore"
	TaskTypeScanTape       = "scan_tape"
	TaskTypeReorganizePool = "reorganize_pool"
	TaskTypeLoadTape       = "load_tape"
	TaskTypeUnloadTape     = "unload_tape"
	TaskTypeSyncHardware   = "sync_hardware"
)

// Task statuses.
const (
	TaskStatusQueued    = "queued"
	TaskStatusRunning   = "running"
	TaskStatusSucceeded = "succeeded"
	TaskStatusFailed    = "failed"
	TaskStatusCancelled = "cancelled" //nolint:misspell // Established REST/UI contract value.
)

// API key roles.
const (
	RoleFullAccess = "full_access"
	RolePoolScoped = "pool_scoped"
)

// Pool is a named group of tapes with aggregated catalog statistics.
type Pool struct {
	ID                 string    `json:"id"`
	Name               string    `json:"name"`
	Description        string    `json:"description"`
	Compression        bool      `json:"compression"`
	AutoEvictOldest    bool      `json:"auto_evict_oldest"`
	TapeCount          int       `json:"tape_count"`
	FileCount          int       `json:"file_count"`
	TotalCapacityBytes int64     `json:"total_capacity_bytes"`
	UsedBytes          int64     `json:"used_bytes"`
	LiveBytes          int64     `json:"live_bytes"`
	LogicalLiveBytes   int64     `json:"logical_live_bytes"`
	DeadBytes          int64     `json:"dead_bytes"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// PoolInput holds the fields for CreatePool.
type PoolInput struct {
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	Compression     bool     `json:"compression"`
	AutoEvictOldest bool     `json:"auto_evict_oldest"`
	VolumeTags      []string `json:"volume_tags,omitempty"`
}

// PoolUpdate holds optional fields for UpdatePool; nil fields are unchanged.
type PoolUpdate struct {
	Description     *string `json:"description,omitempty"`
	Compression     *bool   `json:"compression,omitempty"`
	AutoEvictOldest *bool   `json:"auto_evict_oldest,omitempty"`
}

// TapeSegment represents a contiguous physical span on a tape in write order.
// Kind is "live" (active stored/archiving data) or "reclaimable" (soft-deleted,
// evicted, or failed data awaiting compaction/reuse).
type TapeSegment struct {
	Kind  string `json:"kind"`
	Bytes int64  `json:"bytes"`
}

// Tape is a labeled data cartridge known to the catalog.
type Tape struct {
	VolumeTag string `json:"volume_tag"`
	PoolID    string `json:"pool_id"`
	PoolName  string `json:"pool_name"`
	PoolSeq   int    `json:"pool_seq"`
	MediaType string `json:"media_type"`
	// Status is the lifecycle status, reported as "offline" while the
	// cartridge is absent (location_type "offline") and not damaged.
	Status           string        `json:"status"`
	CapacityBytes    int64         `json:"capacity_bytes"`
	UsedBytes        int64         `json:"used_bytes"`
	LiveBytes        int64         `json:"live_bytes"`
	LogicalLiveBytes int64         `json:"logical_live_bytes"`
	DeadBytes        int64         `json:"dead_bytes"`
	Segments         []TapeSegment `json:"segments"`
	NextFileNumber   int           `json:"next_file_number"`
	LocationType     string        `json:"location_type"`
	LocationAddress  int           `json:"location_address"`
	// Available reports that the cartridge is present and not damaged.
	Available  bool       `json:"available"`
	LastSeenAt *time.Time `json:"last_seen_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	// StoredStatus is the persisted lifecycle status (never "offline").
	StoredStatus  string `json:"-"`
	LiveFragments int    `json:"-"`
}

// DiscoveredTape is one labeled cartridge seen in a hardware inventory.
type DiscoveredTape struct {
	VolumeTag       string
	MediaType       string
	CapacityBytes   int64
	LocationType    string
	LocationAddress int
}

// FileFragment is one contiguous part of a file stored as one tape file.
type FileFragment struct {
	ID                  int64     `json:"id"`
	FileID              string    `json:"file_id"`
	FragmentIndex       int       `json:"fragment_index"`
	VolumeTag           string    `json:"volume_tag"`
	TapeFileNumber      int       `json:"tape_file_number"`
	FragmentOffset      int64     `json:"fragment_offset"`
	SizeBytes           int64     `json:"size_bytes"`
	CompressedSizeBytes int64     `json:"compressed_size_bytes"`
	CompressionMeasured bool      `json:"compression_measured"`
	FragmentSHA256      string    `json:"fragment_sha256"`
	CreatedAt           time.Time `json:"created_at"`
}

// FileRecord is an archived object with its fragments and availability.
type FileRecord struct {
	ID                  string          `json:"id"`
	PoolID              string          `json:"pool_id"`
	PoolName            string          `json:"pool_name"`
	ObjectKey           string          `json:"object_key"`
	SizeBytes           int64           `json:"size_bytes"`
	StoredSizeBytes     int64           `json:"stored_size_bytes"`
	CompressionMeasured bool            `json:"compression_measured"`
	SHA256              string          `json:"sha256"`
	ContentType         string          `json:"content_type"`
	Metadata            json.RawMessage `json:"metadata,omitempty"`
	Compression         bool            `json:"compression"`
	Status              string          `json:"status"`
	Available           bool            `json:"available"`
	UnavailableReason   string          `json:"unavailable_reason"`
	MissingVolumes      []string        `json:"missing_volumes"`
	FragmentCount       int             `json:"fragment_count"`
	VolumeTags          []string        `json:"volume_tags"`
	Fragments           []FileFragment  `json:"fragments"`
	CreatedAt           time.Time       `json:"created_at"`
	StoredAt            *time.Time      `json:"stored_at"`
	DeletedAt           *time.Time      `json:"deleted_at"`
}

// FileListParams selects files for ListPoolFiles.
type FileListParams struct {
	PoolID         string
	Prefix         string
	Delimiter      string
	Query          string
	IncludeDeleted bool
	Limit          int
	Offset         int
}

// FolderEntry is a virtual folder derived from "/" in object keys.
type FolderEntry struct {
	Prefix     string `json:"prefix"`
	Name       string `json:"name"`
	FileCount  int    `json:"file_count"`
	TotalBytes int64  `json:"total_bytes"`
}

// FileListResult is one page of ListPoolFiles; Total counts matching files.
type FileListResult struct {
	Prefix  string        `json:"prefix"`
	Folders []FolderEntry `json:"folders"`
	Files   []FileRecord  `json:"files"`
	Total   int           `json:"total"`
}

// LiveFragment is a stored file's fragment together with its file metadata,
// as needed to rewrite the fragment header during reorganization.
type LiveFragment struct {
	Fragment FileFragment
	File     FileRecord
}

// FragmentPlacement is one destination piece of a relocated fragment.
type FragmentPlacement struct {
	VolumeTag           string
	TapeFileNumber      int
	SizeBytes           int64
	CompressedSizeBytes int64
	FragmentSHA256      string
}

// ScannedFragment is a fragment header and payload summary read by scan_tape.
type ScannedFragment struct {
	PoolName       string
	VolumeTag      string
	TapeFileNumber int
	FileID         string
	ObjectKey      string
	ContentType    string
	Metadata       json.RawMessage
	TotalFileSize  int64
	FileSHA256     string
	FragmentIndex  int
	FragmentOffset int64
	Compression    bool
	CreatedAt      time.Time
	SizeBytes      int64
	FragmentSHA256 string
}

// Task is an asynchronous engine job.
type Task struct {
	ID                string     `json:"id"`
	Type              string     `json:"type"`
	PoolID            string     `json:"pool_id"`
	PoolName          string     `json:"pool_name"`
	FileID            string     `json:"file_id"`
	ObjectKey         string     `json:"object_key"`
	TargetVolumeTag   string     `json:"target_volume_tag"`
	TargetSlot        int        `json:"target_slot,omitempty"`
	Status            string     `json:"status"`
	Stage             string     `json:"stage"`
	ProgressBytes     int64      `json:"progress_bytes"`
	TotalBytes        int64      `json:"total_bytes"`
	SpeedBps          int64      `json:"speed_bps"`
	DriveID           string     `json:"drive_id"`
	VolumeTag         string     `json:"volume_tag"`
	StagingPath       string     `json:"-"`
	DownloadExpiresAt *time.Time `json:"download_expires_at"`
	DownloadReady     bool       `json:"download_ready"`
	ReorgForce        bool       `json:"-"`
	ErrorMessage      string     `json:"error_message"`
	CreatedAt         time.Time  `json:"created_at"`
	StartedAt         *time.Time `json:"started_at"`
	FinishedAt        *time.Time `json:"finished_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

// TaskFilter selects tasks for ListTasks. A nil PoolIDs allows all pools,
// while a non-nil empty list matches none.
type TaskFilter struct {
	PoolID  string
	PoolIDs []string
	Type    string
	Status  string
	Limit   int
}

// EvictOptions constrains FIFO recycling during preview and eviction.
type EvictOptions struct {
	// RestrictMedia, when true, restricts candidates to tapes whose media_type
	// matches an entry in CompatibleMedia (case-insensitive).
	RestrictMedia   bool
	CompatibleMedia []string
	// ProtectedTapes lists volume tags that must not be recycled (e.g. tapes
	// pinned by active restore tasks).
	ProtectedTapes []string
	// RecycleWritable also allows these partially used tapes to be recycled.
	RecycleWritable []string
	// Before evicting live data, the remaining payload must fit at native
	// capacity. A zero RemainingBytes skips this check.
	RemainingBytes int64
	BlockSize      int64
	// ExpectedVolumeTag requires the candidate selected during preview.
	ExpectedVolumeTag string
}

// OperationLog records an audited user or system action.
type OperationLog struct {
	ID         int64     `json:"id"`
	ActorID    string    `json:"actor_id"`
	ActorName  string    `json:"actor_name"`
	Action     string    `json:"action"`
	TargetType string    `json:"target_type"`
	TargetID   string    `json:"target_id"`
	Status     string    `json:"status"`
	Detail     string    `json:"detail"`
	CreatedAt  time.Time `json:"created_at"`
}

// LogFilter selects operation logs for ListLogs; empty fields match everything.
type LogFilter struct {
	Action string
	Status string
	Query  string
	Limit  int
}

// APIKeyPermission grants a pool_scoped key access to one pool.
type APIKeyPermission struct {
	PoolID   string `json:"pool_id"`
	PoolName string `json:"pool_name"`
	CanRead  bool   `json:"can_read"`
	CanWrite bool   `json:"can_write"`
}

// APIKey is an API credential; the raw key is never stored.
type APIKey struct {
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	KeyPrefix   string             `json:"key_prefix"`
	Role        string             `json:"role"`
	Permissions []APIKeyPermission `json:"permissions"`
	LastUsedAt  *time.Time         `json:"last_used_at"`
	CreatedAt   time.Time          `json:"created_at"`
}

// CanRead reports whether the key may read files in poolID.
func (k APIKey) CanRead(poolID string) bool {
	return k.allowed(poolID, func(p APIKeyPermission) bool { return p.CanRead })
}

// CanWrite reports whether the key may write files in poolID.
func (k APIKey) CanWrite(poolID string) bool {
	return k.allowed(poolID, func(p APIKeyPermission) bool { return p.CanWrite })
}

func (k APIKey) allowed(poolID string, check func(APIKeyPermission) bool) bool {
	return k.Role == RoleFullAccess || slices.ContainsFunc(k.Permissions, func(p APIKeyPermission) bool {
		return p.PoolID == poolID && check(p)
	})
}

// MultipartUpload tracks an in-progress S3-style multipart upload session.
type MultipartUpload struct {
	ID            string          `json:"id"`
	PoolID        string          `json:"pool_id"`
	PoolName      string          `json:"pool_name"`
	ObjectKey     string          `json:"object_key"`
	ContentType   string          `json:"content_type"`
	Metadata      json.RawMessage `json:"metadata,omitempty"`
	PartCount     int             `json:"part_count"`
	UploadedBytes int64           `json:"uploaded_bytes"`
	CreatedAt     time.Time       `json:"created_at"`
	UpdatedAt     time.Time       `json:"updated_at"`
	ExpiresAt     time.Time       `json:"expires_at"`
}

// MultipartPart describes one uploaded part of a MultipartUpload.
type MultipartPart struct {
	PartNumber int       `json:"part_number"`
	SizeBytes  int64     `json:"size_bytes"`
	ETag       string    `json:"etag"`
	UploadedAt time.Time `json:"uploaded_at"`
}

package tape

import (
	"context"
	"errors"
	"io"
)

var (
	// ErrUnsupportedMedia is returned when loading unlabeled or cleaning media.
	ErrUnsupportedMedia = errors.New("tape: unsupported media")
	// ErrIncompatibleMedia is returned when a drive cannot use a media type.
	ErrIncompatibleMedia = errors.New("tape: media incompatible with drive")
	// ErrSlotEmpty is returned when a source storage slot holds no cartridge.
	ErrSlotEmpty = errors.New("tape: slot empty")
	// ErrSlotFull is returned when a destination storage slot is occupied.
	ErrSlotFull = errors.New("tape: slot full")
	// ErrDriveEmpty is returned when a drive holds no cartridge.
	ErrDriveEmpty = errors.New("tape: drive empty")
	// ErrDriveFull is returned when loading into an occupied drive.
	ErrDriveFull = errors.New("tape: drive full")
	// ErrInvalidAddress is returned for unknown slot or drive addresses.
	ErrInvalidAddress = errors.New("tape: invalid element address")
	// ErrDeviceBusy is returned when the changer or tape drive is temporarily
	// busy, not ready (e.g. front panel active, door open, inventorying), or
	// reporting a SCSI unit attention condition.
	ErrDeviceBusy = errors.New("tape: device busy or not ready")
)

// SlotStatus is a changer storage element (including import/export slots).
// Media fields are populated only when Full is true.
type SlotStatus struct {
	Address      int  `json:"address"`
	Full         bool `json:"full"`
	ImportExport bool `json:"import_export"`
	MediaInfo
}

// DriveElement is a changer data transfer element. SourceSlot is the storage
// element the cartridge was loaded from, or 0 when unknown or empty.
type DriveElement struct {
	Address    int  `json:"address"`
	Full       bool `json:"full"`
	SourceSlot int  `json:"source_slot"`
	MediaInfo
}

// ChangerStatus is a snapshot of the media changer.
type ChangerStatus struct {
	Device string         `json:"device"`
	Drives []DriveElement `json:"drives"`
	Slots  []SlotStatus   `json:"slots"`
}

// Slot returns the storage element at addr, or nil if absent.
func (st *ChangerStatus) Slot(addr int) *SlotStatus {
	for i := range st.Slots {
		if st.Slots[i].Address == addr {
			return &st.Slots[i]
		}
	}
	return nil
}

// Drive returns the data transfer element at addr, or nil if absent.
func (st *ChangerStatus) Drive(addr int) *DriveElement {
	for i := range st.Drives {
		if st.Drives[i].Address == addr {
			return &st.Drives[i]
		}
	}
	return nil
}

// DriveStatus is the position and state reported by a tape drive.
type DriveStatus struct {
	Online         bool `json:"online"`
	BOT            bool `json:"bot"`
	EOF            bool `json:"eof"`
	EOT            bool `json:"eot"`
	EOD            bool `json:"eod"`
	WriteProtected bool `json:"write_protected"`
	DoorOpen       bool `json:"door_open"`
	FileNumber     int  `json:"file_number"`
	BlockNumber    int  `json:"block_number"`
}

// WriteStats reports cumulative uncompressed host bytes and compressed medium
// bytes observed by the drive's hardware compression engine.
type WriteStats struct {
	Supported     bool
	LogPage       byte // SCSI LOG SENSE page, or zero for simulated counters.
	BytesFromHost int64
	BytesToMedium int64
}

// WriteStatsProvider is optionally implemented by drives that expose hardware
// compression write counters.
type WriteStatsProvider interface {
	WriteStats(ctx context.Context) (WriteStats, error)
}

// Changer moves cartridges between storage slots and drives.
type Changer interface {
	// Status returns the current element map.
	Status(ctx context.Context) (*ChangerStatus, error)
	// Load moves the cartridge in slot into the drive at driveAddr. Unlabeled
	// and cleaning cartridges are rejected with ErrUnsupportedMedia.
	Load(ctx context.Context, slot, driveAddr int) error
	// Unload returns the cartridge in driveAddr to slot; slot <= 0 selects the
	// slot the cartridge was loaded from. Call Drive.Offline first.
	Unload(ctx context.Context, slot, driveAddr int) error
}

// Drive is a sequential tape drive positioned by native tape file numbers.
type Drive interface {
	ID() string
	ChangerAddress() int
	Device() string
	SupportedMedia() []string
	Status(ctx context.Context) (*DriveStatus, error)
	Rewind(ctx context.Context) error
	// Offline rewinds and ejects the cartridge and releases the device.
	Offline(ctx context.Context) error
	ForwardSpaceFiles(ctx context.Context, count int) error
	SpaceToEOD(ctx context.Context) error
	// SeekFile positions at the start of tape file fileNumber (0-based).
	SeekFile(ctx context.Context, fileNumber int) error
	SetCompression(ctx context.Context, enabled bool) error
	// WriteEOF writes count filemarks at the current position.
	WriteEOF(ctx context.Context, count int) error
	// OpenRead streams the current tape file; Read returns io.EOF at the
	// filemark and ErrEndOfData at end of recorded data.
	OpenRead(ctx context.Context) (io.ReadCloser, error)
	// OpenWrite streams a new tape file at the current position, discarding
	// any data after it. Write returns an error wrapping syscall.ENOSPC at
	// end of tape. Closing does not write a filemark; call WriteEOF.
	OpenWrite(ctx context.Context) (io.WriteCloser, error)
}

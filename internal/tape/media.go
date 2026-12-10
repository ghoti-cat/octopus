package tape

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Unsupported media reasons reported in MediaInfo.Reason.
const (
	ReasonUnlabeled = "unlabeled_media"
	ReasonCleaning  = "cleaning_cartridge"
)

// MediaTypeCleaning is the media type reported for CLN* cleaning cartridges.
const MediaTypeCleaning = "CLN"

// ltoCapacities maps the two-character LTO barcode media identifier to native
// (uncompressed) capacity in bytes.
var ltoCapacities = map[string]int64{
	"L1": 100_000_000_000,
	"L2": 200_000_000_000,
	"L3": 400_000_000_000,
	"L4": 800_000_000_000,
	"L5": 1_500_000_000_000,
	"L6": 2_500_000_000_000,
	"L7": 6_000_000_000_000,
	"M8": 9_000_000_000_000,
	"L8": 12_000_000_000_000,
	"L9": 18_000_000_000_000,
}

var rewindingDeviceRE = regexp.MustCompile(`^st[0-9]+[a-z]?$`)

// ErrRewindingDevice is returned for auto-rewinding tape device paths.
var ErrRewindingDevice = errors.New("tape: rewinding tape device not allowed; use a non-rewinding /dev/nst* path")

// MediaInfo describes a cartridge identified by its barcode volume tag.
type MediaInfo struct {
	VolumeTag     string `json:"volume_tag"`
	MediaType     string `json:"media_type"`
	CapacityBytes int64  `json:"capacity_bytes"`
	Unsupported   bool   `json:"unsupported"`
	Reason        string `json:"reason,omitempty"`
}

// ClassifyVolumeTag derives media type and capacity from a barcode. Empty tags
// are unlabeled media and CLN* tags are cleaning cartridges; both are flagged
// Unsupported. Unknown media identifiers use defaultCap and an empty MediaType.
func ClassifyVolumeTag(raw string, defaultCap int64) MediaInfo {
	tag := strings.TrimSpace(raw)
	info := MediaInfo{VolumeTag: tag}
	switch {
	case tag == "":
		info.Unsupported = true
		info.Reason = ReasonUnlabeled
	case len(tag) >= 3 && strings.EqualFold(tag[:3], MediaTypeCleaning):
		info.Unsupported = true
		info.Reason = ReasonCleaning
		info.MediaType = MediaTypeCleaning
	default:
		info.CapacityBytes = defaultCap
		if len(tag) > 2 {
			gen := strings.ToUpper(tag[len(tag)-2:])
			if c, ok := ltoCapacities[gen]; ok {
				info.MediaType = gen
				info.CapacityBytes = c
			}
		}
	}
	return info
}

// IsDataVolumeTag reports whether raw is a labeled, non-cleaning volume tag.
func IsDataVolumeTag(raw string) bool {
	return !ClassifyVolumeTag(raw, 0).Unsupported
}

// IsMediaCompatible reports whether a drive supporting the given media types
// accepts mediaType. An empty list accepts every non-cleaning media type.
func IsMediaCompatible(supported []string, mediaType string) bool {
	if strings.EqualFold(mediaType, MediaTypeCleaning) {
		return false
	}
	return len(supported) == 0 || slices.ContainsFunc(supported, func(s string) bool {
		return strings.EqualFold(strings.TrimSpace(s), mediaType)
	})
}

// ValidateNonRewindingDevice rejects empty paths and auto-rewinding st device
// names such as /dev/st0 or /dev/st0l.
func ValidateNonRewindingDevice(path string) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("tape: empty tape device path")
	}
	if rewindingDeviceRE.MatchString(filepath.Base(path)) {
		return fmt.Errorf("%w: %s", ErrRewindingDevice, path)
	}
	return nil
}

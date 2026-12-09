//go:build linux

package tape

import (
	"runtime"
	"testing"
	"unsafe"
)

func TestLinuxIoctlABIMatchesMtioH(t *testing.T) {
	// Operation codes from <linux/mtio.h>.
	wantOps := map[string][2]int16{
		"MTFSF":         {mtFSF, 1},
		"MTWEOF":        {mtWEOF, 5},
		"MTREW":         {mtREW, 6},
		"MTOFFL":        {mtOFFL, 7},
		"MTEOM":         {mtEOM, 12},
		"MTSETBLK":      {mtSETBLK, 20},
		"MTCOMPRESSION": {mtCOMPRESSION, 32},
	}
	for name, pair := range wantOps {
		if pair[0] != pair[1] {
			t.Errorf("%s = %d, want %d", name, pair[0], pair[1])
		}
	}

	if got := unsafe.Sizeof(mtop{}); got != 8 {
		t.Fatalf("sizeof(mtop) = %d, want 8", got)
	}
	if off := unsafe.Offsetof(mtop{}.count); off != 4 {
		t.Fatalf("offsetof(mtop.count) = %d, want 4", off)
	}
	if mtiocTop != 0x40086d01 {
		t.Fatalf("MTIOCTOP = 0x%x, want 0x40086d01", mtiocTop)
	}

	if runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64" {
		if got := unsafe.Sizeof(mtget{}); got != 48 {
			t.Fatalf("sizeof(mtget) = %d, want 48", got)
		}
		if off := unsafe.Offsetof(mtget{}.gstat); off != 24 {
			t.Fatalf("offsetof(mtget.gstat) = %d, want 24", off)
		}
		if off := unsafe.Offsetof(mtget{}.fileno); off != 40 {
			t.Fatalf("offsetof(mtget.fileno) = %d, want 40", off)
		}
		if off := unsafe.Offsetof(mtget{}.blkno); off != 44 {
			t.Fatalf("offsetof(mtget.blkno) = %d, want 44", off)
		}
		if mtiocGet != 0x80306d02 {
			t.Fatalf("MTIOCGET = 0x%x, want 0x80306d02", mtiocGet)
		}
	}
}

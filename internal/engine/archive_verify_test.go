package engine

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/ghoti-cat/octopus/internal/store"
)

func TestArchiveRejectsChangedPayload(t *testing.T) {
	for _, tt := range []struct {
		name      string
		size      int
		written   int
		fragments int
		detail    string
	}{
		{"same length", testBlock, testBlock, 1, "SHA-256"},
		{"truncated after spanning", 20 * testBlock, 16 * testBlock, 2, "bytes"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t, rigConfig{tapes: []string{"OCT001L6", "OCT002L6"}, drives: 1})
			p := r.pool("vm", false, "OCT001L6", "OCT002L6")
			data := testData(tt.size, 1)
			staged, err := r.eng.StageUpload(r.ctx, bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			defer staged.Discard()
			if tt.written == tt.size {
				data[0] ^= 1
			}
			if err := os.WriteFile(staged.path, data[:tt.written], 0o600); err != nil {
				t.Fatal(err)
			}
			task, file, err := r.eng.CommitArchive(r.ctx, p.ID, "changed.bin", "", nil, staged)
			if err != nil {
				t.Fatal(err)
			}
			done := r.wait(task.ID, store.TaskStatusFailed)
			if !strings.Contains(done.ErrorMessage, ErrVerifyFailed.Error()) || !strings.Contains(done.ErrorMessage, tt.detail) {
				t.Fatalf("unexpected failure: %s", done.ErrorMessage)
			}
			if got := r.file(file.ID); got.Status != store.FileStatusFailed || got.Available || got.FragmentCount != tt.fragments {
				t.Fatalf("failed archive = %+v", got)
			}
		})
	}
}

func TestArchiveEmptyPayload(t *testing.T) {
	r := newRig(t, rigConfig{tapes: []string{"OCT001L6"}, drives: 1})
	p := r.pool("vm", false, "OCT001L6")
	file := r.archive(p, "empty.bin", nil)
	r.restore(file, nil)
}

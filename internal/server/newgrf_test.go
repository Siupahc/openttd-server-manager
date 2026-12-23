package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/newgrf"
)

// testGRF builds a minimal NewGRF in container version 1: the sprite count and
// an Action 8 describing the file.
func testGRF(grfid, name string) []byte {
	action8 := append([]byte{0x08, 8}, grfid...)
	action8 = append(append(action8, name...), 0, 0)
	var b bytes.Buffer
	for _, sprite := range [][]byte{binary.LittleEndian.AppendUint32(nil, 1), action8} {
		b.Write(binary.LittleEndian.AppendUint16(nil, uint16(len(sprite))))
		b.WriteByte(0xFF)
		b.Write(sprite)
	}
	b.Write(make([]byte, 6)) // end of sprites and checksum
	return b.Bytes()
}

func TestNewGRFLibraryAndServers(t *testing.T) {
	t.Parallel()
	h := newStoreHarness(t)
	ctx := WithActor(context.Background(), "alice")
	v := h.create(t, CreateRequest{Name: "Trains"}, "")

	if library, err := h.m.ListLibraryNewGRFs(); err != nil || library == nil || len(library) != 0 {
		t.Fatalf("empty library = %v, %v", library, err)
	}
	items, err := h.m.UploadNewGRF(ctx, "My Set.GRF", bytes.NewReader(testGRF("AB\x01\x02", "My Set")), false)
	if err != nil || len(items) != 1 {
		t.Fatalf("upload = %v, %v", items, err)
	}
	item := items[0]
	for name, tc := range map[string]struct {
		filename string
		content  []byte
		want     error
	}{
		"duplicate": {"My Set.grf", testGRF("AB\x01\x02", "My Set"), ErrConflict},
		"bad name":  {"../x.grf", nil, ErrInvalidInput},
		"bad file":  {"x.grf", []byte("nonsense"), ErrInvalidInput},
	} {
		if _, err := h.m.UploadNewGRF(ctx, tc.filename, bytes.NewReader(tc.content), false); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	h.awaitEvent(t, events.TypeNewGRFsChanged, "", 1)

	if entries, err := h.m.GetServerNewGRFs(v.ID); err != nil || entries == nil || len(entries) != 0 {
		t.Fatalf("initial entries = %v, %v", entries, err)
	}
	if _, _, err := h.m.SetServerNewGRFs(ctx, v.ID, []ServerNewGRFInput{{GRFID: "00000000", MD5: item.MD5}}); !errors.Is(err, ErrNotFound) || !errors.Is(err, newgrf.ErrNotFound) {
		t.Errorf("unknown newgrf: %v", err)
	}
	if _, _, err := h.m.SetServerNewGRFs(ctx, "nope", nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown server: %v", err)
	}

	input := []ServerNewGRFInput{{GRFID: item.GRFID, MD5: item.MD5, Params: []uint32{1, 2}}}
	entries, view, err := h.m.SetServerNewGRFs(ctx, v.ID, input)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Runtime.PendingRestart) != 0 {
		t.Errorf("a stopped server waits for %v", view.Runtime.PendingRestart)
	}
	read, err := h.m.GetServerNewGRFs(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, got := range [][]ServerNewGRFEntry{entries, read} {
		if len(got) != 1 || got[0].Name != "My Set" || !got[0].InLibrary || !slices.Equal(got[0].Params, []uint32{1, 2}) {
			t.Fatalf("entries = %+v", got)
		}
	}
	encoded, err := json.Marshal(read[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"grfid":"41420102"`, `"filename":"My Set.grf"`, `"params":[1,2]`, `"name":"My Set"`, `"inLibrary":true`} {
		if !strings.Contains(string(encoded), field) {
			t.Errorf("JSON %s lacks %s", encoded, field)
		}
	}
	if _, err := os.Stat(filepath.Join(h.dir(v.ID), "newgrf", "My Set.grf")); err != nil {
		t.Errorf("synced file: %v", err)
	}

	library, err := h.m.ListLibraryNewGRFs()
	if err != nil || len(library) != 1 || !slices.Equal(library[0].UsedBy, []ServerRef{{ID: v.ID, Name: "Trains"}}) {
		t.Fatalf("library = %+v, %v", library, err)
	}
	if err := h.m.DeleteNewGRF(ctx, "My Set.grf", false); !errors.Is(err, ErrConflict) {
		t.Fatalf("delete of a used file: %v", err)
	}
	if err := h.m.DeleteNewGRF(ctx, "My Set.grf", true); err != nil {
		t.Fatal(err)
	}
	if err := h.m.DeleteNewGRF(ctx, "other.grf", false); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete of a missing file: %v", err)
	}
	read, err = h.m.GetServerNewGRFs(v.ID)
	if err != nil || len(read) != 1 || read[0].InLibrary || read[0].Name != "My Set.grf" {
		t.Errorf("entries without library file = %+v, %v", read, err)
	}

	// A running server needs a restart.
	h.running(t, v.ID)
	_, view, err = h.m.SetServerNewGRFs(ctx, v.ID, []ServerNewGRFInput{})
	if err != nil || !slices.Equal(view.Runtime.PendingRestart, []string{"newgrf"}) {
		t.Fatalf("pending = %v, %v", view.Runtime.PendingRestart, err)
	}
	h.awaitConfigEvent(t, v.ID, func(s ServerView) bool { return slices.Contains(s.Runtime.PendingRestart, "newgrf") })
	if got := h.actions(t, v.ID); !slices.Contains(got, "alice "+activity.ActionConfigUpdated) {
		t.Errorf("activity = %v", got)
	}
	all := h.actions(t, "")
	for _, want := range []string{"alice " + activity.ActionNewGRFUploaded, "alice " + activity.ActionNewGRFDeleted} {
		if !slices.Contains(all, want) {
			t.Errorf("activity %v lacks %q", all, want)
		}
	}
}

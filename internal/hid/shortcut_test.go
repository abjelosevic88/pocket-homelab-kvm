package hid

import (
	"context"
	"os"
	"testing"
)

func TestMacShortcuts(t *testing.T) {
	for _, tc := range []struct {
		action    string
		mods, key byte
	}{
		{"area", 11, 33}, {"screen", 11, 32}, {"saveArea", 10, 33},
		{"paste", 8, 25}, {"copy", 8, 6}, {"recordControls", 10, 34},
	} {
		t.Run(tc.action, func(t *testing.T) {
			f, err := os.CreateTemp(t.TempDir(), "keyboard")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			k := &Keyboard{w: f, mods: 4, keys: []byte{40}}
			if err := k.MacShortcut(t.Context(), tc.action); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(f.Name())
			if err != nil {
				t.Fatal(err)
			}
			want := [][8]byte{{}, {tc.mods}, {tc.mods, 0, tc.key}, {tc.mods}, {}}
			if len(data) != 8*len(want) {
				t.Fatal(len(data))
			}
			for i, r := range want {
				if got := [8]byte(data[8*i:]); got != r {
					t.Fatalf("report %d: %v want %v", i, got, r)
				}
			}
		})
	}
}

func TestCancelledShortcut(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "keyboard")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	k := &Keyboard{w: f, mods: 4}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if k.MacShortcut(ctx, "paste") == nil || k.MacShortcut(t.Context(), "other") == nil {
		t.Fatal("unexpected success")
	}
	data, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range data {
		if b != 0 {
			t.Fatal("unexpected key")
		}
	}
}

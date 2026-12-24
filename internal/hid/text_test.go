package hid

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestPrintableReports(t *testing.T) {
	seen := map[[8]byte]bool{}
	for i := 32; i <= 126; i++ {
		r := printable[i]
		if seen[r] || r[2] == 0 || (r[0] != 0 && r[0] != 2) || r[2] == usage["Enter"] || r[2] == usage["Tab"] {
			t.Fatalf("bad report for %q: %v", rune(i), r)
		}
		seen[r] = true
	}
}

func TestPaste(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "usb")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	k := &Keyboard{w: f, mods: 8}
	for _, str := range []string{"", "a\tb", "x\ny", "a\rb", "x\x1b", "š", strings.Repeat("a", PasteChunk+1)} {
		if err := k.Paste(t.Context(), str, false); err == nil {
			t.Errorf("accepted %q", str)
		}
	}
	if err := k.Paste(t.Context(), "aA\n!!", true); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	want := [][8]byte{{}, {0, 0, 4}, {}, {2, 0, 4}, {}, {2, 0, 40}, {}, {2, 0, 30}, {}, {2, 0, 30}, {}}
	if len(data) != len(want)*8 {
		t.Fatal(len(data))
	}
	for i, expected := range want {
		if got := [8]byte(data[i*8:]); got != expected {
			t.Fatalf("report %d: %v want %v", i, got, expected)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := k.Paste(ctx, "no", false); err != context.Canceled {
		t.Fatal(err)
	}
}

//go:build linux

package video

import (
	"encoding/binary"
	"testing"
	"unsafe"
)

func TestV4L2ABILayout(t *testing.T) {
	// Verified directly against Raspberry Pi 4 aarch64 <linux/videodev2.h>.
	checks := []struct {
		name string
		got  uintptr
		want uintptr
	}{
		{"sizeof v4l2Format", unsafe.Sizeof(v4l2Format{}), 208},
		{"sizeof v4l2PixFormat", unsafe.Sizeof(v4l2PixFormat{}), 48},
		{"sizeof v4l2PixFormatMplane", unsafe.Sizeof(v4l2PixFormatMplane{}), 192},
		{"sizeof v4l2PlanePixFormat", unsafe.Sizeof(v4l2PlanePixFormat{}), 20},
		{"sizeof v4l2RequestBuffers", unsafe.Sizeof(v4l2RequestBuffers{}), 20},
		{"sizeof v4l2Buffer", unsafe.Sizeof(v4l2Buffer{}), 88},
		{"sizeof v4l2Plane", unsafe.Sizeof(v4l2Plane{}), 64},
		{"sizeof v4l2ExportBuffer", unsafe.Sizeof(v4l2ExportBuffer{}), 64},
		{"sizeof v4l2Control", unsafe.Sizeof(v4l2Control{}), 8},
		{"sizeof v4l2StreamParm", unsafe.Sizeof(v4l2StreamParm{}), 204},
		{"sizeof v4l2DVTimings", unsafe.Sizeof(v4l2DVTimings{}), 132},
		{"sizeof v4l2EventSubscription", unsafe.Sizeof(v4l2EventSubscription{}), 32},
		{"sizeof v4l2Event", unsafe.Sizeof(v4l2Event{}), 136},
		{"off v4l2Event.Data", unsafe.Offsetof(v4l2Event{}.Data), 8},
		{"off v4l2Event.Pending", unsafe.Offsetof(v4l2Event{}.Pending), 72},
		{"off v4l2Event.Sequence", unsafe.Offsetof(v4l2Event{}.Sequence), 76},
		{"off v4l2Format.Raw", unsafe.Offsetof(v4l2Format{}.Raw), 8},
		{"off v4l2Buffer.BytesUsed", unsafe.Offsetof(v4l2Buffer{}.BytesUsed), 8},
		{"off v4l2Buffer.Flags", unsafe.Offsetof(v4l2Buffer{}.Flags), 12},
		{"off v4l2Buffer.Sec", unsafe.Offsetof(v4l2Buffer{}.Sec), 24},
		{"off v4l2Buffer.Sequence", unsafe.Offsetof(v4l2Buffer{}.Sequence), 56},
		{"off v4l2Buffer.M", unsafe.Offsetof(v4l2Buffer{}.M), 64},
		{"off v4l2Buffer.Length", unsafe.Offsetof(v4l2Buffer{}.Length), 72},
		{"off v4l2Plane.M", unsafe.Offsetof(v4l2Plane{}.M), 8},
		{"off v4l2Plane.DataOffset", unsafe.Offsetof(v4l2Plane{}.DataOffset), 16},
		{"off v4l2PixFormatMplane.PlaneFmt", unsafe.Offsetof(v4l2PixFormatMplane{}.PlaneFmt), 20},
		{"off v4l2PixFormatMplane.NumPlanes", unsafe.Offsetof(v4l2PixFormatMplane{}.NumPlanes), 180},
		{"off v4l2ExportBuffer.FD", unsafe.Offsetof(v4l2ExportBuffer{}.FD), 16},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %d, want %d", c.name, c.got, c.want)
		}
	}
}

func TestDVTimingsFPS(t *testing.T) {
	var dv v4l2DVTimings
	binary.LittleEndian.PutUint32(dv.Raw[0:4], 1920)
	binary.LittleEndian.PutUint32(dv.Raw[4:8], 1080)
	binary.LittleEndian.PutUint64(dv.Raw[16:24], 148500000)
	binary.LittleEndian.PutUint32(dv.Raw[28:32], 720) // hsync
	binary.LittleEndian.PutUint32(dv.Raw[40:44], 45)  // vsync
	if dv.width() != 1920 || dv.height() != 1080 {
		t.Fatalf("got %dx%d", dv.width(), dv.height())
	}
	if fps := dv.fps(); fps < 49.9 || fps > 50.1 {
		t.Fatalf("got fps %v, want 50", fps)
	}
}

func TestHasVCLSlice(t *testing.T) {
	spsPps := []byte{0, 0, 0, 1, 0x67, 0x64, 0, 0, 0, 1, 0x68, 0xee}
	if hasVCLSlice(spsPps) {
		t.Fatal("SPS/PPS alone should not be treated as a VCL slice")
	}
	idr := append(append([]byte{}, spsPps...), 0, 0, 0, 1, 0x65, 0x88)
	if !hasVCLSlice(idr) {
		t.Fatal("IDR frame not detected")
	}
	pFrame := []byte{0, 0, 1, 0x41, 0x9a}
	if !hasVCLSlice(pFrame) {
		t.Fatal("P-slice not detected")
	}
}

func TestParseBitrate(t *testing.T) {
	if got := ParseBitrate("10000k", 1); got != 10_000_000 {
		t.Fatalf("got %d", got)
	}
	if got := ParseBitrate("12M", 1); got != 12_000_000 {
		t.Fatalf("got %d", got)
	}
	if got := ParseBitrate("bad", 5000); got != 5000 {
		t.Fatalf("got %d", got)
	}
}

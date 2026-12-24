//go:build linux

package video

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Linux V4L2 ABI definitions verified against aarch64/x86_64 <linux/videodev2.h>.
const (
	v4l2BufTypeVideoCapture       = 1
	v4l2BufTypeVideoCaptureMplane = 9
	v4l2BufTypeVideoOutputMplane  = 10

	v4l2MemoryMmap   = 1
	v4l2MemoryDMABuf = 4

	v4l2FieldNone = 1

	v4l2PixFmtUYVY = 0x59565955 // 'UYVY'
	v4l2PixFmtH264 = 0x34363248 // 'H264'

	v4l2BufFlagKeyframe = 0x00000008

	vidiocGFmt           = 0xc0d05604
	vidiocSFmt           = 0xc0d05605
	vidiocReqbufs        = 0xc0145608
	vidiocQuerybuf       = 0xc0585609
	vidiocQbuf           = 0xc058560f
	vidiocExpbuf         = 0xc0405610
	vidiocDqbuf          = 0xc0585611
	vidiocStreamon       = 0x40045612
	vidiocStreamoff      = 0x40045613
	vidiocSParm          = 0xc0cc5616
	vidiocSCtrl          = 0x00000000 | 0xc008561c
	vidiocSDVTimings     = 0xc0845657
	vidiocGDVTimings     = 0xc0845658
	vidiocDqevent        = 0x80885659
	vidiocSubscribeEvent = 0x4020565a
	vidiocQueryDVTimings = 0x80845663

	v4l2EventSourceChange = 5

	v4l2CidMpegVideoBFrames          = 0x009909ca
	v4l2CidMpegVideoGopSize          = 0x009909cb
	v4l2CidMpegVideoBitrateMode      = 0x009909ce
	v4l2CidMpegVideoBitrate          = 0x009909cf
	v4l2CidMpegVideoHeaderMode       = 0x009909d8
	v4l2CidMpegVideoRepeatSeqHeader  = 0x009909e2
	v4l2CidMpegVideoForceKeyFrame    = 0x009909e5
	v4l2CidMpegVideoH264MinQP        = 0x00990a61
	v4l2CidMpegVideoH264MaxQP        = 0x00990a62
	v4l2CidMpegVideoH264IFramePeriod = 0x00990a66
	v4l2CidMpegVideoH264Level        = 0x00990a67
	v4l2CidMpegVideoH264Profile      = 0x00990a6b

	v4l2MpegVideoBitrateModeVBR = 0
	v4l2MpegVideoHeaderJoined   = 1

	v4l2H264ProfileConstrainedBaseline = 1
	v4l2H264ProfileHigh                = 4

	v4l2H264Level40 = 11
	v4l2H264Level42 = 13
)

type v4l2PixFormat struct {
	Width        uint32
	Height       uint32
	PixelFormat  uint32
	Field        uint32
	BytesPerLine uint32
	SizeImage    uint32
	Colorspace   uint32
	Priv         uint32
	Flags        uint32
	YcbcrEnc     uint32
	Quantization uint32
	XferFunc     uint32
}

type v4l2PlanePixFormat struct {
	SizeImage    uint32
	BytesPerLine uint32
	Reserved     [6]uint16
}

type v4l2PixFormatMplane struct {
	Width        uint32
	Height       uint32
	PixelFormat  uint32
	Field        uint32
	Colorspace   uint32
	PlaneFmt     [8]v4l2PlanePixFormat
	NumPlanes    uint8
	Flags        uint8
	YcbcrEnc     uint8
	Quantization uint8
	XferFunc     uint8
	Reserved     [7]uint8
}

type v4l2Format struct {
	Type uint32
	_    uint32
	Raw  [200]byte
}

type v4l2RequestBuffers struct {
	Count        uint32
	Type         uint32
	Memory       uint32
	Capabilities uint32
	Flags        uint8
	Reserved     [3]uint8
}

type v4l2Plane struct {
	BytesUsed  uint32
	Length     uint32
	M          uint64
	DataOffset uint32
	Reserved   [11]uint32
}

type v4l2Buffer struct {
	Index     uint32
	Type      uint32
	BytesUsed uint32
	Flags     uint32
	Field     uint32
	_         uint32
	Sec       int64
	Usec      int64
	Timecode  [16]byte
	Sequence  uint32
	Memory    uint32
	M         uint64
	Length    uint32
	Reserved2 uint32
	RequestFD int32
	_         uint32
}

type v4l2ExportBuffer struct {
	Type     uint32
	Index    uint32
	Plane    uint32
	Flags    uint32
	FD       int32
	Reserved [11]uint32
}

type v4l2Control struct {
	ID    uint32
	Value int32
}

type v4l2StreamParm struct {
	Type uint32
	Parm [200]byte
}

type v4l2DVTimings struct {
	Type uint32
	Raw  [128]byte
}

type v4l2EventSubscription struct {
	Type     uint32
	ID       uint32
	Flags    uint32
	Reserved [5]uint32
}

type v4l2Event struct {
	Type     uint32
	_        uint32
	Data     [64]byte
	Pending  uint32
	Sequence uint32
	Sec      int64
	Nsec     int64
	ID       uint32
	Reserved [8]uint32
	_        uint32
}

var errSourceChanged = errors.New("hdmi source changed")

func (d *v4l2DVTimings) width() uint32  { return binary.LittleEndian.Uint32(d.Raw[0:4]) }
func (d *v4l2DVTimings) height() uint32 { return binary.LittleEndian.Uint32(d.Raw[4:8]) }

func (d *v4l2DVTimings) fps() float64 {
	// struct v4l2_bt_timings (packed): width(0), height(4), interlaced(8), polarities(12),
	// pixelclock(16, u64), hfrontporch(24), hsync(28), hbackporch(32), vfrontporch(36), vsync(40), vbackporch(44).
	pclk := binary.LittleEndian.Uint64(d.Raw[16:24])
	totW := uint64(d.width()) +
		uint64(binary.LittleEndian.Uint32(d.Raw[24:28])) +
		uint64(binary.LittleEndian.Uint32(d.Raw[28:32])) +
		uint64(binary.LittleEndian.Uint32(d.Raw[32:36]))
	totH := uint64(d.height()) +
		uint64(binary.LittleEndian.Uint32(d.Raw[36:40])) +
		uint64(binary.LittleEndian.Uint32(d.Raw[40:44])) +
		uint64(binary.LittleEndian.Uint32(d.Raw[44:48]))
	if pclk == 0 || totW == 0 || totH == 0 {
		return 0
	}
	return float64(pclk) / float64(totW*totH)
}

func ioctlPtr(fd int, req uintptr, arg unsafe.Pointer) error {
	for {
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), req, uintptr(arg))
		if errno == 0 {
			return nil
		}
		if errno == unix.EINTR {
			continue
		}
		return errno
	}
}

func setCtrl(fd int, id uint32, val int32) error {
	ctrl := v4l2Control{ID: id, Value: val}
	return ioctlPtr(fd, vidiocSCtrl, unsafe.Pointer(&ctrl))
}

// Frame is one complete encoded H.264 access unit with real capture time.
type Frame struct {
	Data      []byte
	Timestamp time.Time
	Keyframe  bool
}

// LiveControl adjusts an active zero-copy hardware encoder without restarting it.
type LiveControl interface {
	ForceKeyframe()
	SetBitrate(bps int)
}

// V4L2Options configures a direct zero-copy capture-to-encoder session.
type V4L2Options struct {
	HighProfile bool
	Bitrate     int
	FPS         int
	MinQP       int
	MaxQP       int
	GOPSeconds  int
}

type ctrlHandle struct {
	wakeW    int
	wantKey  atomic.Bool
	wantRate atomic.Int64
}

func (h *ctrlHandle) wake() {
	var b [1]byte
	_, _ = unix.Write(h.wakeW, b[:])
}

func (h *ctrlHandle) ForceKeyframe() {
	if h.wantKey.CompareAndSwap(false, true) {
		h.wake()
	}
}

func (h *ctrlHandle) SetBitrate(bps int) {
	if bps < 300_000 {
		bps = 300_000
	}
	if bps > 25_000_000 {
		bps = 25_000_000
	}
	h.wantRate.Store(int64(bps))
	h.wake()
}

// DetectV4L2Encoder returns the bcm2835 hardware H.264 encoder device path if present.
func DetectV4L2Encoder() string {
	data, err := os.ReadFile("/sys/class/video4linux/video11/name")
	if err == nil && strings.TrimSpace(string(data)) == "bcm2835-codec-encode" {
		return "/dev/video11"
	}
	return ""
}

// ParseBitrate parses strings like "10000k", "5M", or "5000000" into bits per second.
func ParseBitrate(s string, fallback int) int {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return fallback
	}
	mult := 1
	if strings.HasSuffix(s, "k") {
		mult = 1000
		s = strings.TrimSuffix(s, "k")
	} else if strings.HasSuffix(s, "m") {
		mult = 1000 * 1000
		s = strings.TrimSuffix(s, "m")
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return fallback
	}
	return n * mult
}

// hasVCLSlice reports whether an Annex-B buffer contains at least one coded slice NAL (type 1 or 5).
func hasVCLSlice(b []byte) bool {
	for i := 0; i+3 < len(b); i++ {
		if b[i] != 0 || b[i+1] != 0 {
			continue
		}
		nalOff := -1
		if b[i+2] == 1 {
			nalOff = i + 3
		} else if i+4 < len(b) && b[i+2] == 0 && b[i+3] == 1 {
			nalOff = i + 4
		}
		if nalOff >= 0 && nalOff < len(b) {
			nalType := b[nalOff] & 0x1f
			if nalType == 1 || nalType == 5 {
				return true
			}
			i = nalOff
		}
	}
	return false
}

// CanV4L2 reports whether zero-copy V4L2 capture-to-encoder is available for this config.
func (c Config) CanV4L2() bool {
	if c.V4L2Encoder == "" || c.Device == "" || !c.FullHD() {
		return false
	}
	if _, err := os.Stat(c.Device); err != nil {
		return false
	}
	if _, err := os.Stat(c.V4L2Encoder); err != nil {
		return false
	}
	return true
}

// RunV4L2 streams H.264 access units via zero-copy DMABUF from c.Device to c.V4L2Encoder.
// Every completed encoded buffer is delivered immediately to onFrame with zero lookahead lag.
func (c Config) RunV4L2(ctx context.Context, opts V4L2Options, onReady func(LiveControl), onFrame func(Frame) error) error {
	if opts.Bitrate <= 0 {
		opts.Bitrate = ParseBitrate(c.Bitrate, 10_000_000)
	}
	if opts.FPS <= 0 {
		opts.FPS = c.FPS
		if opts.FPS <= 0 {
			opts.FPS = 30
		}
	}
	if opts.MinQP <= 0 {
		opts.MinQP = 9
	}
	if opts.MaxQP <= 0 {
		opts.MaxQP = 38
	}
	if opts.GOPSeconds <= 0 {
		opts.GOPSeconds = 10
	}

	var wake [2]int
	if err := unix.Pipe2(wake[:], unix.O_NONBLOCK|unix.O_CLOEXEC); err != nil {
		return fmt.Errorf("v4l2 wake pipe: %w", err)
	}
	defer unix.Close(wake[0])
	defer unix.Close(wake[1])

	ctrl := &ctrlHandle{wakeW: wake[1]}
	doneWatch := make(chan struct{})
	defer close(doneWatch)
	go func() {
		select {
		case <-ctx.Done():
			ctrl.wake()
		case <-doneWatch:
		}
	}()

	capFD, err := unix.Open(c.Device, unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("open capture %s: %w", c.Device, err)
	}
	defer unix.Close(capFD)

	// Sync DV timings if supported (handles HDMI resolution/rate changes cleanly).
	var dv v4l2DVTimings
	srcFPS := 0.0
	if err := ioctlPtr(capFD, vidiocQueryDVTimings, unsafe.Pointer(&dv)); err == nil && dv.width() > 0 && dv.height() > 0 {
		var cur v4l2DVTimings
		if ioctlPtr(capFD, vidiocGDVTimings, unsafe.Pointer(&cur)) != nil || cur != dv {
			_ = ioctlPtr(capFD, vidiocSDVTimings, unsafe.Pointer(&dv))
		}
		srcFPS = dv.fps()
	} else if ioctlPtr(capFD, vidiocGDVTimings, unsafe.Pointer(&dv)) == nil && dv.width() > 0 {
		srcFPS = dv.fps()
	}

	// Read current capture format first to preserve driver colorspace metadata, then ensure UYVY.
	var capFmt v4l2Format
	capFmt.Type = v4l2BufTypeVideoCapture
	_ = ioctlPtr(capFD, vidiocGFmt, unsafe.Pointer(&capFmt))
	pix := (*v4l2PixFormat)(unsafe.Pointer(&capFmt.Raw[0]))
	if dv.width() > 0 && dv.height() > 0 {
		pix.Width, pix.Height = dv.width(), dv.height()
	} else if pix.Width == 0 || pix.Height == 0 {
		pix.Width, pix.Height = uint32(c.Width), uint32(c.Height)
	}
	pix.PixelFormat = v4l2PixFmtUYVY
	pix.Field = v4l2FieldNone
	if err := ioctlPtr(capFD, vidiocSFmt, unsafe.Pointer(&capFmt)); err != nil {
		return fmt.Errorf("capture S_FMT: %w", err)
	}
	if pix.PixelFormat != v4l2PixFmtUYVY {
		return fmt.Errorf("capture format mismatch: got 0x%x", pix.PixelFormat)
	}
	width, height := pix.Width, pix.Height
	bytesPerLine, sizeImage := pix.BytesPerLine, pix.SizeImage
	colorspace, ycbcrEnc, quant, xfer := pix.Colorspace, uint8(pix.YcbcrEnc), uint8(pix.Quantization), uint8(pix.XferFunc)

	// Request capture MMAP buffers and export them as zero-copy DMABUFs.
	const bufCount = 4
	capReq := v4l2RequestBuffers{
		Count:  bufCount,
		Type:   v4l2BufTypeVideoCapture,
		Memory: v4l2MemoryMmap,
	}
	if err := ioctlPtr(capFD, vidiocReqbufs, unsafe.Pointer(&capReq)); err != nil {
		return fmt.Errorf("capture REQBUFS: %w", err)
	}
	if capReq.Count < 2 {
		return fmt.Errorf("capture returned only %d buffers", capReq.Count)
	}
	nCap := int(capReq.Count)
	dmabufs := make([]int, nCap)
	for i := range dmabufs {
		dmabufs[i] = -1
	}
	defer func() {
		for _, fd := range dmabufs {
			if fd >= 0 {
				unix.Close(fd)
			}
		}
	}()
	for i := 0; i < nCap; i++ {
		exp := v4l2ExportBuffer{
			Type:  v4l2BufTypeVideoCapture,
			Index: uint32(i),
			Plane: 0,
			Flags: unix.O_RDWR | unix.O_CLOEXEC,
		}
		if err := ioctlPtr(capFD, vidiocExpbuf, unsafe.Pointer(&exp)); err != nil {
			return fmt.Errorf("capture EXPBUF[%d]: %w", i, err)
		}
		dmabufs[i] = int(exp.FD)
		q := v4l2Buffer{
			Index:  uint32(i),
			Type:   v4l2BufTypeVideoCapture,
			Memory: v4l2MemoryMmap,
		}
		if err := ioctlPtr(capFD, vidiocQbuf, unsafe.Pointer(&q)); err != nil {
			return fmt.Errorf("capture QBUF[%d]: %w", i, err)
		}
	}

	// Open hardware H.264 M2M encoder (/dev/video11).
	encFD, err := unix.Open(c.V4L2Encoder, unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("open encoder %s: %w", c.V4L2Encoder, err)
	}
	defer unix.Close(encFD)

	// Set encoder OUTPUT (raw UYVY DMABUF input) format.
	var outFmt v4l2Format
	outFmt.Type = v4l2BufTypeVideoOutputMplane
	outMP := (*v4l2PixFormatMplane)(unsafe.Pointer(&outFmt.Raw[0]))
	outMP.Width = width
	outMP.Height = height
	outMP.PixelFormat = v4l2PixFmtUYVY
	outMP.Field = v4l2FieldNone
	outMP.Colorspace = colorspace
	outMP.YcbcrEnc = ycbcrEnc
	outMP.Quantization = quant
	outMP.XferFunc = xfer
	outMP.NumPlanes = 1
	outMP.PlaneFmt[0].BytesPerLine = bytesPerLine
	outMP.PlaneFmt[0].SizeImage = sizeImage
	if err := ioctlPtr(encFD, vidiocSFmt, unsafe.Pointer(&outFmt)); err != nil {
		return fmt.Errorf("encoder OUTPUT S_FMT: %w", err)
	}
	encOutSize := outMP.PlaneFmt[0].SizeImage
	if encOutSize < sizeImage {
		encOutSize = sizeImage
	}

	// Set encoder CAPTURE (H.264 bitstream output) format.
	var encCapFmt v4l2Format
	encCapFmt.Type = v4l2BufTypeVideoCaptureMplane
	encCapMP := (*v4l2PixFormatMplane)(unsafe.Pointer(&encCapFmt.Raw[0]))
	encCapMP.Width = width
	encCapMP.Height = height
	encCapMP.PixelFormat = v4l2PixFmtH264
	encCapMP.Field = v4l2FieldNone
	encCapMP.NumPlanes = 1
	encCapMP.PlaneFmt[0].SizeImage = 1 << 20 // 1 MiB bitstream buffer
	if err := ioctlPtr(encFD, vidiocSFmt, unsafe.Pointer(&encCapFmt)); err != nil {
		return fmt.Errorf("encoder CAPTURE S_FMT: %w", err)
	}

	// Choose effective target FPS for encoder rate control.
	targetFPS := opts.FPS
	if srcFPS > 1 && float64(targetFPS) > srcFPS {
		targetFPS = int(srcFPS + 0.5)
	}
	var parm v4l2StreamParm
	parm.Type = v4l2BufTypeVideoOutputMplane
	// parm.output.timeperframe sits at offset 8 inside parm.Parm (offset 12 overall).
	binary.LittleEndian.PutUint32(parm.Parm[8:12], 1)
	binary.LittleEndian.PutUint32(parm.Parm[12:16], uint32(targetFPS))
	_ = ioctlPtr(encFD, vidiocSParm, unsafe.Pointer(&parm))

	// Configure encoder controls for maximum text sharpness & minimum latency.
	profile := int32(v4l2H264ProfileConstrainedBaseline)
	if opts.HighProfile {
		profile = v4l2H264ProfileHigh
	}
	level := int32(v4l2H264Level40)
	if targetFPS > 30 {
		level = v4l2H264Level42
	}
	gop := int32(targetFPS * opts.GOPSeconds)
	for _, kv := range [][2]uint32{
		{v4l2CidMpegVideoBFrames, 0},
		{v4l2CidMpegVideoHeaderMode, v4l2MpegVideoHeaderJoined},
		{v4l2CidMpegVideoRepeatSeqHeader, 1},
		{v4l2CidMpegVideoBitrateMode, v4l2MpegVideoBitrateModeVBR},
		{v4l2CidMpegVideoBitrate, uint32(opts.Bitrate)},
		{v4l2CidMpegVideoH264MinQP, uint32(opts.MinQP)},
		{v4l2CidMpegVideoH264MaxQP, uint32(opts.MaxQP)},
		{v4l2CidMpegVideoGopSize, uint32(gop)},
		{v4l2CidMpegVideoH264IFramePeriod, uint32(gop)},
		{v4l2CidMpegVideoH264Profile, uint32(profile)},
		{v4l2CidMpegVideoH264Level, uint32(level)},
	} {
		_ = setCtrl(encFD, kv[0], int32(kv[1]))
	}

	// Request encoder OUTPUT DMABUF slots matching capture buffers 1:1.
	encOutReq := v4l2RequestBuffers{
		Count:  uint32(nCap),
		Type:   v4l2BufTypeVideoOutputMplane,
		Memory: v4l2MemoryDMABuf,
	}
	if err := ioctlPtr(encFD, vidiocReqbufs, unsafe.Pointer(&encOutReq)); err != nil {
		return fmt.Errorf("encoder OUTPUT REQBUFS: %w", err)
	}
	if int(encOutReq.Count) < nCap {
		return fmt.Errorf("encoder OUTPUT returned %d < %d buffers", encOutReq.Count, nCap)
	}

	// Request & mmap encoder CAPTURE H.264 buffers.
	encCapReq := v4l2RequestBuffers{
		Count:  4,
		Type:   v4l2BufTypeVideoCaptureMplane,
		Memory: v4l2MemoryMmap,
	}
	if err := ioctlPtr(encFD, vidiocReqbufs, unsafe.Pointer(&encCapReq)); err != nil {
		return fmt.Errorf("encoder CAPTURE REQBUFS: %w", err)
	}
	nEncCap := int(encCapReq.Count)
	encMaps := make([][]byte, nEncCap)
	defer func() {
		for _, m := range encMaps {
			if m != nil {
				_ = unix.Munmap(m)
			}
		}
	}()
	for i := 0; i < nEncCap; i++ {
		var plane v4l2Plane
		qb := v4l2Buffer{
			Index:  uint32(i),
			Type:   v4l2BufTypeVideoCaptureMplane,
			Memory: v4l2MemoryMmap,
			M:      uint64(uintptr(unsafe.Pointer(&plane))),
			Length: 1,
		}
		err := ioctlPtr(encFD, vidiocQuerybuf, unsafe.Pointer(&qb))
		runtime.KeepAlive(&plane)
		if err != nil {
			return fmt.Errorf("encoder CAPTURE QUERYBUF[%d]: %w", i, err)
		}
		mem, err := unix.Mmap(encFD, int64(uint32(plane.M)), int(plane.Length), unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
		if err != nil {
			return fmt.Errorf("encoder CAPTURE mmap[%d]: %w", i, err)
		}
		encMaps[i] = mem
		var qplane v4l2Plane
		q := v4l2Buffer{
			Index:  uint32(i),
			Type:   v4l2BufTypeVideoCaptureMplane,
			Memory: v4l2MemoryMmap,
			M:      uint64(uintptr(unsafe.Pointer(&qplane))),
			Length: 1,
		}
		err = ioctlPtr(encFD, vidiocQbuf, unsafe.Pointer(&q))
		runtime.KeepAlive(&qplane)
		if err != nil {
			return fmt.Errorf("encoder CAPTURE QBUF[%d]: %w", i, err)
		}
	}

	// Start streaming on all three queues.
	capType := uint32(v4l2BufTypeVideoCapture)
	if err := ioctlPtr(capFD, vidiocStreamon, unsafe.Pointer(&capType)); err != nil {
		return fmt.Errorf("capture STREAMON: %w", err)
	}
	defer func() {
		t := uint32(v4l2BufTypeVideoCapture)
		_ = ioctlPtr(capFD, vidiocStreamoff, unsafe.Pointer(&t))
	}()

	encOutType := uint32(v4l2BufTypeVideoOutputMplane)
	if err := ioctlPtr(encFD, vidiocStreamon, unsafe.Pointer(&encOutType)); err != nil {
		return fmt.Errorf("encoder OUTPUT STREAMON: %w", err)
	}
	defer func() {
		t := uint32(v4l2BufTypeVideoOutputMplane)
		_ = ioctlPtr(encFD, vidiocStreamoff, unsafe.Pointer(&t))
	}()

	encCapType := uint32(v4l2BufTypeVideoCaptureMplane)
	if err := ioctlPtr(encFD, vidiocStreamon, unsafe.Pointer(&encCapType)); err != nil {
		return fmt.Errorf("encoder CAPTURE STREAMON: %w", err)
	}
	defer func() {
		t := uint32(v4l2BufTypeVideoCaptureMplane)
		_ = ioctlPtr(encFD, vidiocStreamoff, unsafe.Pointer(&t))
	}()

	if onReady != nil {
		onReady(ctrl)
	}

	// Subscribe to HDMI mode/sleep change events for instant recovery instead of stall timeouts.
	sub := v4l2EventSubscription{Type: v4l2EventSourceChange}
	_ = ioctlPtr(capFD, vidiocSubscribeEvent, unsafe.Pointer(&sub))

	// Pace frames cleanly when source FPS exceeds target FPS; keep at most 1 frame in flight for minimum lag.
	var minInterval time.Duration
	if srcFPS > float64(targetFPS)+1.5 {
		minInterval = time.Duration(float64(time.Second)/float64(targetFPS)) - 2*time.Millisecond
	}
	var lastQueued time.Time
	var lastKeyForce time.Time
	var pendingHeaders []byte
	inFlight := 0
	const maxInFlight = 1

	pfds := []unix.PollFd{
		{Fd: int32(capFD), Events: unix.POLLIN | unix.POLLPRI},
		{Fd: int32(encFD), Events: unix.POLLIN | unix.POLLOUT},
		{Fd: int32(wake[0]), Events: unix.POLLIN},
	}
	var drain [64]byte

	for ctx.Err() == nil {
		if inFlight > 0 {
			pfds[1].Events = unix.POLLIN | unix.POLLOUT
		} else {
			pfds[1].Events = unix.POLLIN
		}
		n, err := unix.Poll(pfds, 250)
		if err != nil {
			if errors.Is(err, unix.EINTR) {
				continue
			}
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if n == 0 {
			continue
		}

		// Handle live control requests (PLI keyframes, live bitrate changes).
		if pfds[2].Revents&unix.POLLIN != 0 {
			for {
				if _, rerr := unix.Read(wake[0], drain[:]); rerr != nil {
					break
				}
			}
			if ctrl.wantKey.Swap(false) {
				now := time.Now()
				if now.Sub(lastKeyForce) >= 200*time.Millisecond {
					_ = setCtrl(encFD, v4l2CidMpegVideoForceKeyFrame, 1)
					lastKeyForce = now
				}
			}
			if bps := ctrl.wantRate.Swap(0); bps > 0 {
				_ = setCtrl(encFD, v4l2CidMpegVideoBitrate, int32(bps))
				minQP := int32(12)
				if bps >= 6_000_000 {
					minQP = 9
				} else if bps < 4_000_000 {
					minQP = 16
				}
				_ = setCtrl(encFD, v4l2CidMpegVideoH264MinQP, minQP)
			}
		}

		// React immediately to HDMI sleep/wake or resolution changes.
		if pfds[0].Revents&unix.POLLPRI != 0 {
			var ev v4l2Event
			if ioctlPtr(capFD, vidiocDqevent, unsafe.Pointer(&ev)) == nil && ev.Type == v4l2EventSourceChange {
				return errSourceChanged
			}
		}

		// 1. Reclaim finished raw DMABUFs from encoder OUTPUT and return them to capture immediately.
		if pfds[1].Revents&unix.POLLOUT != 0 {
			for {
				var plane v4l2Plane
				db := v4l2Buffer{
					Type:   v4l2BufTypeVideoOutputMplane,
					Memory: v4l2MemoryDMABuf,
					M:      uint64(uintptr(unsafe.Pointer(&plane))),
					Length: 1,
				}
				err := ioctlPtr(encFD, vidiocDqbuf, unsafe.Pointer(&db))
				runtime.KeepAlive(&plane)
				if err != nil {
					if errors.Is(err, unix.EAGAIN) {
						break
					}
					return fmt.Errorf("encoder OUTPUT DQBUF: %w", err)
				}
				inFlight--
				q := v4l2Buffer{
					Index:  db.Index,
					Type:   v4l2BufTypeVideoCapture,
					Memory: v4l2MemoryMmap,
				}
				if err := ioctlPtr(capFD, vidiocQbuf, unsafe.Pointer(&q)); err != nil {
					return fmt.Errorf("capture requeue QBUF[%d]: %w", db.Index, err)
				}
			}
		}

		// 2. Deliver every completed H.264 frame immediately — ZERO lookahead wait!
		if pfds[1].Revents&unix.POLLIN != 0 {
			for {
				var plane v4l2Plane
				db := v4l2Buffer{
					Type:   v4l2BufTypeVideoCaptureMplane,
					Memory: v4l2MemoryMmap,
					M:      uint64(uintptr(unsafe.Pointer(&plane))),
					Length: 1,
				}
				err := ioctlPtr(encFD, vidiocDqbuf, unsafe.Pointer(&db))
				runtime.KeepAlive(&plane)
				if err != nil {
					if errors.Is(err, unix.EAGAIN) {
						break
					}
					return fmt.Errorf("encoder CAPTURE DQBUF: %w", err)
				}
				now := time.Now()
				var frameErr error
				if plane.BytesUsed > plane.DataOffset && int(plane.BytesUsed) <= len(encMaps[db.Index]) {
					chunk := encMaps[db.Index][plane.DataOffset:plane.BytesUsed]
					if !hasVCLSlice(chunk) {
						// Standalone SPS/PPS buffer — prepend to the upcoming coded frame.
						pendingHeaders = append(pendingHeaders[:0], chunk...)
					} else {
						payload := chunk
						if len(pendingHeaders) > 0 {
							merged := bytes.NewBuffer(make([]byte, 0, len(pendingHeaders)+len(chunk)))
							merged.Write(pendingHeaders)
							merged.Write(chunk)
							payload = merged.Bytes()
							pendingHeaders = pendingHeaders[:0]
						}
						frameErr = onFrame(Frame{
							Data:      payload,
							Timestamp: now,
							Keyframe:  db.Flags&v4l2BufFlagKeyframe != 0,
						})
					}
				}
				var qplane v4l2Plane
				q := v4l2Buffer{
					Index:  db.Index,
					Type:   v4l2BufTypeVideoCaptureMplane,
					Memory: v4l2MemoryMmap,
					M:      uint64(uintptr(unsafe.Pointer(&qplane))),
					Length: 1,
				}
				qerr := ioctlPtr(encFD, vidiocQbuf, unsafe.Pointer(&q))
				runtime.KeepAlive(&qplane)
				if frameErr != nil {
					return frameErr
				}
				if qerr != nil {
					return fmt.Errorf("encoder CAPTURE requeue QBUF[%d]: %w", db.Index, qerr)
				}
			}
		}

		// 3. Dequeue fresh HDMI frames and hand their DMABUF FD straight to the hardware encoder.
		if pfds[0].Revents&unix.POLLIN != 0 {
			for {
				db := v4l2Buffer{
					Type:   v4l2BufTypeVideoCapture,
					Memory: v4l2MemoryMmap,
				}
				if err := ioctlPtr(capFD, vidiocDqbuf, unsafe.Pointer(&db)); err != nil {
					if errors.Is(err, unix.EAGAIN) {
						break
					}
					return fmt.Errorf("capture DQBUF: %w", err)
				}
				now := time.Now()
				drop := inFlight >= maxInFlight || (minInterval > 0 && !lastQueued.IsZero() && now.Sub(lastQueued) < minInterval)
				if drop || db.BytesUsed == 0 {
					q := v4l2Buffer{
						Index:  db.Index,
						Type:   v4l2BufTypeVideoCapture,
						Memory: v4l2MemoryMmap,
					}
					if err := ioctlPtr(capFD, vidiocQbuf, unsafe.Pointer(&q)); err != nil {
						return fmt.Errorf("capture drop QBUF[%d]: %w", db.Index, err)
					}
					continue
				}
				plane := v4l2Plane{
					BytesUsed: db.BytesUsed,
					Length:    encOutSize,
					M:         uint64(uint32(dmabufs[db.Index])),
				}
				eq := v4l2Buffer{
					Index:  db.Index,
					Type:   v4l2BufTypeVideoOutputMplane,
					Memory: v4l2MemoryDMABuf,
					Sec:    db.Sec,
					Usec:   db.Usec,
					M:      uint64(uintptr(unsafe.Pointer(&plane))),
					Length: 1,
				}
				err := ioctlPtr(encFD, vidiocQbuf, unsafe.Pointer(&eq))
				runtime.KeepAlive(&plane)
				if err != nil {
					return fmt.Errorf("encoder OUTPUT QBUF[%d]: %w", db.Index, err)
				}
				inFlight++
				lastQueued = now
			}
		}

		if pfds[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 ||
			pfds[1].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
			return io.ErrUnexpectedEOF
		}
	}
	return ctx.Err()
}

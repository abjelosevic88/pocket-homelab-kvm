package hid

import (
	"context"
	"errors"
	"time"
)

// Keep at most one short burst in flight so Escape and focus changes stop
// typing promptly, even when the viewer has a long network round trip.
const PasteChunk = 12

var printable = func() [128][8]byte {
	var table [128][8]byte
	// US layout, indexed by the USB boot keyboard usages for these keys.
	const plain = "abcdefghijklmnopqrstuvwxyz1234567890"
	const punctuation = " -=[]\\;'\u0060,./"
	const shifted = "ABCDEFGHIJKLMNOPQRSTUVWXYZ!@#$%^&*()"
	const symbols = " _+{}|:\"~<>?"
	for i, code := range []byte{0x2c, 0x2d, 0x2e, 0x2f, 0x30, 0x31, 0x33, 0x34, 0x35, 0x36, 0x37, 0x38} {
		table[symbols[i]] = [8]byte{modBit["ShiftLeft"], 0, code}
		table[punctuation[i]] = [8]byte{0, 0, code}
	}
	for i := range len(plain) {
		table[plain[i]] = [8]byte{0, 0, byte(4 + i)}
		table[shifted[i]] = [8]byte{modBit["ShiftLeft"], 0, byte(4 + i)}
	}
	return table
}()

func (k *Keyboard) Paste(ctx context.Context, text string, lineBreaks bool) error {
	if len(text) == 0 || len(text) > PasteChunk {
		return errors.New("invalid paste length")
	}
	var reports [PasteChunk][8]byte
	for i, b := range []byte(text) {
		switch {
		case b == '\n' && lineBreaks:
			reports[i] = [8]byte{modBit["ShiftLeft"], 0, usage["Enter"]}
		case b >= 32 && b <= 126:
			reports[i] = printable[b]
		default:
			return errors.New("unsupported character")
		}
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.mods = 0
	k.keys = k.keys[:0]
	if err := k.send(); err != nil {
		return err
	}
	for _, report := range reports[:len(text)] {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := k.w.Write(report[:]); err != nil {
			return err
		}
		time.Sleep(4 * time.Millisecond)
		if err := k.send(); err != nil {
			return err
		}
		time.Sleep(4 * time.Millisecond)
	}
	return nil
}

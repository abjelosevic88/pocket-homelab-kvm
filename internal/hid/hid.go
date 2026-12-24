// Package hid turns browser keyboard and mouse events into USB HID gadget
// reports, written to the Linux /dev/hidgN character devices created by a
// configfs USB gadget (keyboard + absolute pointer + optional relative mouse).
//
// Expected gadget report descriptors (set these up on the device; see README):
//   - keyboard: standard 8-byte boot keyboard  [mods, 0, k1..k6]
//   - absolute pointer: 6-byte  [buttons, x_lo, x_hi, y_lo, y_hi, wheel]
//     with X/Y logical range 0..32767
//   - relative mouse: 4-byte  [buttons, dx, dy, wheel]
package hid

import (
	"os"
	"sync"
)

// Keyboard holds the pressed-key state and writes 8-byte boot reports.
type Keyboard struct {
	mu   sync.Mutex
	w    *os.File
	mods byte
	keys []byte // up to 6 non-modifier usages currently down
}

// OpenKeyboard opens the keyboard gadget device.
func OpenKeyboard(path string) (*Keyboard, error) {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return nil, err
	}
	return &Keyboard{w: f}, nil
}

func (k *Keyboard) Close() error { return k.w.Close() }

// Down presses the key named by a KeyboardEvent.code. Unknown codes are ignored.
func (k *Keyboard) Down(code string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if b, ok := modBit[code]; ok {
		k.mods |= b
		return k.send()
	}
	u, ok := usage[code]
	if !ok {
		return nil
	}
	for _, c := range k.keys {
		if c == u {
			return k.send() // already down
		}
	}
	if len(k.keys) < 6 {
		k.keys = append(k.keys, u)
	}
	return k.send()
}

// Up releases the key named by a KeyboardEvent.code.
func (k *Keyboard) Up(code string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if b, ok := modBit[code]; ok {
		k.mods &^= b
		return k.send()
	}
	u, ok := usage[code]
	if !ok {
		return nil
	}
	for i, c := range k.keys {
		if c == u {
			k.keys = append(k.keys[:i], k.keys[i+1:]...)
			break
		}
	}
	return k.send()
}

// Release lifts every key and modifier. Call it on disconnect so nothing is
// left held on the target.
func (k *Keyboard) Release() error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.mods = 0
	k.keys = k.keys[:0]
	return k.send()
}

func (k *Keyboard) send() error {
	var r [8]byte
	r[0] = k.mods
	for i := 0; i < len(k.keys) && i < 6; i++ {
		r[2+i] = k.keys[i]
	}
	_, err := k.w.Write(r[:])
	return err
}

// Mouse writes absolute and/or relative pointer reports.
type Mouse struct {
	mu  sync.Mutex
	abs *os.File
	rel *os.File
}

// OpenMouse opens the pointer gadget device(s). Either path may be "" to skip it.
func OpenMouse(absPath, relPath string) (*Mouse, error) {
	m := &Mouse{}
	if absPath != "" {
		f, err := os.OpenFile(absPath, os.O_WRONLY, 0)
		if err != nil {
			return nil, err
		}
		m.abs = f
	}
	if relPath != "" {
		f, err := os.OpenFile(relPath, os.O_WRONLY, 0)
		if err != nil {
			if m.abs != nil {
				m.abs.Close()
			}
			return nil, err
		}
		m.rel = f
	}
	return m, nil
}

func (m *Mouse) Close() error {
	if m.abs != nil {
		m.abs.Close()
	}
	if m.rel != nil {
		m.rel.Close()
	}
	return nil
}

// HasAbs reports whether an absolute pointer is available.
func (m *Mouse) HasAbs() bool { return m != nil && m.abs != nil }

// HasRel reports whether a relative mouse is available.
func (m *Mouse) HasRel() bool { return m != nil && m.rel != nil }

// Absolute moves the pointer to x,y given as fractions 0..1 of the screen,
// with a button bitmask (bit0 left, bit1 right, bit2 middle) and a wheel step.
func (m *Mouse) Absolute(x, y float64, buttons int, wheel int) error {
	if m.abs == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	ax := clamp16(x)
	ay := clamp16(y)
	r := []byte{byte(buttons), byte(ax & 0xff), byte(ax >> 8), byte(ay & 0xff), byte(ay >> 8), byte(int8(wheel))}
	_, err := m.abs.Write(r)
	return err
}

// Relative moves the pointer by dx,dy pixels (-127..127), with buttons and wheel.
func (m *Mouse) Relative(dx, dy, buttons, wheel int) error {
	if m.rel == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r := []byte{byte(buttons), byte(int8(clampI(dx))), byte(int8(clampI(dy))), byte(int8(wheel))}
	_, err := m.rel.Write(r)
	return err
}

func clamp16(f float64) int {
	v := int(f * 32767 + 0.5)
	if v < 0 {
		return 0
	}
	if v > 32767 {
		return 32767
	}
	return v
}

func clampI(v int) int {
	if v < -127 {
		return -127
	}
	if v > 127 {
		return 127
	}
	return v
}

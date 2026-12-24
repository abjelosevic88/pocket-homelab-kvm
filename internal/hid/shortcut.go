package hid

import (
	"context"
	"errors"
	"time"
)

// MacShortcut executes one complete shortcut at the USB endpoint. Keep modifiers
// held across key-up so their ordering doesn't depend on the browser or network.
func (k *Keyboard) MacShortcut(ctx context.Context, action string) (err error) {
	mods := modBit["MetaLeft"]
	var key byte
	switch action {
	case "paste":
		key = usage["KeyV"]
	case "copy":
		key = usage["KeyC"]
	case "recordControls":
		mods |= modBit["ShiftLeft"]
		key = usage["Digit5"]
	case "area", "screen", "saveArea":
		mods |= modBit["ShiftLeft"]
		if action != "saveArea" {
			mods |= modBit["ControlLeft"]
		}
		key = usage["Digit4"]
		if action == "screen" {
			key = usage["Digit3"]
		}
	default:
		return errors.New("unknown shortcut")
	}

	k.mu.Lock()
	defer k.mu.Unlock()
	k.mods, k.keys = 0, k.keys[:0]
	defer func() {
		k.mods, k.keys = 0, k.keys[:0]
		if releaseErr := k.send(); err == nil {
			err = releaseErr
		}
	}()
	if err = k.send(); err != nil || ctx.Err() != nil {
		return errors.Join(err, ctx.Err())
	}
	k.mods = mods
	if err = k.send(); err != nil {
		return err
	}
	time.Sleep(12 * time.Millisecond)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	k.keys = append(k.keys, key)
	if err = k.send(); err != nil {
		return err
	}
	time.Sleep(30 * time.Millisecond)
	k.keys = k.keys[:0]
	if err = k.send(); err != nil {
		return err
	}
	time.Sleep(12 * time.Millisecond)
	return nil
}

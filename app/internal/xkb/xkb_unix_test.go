// SPDX-License-Identifier: Unlicense OR MIT

//go:build (linux && !android) || freebsd || openbsd

package xkb

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gioui.org/io/event"
	"gioui.org/io/key"
)

// Keycodes of testdata/keymap.xkb (evdev codes plus 8, as X11 and Wayland
// deliver them).
const (
	kcEscape     = 9
	kcBackSpace  = 22
	kcTab        = 23
	kcReturn     = 36
	kcShift      = 50 // Shift_L
	kcLeft       = 113
	kcDelete     = 119
	kc6          = 15 // 6, dead_circumflex
	kcE          = 26
	kcO          = 32
	kcA          = 38
	kcD          = 40
	kcApostrophe = 48 // dead_acute, dead_diaeresis
	kcGrave      = 49 // dead_grave, dead_tilde
	kcSpace      = 65
	kcCompose    = 135 // Multi_key
)

// Modifier masks for UpdateMask: the core modifiers' bits.
const (
	none    = 0
	shift   = 1 << 0
	control = 1 << 2
)

// stroke is one key pressed and released, with mods held.
type stroke struct {
	keyCode uint32
	mods    uint32
}

// newTestContext returns a Context with the US international keymap and the
// compose sequences of testdata, so the test needs neither a display nor
// the system's keyboard and locale files.
func newTestContext(t *testing.T) *Context {
	t.Helper()
	compose, err := filepath.Abs(filepath.Join("testdata", "Compose"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XCOMPOSEFILE", compose)
	t.Setenv("LC_ALL", "C")
	x, err := New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(x.Destroy)
	keymap, err := os.ReadFile(filepath.Join("testdata", "keymap.xkb"))
	if err != nil {
		t.Fatal(err)
	}
	// LoadKeymap reads a NUL-terminated keymap from a file descriptor, as
	// the Wayland compositor sends it.
	path := filepath.Join(t.TempDir(), "keymap.xkb")
	if err := os.WriteFile(path, append(keymap, 0), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := x.LoadKeymap(0, int(f.Fd()), len(keymap)+1); err != nil {
		t.Fatal(err)
	}
	return x
}

// editText returns the text of the edit events among events.
func editText(events []event.Event) string {
	var text string
	for _, e := range events {
		if e, ok := e.(key.EditEvent); ok {
			text += e.Text
		}
	}
	return text
}

// dispatch sends one key event and returns the text it typed.
func dispatch(x *Context, keyCode uint32, state key.State) string {
	_, events := x.DispatchKey(keyCode, state)
	return editText(events)
}

func TestDeadKeys(t *testing.T) {
	tests := []struct {
		name    string
		strokes []stroke
		want    string
	}{
		{"plain key", []stroke{{kcD, none}}, "d"},
		{"acute and space", []stroke{{kcApostrophe, none}, {kcSpace, none}}, "'"},
		{"acute and e", []stroke{{kcApostrophe, none}, {kcE, none}}, "é"},
		{"acute twice", []stroke{{kcApostrophe, none}, {kcApostrophe, none}}, "´"},
		{"diaeresis and o", []stroke{{kcApostrophe, shift}, {kcO, none}}, "ö"},
		{"acute and d", []stroke{{kcApostrophe, none}, {kcD, none}}, "'d"},
		{"acute and D", []stroke{{kcApostrophe, none}, {kcD, shift}}, "'D"},
		{"diaeresis and d", []stroke{{kcApostrophe, shift}, {kcD, none}}, `"d`},
		{"grave and d", []stroke{{kcGrave, none}, {kcD, none}}, "`d"},
		{"tilde and d", []stroke{{kcGrave, shift}, {kcD, none}}, "~d"},
		{"circumflex and d", []stroke{{kc6, shift}, {kcD, none}}, "^d"},
		{"grave, then acute and e", []stroke{{kcGrave, none}, {kcApostrophe, none}, {kcE, none}}, "`é"},
		{"acute and BackSpace", []stroke{{kcApostrophe, none}, {kcBackSpace, none}}, ""},
		{"acute and a shortcut", []stroke{{kcApostrophe, none}, {kcD, control}}, ""},
		{"acute, a shortcut and e", []stroke{{kcApostrophe, none}, {kcD, control}, {kcE, none}}, "e"},
		{"acute, BackSpace and e", []stroke{{kcApostrophe, none}, {kcBackSpace, none}, {kcE, none}}, "e"},
		{"compose sequence", []stroke{{kcCompose, none}, {kcA, none}, {kcE, none}}, "æ"},
		{"compose sequence cancelled", []stroke{{kcCompose, none}, {kcA, none}, {kcD, none}}, "ad"},
		{"acute and d, then acute and e", []stroke{{kcApostrophe, none}, {kcD, none}, {kcApostrophe, none}, {kcE, none}}, "'dé"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			x := newTestContext(t)
			var got string
			for _, s := range tt.strokes {
				x.UpdateMask(s.mods, 0, 0, 0, 0, 0)
				got += dispatch(x, s.keyCode, key.Press)
				got += dispatch(x, s.keyCode, key.Release)
			}
			if got != tt.want {
				t.Errorf("typed %q, want %q", got, tt.want)
			}
		})
	}
}

// TestDeadKeyRolled presses the next key before the dead key is released.
func TestDeadKeyRolled(t *testing.T) {
	x := newTestContext(t)
	got := dispatch(x, kcApostrophe, key.Press)
	got += dispatch(x, kcE, key.Press)
	got += dispatch(x, kcApostrophe, key.Release)
	got += dispatch(x, kcE, key.Release)
	if want := "é"; got != want {
		t.Errorf("typed %q, want %q", got, want)
	}
}

// TestDeadKeyEvents checks the events of the key that breaks off a dead
// key's sequence, in order: a key without text types the dead key ahead
// of its own event (a quote before the new line), unless it undoes or
// abandons typing.
func TestDeadKeyEvents(t *testing.T) {
	apostrophe := key.EditEvent{Text: "'"}
	press := func(name key.Name, mods key.Modifiers) key.Event {
		return key.Event{Name: name, Modifiers: mods, State: key.Press}
	}
	tests := []struct {
		name string
		next stroke
		want []event.Event
	}{
		{"d", stroke{kcD, none}, []event.Event{press("D", 0), key.EditEvent{Text: "'d"}}},
		{"Return", stroke{kcReturn, none}, []event.Event{apostrophe, press(key.NameReturn, 0)}},
		{"Tab", stroke{kcTab, none}, []event.Event{apostrophe, press(key.NameTab, 0)}},
		{"Left", stroke{kcLeft, none}, []event.Event{apostrophe, press(key.NameLeftArrow, 0)}},
		{"BackSpace", stroke{kcBackSpace, none}, []event.Event{press(key.NameDeleteBackward, 0)}},
		{"Delete", stroke{kcDelete, none}, []event.Event{press(key.NameDeleteForward, 0)}},
		{"Escape", stroke{kcEscape, none}, []event.Event{press(key.NameEscape, 0)}},
		{"a shortcut", stroke{kcD, control}, []event.Event{press("D", key.ModCtrl)}},
		{"a shortcut without text", stroke{kcReturn, control}, []event.Event{press(key.NameReturn, key.ModCtrl)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			x := newTestContext(t)
			dispatch(x, kcApostrophe, key.Press)
			dispatch(x, kcApostrophe, key.Release)
			x.UpdateMask(tt.next.mods, 0, 0, 0, 0, 0)
			_, got := x.DispatchKey(tt.next.keyCode, key.Press)
			if !slices.Equal(got, tt.want) {
				t.Errorf("events %v, want %v", got, tt.want)
			}
		})
	}
}

// TestDeadKeyRealShift presses and releases Shift as keys, as a user
// does, with the modifier state following each Shift event as X11's
// state notifications make it, rather than setting the mask only.
func TestDeadKeyRealShift(t *testing.T) {
	type keyEvent struct {
		keyCode uint32
		state   key.State
	}
	down := func(kc uint32) keyEvent { return keyEvent{kc, key.Press} }
	up := func(kc uint32) keyEvent { return keyEvent{kc, key.Release} }
	tests := []struct {
		name   string
		events []keyEvent
		want   string
	}{
		{"diaeresis, then d", []keyEvent{down(kcShift), down(kcApostrophe), up(kcApostrophe), up(kcShift), down(kcD), up(kcD)}, `"d`},
		{"diaeresis, then o", []keyEvent{down(kcShift), down(kcApostrophe), up(kcApostrophe), up(kcShift), down(kcO), up(kcO)}, "ö"},
		{"acute, then D", []keyEvent{down(kcApostrophe), up(kcApostrophe), down(kcShift), down(kcD), up(kcD), up(kcShift)}, "'D"},
		{"diaeresis, then Return", []keyEvent{down(kcShift), down(kcApostrophe), up(kcApostrophe), up(kcShift), down(kcReturn), up(kcReturn)}, `"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			x := newTestContext(t)
			var got string
			for _, e := range tt.events {
				got += dispatch(x, e.keyCode, e.state)
				if e.keyCode == kcShift {
					var mods uint32
					if e.state == key.Press {
						mods = shift
					}
					x.UpdateMask(mods, 0, 0, 0, 0, 0)
				}
			}
			if got != tt.want {
				t.Errorf("typed %q, want %q", got, tt.want)
			}
		})
	}
}

func TestPrintable(t *testing.T) {
	tests := []struct{ in, want string }{
		{"", ""},
		{"a", "a"},
		{"\b", ""},
		{"é\bd\x7f", "éd"},
		{"\b\ba", "a"},
	}
	for _, tt := range tests {
		if got := string(printable([]byte(tt.in))); got != tt.want {
			t.Errorf("printable(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

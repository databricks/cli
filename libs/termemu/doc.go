// Package termemu models a terminal screen fed with the bytes a program writes
// to it, and exposes the screen as plain values that tests can compare.
//
// Layering: nothing outside this package imports github.com/charmbracelet/x/vt
// or github.com/charmbracelet/ultraviolet. Their types are converted to the
// Cell, Style and Color types here, so replacing the emulator touches only this
// package.
//
// Subscribe contract: callbacks run after the screen's lock is released, so
// they may call Snapshot and Generation. Notifications are coalesced: at most
// one is pending at a time, so a burst of writes yields one or a few calls, not
// one per write. Callbacks take no arguments and read the state themselves;
// comparing Snapshot.Generation with the generation they last handled tells
// them whether anything changed.
//
// Rendering: Snapshot.Text gives the text golden, one row per screen line.
//
// The design principles of the terminal tests built on this package are in the
// ptytest README of the acceptance harness.
package termemu

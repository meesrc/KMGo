// Package clip abstracts the system clipboard: text and copied files.
package clip

import "github.com/atotto/clipboard"

type Clipboard interface {
	Read() (string, error)
	Write(text string) error
	// ReadFiles returns the absolute paths of the files/directories on the
	// clipboard; empty when the clipboard holds something else.
	ReadFiles() ([]string, error)
	// WriteFiles puts files on the clipboard as if copied in a file manager.
	WriteFiles(paths []string) error
}

type system struct{}

// System returns the OS clipboard (Win32 on Windows, pbcopy/osascript on
// macOS, xclip/xsel/wl-clipboard on Linux).
func System() Clipboard { return system{} }

type none struct{}

// None returns a clipboard that is always empty and ignores writes, for
// running where there is nothing to share (the login screen).
func None() Clipboard { return none{} }

func (none) Read() (string, error)        { return "", nil }
func (none) Write(string) error           { return nil }
func (none) ReadFiles() ([]string, error) { return nil, nil }
func (none) WriteFiles([]string) error    { return nil }

func (system) Read() (string, error)   { return clipboard.ReadAll() }
func (system) Write(text string) error { return clipboard.WriteAll(text) }

func (system) ReadFiles() ([]string, error)    { return readFiles() }
func (system) WriteFiles(paths []string) error { return writeFiles(paths) }

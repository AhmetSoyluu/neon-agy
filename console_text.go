package main

import (
	"unicode/utf8"

	"golang.org/x/sys/windows"
)

// Windows code pages of a program that does not write UTF-8 into a pipe.
// Python takes the first one, .NET and the command interpreter the second.
const (
	ansiPage = uint32(0)
	oemPage  = uint32(1)
)

// consoleText reads one line of a local program. Forcing UTF-8 on the program
// with a variable would also change what its own child processes see. cut is
// true for a line that was longer than the limit.
func consoleText(line []byte, page uint32, cut bool) string {
	if len(line) == 0 || utf8.Valid(line) {
		return string(line)
	}
	// The limit counts bytes. Half a letter at the end does not make the rest
	// another code page. In a complete line that byte is a letter of its own.
	for i := 1; cut && i < utf8.UTFMax && i <= len(line); i++ {
		if tail := line[len(line)-i:]; utf8.RuneStart(tail[0]) {
			if whole := line[:len(line)-i]; !utf8.FullRune(tail) && utf8.Valid(whole) {
				return string(whole)
			}
			break
		}
	}
	n, err := windows.MultiByteToWideChar(page, 0, &line[0], int32(len(line)), nil, 0)
	if err != nil || n <= 0 {
		return string(line)
	}
	wide := make([]uint16, n)
	if n, err = windows.MultiByteToWideChar(page, 0, &line[0], int32(len(line)), &wide[0], n); err != nil {
		return string(line)
	}
	return windows.UTF16ToString(wide[:n])
}

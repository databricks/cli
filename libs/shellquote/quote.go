// Package shellquote quotes arguments for shells.
//
// BashArg quotes for a POSIX shell that runs the result, such as a script or a
// remote command passed to ssh: a single-quoted argument keeps every byte but
// NUL literal there. WindowsArg quotes for cmd.exe and PowerShell, whether they
// run the result or a user pastes it, and refuses values with control
// characters. Arg quotes a command printed for a user to paste, with BashArg
// or WindowsArg, and refuses values with control characters on every platform.
package shellquote

import (
	"strings"
	"unicode"
)

// BashArg quotes a string for safe use as a bash command argument.
// It returns the argument unquoted if it contains only safe characters,
// otherwise it wraps it in single quotes and escapes any single quotes within.
// Inside single quotes a POSIX shell keeps every byte but NUL literal, so a
// script that runs the result gets one argument with the original value (no
// argument can hold a NUL byte). Pasted at an interactive prompt, a line feed
// stays in the argument, but the terminal and the line editor act on other
// control characters first: a carriage return becomes a line feed, a tab
// completes and ^C cancels the line. Arg refuses such values.
func BashArg(s string) string {
	if s == "" {
		return "''"
	}

	// Check if string needs quoting
	needsQuoting := false
	for _, c := range s {
		if !isSafeChar(c) {
			needsQuoting = true
			break
		}
	}

	if !needsQuoting {
		return s
	}

	// Use single quotes and escape any single quotes in the string
	// by ending the quote, adding an escaped quote, and starting a new quote
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// isSafeChar returns true if the character is safe to use unquoted in bash.
func isSafeChar(c rune) bool {
	return (c >= 'a' && c <= 'z') ||
		(c >= 'A' && c <= 'Z') ||
		(c >= '0' && c <= '9') ||
		c == '-' || c == '_' || c == '/' || c == '.' || c == ':'
}

// WindowsArg quotes a string for use as a command argument that cmd.exe and
// PowerShell pass to the program as one argument, without expanding anything
// in it. It returns the argument unquoted unless it contains whitespace (any
// Unicode space: PowerShell splits arguments at a no-break space too), a
// cmd.exe command separator, or a character PowerShell treats specially outside
// quotes (a single quote starts a string, braces a script block, @ and #
// splatting and comments); backslashes are path separators there, not escapes.
// Quoted arguments get their trailing backslashes doubled, so the closing
// quote is not escaped when the program parses its command line from cmd.exe.
// PowerShell 7.3 and later quote arguments themselves and treat a backslash as
// a literal, so there a doubled trailing backslash reaches the program as two
// backslashes; for a path that is harmless.
//
// Parsing rules encoded here:
//   - Program command lines: https://learn.microsoft.com/en-us/cpp/c-language/parsing-c-command-line-arguments
//   - cmd.exe: https://learn.microsoft.com/en-us/windows-server/administration/windows-commands/cmd
//   - PowerShell quoting: https://learn.microsoft.com/en-us/powershell/module/microsoft.powershell.core/about/about_quoting_rules
//   - PowerShell native argument passing: https://learn.microsoft.com/en-us/powershell/module/microsoft.powershell.core/about/about_parsing
//
// The second result is false when no quoting keeps s literal in both shells:
// inside double quotes PowerShell still expands $ and ` (a $(...) runs a
// command), cmd.exe still expands %VAR% and, with delayed expansion, !VAR!, a
// double quote ends the string, and a control character such as a line break
// ends the command when pasted. Callers must not print such a string as part
// of a command.
func WindowsArg(s string) (string, bool) {
	if strings.ContainsAny(s, "$`%!\"“”„") || strings.ContainsFunc(s, unicode.IsControl) {
		return "", false
	}
	if s == "" {
		return `""`, true
	}
	if !strings.ContainsAny(s, "&^()<>|,;='{}@#‘’‚‛") && !strings.ContainsFunc(s, unicode.IsSpace) {
		return s, true
	}
	trailing := len(s) - len(strings.TrimRight(s, `\`))
	return `"` + s + strings.Repeat(`\`, trailing) + `"`, true
}

// Arg quotes a flag value for the shell a user on goos pastes a printed command
// into, only when it needs it, so the common case stays readable: cmd.exe or
// PowerShell on Windows, a POSIX shell elsewhere. It reports false for a value no
// quoting keeps literal there, and for any value with a control character, which
// the terminal or the shell acts on when the command is printed or pasted: a line
// break ends the command in cmd.exe and PowerShell, and a POSIX prompt turns a
// carriage return into a line feed and cancels the line at ^C.
func Arg(goos, value string) (string, bool) {
	if goos == "windows" {
		return WindowsArg(value)
	}
	if strings.ContainsFunc(value, unicode.IsControl) {
		return "", false
	}
	return BashArg(value), true
}

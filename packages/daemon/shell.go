package daemon

import (
	"fmt"
	"strings"
)

const maxShellNesting = 8

// shellAnalysis describes a shell command after conservative hardening:
// Segments are every simple command that will execute (including commands
// nested in substitutions or shell wrappers); flags force at least Ask.
type shellAnalysis struct {
	Segments       []string
	EnvHijack      bool
	HasRedirection bool
	Opaque         bool
}

type shellScan struct {
	segments  []string
	nested    []string
	env       bool
	redirect  bool
	opaque    bool
	badSyntax bool
}

func analyzeShellCommand(raw string, depth int) (shellAnalysis, error) {
	if depth > maxShellNesting {
		return shellAnalysis{}, fmt.Errorf("%w: shell command nesting is too deep", ErrInvalidInput)
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return shellAnalysis{}, fmt.Errorf("%w: empty command", ErrInvalidInput)
	}
	scan := &shellScan{}
	scanTopLevel(trimmed, scan)
	if scan.badSyntax {
		return shellAnalysis{}, fmt.Errorf("%w: unterminated quote, escape, substitution, or backtick", ErrInvalidInput)
	}

	out := shellAnalysis{EnvHijack: scan.env, HasRedirection: scan.redirect, Opaque: scan.opaque}
	if strings.Contains(raw, "$IFS") || strings.Contains(raw, "${IFS}") {
		out.EnvHijack = true
	}
	seen := map[string]bool{}
	add := func(seg string) {
		seg = normalizeCommandForMatch(seg)
		if seg != "" && !seen[seg] {
			seen[seg] = true
			out.Segments = append(out.Segments, seg)
		}
	}
	for _, seg := range scan.segments {
		// Redirection/environment flags from scanner already recorded.
		add(seg)
		scanSegmentTokens(seg, scan)
		if scan.badSyntax {
			return shellAnalysis{}, fmt.Errorf("%w: unterminated quote, escape, substitution, or backtick", ErrInvalidInput)
		}
	}
	out.EnvHijack = out.EnvHijack || scan.env
	out.HasRedirection = out.HasRedirection || scan.redirect
	out.Opaque = out.Opaque || scan.opaque
	for _, inner := range scan.nested {
		sub, err := analyzeShellCommand(inner, depth+1)
		if err != nil {
			return shellAnalysis{}, err
		}
		out.EnvHijack = out.EnvHijack || sub.EnvHijack
		out.HasRedirection = out.HasRedirection || sub.HasRedirection
		out.Opaque = out.Opaque || sub.Opaque
		for _, s := range sub.Segments {
			add(s)
		}
	}
	if len(scan.segments) == 0 && len(scan.nested) == 0 {
		return shellAnalysis{}, fmt.Errorf("%w: empty command", ErrInvalidInput)
	}
	if len(out.Segments) == 0 {
		return shellAnalysis{}, fmt.Errorf("%w: empty command", ErrInvalidInput)
	}
	return out, nil
}

// scanTopLevel splits a shell expression on top-level command separators
// (; && || | & newline) while honoring quotes, escapes, substitutions and
// backticks. Substitution bodies are recorded for recursive analysis.
func scanTopLevel(input string, scan *shellScan) {
	var cur strings.Builder
	flush := func() {
		if s := strings.TrimSpace(cur.String()); s != "" {
			scan.segments = append(scan.segments, s)
		}
		cur.Reset()
	}
	inSingle, inDouble := false, false
	for i := 0; i < len(input); i++ {
		c := input[i]
		if inSingle {
			cur.WriteByte(c)
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			if c == '\\' && i+1 < len(input) {
				cur.WriteByte(c)
				i++
				cur.WriteByte(input[i])
				continue
			}
			if c == '"' {
				inDouble = false
				cur.WriteByte(c)
				continue
			}
			if c == '$' && i+1 < len(input) && input[i+1] == '(' {
				end, inner, ok := findSubstitution(input, i+2)
				if !ok {
					scan.badSyntax = true
					cur.WriteByte(c)
					continue
				}
				cur.WriteString(input[i : end+1])
				if strings.TrimSpace(inner) != "" {
					scan.nested = append(scan.nested, inner)
				}
				i = end
				continue
			}
			if c == '`' {
				end, inner, ok := findBacktick(input, i+1)
				if !ok {
					scan.badSyntax = true
					cur.WriteByte(c)
					continue
				}
				cur.WriteString(input[i : end+1])
				if strings.TrimSpace(inner) != "" {
					scan.nested = append(scan.nested, inner)
				}
				i = end
				continue
			}
			cur.WriteByte(c)
			continue
		}
		// Normal mode.
		if c == '\\' && i+1 < len(input) {
			cur.WriteByte(c)
			i++
			cur.WriteByte(input[i])
			continue
		}
		switch c {
		case '\'':
			inSingle = true
			cur.WriteByte(c)
		case '"':
			inDouble = true
			cur.WriteByte(c)
		case '`':
			end, inner, ok := findBacktick(input, i+1)
			if !ok {
				scan.badSyntax = true
				cur.WriteByte(c)
				continue
			}
			cur.WriteString(input[i : end+1])
			if strings.TrimSpace(inner) != "" {
				scan.nested = append(scan.nested, inner)
			}
			i = end
		case '$':
			if i+1 < len(input) && input[i+1] == '(' {
				end, inner, ok := findSubstitution(input, i+2)
				if !ok {
					scan.badSyntax = true
					cur.WriteByte(c)
					continue
				}
				cur.WriteString(input[i : end+1])
				if strings.TrimSpace(inner) != "" {
					scan.nested = append(scan.nested, inner)
				}
				i = end
				continue
			}
			if i+1 < len(input) && (input[i+1] == '<' || input[i+1] == '>') && i+2 < len(input) && input[i+2] == '(' {
				scan.redirect = true
				cur.WriteByte(c)
				continue
			}
			cur.WriteByte(c)
		case '<':
			if i+1 < len(input) && input[i+1] == '(' {
				scan.redirect = true
			}
			if i+1 < len(input) && input[i+1] == '<' {
				// heredoc marker
				scan.redirect = true
				cur.WriteByte(c)
				i++
				cur.WriteByte('<')
				continue
			}
			if i+1 >= len(input) || input[i+1] != '&' {
				// Input redirection (skip fd dup like <&0? treat redirection anyway except <&)
				if !(i+1 < len(input) && input[i+1] == '&') {
					scan.redirect = true
				}
			}
			cur.WriteByte(c)
		case '>':
			if i+1 < len(input) && input[i+1] == '(' {
				scan.redirect = true
			}
			if i+1 >= len(input) || input[i+1] != '&' {
				scan.redirect = true
			}
			cur.WriteByte(c)
		case ';', '\n':
			flush()
		case '&':
			if i+1 < len(input) && input[i+1] == '&' {
				i++
				flush()
				continue
			}
			// A lone & after a redirection operator (>&, <&) is part of the redirection.
			if i > 0 && (input[i-1] == '>' || input[i-1] == '<') {
				cur.WriteByte(c)
				continue
			}
			if i+1 < len(input) && input[i+1] == '>' {
				// &> file redirects both streams
				scan.redirect = true
				cur.WriteByte(c)
				continue
			}
			flush()
		case '|':
			if i+1 < len(input) && input[i+1] == '|' {
				i++
			}
			flush()
		default:
			cur.WriteByte(c)
		}
	}
	if inSingle || inDouble {
		scan.badSyntax = true
		return
	}
	flush()
}

// scanSegmentTokens checks one segment's words for env-hijack assignments,
// shell wrappers with inline scripts, and eval arguments.
func scanSegmentTokens(segment string, scan *shellScan) {
	tokens, err := shellTokens(segment)
	if err != nil {
		scan.badSyntax = true
		return
	}
	for _, tok := range tokens {
		if name, _, ok := splitEnvAssignment(tok); ok && sensitiveEnvVar(name) {
			scan.env = true
		}
	}
	firstCmd := -1
	for i, tok := range tokens {
		if _, _, ok := splitEnvAssignment(tok); ok {
			continue
		}
		firstCmd = i
		break
	}
	if firstCmd < 0 {
		return
	}
	cmd := strings.ToLower(filepathBase(tokens[firstCmd]))
	args := tokens[firstCmd+1:]
	switch cmd {
	case "bash", "sh", "zsh", "dash", "ksh":
		if script, ok := flagScriptArg(args, func(f string) bool {
			if len(f) < 2 || f[0] != '-' || f[1] == '-' {
				return false
			}
			// combined short flags containing c: -c, -lc, -ic, ...
			return strings.ContainsRune(f[1:], 'c')
		}); ok {
			scan.nested = append(scan.nested, script)
		}
	case "pwsh", "powershell":
		for _, a := range args {
			lf := strings.ToLower(a)
			if lf == "-e" || lf == "-ec" || lf == "-enc" || lf == "-encodedcommand" || lf == "/e" || lf == "/ec" || lf == "/enc" || lf == "/encodedcommand" {
				scan.opaque = true
			}
		}
		if script, ok := flagScriptArg(args, func(f string) bool {
			lf := strings.ToLower(f)
			return lf == "-c" || lf == "-command"
		}); ok {
			scan.nested = append(scan.nested, script)
		}
	case "cmd", "cmd.exe":
		if script, ok := flagScriptArg(args, func(f string) bool {
			lf := strings.ToLower(f)
			return lf == "/c" || lf == "/k"
		}); ok {
			scan.nested = append(scan.nested, script)
		}
	case "eval":
		if len(args) > 0 {
			scan.nested = append(scan.nested, strings.Join(args, " "))
		}
	}
}

func flagScriptArg(args []string, isFlag func(string) bool) (string, bool) {
	for i, a := range args {
		if a == "--" {
			return "", false
		}
		if isFlag(a) {
			if i+1 < len(args) {
				return args[i+1], true
			}
			return "", false
		}
	}
	return "", false
}

func filepathBase(p string) string {
	// Works with both Unix and Windows separators regardless of host OS.
	p = strings.ReplaceAll(p, "\\", "/")
	if idx := strings.LastIndex(p, "/"); idx >= 0 {
		return p[idx+1:]
	}
	return p
}

func findSubstitution(input string, start int) (end int, inner string, ok bool) {
	depth := 1
	inSingle, inDouble := false, false
	for i := start; i < len(input); i++ {
		c := input[i]
		if inSingle {
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			if c == '\\' && i+1 < len(input) {
				i++
				continue
			}
			if c == '"' {
				inDouble = false
			}
			continue
		}
		switch c {
		case '\\':
			if i+1 < len(input) {
				i++
			}
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i, input[start:i], true
			}
		}
	}
	return 0, "", false
}

func findBacktick(input string, start int) (end int, inner string, ok bool) {
	for i := start; i < len(input); i++ {
		if input[i] == '\\' && i+1 < len(input) {
			i++
			continue
		}
		if input[i] == '`' {
			return i, input[start:i], true
		}
	}
	return 0, "", false
}

// shellTokens splits a segment into words with quote removal and backslash
// unescaping, rejecting unterminated quotes/escapes.
func shellTokens(s string) ([]string, error) {
	var tokens []string
	var cur strings.Builder
	inToken := false
	inSingle, inDouble := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inSingle {
			if c == '\'' {
				inSingle = false
			} else {
				cur.WriteByte(c)
			}
			continue
		}
		if inDouble {
			if c == '\\' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\' || s[i+1] == '$' || s[i+1] == '`') {
				i++
				cur.WriteByte(s[i])
				continue
			}
			if c == '"' {
				inDouble = false
				continue
			}
			cur.WriteByte(c)
			continue
		}
		switch c {
		case '\\':
			if i+1 >= len(s) {
				return nil, fmt.Errorf("unterminated escape")
			}
			i++
			cur.WriteByte(s[i])
			inToken = true
		case '\'':
			inSingle = true
			inToken = true
		case '"':
			inDouble = true
			inToken = true
		case ' ', '\t', '\r', '\n':
			if inToken {
				tokens = append(tokens, cur.String())
				cur.Reset()
				inToken = false
			}
		default:
			cur.WriteByte(c)
			inToken = true
		}
	}
	if inSingle || inDouble {
		return nil, fmt.Errorf("unterminated quote")
	}
	if inToken {
		tokens = append(tokens, cur.String())
	}
	return tokens, nil
}

func splitEnvAssignment(tok string) (name, value string, ok bool) {
	idx := strings.IndexByte(tok, '=')
	if idx <= 0 {
		return "", "", false
	}
	name = tok[:idx]
	for i := 0; i < len(name); i++ {
		c := name[i]
		if i == 0 {
			if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
				return "", "", false
			}
		} else if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return "", "", false
		}
	}
	return name, tok[idx+1:], true
}

func sensitiveEnvVar(name string) bool {
	up := strings.ToUpper(name)
	switch up {
	case "LD_PRELOAD", "LD_LIBRARY_PATH", "PATH", "BASH_ENV", "ENV", "IFS", "CDPATH", "SHELLOPTS":
		return true
	}
	return strings.HasPrefix(up, "DYLD_") || strings.HasPrefix(up, "LD_")
}

func normalizeCommandForMatch(s string) string {
	fields := strings.Fields(s)
	return strings.Join(fields, " ")
}

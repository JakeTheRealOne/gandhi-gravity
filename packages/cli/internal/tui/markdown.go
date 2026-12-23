package tui

import (
	"strings"

	"github.com/mattn/go-runewidth"
)

// renderMarkdown renders assistant Markdown as safe plain-text lines:
// headings/bullets/quotes are simplified, fenced code is wrapped and indented,
// HTML tags are stripped, and links become "label (url)" only for http(s),
// mailto, or relative URLs. All output is sanitized against terminal escapes.
func renderMarkdown(text string, width int) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "")
	rawLines := strings.Split(text, "\n")
	var out []string
	inCode := false
	for _, raw := range rawLines {
		line := sanitizeTerminal(raw)
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "```") {
			inCode = !inCode
			if inCode {
				out = append(out, "  ┌─ code")
			} else {
				out = append(out, "  └─")
			}
			continue
		}
		if inCode {
			for _, w := range wrapText(line, width-6) {
				out = append(out, "  │ "+w)
			}
			if trim == "" {
				if len(out) > 0 && out[len(out)-1] != "  │" {
					out = append(out, "  │")
				}
			}
			continue
		}
		if trim == "" {
			out = append(out, "")
			continue
		}
		// Strip HTML tags like <script> or <b>, keeping angle brackets in code-like text simple.
		line = stripHTMLTags(line)
		if strings.HasPrefix(trim, "#") {
			heading := strings.TrimLeft(trim, "#")
			heading = strings.TrimSpace(heading)
			heading = strings.ToUpper(heading)
			line = heading
		} else if strings.HasPrefix(trim, "- ") || strings.HasPrefix(trim, "* ") {
			line = strings.Replace(strings.TrimLeft(line, " "), trim[:2], "• ", 1)
		} else if strings.HasPrefix(trim, "> ") {
			line = "│ " + strings.TrimSpace(trim[2:])
		}
		line = renderInlineLinks(line)
		line = strings.ReplaceAll(line, "`", "")
		for _, w := range wrapText(line, width) {
			out = append(out, strings.TrimRight(w, " "))
		}
	}
	return out
}

func stripHTMLTags(s string) string {
	var b strings.Builder
	in := false
	for _, r := range s {
		if r == '<' {
			in = true
			continue
		}
		if r == '>' && in {
			in = false
			continue
		}
		if !in {
			b.WriteRune(r)
		}
	}
	// If an unmatched '<' was opened, keep original text minus brackets? Safer drop since untrusted.
	return b.String()
}

func safeLinkTarget(url string) bool {
	u := strings.ToLower(strings.TrimSpace(url))
	if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "mailto:") {
		return true
	}
	if strings.HasPrefix(u, "javascript:") || strings.HasPrefix(u, "data:") || strings.HasPrefix(u, "vbscript:") {
		return false
	}
	return !strings.Contains(u, ":")
}

func renderInlineLinks(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '[' {
			b.WriteByte(s[i])
			continue
		}
		closeLabel := strings.IndexByte(s[i+1:], ']')
		if closeLabel < 0 {
			b.WriteByte(s[i])
			continue
		}
		labelEnd := i + 1 + closeLabel
		if labelEnd+1 >= len(s) || s[labelEnd+1] != '(' {
			b.WriteByte(s[i])
			continue
		}
		urlEnd := strings.IndexByte(s[labelEnd+2:], ')')
		if urlEnd < 0 {
			b.WriteByte(s[i])
			continue
		}
		label := s[i+1 : labelEnd]
		url := strings.TrimSpace(s[labelEnd+2 : labelEnd+2+urlEnd])
		b.WriteString(label)
		if url != "" {
			if safeLinkTarget(url) {
				b.WriteString(" (" + sanitizeTerminal(url) + ")")
			} else {
				b.WriteString(" [blocked link]")
			}
		}
		i = labelEnd + 2 + urlEnd
	}
	return b.String()
}

func wrapText(s string, width int) []string {
	if width <= 4 {
		width = 40
	}
	if s == "" {
		return []string{""}
	}
	var out []string
	var cur strings.Builder
	curW := 0
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
			curW = 0
		}
	}
	words := strings.Fields(s)
	if len(words) == 0 {
		return []string{""}
	}
	for _, w := range words {
		wW := runewidth.StringWidth(w)
		if curW > 0 && curW+1+wW > width {
			flush()
		}
		if curW > 0 {
			cur.WriteByte(' ')
			curW++
		}
		if wW > width {
			for _, r := range w {
				rw := runewidth.RuneWidth(r)
				if curW+rw > width {
					flush()
				}
				cur.WriteRune(r)
				curW += rw
			}
			continue
		}
		cur.WriteString(w)
		curW += wW
	}
	flush()
	if len(out) == 0 {
		out = append(out, "")
	}
	return out
}

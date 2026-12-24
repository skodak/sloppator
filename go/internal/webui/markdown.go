package webui

// A small Markdown renderer for what the chat model answers: the common subset, every
// character escaped first, nothing fetched (links are shown as text with their
// address, as Sloppator talks to nothing but mlx-serve). No library: few needs.

import (
	"html"
	"html/template"
	"regexp"
	"strings"
)

var (
	mdHeading  = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*\s*$`)
	mdBullet   = regexp.MustCompile(`^(\s*)[-*+]\s+(.*)$`)
	mdNumber   = regexp.MustCompile(`^(\s*)(\d{1,9})[.)]\s+(.*)$`)
	mdRule     = regexp.MustCompile(`^\s*([-*_])(\s*[-*_]){2,}\s*$`)
	mdTableSep = regexp.MustCompile(`^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$`)
	mdBold     = regexp.MustCompile(`\*\*(\S(?:.*?\S)?)\*\*|__(\S(?:.*?\S)?)__`)
	mdStars    = regexp.MustCompile(`\*\*([^\s*](?:[^*]*[^\s*])?)\*\*`)
	mdItalic   = regexp.MustCompile(`(^|[^\w*])\*(\S(?:[^*]*?\S)?)\*($|[^\w*])|(^|[^\w])_(\S(?:[^_]*?\S)?)_($|[^\w])`)
	mdLink     = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)\)`)
)

// copyIcon is ico-copy of icons.html, which code blocks need too.
const copyIcon template.HTML = `<svg class="ico" viewBox="0 0 24 24" aria-hidden="true"><g class="pages"><rect x="8.5" y="8.5" width="12" height="12.5" rx="2"/><path d="M5 15.5A1.8 1.8 0 0 1 3.5 13.7V5.3A2.3 2.3 0 0 1 5.8 3h7.9a1.8 1.8 0 0 1 1.8 1.5"/></g><path class="tick" d="M5 12.8l4.6 4.7L19 7"/></svg>`

// markdown renders text as HTML.
func markdown(text string) template.HTML {
	var b strings.Builder
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var para []string
	flush := func() {
		if len(para) > 0 {
			b.WriteString("<p>")
			for i, l := range para {
				if i > 0 {
					b.WriteString("<br>")
				}
				b.WriteString(mdInline(strings.TrimSpace(l)))
			}
			b.WriteString("</p>\n")
			para = nil
		}
	}
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~"):
			flush()
			i = mdCode(&b, lines, i)
		case trimmed == "":
			flush()
		case mdHeading.MatchString(trimmed):
			flush()
			m := mdHeading.FindStringSubmatch(trimmed)
			tag := [...]string{"h3", "h4", "h5", "h5", "h5", "h5"}[len(m[1])-1]
			b.WriteString("<" + tag + ">" + mdInline(m[2]) + "</" + tag + ">\n")
		case mdRule.MatchString(line):
			flush()
			b.WriteString("<hr>\n")
		case mdBullet.MatchString(line) || mdNumber.MatchString(line):
			flush()
			i = mdList(&b, lines, i, mdInline, true) - 1
		case strings.HasPrefix(trimmed, ">"):
			flush()
			var quote []string
			for ; i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), ">"); i++ {
				quote = append(quote, strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(lines[i]), ">"), " "))
			}
			i--
			b.WriteString("<blockquote>" + string(markdown(strings.Join(quote, "\n"))) + "</blockquote>\n")
		case strings.Contains(trimmed, "|") && i+1 < len(lines) && mdTableSep.MatchString(lines[i+1]):
			flush()
			i = mdTable(&b, lines, i) - 1
		default:
			para = append(para, line)
		}
	}
	flush()
	return template.HTML(b.String())
}

// mdCodeEnd ends each code block and stands nowhere else, as all text is escaped.
const mdCodeEnd = "</button></div></div>\n"

// markdownBlocks is markdown cut after each code block, so that something can stand there.
func markdownBlocks(text string) []template.HTML {
	var out []template.HTML
	for _, p := range strings.SplitAfter(string(markdown(text)), mdCodeEnd) {
		out = append(out, template.HTML(p))
	}
	return out
}

// mdCode writes the code block whose fence is lines[i] and returns the line of its end. Its
// text is exact, but for the indent of the fence (in a list). Any block can be a prompt the
// model wrote, whatever its label says, so each has the buttons for that (chats.js); the labels
// "image" and "video" say what it is for.
func mdCode(b *strings.Builder, lines []string, i int) int {
	line := strings.TrimLeft(lines[i], " \t")
	fence, indent := line[:3], len(lines[i])-len(line)
	media := ""
	if label := strings.ToLower(strings.TrimSpace(strings.TrimLeft(line, fence[:1]))); label == "image" || label == "video" {
		media = ` data-media="` + label + `"`
	}
	var code []string
	for i++; i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), fence); i++ {
		l := lines[i]
		for n := 0; n < indent && l != "" && (l[0] == ' ' || l[0] == '\t'); n++ {
			l = l[1:]
		}
		code = append(code, l)
	}
	b.WriteString(`<div class="mdcode"><pre><code>` + html.EscapeString(strings.Join(code, "\n")) + `</code></pre><div class="mdacts">` +
		`<button type="button" data-newfrom` + media + ` aria-expanded="false">New prompt from this</button>` +
		`<button type="button" class="ccopy" data-copytext title="Copy this text" aria-label="Copy this text">` + string(copyIcon) + mdCodeEnd)
	return i
}

// mdList writes the list that starts at lines[i] (bullets or numbers, items by
// their marker, deeper ones indented) and returns the line after it.
func mdList(b *strings.Builder, lines []string, i int, inline func(string) string, code bool) int {
	type open struct {
		tag    string
		indent int
	}
	var stack []open
	closeTo := func(n int) {
		for len(stack) > n {
			b.WriteString("</li></" + stack[len(stack)-1].tag + ">\n")
			stack = stack[:len(stack)-1]
		}
	}
	item := func(line string) bool {
		return mdBullet.MatchString(line) && !mdRule.MatchString(line) || mdNumber.MatchString(line)
	}
	for ; i < len(lines); i++ {
		line := lines[i]
		if strings.TrimSpace(line) == "" { // a blank line between items keeps the list going
			j := i + 1
			for j < len(lines) && strings.TrimSpace(lines[j]) == "" {
				j++
			}
			if j < len(lines) && (item(lines[j]) || strings.HasPrefix(lines[j], " ")) {
				i = j - 1
				continue
			}
			break
		}
		var indent, text, tag, start string
		if m := mdBullet.FindStringSubmatch(line); m != nil && !mdRule.MatchString(line) {
			indent, text, tag = m[1], m[2], "ul"
		} else if m := mdNumber.FindStringSubmatch(line); m != nil {
			indent, text, tag, start = m[1], m[3], "ol", strings.TrimLeft(m[2], "0")
		} else if strings.TrimSpace(line) != "" && len(stack) > 0 && strings.HasPrefix(line, " ") {
			if t := strings.TrimSpace(line); code && (strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~")) {
				i = mdCode(b, lines, i)
				continue
			}
			b.WriteString("<br>" + inline(strings.TrimSpace(line))) // an item's next line
			continue
		} else {
			break
		}
		n := len(strings.ReplaceAll(indent, "\t", "    "))
		for len(stack) > 0 && n < stack[len(stack)-1].indent {
			closeTo(len(stack) - 1)
		}
		opening := "<" + tag + "><li>"
		if tag == "ol" && start != "1" && start != "" {
			opening = `<ol start="` + start + `"><li>`
		}
		switch {
		case len(stack) == 0 || n > stack[len(stack)-1].indent:
			stack = append(stack, open{tag, n})
			b.WriteString(opening)
		case stack[len(stack)-1].tag != tag:
			closeTo(len(stack) - 1)
			stack = append(stack, open{tag, n})
			b.WriteString(opening)
		default:
			b.WriteString("</li><li>")
		}
		b.WriteString(inline(text))
	}
	closeTo(0)
	return i
}

// mdTable writes the pipe table whose header is lines[i] and returns the line after it.
func mdTable(b *strings.Builder, lines []string, i int) int {
	cells := func(line string) []string {
		line = strings.TrimSpace(line)
		line = strings.TrimSuffix(strings.TrimPrefix(line, "|"), "|")
		cs := strings.Split(line, "|")
		for j := range cs {
			cs[j] = mdInline(strings.TrimSpace(cs[j]))
		}
		return cs
	}
	b.WriteString("<table><thead><tr>")
	for _, c := range cells(lines[i]) {
		b.WriteString("<th>" + c + "</th>")
	}
	b.WriteString("</tr></thead><tbody>\n")
	for i += 2; i < len(lines) && strings.Contains(lines[i], "|") && strings.TrimSpace(lines[i]) != ""; i++ {
		b.WriteString("<tr>")
		for _, c := range cells(lines[i]) {
			b.WriteString("<td>" + c + "</td>")
		}
		b.WriteString("</tr>\n")
	}
	b.WriteString("</tbody></table>\n")
	return i
}

// mdInline renders the marks inside a line: `code`, **bold**, *italic*, [links](…).
func mdInline(s string) string {
	parts := strings.Split(s, "`")
	if len(parts)%2 == 0 { // an unclosed backtick is a backtick
		parts[len(parts)-2] += "`" + parts[len(parts)-1]
		parts = parts[:len(parts)-1]
	}
	var b strings.Builder
	for i, p := range parts {
		if i%2 == 1 {
			b.WriteString("<code>" + html.EscapeString(p) + "</code>")
			continue
		}
		p = html.EscapeString(p)
		p = mdLink.ReplaceAllString(p, `$1 (<span class="url">$2</span>)`)
		p = mdBold.ReplaceAllString(p, "<strong>$1$2</strong>")
		for range 2 { // neighbours share the character between them
			p = mdItalic.ReplaceAllString(p, "$1$4<em>$2$5</em>$3$6")
		}
		b.WriteString(p)
	}
	return b.String()
}

// promptMarkdown renders a prompt for reading: headings, lists and **bold**, nothing else.
// All other characters stay as they were typed, as they can be part of trigger words of
// LoRAs and the like: <lora:x:1>, my_style_, __x__, [a](b), `x`.
func promptMarkdown(text string) template.HTML {
	inline := func(s string) string {
		return mdStars.ReplaceAllString(html.EscapeString(s), "<strong>$1</strong>")
	}
	var b strings.Builder
	var para []string
	flush := func() {
		if len(para) > 0 {
			b.WriteString("<p>" + strings.Join(para, "<br>") + "</p>\n")
			para = nil
		}
	}
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if m := mdHeading.FindStringSubmatch(line); m != nil {
			flush()
			tag := [...]string{"h3", "h4", "h5", "h5", "h5", "h5"}[len(m[1])-1]
			b.WriteString("<" + tag + ">" + inline(m[2]) + "</" + tag + ">\n")
		} else if (mdBullet.MatchString(line) || mdNumber.MatchString(line)) && !mdRule.MatchString(line) {
			flush()
			i = mdList(&b, lines, i, inline, false) - 1
		} else if strings.TrimSpace(line) == "" {
			flush()
		} else {
			para = append(para, inline(line))
		}
	}
	flush()
	return template.HTML(b.String())
}

package webui

import (
	"strings"
	"testing"
)

func TestMarkdown(t *testing.T) {
	for in, want := range map[string]string{
		"Hello <script>alert(1)</script> & you": "<p>Hello &lt;script&gt;alert(1)&lt;/script&gt; &amp; you</p>\n",
		"one\ntwo\n\nthree":                     "<p>one<br>two</p>\n<p>three</p>\n",
		"# Title\n## Sub":                       "<h3>Title</h3>\n<h4>Sub</h4>\n",
		"**bold** and *it* and _it_ and a*b*c":  "<p><strong>bold</strong> and <em>it</em> and <em>it</em> and a*b*c</p>\n",
		"*a* *b*":                               "<p><em>a</em> <em>b</em></p>\n",
		"use `<b>` and `x*y*z`":                 "<p>use <code>&lt;b&gt;</code> and <code>x*y*z</code></p>\n",
		"a ` b":                                 "<p>a ` b</p>\n",
		"```go\nif a < b {\n}\n```":             "<pre><code>if a &lt; b {\n}</code></pre>\n",
		"- a\n- b\n  - c\n- d":                  "<ul><li>a</li><li>b<ul><li>c</li></ul>\n</li><li>d</li></ul>\n",
		"1. one\n2. two":                        "<ol><li>one</li><li>two</li></ol>\n",
		"1. a\n   - x\n\n2. b\n\nAfter.":        "<ol><li>a<ul><li>x</li></ul>\n</li><li>b</li></ol>\n<p>After.</p>\n",
		"3. three\n4. four":                     `<ol start="3"><li>three</li><li>four</li></ol>` + "\n",
		"[site](https://x.org/?a=1&b=2)":        `<p>site (<span class="url">https://x.org/?a=1&amp;b=2</span>)</p>` + "\n",
		"> quoted\n> more":                      "<blockquote><p>quoted<br>more</p>\n</blockquote>\n",
		"---":                                   "<hr>\n",
		"| a | b |\n|---|:-:|\n| 1 | **2** |":   "<table><thead><tr><th>a</th><th>b</th></tr></thead><tbody>\n<tr><td>1</td><td><strong>2</strong></td></tr>\n</tbody></table>\n",
		"[x](javascript:alert(1))":              `<p>x (<span class="url">javascript:alert(1</span>))</p>` + "\n",
	} {
		if got := string(markdown(in)); got != want {
			t.Errorf("%q:\n got %q\nwant %q", in, got, want)
		}
	}
	if got := string(markdown("<img src=x onerror=alert(1)>")); strings.Contains(got, "<img") {
		t.Errorf("unescaped: %s", got)
	}
}

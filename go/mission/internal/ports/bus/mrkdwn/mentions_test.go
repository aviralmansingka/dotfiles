package mrkdwn

import "testing"

var (
	users  = map[string]string{"U0456": "aviral", "U0789": "aviral/captain-bus"}
	actors = map[string]string{"aviral": "U0456", "aviral/captain-bus": "U0789"}
)

func TestToBus(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"hi <@U0456>", "hi @aviral"},
		{"<@U0789|cap> look", "@aviral/captain-bus look"},
		{"cc <@U0999>", "cc @slack.U0999"},
		{"`<@U0456>` and ```\n<@U0456>\n```", "`<@U0456>` and ```\n<@U0456>\n```"},
		{"a &lt;b&gt; &amp; c", "a <b> & c"},
		{"see <#C0123|general>", "see #general"},
		{"<!here> now", "@here now"},
		{"<https://x.dev/a>", "https://x.dev/a"},
		{"<https://x.dev/a|the doc>", "[the doc](https://x.dev/a)"},
		{"<mailto:a@b.dev|a@b.dev>", "a@b.dev"},
		{"unclosed `<@U0456>", "unclosed `@aviral"},
	} {
		if got := ToBus(c.in, users, nil); got != c.want {
			t.Errorf("ToBus(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestToBusNamesUnmappedUsersAndChannels(t *testing.T) {
	names := func(id string) string { return map[string]string{"U0999": "Jane *Doe*", "C0777": "ops"}[id] }
	for _, c := range []struct{ in, want string }{
		{"cc <@U0999> and <@U0888>", "cc @**Jane Doe** and @slack.U0888"},
		{"in <#C0777> and <#C0777|> and <#C0666>", "in #ops and #ops and #C0666"},
		{"<@U0456> mapped wins", "@aviral mapped wins"},
		{"empty <@> and <#>", "empty @slack. and #"},
	} {
		if got := ToBus(c.in, users, names); got != c.want {
			t.Errorf("ToBus(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestMrkdwnToMarkdown(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"*bold* and _italic_ and ~gone~", "**bold** and _italic_ and ~~gone~~"},
		{"*one* *two*", "**one** **two**"},
		{"2*3*4 and a~b~c stay", "2*3*4 and a~b~c stay"},
		{"(*wrapped*), *end*.", "(**wrapped**), **end**."},
		{"&gt; quoted *line*", "> quoted **line**"},
		{"• first\n    ◦ nested", "- first\n    - nested"},
		{"```fmt.Println(1)```", "```\nfmt.Println(1)\n```"},
		{"```\nkeep *as is*\n```", "```\nkeep *as is*\n```"},
		{"`*code*` *text*", "`*code*` **text**"},
		{"ship :rocket: :+1::skin-tone-2: :partyparrot:", "ship 🚀 👍 :partyparrot:"},
		{"`:rocket:` in code", "`:rocket:` in code"},
		{"*<https://x.dev|the doc>*", "**[the doc](https://x.dev)**"},
	} {
		if got := ToBus(c.in, users, nil); got != c.want {
			t.Errorf("ToBus(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestMarkdownToMrkdwn(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"**bold**, __also__, *italic* and ~~gone~~", "*bold*, *also*, _italic_ and ~gone~"},
		{"## Plan\n- one\n* two\n  + three", "*Plan*\n• one\n• two\n  • three"},
		{"see [the doc](https://x.dev/a?b=1&c=2) and ![shot](https://x.dev/s.png)", "see <https://x.dev/a?b=1&amp;c=2|the doc> and <https://x.dev/s.png|shot>"},
		{"```go\nx := *p\n```", "```\nx := *p\n```"},
		{"`**raw**` stays", "`**raw**` stays"},
		{"> quoted **bold**", "&gt; quoted *bold*"},
		{"2 * 3 * 4 and a*b", "2 * 3 * 4 and a*b"},
		{"ping @slack.U0888 and @slack.W0111.", "ping <@U0888> and <@W0111>."},
	} {
		if got := ToSlack("bo", c.in, actors); got != c.want {
			t.Errorf("ToSlack(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestToSlack(t *testing.T) {
	for _, c := range []struct{ author, in, want string }{
		{"bo", "hi @aviral.", "hi <@U0456>."},
		{"aviral/judge-x-1", "@captain-bus ready", "<@U0789> ready"},
		{"bo", "@aviral/captain-bus ready", "<@U0789> ready"},
		{"bo", "@nobody stays", "@nobody stays"},
		{"bo", "mail a@aviral", "mail a@aviral"},
		{"bo", "`@aviral` ```\n@aviral\n```", "`@aviral` ```\n@aviral\n```"},
		{"bo", "a <b> & @aviral", "a &lt;b&gt; &amp; <@U0456>"},
	} {
		if got := ToSlack(c.author, c.in, actors); got != c.want {
			t.Errorf("ToSlack(%q, %q) = %q, want %q", c.author, c.in, got, c.want)
		}
	}
}

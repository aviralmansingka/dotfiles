package slack

import "testing"

var users = map[string]string{"U0456": "aviral", "U0789": "aviral/captain-bus"}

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
		if got := ToBus(c.in, users); got != c.want {
			t.Errorf("ToBus(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestToSlack(t *testing.T) {
	actors := invert(users)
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

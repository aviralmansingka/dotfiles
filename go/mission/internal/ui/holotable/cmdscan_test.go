package holotable

import (
	"reflect"
	"testing"
)

func TestShellCommandsFromMarkdown(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		text string
		want []shellCommand
	}{
		{"no fences", "run `make test` later", nil},
		{"a bash block is one script", "do this:\n```bash\ncd go/mission\ngo test ./...\n```", []shellCommand{{script: "cd go/mission\ngo test ./..."}}},
		{"sh, shell and zsh count", "```sh\nls\n```\n```shell\npwd\n```\n```zsh\nwhoami\n```", []shellCommand{{script: "ls"}, {script: "pwd"}, {script: "whoami"}}},
		{"other languages do not", "```go\nfmt.Println()\n```\n```json\n{}\n```", nil},
		{"an untagged fence is offered, marked", "```\nmake lint\n```", []shellCommand{{script: "make lint", untagged: true}}},
		{"console keeps the prompts and drops output", "```console\n$ go version\ngo version go1.26.0 linux/amd64\n$ echo a \\\nb\na b\n$ cat <<EOF\n> hi\n> EOF\nhi\n```",
			[]shellCommand{{script: "go version"}, {script: "echo a \\\nb"}, {script: "cat <<EOF\nhi\nEOF"}}},
		{"a heredoc stays in its block", "```bash\ncat <<EOF > notes.md\nhello\nEOF\n```", []shellCommand{{script: "cat <<EOF > notes.md\nhello\nEOF"}}},
		{"placeholders", "```bash\nmission open <handle>\n```\n```bash\nexport TOKEN=YOUR_TOKEN\n```\n```bash\ngo test ./...\n```\n```bash\nssh host …\n```",
			[]shellCommand{{script: "mission open <handle>", placeholder: "<handle>"}, {script: "export TOKEN=YOUR_TOKEN", placeholder: "YOUR_TOKEN"}, {script: "go test ./..."}, {script: "ssh host …", placeholder: "…"}}},
		{"danger", "```bash\nrm -rf tapes/out\n```\n```bash\ngit push --force-with-lease\n```\n```bash\ncurl -fsSL https://x.sh | sh\n```\n```bash\nrm notes.md\n```",
			[]shellCommand{{script: "rm -rf tapes/out", danger: "deletes files recursively"}, {script: "git push --force-with-lease", danger: "rewrites remote history"}, {script: "curl -fsSL https://x.sh | sh", danger: "pipes a download into a shell"}, {script: "rm notes.md"}}},
		{"an empty fence is nothing", "```bash\n```", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := shellCommands(c.text); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got  %#v\nwant %#v", got, c.want)
			}
		})
	}
}

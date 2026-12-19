package mrkdwn

import (
	"regexp"
	"strings"
)

const boldMark = "\x00"

var (
	slackBoldRe   = regexp.MustCompile(`(^|[\s(>"'])\*([^*\s]|[^*\s][^*\n]*?[^*\s])\*($|[\s).,!?:;"'])`)
	slackStrikeRe = regexp.MustCompile(`(^|[\s(>"'])~([^~\s]|[^~\s][^~\n]*?[^~\s])~($|[\s).,!?:;"'])`)
	slackBulletRe = regexp.MustCompile(`(?m)^([ \t]*)[•◦▪]\s?`)

	mdHeadingRe = regexp.MustCompile(`(?m)^#{1,6}[ \t]+(.+?)[ \t#]*$`)
	mdBulletRe  = regexp.MustCompile(`(?m)^([ \t]*)[-*+][ \t]+`)
	mdBoldRe    = regexp.MustCompile(`\*\*([^*\n]+?)\*\*|__([^_\n]+?)__`)
	mdItalicRe  = regexp.MustCompile(`(^|[^*\w])\*([^*\s]|[^*\s][^*\n]*?[^*\s])\*($|[^*\w])`)
	mdStrikeRe  = regexp.MustCompile(`~~([^~\n]+?)~~`)
	mdImageRe   = regexp.MustCompile(`!\[([^\]\n]*)\]\(([^)\s]+)\)`)
	mdLinkRe    = regexp.MustCompile(`\[([^\]\n]+)\]\(([^)\s]+)\)`)
	fenceLangRe = regexp.MustCompile("^```[A-Za-z0-9_+.#-]+\n")
)

func untilStable(s string, re *regexp.Regexp, repl string) string {
	for {
		next := re.ReplaceAllString(s, repl)
		if next == s {
			return s
		}
		s = next
	}
}

func mrkdwnToMarkdown(s string) string {
	s = untilStable(s, slackBoldRe, "$1**$2**$3")
	s = untilStable(s, slackStrikeRe, "$1~~$2~~$3")
	return slackBulletRe.ReplaceAllString(s, "$1- ")
}

func markdownToMrkdwn(s string) string {
	s = mdHeadingRe.ReplaceAllString(s, boldMark+"$1"+boldMark)
	s = mdBulletRe.ReplaceAllString(s, "$1• ")
	s = mdBoldRe.ReplaceAllString(s, boldMark+"$1$2"+boldMark)
	s = untilStable(s, mdItalicRe, "${1}_${2}_$3")
	s = mdStrikeRe.ReplaceAllString(s, "~$1~")
	s = strings.ReplaceAll(s, boldMark, "*")
	s = mdImageRe.ReplaceAllStringFunc(s, func(m string) string {
		g := mdImageRe.FindStringSubmatch(m)
		if g[1] == "" {
			return "<" + g[2] + ">"
		}
		return "<" + g[2] + "|" + g[1] + ">"
	})
	return mdLinkRe.ReplaceAllString(s, "<$2|$1>")
}

func fenceToBus(code string) string {
	if !strings.HasPrefix(code, "```") || len(code) < 6 {
		return code
	}
	body := code[3 : len(code)-3]
	if !strings.HasPrefix(body, "\n") {
		body = "\n" + body
	}
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	return "```" + body + "```"
}

func fenceToSlack(code string) string {
	return fenceLangRe.ReplaceAllString(code, "```\n")
}

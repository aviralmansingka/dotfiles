package bus

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

var (
	mentionRe = regexp.MustCompile(`(^|[^A-Za-z0-9._/@-])@(` + segment + `(?:/` + segment + `)*)`)
	tickRun   = regexp.MustCompile("`+")
)

func ResolveMentions(channel, author, text string, actors []Actor) ([]string, error) {
	return resolveMentions(channel, author, text, actors, true)
}

func ResolveKnownMentions(channel, author, text string, actors []Actor) ([]string, error) {
	return resolveMentions(channel, author, text, actors, false)
}

func resolveMentions(channel, author, text string, actors []Actor, strict bool) ([]string, error) {
	if err := ValidActor(author); err != nil {
		return nil, err
	}
	user, _, _ := strings.Cut(author, "/")
	known := make(map[string]bool, len(actors))
	for _, actor := range actors {
		known[actor.ID] = true
	}
	var ids, unknown []string
	seenToken, seenID := map[string]bool{}, map[string]bool{}
	prose(text, func(fragment string) {
		for _, m := range mentionRe.FindAllStringSubmatch(fragment, -1) {
			token := strings.TrimRight(m[2], ".-_")
			if seenToken[token] {
				continue
			}
			seenToken[token] = true
			id, tried := token, token
			if !strings.Contains(token, "/") {
				id, tried = user+"/"+token, user+"/"+token+" or "+token
				if !known[id] && known[token] {
					id = token
				}
				if profile, crew := CrewProfile(channel, token); crew && known[user+"/"+profile] {
					id = user + "/" + profile
				}
			}
			if !known[id] {
				hint := "no actors have been seen yet"
				if len(actors) != 0 {
					hint = "closest: @" + strings.Join(closestActors(id, actors), ", @")
				}
				unknown = append(unknown, fmt.Sprintf("@%s (%s; %s)", token, tried, hint))
			} else if !seenID[id] {
				seenID[id] = true
				ids = append(ids, id)
			}
		}
	})
	if strict && len(unknown) > 0 {
		return nil, fmt.Errorf("%w: %s. To use a literal @token, wrap non-mentions in backticks", ErrUnknownMention, strings.Join(unknown, "; "))
	}
	return ids, nil
}

func prose(text string, visit func(string)) {
	var fence string
	start, offset := 0, 0
	for line := range strings.SplitAfterSeq(text, "\n") {
		indented := strings.TrimLeft(line, " ")
		if len(line)-len(indented) <= 3 && len(indented) > 0 && (indented[0] == '`' || indented[0] == '~') {
			rest := strings.TrimLeft(indented, indented[:1])
			run := indented[:len(indented)-len(rest)]
			switch {
			case fence == "" && len(run) >= 3 && (run[0] == '~' || !strings.Contains(rest, "`")):
				outsideSpans(text[start:offset], visit)
				fence = run
			case fence != "" && strings.HasPrefix(run, fence) && strings.TrimSpace(rest) == "":
				fence = ""
				start = offset + len(line)
			}
		}
		offset += len(line)
	}
	if fence == "" {
		outsideSpans(text[start:], visit)
	}
}

func outsideSpans(text string, visit func(string)) {
	runs := tickRun.FindAllStringIndex(text, -1)
	next := make([]int, len(runs))
	byLength := map[int]int{}
	for i := len(runs) - 1; i >= 0; i-- {
		n := runs[i][1] - runs[i][0]
		next[i] = byLength[n]
		byLength[n] = i
	}
	start := 0
	for i := 0; i < len(runs); i++ {
		if j := next[i]; j != 0 {
			visit(text[start:runs[i][0]])
			start = runs[j][1]
			i = j
		}
	}
	visit(text[start:])
}

func closestActors(id string, actors []Actor) []string {
	type match struct {
		id       string
		distance int
	}
	matches := make([]match, 0, len(actors))
	for _, a := range actors {
		matches = append(matches, match{a.ID, editDistance(id, a.ID)})
	}
	sort.Slice(matches, func(i, j int) bool {
		a, b := matches[i], matches[j]
		if a.distance != b.distance {
			return a.distance < b.distance
		}
		return a.id < b.id
	})
	ids := make([]string, min(3, len(matches)))
	for i := range ids {
		ids[i] = matches[i].id
	}
	return ids
}

func editDistance(a, b string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := range len(a) {
		prev := row[0]
		row[0] = i + 1
		for j := range len(b) {
			cost := 0
			if a[i] != b[j] {
				cost = 1
			}
			row[j+1], prev = min(row[j+1]+1, row[j]+1, prev+cost), row[j+1]
		}
	}
	return row[len(b)]
}

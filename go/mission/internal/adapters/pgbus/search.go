package pgbus

import (
	"context"
	"strings"
	"unicode"

	"mission.local/prototype/internal/ports/bus"
)

const (
	searchLimit    = 50
	snippetOptions = `StartSel="` + bus.MatchOpen + `", StopSel="` + bus.MatchClose + `", MaxWords=16, MinWords=8, ShortWord=0, MaxFragments=1, FragmentDelimiter="…"`
)

func (s *Store) Search(ctx context.Context, sq bus.SearchQuery) ([]bus.SearchHit, error) {
	if err := bus.ValidSearch(sq); err != nil {
		return nil, err
	}
	where := []string{"m.deleted_at IS NULL"}
	var args []any
	query := `SELECT m.id, m.text, '' FROM messages m`
	if tsq := prefixQuery(sq.Text); tsq != "" {
		query = `SELECT m.id, m.text, ts_headline('mission_search', m.text, q, '` + snippetOptions + `')
FROM messages m, to_tsquery('mission_search', ?) q`
		args = append(args, tsq)
		where = append(where, "m.search @@ q")
	}
	if sq.Channel != "" {
		where = append(where, "(m.channel = ? OR left(m.channel, ?) = ?)")
		args = append(args, sq.Channel, len(sq.Channel)+1, sq.Channel+"/")
	}
	if sq.From != "" {
		where = append(where, "(m.author = ? OR strpos(m.author, '/') > 0 AND substr(m.author, strpos(m.author, '/') + 1) = ?)")
		args = append(args, sq.From, sq.From)
	}
	if !sq.Before.IsZero() {
		where, args = append(where, "m.created_at < ?"), append(args, sq.Before.UTC())
	}
	if !sq.After.IsZero() {
		where, args = append(where, "m.created_at >= ?"), append(args, sq.After.UTC())
	}
	for _, h := range sq.Has {
		switch h {
		case bus.HasFile:
			where = append(where, "EXISTS (SELECT 1 FROM attachments a WHERE a.message = m.id)")
		case bus.HasLink:
			where = append(where, "(strpos(m.text, 'http://') > 0 OR strpos(m.text, 'https://') > 0)")
		}
	}
	limit := sq.Limit
	if limit == 0 {
		limit = searchLimit
	}
	rows, err := s.q().QueryContext(ctx, query+` WHERE `+strings.Join(where, " AND ")+` ORDER BY m.id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	var hits []bus.SearchHit
	var ids []any
	for rows.Next() {
		var h bus.SearchHit
		var text string
		if err := rows.Scan(&h.Message.ID, &text, &h.Snippet); err != nil {
			rows.Close()
			return nil, err
		}
		h.Snippet = ellipsize(h.Snippet, text)
		hits, ids = append(hits, h), append(ids, h.Message.ID)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(ids) == 0 {
		return hits, err
	}
	msgs, err := loadMessages(ctx, s.q(), `WHERE m.id IN `+placeholders(len(ids)), ids, "m.id")
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]bus.Message, len(msgs))
	for _, m := range msgs {
		byID[m.ID] = m
	}
	for i := range hits {
		hits[i].Message = byID[hits[i].Message.ID]
	}
	return hits, nil
}

func prefixQuery(text string) string {
	var parts []string
	for _, term := range bus.SearchTerms(text) {
		for _, w := range strings.FieldsFunc(term, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
			parts = append(parts, "'"+strings.ToLower(w)+"':*")
		}
	}
	return strings.Join(parts, " & ")
}

func ellipsize(snippet, text string) string {
	if snippet == "" {
		return ""
	}
	plain := strings.NewReplacer(bus.MatchOpen, "", bus.MatchClose, "").Replace(snippet)
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, plain) {
		snippet = "…" + snippet
	}
	if !strings.HasSuffix(text, plain) {
		snippet += "…"
	}
	return snippet
}

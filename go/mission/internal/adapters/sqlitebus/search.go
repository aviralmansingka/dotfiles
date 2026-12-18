package sqlitebus

import (
	"context"
	"strings"

	"mission.local/prototype/internal/ports/bus"
)

const searchLimit = 50

func (s *Store) Search(ctx context.Context, q bus.SearchQuery) ([]bus.SearchHit, error) {
	if err := bus.ValidSearch(q); err != nil {
		return nil, err
	}
	where := []string{"m.deleted_at IS NULL"}
	var args []any
	query := `SELECT m.id, '' FROM messages m`
	if terms := bus.SearchTerms(q.Text); len(terms) > 0 {
		var match []string
		for _, t := range terms {
			match = append(match, `"`+strings.ReplaceAll(t, `"`, `""`)+`"*`)
		}
		query = `SELECT m.id, snippet(messages_fts, 0, '` + bus.MatchOpen + `', '` + bus.MatchClose + `', '…', 16)
FROM messages_fts JOIN messages m ON m.id = messages_fts.rowid`
		where = append(where, "messages_fts MATCH ?")
		args = append(args, strings.Join(match, " "))
	}
	if q.Channel != "" {
		where = append(where, "(m.channel = ? OR substr(m.channel, 1, ?) = ?)")
		args = append(args, q.Channel, len(q.Channel)+1, q.Channel+"/")
	}
	if q.From != "" {
		where = append(where, "(m.author = ? OR substr(m.author, instr(m.author, '/') + 1) = ? AND instr(m.author, '/') > 0)")
		args = append(args, q.From, q.From)
	}
	if !q.Before.IsZero() {
		where, args = append(where, "m.created_at < ?"), append(args, stamp(q.Before))
	}
	if !q.After.IsZero() {
		where, args = append(where, "m.created_at >= ?"), append(args, stamp(q.After))
	}
	for _, h := range q.Has {
		switch h {
		case bus.HasFile:
			where = append(where, "EXISTS (SELECT 1 FROM attachments a WHERE a.message = m.id)")
		case bus.HasLink:
			where = append(where, "(instr(m.text, 'http://') > 0 OR instr(m.text, 'https://') > 0)")
		}
	}
	limit := q.Limit
	if limit == 0 {
		limit = searchLimit
	}
	rows, err := s.db.QueryContext(ctx, query+` WHERE `+strings.Join(where, " AND ")+` ORDER BY m.id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	var hits []bus.SearchHit
	var ids []any
	for rows.Next() {
		var h bus.SearchHit
		if err := rows.Scan(&h.Message.ID, &h.Snippet); err != nil {
			rows.Close()
			return nil, err
		}
		hits, ids = append(hits, h), append(ids, h.Message.ID)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(ids) == 0 {
		return hits, err
	}
	in := "(" + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + ")"
	msgs, err := loadMessages(ctx, s.db, `WHERE m.id IN `+in, ids, "m.id")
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

package pgbus

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/transfer"
)

const loadBatch = 200

var errRehearsal = errors.New("rehearsal")

func (s *Store) Load(ctx context.Context, tables []transfer.Table, dry bool) (transfer.Loaded, error) {
	var out transfer.Loaded
	err := s.tx(ctx, func(tx q) error {
		out = transfer.Loaded{Rows: map[string]int{}}
		var typed []transfer.Table
		for _, t := range withBlobs(tables) {
			conv, cleaned, err := convert(ctx, tx, t)
			if err != nil {
				return err
			}
			typed = append(typed, conv)
			out.Cleaned += cleaned
			out.Rows[t.Name] = len(t.Rows)
		}
		empty, err := unused(ctx, tx, typed)
		if err != nil {
			return err
		}
		if !empty {
			if err := same(ctx, tx, typed); err != nil {
				return fmt.Errorf("%w: the Postgres bus already holds other data, so nothing was copied: %v", bus.ErrInvalid, err)
			}
			out.Present = true
			return nil
		}
		for _, t := range typed {
			if err := insert(ctx, tx, t); err != nil {
				return fmt.Errorf("copy %s: %w", t.Name, err)
			}
		}
		if err := same(ctx, tx, typed); err != nil {
			return err
		}
		if dry {
			return errRehearsal
		}
		return nil
	})
	if errors.Is(err, errRehearsal) {
		err = nil
	}
	return out, err
}

func withBlobs(tables []transfer.Table) []transfer.Table {
	blobs := transfer.Table{Name: "blobs", Columns: []string{"sha256"}}
	seen := map[any]bool{}
	for _, t := range tables {
		if t.Name != "attachments" {
			continue
		}
		col := slices.Index(t.Columns, "sha256")
		for _, r := range t.Rows {
			if !seen[r[col]] {
				seen[r[col]] = true
				blobs.Rows = append(blobs.Rows, []any{r[col]})
			}
		}
	}
	return append([]transfer.Table{blobs}, tables...)
}

func convert(ctx context.Context, tx q, t transfer.Table) (transfer.Table, int, error) {
	types := map[string]string{}
	rows, err := tx.QueryContext(ctx, `SELECT column_name, data_type FROM information_schema.columns
WHERE table_schema = current_schema() AND table_name = ?`, t.Name)
	if err != nil {
		return t, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var name, kind string
		if err := rows.Scan(&name, &kind); err != nil {
			return t, 0, err
		}
		types[name] = kind
	}
	if err := rows.Err(); err != nil {
		return t, 0, err
	}
	for _, c := range t.Columns {
		if types[c] == "" {
			return t, 0, fmt.Errorf("%w: Postgres has no column %s.%s", bus.ErrInvalid, t.Name, c)
		}
	}
	cleaned := 0
	out := t
	out.Rows = make([][]any, len(t.Rows))
	for i, r := range t.Rows {
		row := make([]any, len(r))
		for j, v := range r {
			fixed, err := value(types[t.Columns[j]], v)
			if err != nil {
				return t, 0, fmt.Errorf("%s row %d, %s: %w", t.Name, i+1, t.Columns[j], err)
			}
			if text, ok := v.(string); ok && types[t.Columns[j]] == "text" && fixed != text {
				cleaned++
			}
			row[j] = fixed
		}
		out.Rows[i] = row
	}
	return out, cleaned, nil
}

func value(kind string, v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	switch kind {
	case "timestamp with time zone":
		text, _ := v.(string)
		at, err := time.Parse(time.RFC3339Nano, text)
		return at.UTC().Truncate(time.Microsecond), err
	case "boolean":
		n, ok := v.(int64)
		if !ok {
			return nil, fmt.Errorf("%v is not a flag", v)
		}
		return n != 0, nil
	case "text":
		if b, ok := v.([]byte); ok {
			v = string(b)
		}
		text, ok := v.(string)
		if !ok {
			return fmt.Sprint(v), nil
		}
		return strings.ReplaceAll(strings.ToValidUTF8(text, "\uFFFD"), "\x00", ""), nil
	}
	return v, nil
}

func unused(ctx context.Context, tx q, tables []transfer.Table) (bool, error) {
	for _, t := range tables {
		var any bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM `+t.Name+`)`).Scan(&any); err != nil || any {
			return false, err
		}
	}
	return true, nil
}

func insert(ctx context.Context, tx q, t transfer.Table) error {
	head := `INSERT INTO ` + t.Name + `(` + strings.Join(t.Columns, ", ") + `) OVERRIDING SYSTEM VALUE VALUES `
	tuple := `(?` + strings.Repeat(`, ?`, len(t.Columns)-1) + `)`
	for rows := range slices.Chunk(t.Rows, loadBatch) {
		if _, err := tx.ExecContext(ctx, head+tuple+strings.Repeat(", "+tuple, len(rows)-1), slices.Concat(rows...)...); err != nil {
			return err
		}
	}
	if t.LastID == 0 {
		return nil
	}
	key := "id"
	if !slices.Contains(t.Columns, key) {
		key = "seq"
	}
	_, err := tx.ExecContext(ctx, `SELECT setval(pg_get_serial_sequence(?, ?), ?)`, t.Name, key, t.LastID)
	return err
}

func same(ctx context.Context, tx q, tables []transfer.Table) error {
	for _, t := range tables {
		want := map[string]int{}
		for _, r := range t.Rows {
			want[fingerprint(r)]++
		}
		rows, err := tx.QueryContext(ctx, `SELECT `+strings.Join(t.Columns, ", ")+` FROM `+t.Name)
		if err != nil {
			return err
		}
		n, differ := 0, 0
		for rows.Next() {
			row := make([]any, len(t.Columns))
			into := make([]any, len(row))
			for i := range row {
				into[i] = &row[i]
			}
			if err := rows.Scan(into...); err != nil {
				rows.Close()
				return err
			}
			n++
			key := fingerprint(row)
			if want[key] == 0 {
				differ++
			}
			want[key]--
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if n != len(t.Rows) || differ > 0 {
			return fmt.Errorf("%s has %d rows, %d of them different, against %d in the source", t.Name, n, differ, len(t.Rows))
		}
	}
	return nil
}

func fingerprint(row []any) string {
	var b strings.Builder
	for _, v := range row {
		switch v := v.(type) {
		case nil:
			b.WriteString("-;")
		case time.Time:
			fmt.Fprintf(&b, "t%d;", v.UnixMicro())
		case []byte:
			fmt.Fprintf(&b, "%x;", v)
		default:
			fmt.Fprintf(&b, "%q;", fmt.Sprint(v))
		}
	}
	return b.String()
}

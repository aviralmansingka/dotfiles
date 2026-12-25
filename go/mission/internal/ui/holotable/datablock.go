package holotable

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/color"
	"strings"

	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/yuin/goldmark/ast"

	"mission.local/prototype/internal/ports/bus"
)

const cardRows = 8

type field struct {
	key string
	val any
}

func objectFields(src []byte) ([]field, bool) {
	dec := json.NewDecoder(bytes.NewReader(src))
	dec.UseNumber()
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, false
	}
	var fields []field
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, false
		}
		var v any
		if err := dec.Decode(&v); err != nil {
			return nil, false
		}
		fields = append(fields, field{tok.(string), v})
	}
	if _, err := dec.Token(); err != nil {
		return nil, false
	}
	if _, err := dec.Token(); err == nil {
		return nil, false
	}
	return fields, true
}

func (r *mdRender) data(n *ast.FencedCodeBlock, w int) ([]string, bool) {
	lang := string(n.Language(r.src))
	schema, typed := strings.CutPrefix(lang, "json#")
	if lang != "json" && !typed {
		return nil, false
	}
	var src []byte
	for i := range n.Lines().Len() {
		seg := n.Lines().At(i)
		src = append(src, seg.Value(r.src)...)
	}
	fields, ok := objectFields(src)
	if !ok {
		return nil, false
	}
	r.carded = true
	obj := map[string]any{}
	for _, f := range fields {
		obj[f.key] = f.val
	}
	if card := r.m.shapeCard(obj, w, r.open); card != nil {
		return card, true
	}
	var out []string
	if typed {
		out = append(out, r.m.pal.fg(r.m.pal.muted).Render(clip(schema, w)))
	}
	if r.open {
		var pretty bytes.Buffer
		_ = json.Indent(&pretty, src, "", "  ")
		return append(out, r.codeLines(strings.Split(strings.TrimSpace(pretty.String()), "\n"), "json", w)...), true
	}
	return append(out, r.m.fieldRows(fields, w)...), true
}

func (m *Model) fieldRows(fields []field, w int) []string {
	keyW := 0
	for _, f := range fields {
		keyW = max(keyW, lg.Width(f.key))
	}
	keyW = min(keyW, max(1, w/3))
	valW := max(1, w-keyW-2)
	key := m.pal.fg(m.pal.muted)
	var out []string
	for i, f := range fields {
		if i == cardRows && len(fields) > cardRows+1 {
			return append(out, key.Render(fmt.Sprintf("▸ %d more", len(fields)-cardRows)))
		}
		k := fit(clip(f.key, keyW), keyW)
		text, k2 := m.jsonValue(f.val)
		out = append(out, key.Render(k)+"  "+m.inkStyle(k2).Render(clip(text, valW)))
	}
	return out
}

func (m *Model) jsonValue(v any) (string, ink) {
	switch v := v.(type) {
	case string:
		return strings.Join(strings.Fields(v), " "), 0
	case json.Number:
		return v.String(), inkCode
	case bool:
		return fmt.Sprint(v), inkCode
	case nil:
		return "null", inkMuted
	case map[string]any:
		return "{" + plural(len(v), "key", "keys") + "}", inkMuted
	case []any:
		return "[" + plural(len(v), "item", "items") + "]", inkMuted
	}
	return fmt.Sprint(v), 0
}

func (m *Model) shapeCard(obj map[string]any, w int, open bool) []string {
	str := func(k string) (string, bool) { s, ok := obj[k].(string); return s, ok }
	switch obj["kind"] {
	case "check":
		name, okName := str("name")
		pass, okPass := obj["ok"].(bool)
		dur, okDur := obj["duration"]
		if !okName || !okPass || !okDur {
			return nil
		}
		d, _ := m.jsonValue(dur)
		if _, num := dur.(json.Number); num {
			d += "s"
		}
		glyph, c := "✓", m.pal.accent
		if !pass {
			glyph, c = "✗", m.pal.alert
		}
		return m.statusCard(glyph, c, name, d, w, open)
	case "progress":
		status, okStatus := str("status")
		summary, okSummary := str("summary")
		if !okStatus || !okSummary {
			return nil
		}
		return m.statusCard("◐", m.pal.stateClaimed, status, summary, w, open)
	}
	return nil
}

func (m *Model) statusCard(glyph string, c color.Color, head, detail string, w int, open bool) []string {
	icon := m.pal.fg(c).Render(glyph) + " "
	headSt, dot, text := m.inkStyle(inkBold), m.pal.fg(m.pal.muted).Render(" · "), m.pal.fg(m.pal.text)
	detail = strings.Join(strings.Fields(detail), " ")
	if detail == "" {
		return []string{icon + headSt.Render(clip(head, max(1, w-2)))}
	}
	line := head + " · " + detail
	if !open || lg.Width(line) <= w-2 {
		h := clip(head, max(1, w-2))
		rest := max(0, w-2-lg.Width(h)-3)
		if rest == 0 {
			return []string{icon + headSt.Render(h)}
		}
		return []string{icon + headSt.Render(h) + dot + text.Render(clip(detail, rest))}
	}
	out := []string{icon + headSt.Render(clip(head, max(1, w-4))) + strings.TrimRight(dot, " ")}
	for _, l := range wrapWords(detail, max(1, w-2)) {
		out = append(out, "  "+text.Render(l))
	}
	return out
}

func (m *Model) eventCard(msg bus.Message, w int, open bool) []string {
	switch msg.Labels["kind"] {
	case "event":
		ev := msg.Labels["mission.event"]
		glyph, c := "◐", m.pal.stateClaimed
		switch ev {
		case "completed", "succeeded", "checkpoint-approved":
			glyph, c = "✓", m.pal.accent
		case "failed":
			glyph, c = "✗", m.pal.alert
		case "stopped", "canceled":
			glyph, c = "■", m.pal.muted
		}
		return m.statusCard(glyph, c, ev, strings.TrimPrefix(msg.Text, ev+": "), w, open)
	case "verdict":
		v := msg.Labels["verdict"]
		glyph, c := "✓", m.pal.accent
		if v != "pass" {
			glyph, c = "✗", m.pal.alert
		}
		n := 0
		for k := range msg.Labels {
			if strings.HasPrefix(k, "evidence.") && strings.HasSuffix(k, ".path") {
				n++
			}
		}
		detail := ""
		if n > 0 {
			detail = fmt.Sprintf("%d evidence", n)
		}
		return m.statusCard(glyph, c, "verdict "+v, detail, w, open)
	}
	return nil
}

func clip(s string, w int) string {
	if lg.Width(s) <= w {
		return s
	}
	return strings.TrimRight(ansi.Truncate(s, max(0, w-1), ""), " ") + "…"
}

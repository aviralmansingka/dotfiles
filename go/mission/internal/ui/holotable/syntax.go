package holotable

import (
	"image/color"
	"strings"

	lg "charm.land/lipgloss/v2"
	"github.com/alecthomas/chroma/v2"
)

const syntaxMost = 1 << 16

type syntaxColors struct {
	keyword, str, number, function, typ, removed color.Color
}

func (p palette) token(t chroma.TokenType) lg.Style {
	switch {
	case t == chroma.GenericInserted:
		return p.fg(p.syntax.function)
	case t == chroma.GenericDeleted:
		return p.fg(p.syntax.removed)
	case t == chroma.GenericHeading, t == chroma.GenericSubheading:
		return p.fg(p.bright).Bold(true)
	case t.InCategory(chroma.Comment):
		return p.fg(p.muted).Italic(true)
	case t == chroma.KeywordType, t == chroma.NameClass, t == chroma.NameBuiltinPseudo, t == chroma.NameAttribute:
		return p.fg(p.syntax.typ)
	case t.InCategory(chroma.Keyword), t == chroma.NameTag, t == chroma.OperatorWord:
		return p.fg(p.syntax.keyword)
	case t.InSubCategory(chroma.LiteralString):
		return p.fg(p.syntax.str)
	case t.InCategory(chroma.Literal), t == chroma.NameConstant:
		return p.fg(p.syntax.number)
	case t == chroma.NameFunction, t == chroma.NameBuiltin, t == chroma.NameDecorator:
		return p.fg(p.syntax.function)
	case t.InCategory(chroma.Operator), t.InCategory(chroma.Punctuation):
		return p.fg(p.grey2)
	}
	return p.fg(p.text)
}

func (m *Model) syntax(src string, lexer chroma.Lexer) []string {
	want := strings.Count(src, "\n") + 1
	lines := []string{""}
	it, err := chroma.Coalesce(lexer).Tokenise(nil, src)
	if err != nil {
		it = chroma.Literator(chroma.Token{Type: chroma.Text, Value: src})
	}
	for tok := it(); tok != chroma.EOF; tok = it() {
		st := m.pal.token(tok.Type)
		for i, part := range strings.Split(tok.Value, "\n") {
			if i > 0 {
				lines = append(lines, "")
			}
			if part != "" {
				lines[len(lines)-1] += st.Render(part)
			}
		}
	}
	for len(lines) < want {
		lines = append(lines, "")
	}
	return lines[:want]
}

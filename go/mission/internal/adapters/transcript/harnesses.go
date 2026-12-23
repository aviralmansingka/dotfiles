package transcript

import (
	"encoding/json"
	"strings"
)

type pi struct {
	idle      bool
	delivered *piLine
}

type piLine struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Timestamp string          `json:"timestamp"`
	Content   json.RawMessage `json:"content"`
	Message   *struct {
		Role       string          `json:"role"`
		Model      string          `json:"model"`
		Content    json.RawMessage `json:"content"`
		StopReason string          `json:"stopReason"`
		Usage      *struct {
			Input      int64 `json:"input"`
			Output     int64 `json:"output"`
			CacheRead  int64 `json:"cacheRead"`
			CacheWrite int64 `json:"cacheWrite"`
			Cost       struct {
				Total float64 `json:"total"`
			} `json:"cost"`
		} `json:"usage"`
	} `json:"message"`
}

func (p *pi) line(b *builder, raw []byte) {
	var l piLine
	if json.Unmarshal(raw, &l) != nil {
		return
	}
	at := stamp(l.Timestamp)
	if l.Type == "session" {
		b.session = l.ID
		return
	}
	if l.Type == "custom_message" && p.idle && p.delivered == nil {
		p.delivered = &l
	}
	if l.Message == nil {
		return
	}
	m := l.Message
	switch m.Role {
	case "user":
		p.idle, p.delivered = false, nil
		b.begin(at, textOf(m.Content))
	case "assistant":
		if p.delivered != nil {
			b.begin(stamp(p.delivered.Timestamp), delivery(p.delivered.Content))
		}
		p.idle, p.delivered = m.StopReason != "" && m.StopReason != "toolUse", nil
		t := b.turn(at)
		if m.Model != "" {
			b.model, t.Model = m.Model, m.Model
		}
		if u := m.Usage; u != nil {
			t.Input += u.Input
			t.Output += u.Output
			t.CacheRead += u.CacheRead
			t.CacheWrite += u.CacheWrite
			t.HarnessCost += u.Cost.Total
		}
	}
	b.seen(at)
}

func (*pi) close(*builder) {}

func delivery(raw json.RawMessage) string {
	text := textOf(raw)
	for line := range strings.Lines(text) {
		var post struct {
			Text string `json:"text"`
		}
		if json.Unmarshal([]byte(line), &post) == nil && post.Text != "" {
			return post.Text
		}
	}
	return text
}

type claudeUsage struct {
	Input      int64 `json:"input_tokens"`
	Output     int64 `json:"output_tokens"`
	CacheRead  int64 `json:"cache_read_input_tokens"`
	CacheWrite int64 `json:"cache_creation_input_tokens"`
}

type claude struct {
	messages map[string]claudeUsage
	order    []string
}

type claudeLine struct {
	Type        string `json:"type"`
	SessionID   string `json:"sessionId"`
	Timestamp   string `json:"timestamp"`
	IsSidechain bool   `json:"isSidechain"`
	IsMeta      bool   `json:"isMeta"`
	Message     *struct {
		ID      string          `json:"id"`
		Model   string          `json:"model"`
		Content json.RawMessage `json:"content"`
		Usage   *claudeUsage    `json:"usage"`
	} `json:"message"`
}

func (c *claude) flush(b *builder) {
	if b.cur == nil {
		c.messages, c.order = nil, nil
		return
	}
	for _, id := range c.order {
		u := c.messages[id]
		b.cur.Input += u.Input
		b.cur.Output += u.Output
		b.cur.CacheRead += u.CacheRead
		b.cur.CacheWrite += u.CacheWrite
	}
	c.messages, c.order = nil, nil
}

func (c *claude) line(b *builder, raw []byte) {
	var l claudeLine
	if json.Unmarshal(raw, &l) != nil {
		return
	}
	if l.SessionID != "" && b.session == "" {
		b.session = l.SessionID
	}
	at := stamp(l.Timestamp)
	if l.Message == nil {
		return
	}
	m := l.Message
	switch l.Type {
	case "user":
		if prompt, ok := claudePrompt(m.Content); ok && !l.IsSidechain && !l.IsMeta {
			c.flush(b)
			b.begin(at, prompt)
		}
	case "assistant":
		t := b.turn(at)
		if m.Model != "" && !strings.HasPrefix(m.Model, "<") {
			b.model, t.Model = m.Model, m.Model
		}
		if m.Usage != nil {
			id := m.ID
			if id == "" {
				id = "line-" + l.Timestamp
			}
			if c.messages == nil {
				c.messages = map[string]claudeUsage{}
			}
			old, ok := c.messages[id]
			if !ok {
				c.order = append(c.order, id)
			}
			c.messages[id] = claudeUsage{
				Input: max(old.Input, m.Usage.Input), Output: max(old.Output, m.Usage.Output),
				CacheRead: max(old.CacheRead, m.Usage.CacheRead), CacheWrite: max(old.CacheWrite, m.Usage.CacheWrite),
			}
		}
	}
	b.seen(at)
}

func (c *claude) close(b *builder) { c.flush(b) }

func claudePrompt(raw json.RawMessage) (string, bool) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, true
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil || len(blocks) == 0 {
		return "", false
	}
	text := ""
	for _, bl := range blocks {
		if bl.Type == "tool_result" {
			return "", false
		}
		if bl.Type == "text" && text == "" {
			text = bl.Text
		}
	}
	return text, true
}

type codexTotal struct {
	Input  int64 `json:"input_tokens"`
	Cached int64 `json:"cached_input_tokens"`
	Output int64 `json:"output_tokens"`
}

type codex struct {
	last, start codexTotal
}

type codexLine struct {
	Timestamp string `json:"timestamp"`
	Type      string `json:"type"`
	Payload   struct {
		Type    string `json:"type"`
		ID      string `json:"id"`
		Model   string `json:"model"`
		Message string `json:"message"`
		Info    *struct {
			Total *codexTotal `json:"total_token_usage"`
		} `json:"info"`
	} `json:"payload"`
}

func (c *codex) settle(b *builder) {
	if b.cur == nil {
		return
	}
	b.cur.Input = max(0, (c.last.Input-c.last.Cached)-(c.start.Input-c.start.Cached))
	b.cur.CacheRead = max(0, c.last.Cached-c.start.Cached)
	b.cur.Output = max(0, c.last.Output-c.start.Output)
	b.cur.NoCacheWrite = true
}

func (c *codex) line(b *builder, raw []byte) {
	var l codexLine
	if json.Unmarshal(raw, &l) != nil {
		return
	}
	at := stamp(l.Timestamp)
	p := l.Payload
	switch {
	case l.Type == "session_meta":
		b.session = p.ID
	case l.Type == "turn_context" && p.Model != "":
		b.model = p.Model
		if b.cur != nil {
			b.cur.Model = p.Model
		}
	case l.Type == "event_msg" && p.Type == "user_message":
		c.settle(b)
		c.start = c.last
		b.begin(at, p.Message)
	case l.Type == "event_msg" && p.Type == "token_count" && p.Info != nil && p.Info.Total != nil:
		b.turn(at)
		c.last = *p.Info.Total
	}
	b.seen(at)
}

func (c *codex) close(b *builder) { c.settle(b) }

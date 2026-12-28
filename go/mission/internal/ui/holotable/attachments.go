package holotable

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
)

// AttachmentStore is the store side of `mission attachment get`: an
// attachment by id or SHA-256, and the path of its stored bytes.
type AttachmentStore interface {
	Attachment(ctx context.Context, ref string) (bus.Attachment, string, error)
}

const chipGlyph = "📎"

// filePick is a file action waiting for 1–9 to pick one of a message's files.
type filePick struct {
	act   action
	files []bus.Attachment
}

// fileDoneMsg settles a file action: a notice, or the stored path to yank.
type fileDoneMsg struct {
	flash, clip string
	err         error
}

func sizeText(n int64) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%d KB", (n+1<<9)>>10)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

// fileChip is one file as `📎 name · 12 KB` in at most w columns; a long name
// is cut first so the size stays.
func fileChip(name string, size int64, w int) string {
	tail := " · " + sizeText(size)
	if room := w - lg.Width(chipGlyph+" "+tail); room >= 4 {
		return chipGlyph + " " + ansi.Truncate(name, room, "…") + tail
	}
	return ansi.Truncate(chipGlyph+" "+name+tail, max(1, w), "…")
}

// chipRows lays chips out in w columns, two cells apart, wrapping chip by
// chip as the labels do.
func (m *Model) chipRows(chips []string, w int) []string {
	var rows []string
	cur := ""
	for _, c := range chips {
		if cur != "" && lg.Width(cur)+2+lg.Width(c) > w {
			rows, cur = append(rows, cur), ""
		}
		if cur != "" {
			cur += "  "
		}
		cur += c
	}
	if cur != "" {
		rows = append(rows, cur)
	}
	mu := m.pal.fg(m.pal.muted)
	for i, r := range rows {
		rows[i] = mu.Render(r)
	}
	return rows
}

// attachmentRows are a message's files, under its body.
func (m *Model) attachmentRows(files []bus.Attachment, w int) []string {
	chips := make([]string, len(files))
	for i, f := range files {
		chips[i] = fileChip(f.Name, f.Size, w)
	}
	return m.chipRows(chips, w)
}

func (m *Model) draftFileRow(files []bus.AttachmentInput, w int) string {
	var chips []string
	for _, f := range files {
		chips = append(chips, fileChip(f.Name, int64(len(f.Data)), w-4))
	}
	return fit("  "+m.pal.fg(m.pal.muted).Render(strings.Join(chips, "  ")+"  space X drops"), w)
}

// chipAt is which file of a message a click at col of content line hits:
// chips are the run of lines that begin with 📎 within the message that
// starts at start. -1 for none.
func chipAt(lines []string, start, line, col int) int {
	isChips := func(s string) bool { return strings.HasPrefix(strings.TrimLeft(s, " "), chipGlyph+" ") }
	if line < start || line >= len(lines) {
		return -1
	}
	s := ansi.Strip(lines[line])
	if !isChips(s) || col >= lg.Width(strings.TrimRight(s, " ")) {
		return -1
	}
	n := strings.Count(ansi.Strip(ansi.Truncate(lines[line], col+1, "")), chipGlyph)
	if n == 0 {
		return -1
	}
	for i := line - 1; i >= start; i-- {
		p := ansi.Strip(lines[i])
		if !isChips(p) {
			break
		}
		n += strings.Count(p, chipGlyph)
	}
	return n - 1
}

// selectedMsg is the message the menu acts on.
func (m *Model) selectedMsg() (bus.Message, bool) {
	id := m.selectedID()
	for _, msg := range m.thread {
		if msg.ID == id {
			return msg, true
		}
	}
	for _, it := range m.items {
		if it.msg.ID == id {
			return it.msg, true
		}
	}
	return bus.Message{}, false
}

// fileKey acts on the selected message's one file, or ask
// for 1–9 when it has several.
func (m *Model) fileKey(act action) tea.Cmd {
	msg, ok := m.selectedMsg()
	if !ok || len(msg.Attachments) == 0 {
		m.flash = "the selected message has no attachments"
		return nil
	}
	return m.pickFile(act, msg.Attachments)
}

func (m *Model) pickFile(act action, files []bus.Attachment) tea.Cmd {
	if len(files) == 1 {
		return m.fileAct(act, files[0])
	}
	verb := map[action]string{actOpenFile: "open", actYankFile: "yank", actViewFile: "view"}[act]
	if m.drawer() {
		var items []sheetItem
		for i, f := range files[:min(9, len(files))] {
			items = append(items, sheetItem{strconv.Itoa(i + 1), f.Name, func() tea.Cmd { return m.fileAct(act, f) }})
		}
		return m.choose(strings.ToUpper(verb[:1])+verb[1:]+" which file?", items...)
	}
	m.picking = &filePick{act: act, files: files}
	parts := []string{verb + ":"}
	for i, f := range files[:min(9, len(files))] {
		parts = append(parts, fmt.Sprintf("%d %s", i+1, f.Name))
	}
	m.flash = strings.Join(parts, "  ")
	return nil
}

// pickKey takes the key after a file picker: 1–9 picks, any other key
// closes it.
func (m *Model) enterPreview() (tea.Cmd, bool) {
	switch {
	case m.focus == PaneThread && m.threadOpen && m.view.kind != entryTasks:
	case m.focus == PaneMain && m.view.kind == entryChannel && m.mainCur < len(m.items) && m.items[m.mainCur].replies == 0 && m.items[m.mainCur].card == "":
	default:
		return nil, false
	}
	msg, ok := m.selectedMsg()
	if !ok || !m.thumbShown(msg.ID) {
		return nil, false
	}
	var files []bus.Attachment
	for _, p := range m.previewsOf(msg) {
		files = append(files, p.file)
	}
	if len(files) == 0 {
		return nil, false
	}
	return m.pickFile(actViewFile, files), true
}

func (m *Model) pickKey(msg tea.KeyPressMsg) tea.Cmd {
	p := m.picking
	m.picking = nil
	if i := int(msg.Code - '1'); msg.Mod == 0 && i >= 0 && i < min(9, len(p.files)) {
		return m.fileAct(p.act, p.files[i])
	}
	return nil
}

func (m *Model) fileAct(act action, f bus.Attachment) tea.Cmd {
	switch act {
	case actYankFile:
		return m.yankFile(f)
	case actViewFile:
		return m.viewFile(f)
	}
	return m.openFile(f)
}

func (m *Model) attachmentStore() (AttachmentStore, bool) {
	s, ok := m.store.(AttachmentStore)
	if !ok {
		m.flash = "this store keeps no attachment bytes"
	}
	return s, ok
}

// openFile copies the file's stored bytes to a cache path under its own
// name, so the opener can tell its type, and opens it with $MISSION_OPEN,
// else open on macOS and xdg-open elsewhere.
func (m *Model) openFile(f bus.Attachment) tea.Cmd {
	s, ok := m.attachmentStore()
	if !ok {
		return nil
	}
	ctx := m.ctx
	return func() tea.Msg {
		_, stored, err := s.Attachment(ctx, strconv.FormatInt(f.ID, 10))
		if err != nil {
			return fileDoneMsg{err: err}
		}
		path, err := materialize(stored, f)
		if err != nil {
			return fileDoneMsg{err: err}
		}
		if err := exec.Command(opener(), path).Run(); err != nil {
			return fileDoneMsg{err: fmt.Errorf("open %s: %w", f.Name, err)}
		}
		return fileDoneMsg{flash: "opened " + f.Name}
	}
}

func (m *Model) yankFile(f bus.Attachment) tea.Cmd {
	s, ok := m.attachmentStore()
	if !ok {
		return nil
	}
	ctx := m.ctx
	return func() tea.Msg {
		_, stored, err := s.Attachment(ctx, strconv.FormatInt(f.ID, 10))
		return fileDoneMsg{clip: stored, err: err}
	}
}

func (m *Model) fileDone(v fileDoneMsg) tea.Cmd {
	switch {
	case v.err != nil:
		m.flash = "✗ " + v.err.Error()
	case v.clip != "":
		return m.clip(v.clip)
	default:
		m.flash = v.flash
	}
	return nil
}

func opener() string {
	if o := os.Getenv("MISSION_OPEN"); o != "" {
		return o
	}
	if goruntime.GOOS == "darwin" {
		return "open"
	}
	return "xdg-open"
}

// materialize copies stored to <user cache>/mission/attachments/SHA/NAME,
// once.
func materialize(stored string, f bus.Attachment) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dst := filepath.Join(cache, "mission", "attachments", f.SHA256, filepath.Base(f.Name))
	if st, err := os.Stat(dst); err == nil && st.Size() == f.Size {
		return dst, nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", err
	}
	in, err := os.Open(stored)
	if err != nil {
		return "", err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".part-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	return dst, os.Rename(tmp.Name(), dst)
}

// attachFiles is /attach PATH...: each file joins the draft, or the first
// that cannot be read is a notice and the draft stays as written.
func (m *Model) attachFiles(name string, d *draft, paths []string) {
	if len(paths) == 0 {
		m.flash = "✗ /attach PATH: name a file"
		return
	}
	files := d.files
	for _, p := range paths {
		f, err := readAttachment(expandHome(p))
		if err == nil && len(files) >= bus.MaxAttachments {
			err = fmt.Errorf("a message carries at most %d files", bus.MaxAttachments)
		}
		if err != nil {
			m.flash = "✗ /attach: " + err.Error()
			return
		}
		files = append(files, f)
	}
	d.files = files
	m.flash = ""
	m.setDraftText(name, "")
}

func (m *Model) fileDraft() (string, *draft) {
	name := m.mainKey
	if m.focus == PaneThread {
		name = m.threadKey
	}
	if d := m.drafts[name]; d != nil && len(d.files) > 0 {
		return name, d
	}
	return "", nil
}

func (m *Model) dropFile() {
	if name, d := m.fileDraft(); d != nil {
		d.files = d.files[:len(d.files)-1]
		m.tidy(name)
	}
}

func expandHome(p string) string {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return p
}

// fileCands completes the path being typed after /attach: the entries of
// its directory that start with its last part, a directory with a /.
func fileCands(token string) []cand {
	dir, base := "", token
	if i := strings.LastIndex(token, "/"); i >= 0 {
		dir, base = token[:i+1], token[i+1:]
	}
	read := expandHome(dir)
	if read == "" {
		read = "."
	}
	entries, _ := os.ReadDir(read)
	var out []cand
	for _, e := range entries {
		n := e.Name()
		if !strings.HasPrefix(n, base) || strings.HasPrefix(n, ".") && !strings.HasPrefix(base, ".") {
			continue
		}
		if e.IsDir() {
			n += "/"
		}
		out = append(out, cand{insert: dir + n, file: true})
		if len(out) == 50 {
			break
		}
	}
	return out
}

func readAttachment(path string) (bus.AttachmentInput, error) {
	st, err := os.Stat(path)
	if err == nil && st.Size() > bus.MaxAttachmentSize {
		return bus.AttachmentInput{}, fmt.Errorf("%w: %s is %d bytes; the limit is %d", bus.ErrTooLarge, path, st.Size(), bus.MaxAttachmentSize)
	}
	if st, err = os.Lstat(path); err != nil {
		return bus.AttachmentInput{}, err
	}
	if !st.Mode().IsRegular() {
		return bus.AttachmentInput{}, fmt.Errorf("not a regular file: %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return bus.AttachmentInput{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, bus.MaxAttachmentSize+1))
	if len(data) > bus.MaxAttachmentSize {
		return bus.AttachmentInput{}, fmt.Errorf("file exceeds %d bytes", bus.MaxAttachmentSize)
	}
	if err != nil {
		return bus.AttachmentInput{}, err
	}
	return bus.AttachmentInput{Name: filepath.Base(path), Data: data}, nil
}

package holotable

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"

	"mission.local/prototype/internal/domain/mission"
)

const (
	formName = iota
	formRepo
	formTakes
	formLabel
)

type projForm struct {
	name, label textinput.Model
	row, repo   int
	labelled    bool
	busy        bool
	note        string
}

type projMadeMsg struct {
	made []string
	err  error
}

func (m *Model) formInput(placeholder string) textinput.Model {
	in := textinput.New()
	in.SetStyles(m.filter.Styles())
	in.Prompt, in.Placeholder = "", placeholder
	in.SetWidth(max(10, m.projFormW()-16))
	return in
}

func (m *Model) startProjForm() tea.Cmd {
	if len(m.book.Repos) == 0 {
		m.flash = "a project groups a repo's missions, and no repo is registered: mission repo add"
		return nil
	}
	f := &projForm{name: m.formInput("a name for the sidebar"), label: m.formInput("project:name")}
	if r, ok := m.projRow(); ok {
		repo := r.repo
		if head, _, isMission := missionParts(r.path); isMission {
			repo = head
		}
		if r.project != nil {
			repo = r.project.Repo
		}
		f.repo = max(0, slices.Index(m.book.Repos, repo))
		if r.path == "" && r.project == nil {
			f.name.SetValue(r.name)
			f.name.CursorEnd()
		}
	}
	m.projForm = f
	return f.name.Focus()
}

func (m *Model) projDraft() mission.Project {
	f := m.projForm
	p := mission.Project{Name: strings.TrimSpace(f.name.Value()), Repo: m.book.Repos[f.repo]}
	if f.labelled {
		p.Label = strings.TrimSpace(f.label.Value())
	}
	return p
}

func (m *Model) projFormKey(msg tea.KeyPressMsg) tea.Cmd {
	f := m.projForm
	k := msg.String()
	switch k {
	case "ctrl+c":
		return tea.Quit
	case "esc":
		m.projForm = nil
		return nil
	}
	if f.busy {
		return nil
	}
	f.note = ""
	rows := formLabel
	if f.labelled {
		rows++
	}
	switch k {
	case "enter":
		return m.saveProjForm()
	case "tab", "down":
		return m.focusFormRow((f.row + 1) % rows)
	case "shift+tab", "up":
		return m.focusFormRow((f.row + rows - 1) % rows)
	}
	var cmd tea.Cmd
	switch f.row {
	case formName:
		f.name, cmd = f.name.Update(msg)
	case formLabel:
		if hint := m.labelHint(); k == "right" && hint != "" && f.label.Position() == len([]rune(f.label.Value())) {
			f.label.SetValue(hint)
			f.label.CursorEnd()
			return nil
		}
		f.label, cmd = f.label.Update(msg)
	case formRepo:
		n := len(m.book.Repos)
		switch k {
		case "right", "l", "space":
			f.repo = (f.repo + 1) % n
		case "left", "h":
			f.repo = (f.repo + n - 1) % n
		}
	case formTakes:
		switch k {
		case "right", "l", "space", "left", "h":
			f.labelled = !f.labelled
		}
	}
	return cmd
}

func (m *Model) focusFormRow(row int) tea.Cmd {
	f := m.projForm
	f.row = row
	f.name.Blur()
	f.label.Blur()
	switch row {
	case formName:
		return f.name.Focus()
	case formLabel:
		return f.label.Focus()
	}
	return nil
}

func (m *Model) saveProjForm() tea.Cmd {
	f, p := m.projForm, m.projDraft()
	switch {
	case p.Name == "":
		f.note = "give it a name"
		return m.focusFormRow(formName)
	case f.labelled && p.Label == "":
		f.note = "give the label its missions carry, such as project:missions"
		return m.focusFormRow(formLabel)
	}
	if err := mission.CheckNewProject(p, m.book.Projects); err != nil {
		f.note = err.Error()
		return nil
	}
	f.busy = true
	return m.createProjects([]mission.Project{p})
}

func (m *Model) createProjects(ps []mission.Project) tea.Cmd {
	ctx, src := m.ctx, m.projects
	return func() tea.Msg {
		var out projMadeMsg
		for _, p := range ps {
			if out.err = src.Create(ctx, p); out.err != nil {
				break
			}
			out.made = append(out.made, p.Name)
		}
		return out
	}
}

func (m *Model) applyMade(v projMadeMsg) tea.Cmd {
	if v.err != nil {
		note := v.err.Error()
		if len(v.made) > 0 {
			note = "added " + strings.Join(v.made, ", ") + ", then: " + note
		}
		switch {
		case m.projForm != nil:
			m.projForm.busy, m.projForm.note = false, note
		case m.projImport != nil:
			m.projImport.busy, m.projImport.note = false, note
		default:
			m.flash = note
		}
		return m.loadBook()
	}
	m.projForm, m.projImport = nil, nil
	m.projMade = v.made[0]
	m.flash = "added " + strings.Join(v.made, ", ")
	return m.loadBook()
}

func (m *Model) showMade() {
	if m.projMade == "" {
		return
	}
	for i, r := range m.projRows() {
		if r.path == "" && r.section == projectKey(m.projMade) {
			m.projCur = i
		}
	}
	m.projMade = ""
}

type facetCount struct {
	label string
	n     int
}

func (m *Model) repoFacets(repo string) []facetCount {
	counts := map[string]int{}
	for path, labels := range m.book.Labels {
		if r, _, ok := missionParts(path); !ok || r != repo {
			continue
		}
		for k, v := range labels {
			if k != mission.LinearFacet {
				counts[k+":"+v]++
			}
		}
	}
	var out []facetCount
	for label, n := range counts {
		if (mission.Project{Name: "x", Repo: repo, Label: label}).Validate() == nil {
			out = append(out, facetCount{label, n})
		}
	}
	slices.SortFunc(out, func(a, b facetCount) int { return cmp.Or(cmp.Compare(b.n, a.n), cmp.Compare(a.label, b.label)) })
	return out
}

func (m *Model) labelHint() string {
	typed := m.projForm.label.Value()
	for _, f := range m.repoFacets(m.book.Repos[m.projForm.repo]) {
		if strings.HasPrefix(f.label, typed) && f.label != typed {
			return f.label
		}
	}
	return ""
}

func (m *Model) movesTo(p mission.Project) (n int, from []string) {
	next := append(slices.Clone(m.book.Projects), p)
	for path, labels := range m.book.Labels {
		repo, _, _ := missionParts(path)
		if to, ok := mission.ProjectFor(next, repo, labels); !ok || to != p {
			continue
		}
		n++
		if was, ok := mission.ProjectFor(m.book.Projects, repo, labels); ok && !slices.Contains(from, was.Name) {
			from = append(from, was.Name)
		}
	}
	slices.Sort(from)
	return n, from
}

func (m *Model) projFormW() int { return min(m.width-2, 72) }

func (m *Model) projFormBox() string {
	f := m.projForm
	w := m.projFormW()
	in := w - 4
	muted, text := m.pal.fg(m.pal.muted), m.pal.fg(m.pal.text)
	row := func(i int, label, value string) string {
		cursor := "  "
		if f.row == i {
			cursor = m.pal.fg(m.pal.insert).Render("▸ ")
		}
		return fit(cursor+muted.Render(fit(label, 8))+value, in)
	}
	choice := func(i int, value string) string {
		if f.row != i {
			return text.Render(value)
		}
		return muted.Render("‹ ") + m.pal.fg(m.pal.title).Bold(true).Render(value) + muted.Render(" ›")
	}
	p := m.projDraft()
	takes := "every mission in the repo"
	if f.labelled {
		takes = "missions with a label"
	}
	body := []string{
		row(formName, "Name", f.name.View()),
		row(formRepo, "Repo", choice(formRepo, p.Repo)),
		row(formTakes, "Takes", choice(formTakes, takes)),
	}
	if f.labelled {
		body = append(body, row(formLabel, "Label", f.label.View()))
		complete := ""
		if f.row == formLabel {
			complete = m.labelHint()
		}
		first, known := "", []string{}
		for _, c := range m.repoFacets(p.Repo) {
			if entry := fmt.Sprintf("%s (%d)", c.label, c.n); c.label == complete {
				first = entry
			} else {
				known = append(known, entry)
			}
		}
		hint := "in use: " + strings.Join(known, " · ")
		switch {
		case first != "":
			hint = "→ " + strings.Join(append([]string{first}, known...), " · ")
		case len(known) == 0:
			hint = "no mission in " + p.Repo + " has a label yet"
		}
		body = append(body, fit("          "+muted.Render(hint), in))
	}
	body = append(body, "", fit(m.projFormStatus(p), in), "")
	body = append(body, m.hintRows(in, true, "  ", m.projFormHints()...)...)
	return m.box(w, len(body)+2, "New project", strings.Join(body, "\n"), true)
}

func (m *Model) projFormHints() []string {
	hints := []string{"enter", "create", "tab", "next"}
	if row := m.projForm.row; row == formRepo || row == formTakes {
		hints = append(hints, "← →", "change")
	}
	return append(hints, "esc", "cancel")
}

func (m *Model) projFormStatus(p mission.Project) string {
	f := m.projForm
	muted := m.pal.fg(m.pal.muted)
	switch {
	case f.busy:
		return muted.Render("creating…")
	case f.note != "":
		return m.pal.fg(m.pal.alert).Render(f.note)
	case f.labelled && p.Label == "":
		return ""
	}
	for _, e := range m.book.Projects {
		if e.Repo == p.Repo && e.Label == p.Label {
			return m.pal.fg(m.pal.warn).Render("! " + e.Name + " already takes those missions")
		}
	}
	n, from := m.movesTo(p)
	line := plural(n, "mission goes", "missions go") + " here now"
	if len(from) > 0 {
		line += ", from " + strings.Join(from, " and ")
	}
	return muted.Render(line)
}

type projImport struct {
	list    []mission.TrackerProject
	marked  map[int]bool
	cur     int
	loading bool
	busy    bool
	note    string
}

type projImportMsg struct {
	ask  *projImport
	list []mission.TrackerProject
	err  error
}

func (m *Model) startProjImport() tea.Cmd {
	ask := &projImport{loading: true, marked: map[int]bool{}}
	m.projImport = ask
	ctx, src := m.ctx, m.projects
	return func() tea.Msg {
		list, err := src.TrackerProjects(ctx)
		return projImportMsg{ask: ask, list: list, err: err}
	}
}

func (m *Model) applyImportList(v projImportMsg) {
	v.ask.loading, v.ask.list = false, v.list
	if v.err != nil {
		v.ask.note = v.err.Error()
	}
}

func (m *Model) projImportKey(msg tea.KeyPressMsg) tea.Cmd {
	p := m.projImport
	k := msg.String()
	switch k {
	case "ctrl+c":
		return tea.Quit
	case "esc", "q":
		m.projImport = nil
		return nil
	}
	if p.busy || p.loading || len(p.list) == 0 {
		return nil
	}
	p.note = ""
	fresh := func(i int) bool { _, had := p.list[i].ImportedAs(m.book.Projects); return !had }
	switch k {
	case "j", "down":
		p.cur = min(p.cur+1, len(p.list)-1)
	case "k", "up":
		p.cur = max(p.cur-1, 0)
	case "g":
		p.cur = 0
	case "G":
		p.cur = len(p.list) - 1
	case "space", "x":
		if !fresh(p.cur) {
			p.note = p.list[p.cur].Name + " is imported already"
			return nil
		}
		p.marked[p.cur] = !p.marked[p.cur]
		p.cur = min(p.cur+1, len(p.list)-1)
	case "a", "n":
		for i := range p.list {
			p.marked[i] = k == "a" && fresh(i)
		}
	case "enter":
		next := m.importing()
		if len(next) == 0 {
			p.note = p.list[p.cur].Name + " is imported already"
			return nil
		}
		p.busy = true
		return m.createProjects(next)
	}
	return nil
}

func (m *Model) importing() []mission.Project {
	p := m.projImport
	taken := slices.Clone(m.book.Projects)
	var out []mission.Project
	add := func(i int) {
		t := p.list[i]
		if _, had := t.ImportedAs(taken); had {
			return
		}
		next := mission.Project{Name: mission.FreeProjectName(t.Name, taken), Repo: t.Repo, Label: t.Label}
		taken, out = append(taken, next), append(out, next)
	}
	for i := range p.list {
		if p.marked[i] {
			add(i)
		}
	}
	if len(out) == 0 {
		add(p.cur)
	}
	return out
}

func (m *Model) allNoneHints() []string {
	if m.drawer() {
		return []string{"a", "all", "n", "none"}
	}
	return []string{"a/n", "all/none"}
}

func (m *Model) projImportHints() []string {
	p := m.projImport
	if len(p.list) > 0 && !p.busy {
		if next := m.importing(); len(next) > 0 {
			hints := append([]string{"enter", fmt.Sprintf("import %d", len(next)), "space", "mark"}, m.allNoneHints()...)
			return append(hints, "esc", "close")
		}
	}
	return []string{"esc", "close"}
}

func (m *Model) importWindow() (from, room int) {
	room = max(1, m.height-10)
	return max(0, min(m.projImport.cur-room/2, len(m.projImport.list)-room)), room
}

func (m *Model) projImportBox() string {
	p := m.projImport
	w := min(m.width-2, 84)
	in := w - 4
	muted, text, faint := m.pal.fg(m.pal.muted), m.pal.fg(m.pal.text), m.pal.fg(m.pal.faint)
	var body []string
	switch {
	case p.loading:
		body = append(body, muted.Render("reading Linear…"))
	case len(p.list) == 0 && p.note == "":
		body = append(body, muted.Render("No Linear project belongs to a registered repo."),
			muted.Render("mission repo add NAME --tracker linear --linear-team KEY links a team."))
	}
	nameW := 0
	for _, t := range p.list {
		nameW = max(nameW, lg.Width(t.Name))
	}
	nameW = min(nameW, max(12, in/2))
	from, room := m.importWindow()
	for i := from; i < min(len(p.list), from+room); i++ {
		t := p.list[i]
		cursor, mark, name := "  ", muted.Render("[ ] "), text.Render(fit(t.Name, nameW))
		if i == p.cur {
			cursor = m.pal.fg(m.pal.insert).Render("▸ ")
		}
		detail := t.Team + " · " + t.Status + " · into " + t.Repo
		if as, had := t.ImportedAs(m.book.Projects); had {
			mark, name, detail = faint.Render(" ✓  "), faint.Render(fit(t.Name, nameW)), "imported as "+as.Name
		} else if p.marked[i] {
			mark = m.pal.fg(m.pal.accent).Render("[x] ")
		}
		body = append(body, fit(cursor+mark+name+"  "+muted.Render(detail), in))
	}
	if len(p.list) > room {
		body = append(body, faint.Render(fmt.Sprintf("%d of %d", p.cur+1, len(p.list))))
	}
	if len(p.list) > 0 && !p.busy {
		status := ""
		if next := m.importing(); len(next) > 0 {
			status = "adds " + next[0].Name
			if len(next) > 1 {
				status += fmt.Sprintf(" and %d more", len(next)-1)
			}
			status += " · nothing is written to Linear"
		}
		if status != "" {
			body = append(body, "", fit(muted.Render(status), in))
		}
	}
	if p.busy {
		body = append(body, "", muted.Render("importing…"))
	}
	if p.note != "" {
		body = append(body, "", fit(m.pal.fg(m.pal.alert).Render(p.note), in))
	}
	body = append(append(body, ""), m.hintRows(in, true, "  ", m.projImportHints()...)...)
	return m.box(w, len(body)+2, "Import from Linear", strings.Join(body, "\n"), true)
}

type DemoProjects struct {
	mu       sync.Mutex
	projects []mission.Project
}

func NewDemoProjects() *DemoProjects {
	return &DemoProjects{projects: []mission.Project{{Name: "Missions", Repo: "dotfiles", Label: "project:missions"}, {Name: "dotfiles", Repo: "dotfiles"}}}
}

func (d *DemoProjects) Book(context.Context) (ProjectBook, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	missions := mission.Labels{"project": "missions"}
	return ProjectBook{
		Projects: slices.Clone(d.projects),
		Repos:    []string{"dotfiles", "sandbox"},
		Labels:   map[string]mission.Labels{"m/dotfiles/bus-store": missions, "m/dotfiles/holotable-comms": missions},
		Status:   map[string]string{"m/dotfiles/bus-store": string(mission.StatusRunning), "m/dotfiles/holotable-comms": string(mission.StatusSucceeded)},
	}, nil
}

func (d *DemoProjects) Create(_ context.Context, p mission.Project) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := mission.CheckNewProject(p, d.projects); err != nil {
		return err
	}
	d.projects = append(d.projects, p)
	return nil
}

func (d *DemoProjects) TrackerProjects(context.Context) ([]mission.TrackerProject, error) {
	return []mission.TrackerProject{
		{Repo: "sandbox", Team: "LAB", ID: "soc2", Name: "SOC2 Type I", Status: "In Progress", Label: mission.LinearLabel("soc2")},
		{Repo: "sandbox", Team: "LAB", ID: "billing", Name: "Billing & invoices", Status: "Planned", Label: mission.LinearLabel("billing")},
	}, nil
}

// Package holotable is the mission chat TUI: a Bubble Tea v2 program over the
// bus port. It reads and writes only through bus.Store and never sees SQL.
package holotable

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"time"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"

	"mission.local/prototype/internal/ports/bus"
)

// Pane is one focusable region of the frame.
type Pane int

const (
	PaneSidebar Pane = iota
	PaneMain
	PaneThread
)

func (p Pane) String() string {
	return [...]string{"sidebar", "main", "thread"}[p]
}

// Mode is the vim-style input mode shown in the status bar.
type Mode int

const (
	ModeNormal Mode = iota
	ModeInsert
	ModeFilter // typing a / filter
	ModeJump   // picking from the / list or the g a profiles
	ModeLabel  // typing a label to toggle on the selected message
)

func (m Mode) String() string {
	switch m {
	case ModeInsert:
		return "INSERT"
	case ModeFilter:
		return "FILTER"
	case ModeJump:
		return "JUMP"
	case ModeLabel:
		return "LABEL"
	}
	return "NORMAL"
}

type entryKind int

const (
	entryInbox entryKind = iota
	entryChannel
	entryGroup        // a section header (Channels, or a repo); folds
	entryHeading      // a blank line; never selected
	entryTasks        // board's task view over mission steps
	entryThreads      // threads with replies newer than the actor's last view
	entryFollowThread // a followed thread, path is its root id
	entryScheduled
	entryProjects
	entryClones
	entryMissions
	entryTickets
	entryCommsMission
	entryNotes
)

// sideRow is one sidebar line. Inbox, Tasks, channels and section
// headers are selectable; blank lines are not. A section header's path is
// its fold key.
type sideRow struct {
	kind     entryKind
	label    string
	path     string
	unread   int64
	foldable bool // a section header
	folded   bool
	count    int // a plain count at the right edge (open tasks); 0 shows none
	private  bool
	followed bool
	archived bool
	finished bool
	status   string
	waiting  int
}

func (r sideRow) selectable() bool { return r.kind != entryHeading }

// view is what the main pane shows: inbox, tasks, or one channel.
type view struct {
	kind entryKind
	path string
}

// Location names a view the way the status bar shows it.
func (v view) Location() string {
	switch v.kind {
	case entryInbox:
		return "inbox"
	case entryTasks:
		return "tasks"
	case entryThreads:
		return "tags"
	case entryFollowThread:
		return "thread " + v.path
	case entryScheduled:
		return "scheduled"
	case entryProjects:
		return "projects"
	case entryClones:
		return "clones"
	case entryMissions:
		return "missions"
	case entryTickets:
		return "tickets"
	case entryNotes:
		return "notes " + v.path
	case entryChannel:
		return "#" + v.path
	}
	return "loading…"
}

func (r sideRow) view() view { return view{kind: r.kind, path: r.path} }

// item is one main-pane row. In a channel it is a thread root with its reply
// count, last reply time, the reply authors, and the ids of replies by other
// actors; in the inbox it carries the delivery reason.
type item struct {
	msg          bus.Message
	replies      int
	lastReply    time.Time
	participants []string // reply authors, in order of their first reply
	others       []int64  // replies by other actors, for the unread count
	reason       string
	unread       bool
	unseen       int // unread replies in a Threads row
	watched      bool
	quoted       map[int64]bus.Message
	card         string
	stub         bool
}

// posted is one message of the open channel: enough to decide how far the
// read position may advance.
type posted struct {
	id     int64
	author string
	reply  bool
}

// Store results arrive as messages, so a slow store never blocks a key, and
// live updates arrive the same way.
type (
	startMsg struct {
		head, rev int64
		err       error
	}
	sidebarMsg struct {
		seq      int
		channels []bus.Channel // Unread is the count of unread roots by others
		unread   int
		// threadIDs are the unread inbox entries with reason thread, by
		// message id, and threads how many threads they fall in.
		threadIDs     []int64
		threads       int
		watches       []bus.FollowTarget
		watchedUnread map[int64]int64
		snoozed       int
		wake          time.Time
		// counts is the root-unread cache the answer was computed with.
		counts map[string]rootCount
		err    error
	}
	itemsMsg struct {
		seq     int
		loc     string
		refresh bool // a live re-read: keep the selection and scroll
		items   []item
		readPos int64    // the actor's read position in the channel
		posts   []posted // every message of the channel, in id order
		err     error
	}
	threadMsg struct {
		seq     int
		id      int64
		refresh bool
		msgs    []bus.Message
		err     error
	}
	// liveMsg is the answer of the port's WaitRev: the store's new change
	// cursor and message head.
	liveMsg struct {
		head, rev int64
		err       error
	}
	liveRetryMsg struct{}
	stateMsg     struct {
		state actorState
		err   error
	}
	savedMsg  struct{ err error }
	markedMsg struct {
		path string
		id   int64
		err  error
	}
)

// liveRetry is how long a failed Wait rests before it is tried again.
const liveRetry = time.Second

// Model is the holotable program state.
type Model struct {
	ctx       context.Context
	store     bus.Store
	actor     string
	statePath string
	// live runs the port's Wait to follow other writers. Tests that step the
	// model by hand turn it off, since Wait blocks until a post arrives.
	live bool
	head int64
	rev  int64

	width, height int
	rows          int
	dark          bool
	pal           palette

	mode       Mode
	focus      Pane
	threadOpen bool
	threadMax  bool
	// motion eases the drawer, the thread pane and long messages; Render
	// and hitAt read only its current values.
	motion             motion
	help               bool
	helpOff            int    // first help body row shown when the table is taller than the terminal
	flash              string // a one-key notice in the status bar
	picking            *filePick
	keyboard           Keyboard
	keyboardOn, tapped bool
	dropAsked          bool

	channels       []bus.Channel
	projects       ProjectSource
	book           ProjectBook
	bookSeen       map[string]bool
	showArchived   bool
	showFinished   map[string]bool
	archiving      *archiveAsk
	projMarks      map[string]bool
	projMade       string
	projForm       *projForm
	projImport     *projImport
	projCur        int
	listed         bool // the channel list has arrived at least once
	inbox          int
	watches        []bus.FollowTarget
	watchedUnread  map[int64]int64
	inboxUnread    bool
	inboxReason    string
	notifications  notificationSettings
	mentionPending bool // live delivery before the startup settings load finishes
	// threadsUnread is the Threads entry's count; threadInbox holds the
	// unread thread inbox entries, which drawing a reply marks read.
	threadsUnread int
	threadInbox   map[int64]bool
	// rootCounts caches each channel's root-unread count by its read
	// position and newest message, so a refresh re-reads only channels
	// that changed.
	rootCounts map[string]rootCount
	folded     map[string]bool
	// stateLoaded is set once the saved state has been read (or failed to
	// be), so the first view can be the saved last channel. last is the
	// channel last opened, as saved.
	stateLoaded bool
	last        string
	// lastView is the kind of view last opened, as saved: viewKey's name.
	lastView string
	// msgChips are the / filter on a message view; changing view drops them.
	msgChips []chip
	// jump is the open / or g a list.
	jump *jumpList
	// labeling is the message the L prompt toggles a label on.
	labeling int64
	side     []sideRow
	sideCur  int // selected row in side
	seg      int
	opened   bool
	view     view // the main pane's view

	items   []item
	loading bool
	mainCur int
	// Reading: a channel's read position advances to N only when every
	// message with id <= N is seen. A root is seen once its header shows in
	// the main pane, a reply once it shows in the thread pane; the actor's
	// own posts and anything at or below the stored position count as seen.
	posts    []posted
	seenBase int64
	seenSet  map[int64]bool
	openBase int64 // the read position when the channel opened
	// newFrom is the root the New divider sits above, 0 for none. It is set
	// from the read position the channel opened with, and stays put while
	// the channel is open; a live post adds one only when it arrives out of
	// sight, not while the newest message is on screen.
	newFrom int64
	// engaged is set once the actor opens the view, with enter or by moving
	// focus off the sidebar; moving the sidebar cursor only previews a
	// channel, which marks nothing until then.
	engaged bool
	// arrivedMain and arrivedThread are live posts that arrived below the
	// visible rows while the pane was not at its bottom: "↓ N new".
	arrivedMain, arrivedThread map[int64]bool
	marked                     int64 // the read position stored, or being stored

	// The header line of each main-pane item and thread message, so observe
	// can tell which are on screen, and the rendered lines of each pane.
	mainStarts, threadStarts                        []int
	sideContent, mainContent, threadText, threadPin []string

	// seq numbers store requests; each answer kind keeps the newest seq it
	// applied, and an older answer that finishes late is dropped.
	seq                              int
	sideSeq, itemsSeq, threadSeqDone int

	thread    []bus.Message
	threadID  int64 // the message whose thread is wanted
	threadCur int

	sideVP, mainVP, threadVP viewport.Model
	composer                 textarea.Model
	// reply is the thread pane's Reply composer; replying is set while
	// insert mode writes into it rather than the channel's composer.
	reply    textarea.Model
	replying bool
	// drafts are the unsent posts by channel ("#path") and by thread
	// ("^root"); mainKey and threadKey name the ones the composer and the
	// Reply composer show. comp is the open completion list, compOff the
	// token esc closed it on, and actors the actors it completes over.
	drafts             map[string]*draft
	mainKey, threadKey string
	out                []*outgoing
	sentFrom           string
	quitting           bool
	rendered           map[renderKey][]string
	// mainFit and replyFit are what each composer was last sized for.
	mainFit, replyFit string
	comp              *completion
	compOff           string
	picked            bool // the last key picked a completion
	actors            []bus.Actor
	// posted is the actor's last post, selected once a read brings it in.
	posted       int64
	mainRowLines int      // average lines per main-pane row, for paging
	taskHead     string   // the tasks list's column headers, set by taskLines
	taskCols     taskCols // the tasks list's column widths, set by taskLines

	// pinned holds e's pins: a long message kept expanded (true) or
	// collapsed (false) whether or not it is selected.
	pinned map[int64]bool

	// errs holds the last error of each source. An answer sets or clears only
	// its own source, so a good thread load never hides a failed channel read.
	errs [numSources]error

	// The tasks view. tasks are the chips' matches in every state; the tab is
	// applied as rows are drawn, since a lapsing lease moves a task between
	// tabs with no event. allTasks feed the sidebar count and the needs.
	msn     missionsState
	comms   commsState
	tickets ticketsState

	tasksSrc    TaskSource
	tasksNone   string
	tasks       []Task
	allTasks    []Task
	tasksLoaded bool
	taskTab     int
	taskChips   []chip
	taskRows    []Task // the tab's rows, settled by sync
	taskSel     string // the selected task's id
	// taskOut is the open card's task while the tab or the chips leave it
	// out: it stays listed, muted, with outNote, so the highlight and the
	// card never disagree.
	taskOut, outNote string
	// outFor is the task outNote was set for, and noteSeq the task load a
	// filter change asked for: until that load lands, the note stays.
	outFor        string
	noteSeq       int
	detail        taskDetail
	tasksSeqDone  int
	detailSeqDone int
	tasksVersion  int64
	// ticking is set while the one countdown tick is pending; tick makes it,
	// and tests swap in a recorder.
	ticking bool
	tick    func(time.Duration, func(time.Time) tea.Msg) tea.Cmd

	// The / filter input.
	filter textinput.Model
	// wantSel selects a root when a channel opens from a link; wantOpen also
	// opens its thread.
	wantSel  int64
	wantOpen bool
	// history is the g o stack of places left, newest last. navFrom is
	// the place a navigating key left, recorded once Update settles.
	history    []place
	navFrom    place
	navigating bool
	// backTo is a place g o is going back to, restored once its rows
	// load; wantReply and wantThreadOff restore its thread's selection and
	// scroll once the thread loads.
	backTo    *place
	wantReply int64
	found     *found
	// wantMainAt and wantThreadAt are where on screen to put the selection
	// once the pane's rows are drawn: the selected row's distance from the
	// pane's top, which survives a divider added or gone above it. sync
	// applies them, then keeps the selection visible. mainSelAt and
	// threadSelAt are that distance now.
	wantMainAt, wantThreadAt *int
	mainSelAt, threadSelAt   int
	// mainHead is the main pane's header lines, settled by sync.
	mainHead []string
	// at is the clock sync read, so every countdown in a frame agrees.
	at time.Time

	gest                 recognizer
	pendingTap           *pendingTap
	actions              *actionSheet
	longIDs              map[int64]bool
	raw                  map[int64]bool
	freeMain, freeThread *int
	dragBase             *int
	keepBottom           bool

	editing     *editing
	confirmDel  int64
	runPick     *runPick
	decisions   *decisionFloat
	commands    CommandRunner
	typers      []bus.Typer
	addressees  map[spot]string
	spin        int
	spinTicking bool
	typedAt     time.Time
	typedWhere  string
	schedules   []bus.Schedule
	notes       notesState
	schedEdit   *schedEdit
	snoozing    int64
	snoozed     int
	wakeAt      time.Time

	checkpoints Checkpoints
	agents      Agents
	clones      clonesState
	deciding    *deciding
	taskRunner  TaskRunner
	acting      *taskMove
	taskBusy    bool

	gfx    graphics
	rich   richState
	viewer *viewer
}

// source names who owns an error shown in the status bar.
type source int

const (
	srcSidebar source = iota
	srcItems
	srcThread
	srcLive
	srcRead
	srcState
	srcTasks
	srcDetail
	srcFollow
	srcNotify
	srcSchedules
	srcProjects
	srcMissions
	srcMissionEdit
	srcTickets
	numSources
)

// Err is the first outstanding error, in source order, or nil.
func (m *Model) Err() error {
	for _, err := range m.errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// New builds the model for actor over s. It touches no store and no file:
// Init loads the fold state, the sidebar, and the first view, #general when
// it exists, and starts following the store.
func New(ctx context.Context, s bus.Store, actor string, opts ...Option) *Model {
	m := &Model{ctx: ctx, store: s, actor: actor, live: true, width: 80, height: 24, dark: true,
		focus: PaneSidebar, folded: map[string]bool{}, mainRowLines: 3, seenSet: map[int64]bool{}, tick: tea.Tick,
		threadInbox: map[int64]bool{}, arrivedMain: map[int64]bool{}, arrivedThread: map[int64]bool{},
		drafts: map[string]*draft{}, addressees: map[spot]string{}, motion: newMotion(), gest: newRecognizer(), longIDs: map[int64]bool{}, raw: map[int64]bool{}}
	m.filter = textinput.New()
	m.filter.Prompt = "/ "
	m.gfx = graphics{truecolor: true}
	for _, o := range opts {
		o(m)
	}
	m.statePath, m.errs[srcState] = StatePath()
	m.sideVP, m.mainVP, m.threadVP = viewport.New(), viewport.New(), viewport.New()
	m.composer, m.reply = newComposer("Message"), newComposer("Reply…")
	m.setPalette(true)
	m.sync()
	return m
}

// Run opens the holotable on the terminal until the user quits or ctx ends.
func Run(ctx context.Context, s bus.Store, actor string, opts ...Option) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel() // ends the pending Wait before the caller closes the store
	opts = append([]Option{WithGraphics(os.Getenv, tmuxClientTerm)}, opts...)
	m := New(ctx, s, actor, opts...)
	_, err := tea.NewProgram(m, tea.WithContext(ctx), tea.WithFilter(holdQuit)).Run()
	if clean := m.KittyCleanup(); clean != "" {
		os.Stdout.WriteString(clean)
	}
	return err
}

func (m *Model) setPalette(dark bool) {
	m.dark, m.pal = dark, newPalette(dark)
	if m.viewer != nil {
		m.viewer.linesOf = false
	}
	st := textarea.DefaultStyles(dark)
	st.Cursor.Blink = false
	for _, s := range []*textarea.StyleState{&st.Focused, &st.Blurred} {
		s.CursorLine = lg.NewStyle()
		s.Base = lg.NewStyle()
		s.Placeholder = lg.NewStyle().Foreground(m.pal.grey2) // on the composer's fill
		s.Text = lg.NewStyle().Foreground(m.pal.text)
	}
	st.Focused.Prompt = lg.NewStyle().Foreground(m.pal.insert)
	st.Blurred.Prompt = lg.NewStyle().Foreground(m.pal.faint)
	m.composer.SetStyles(st)
	m.reply.SetStyles(st)
	fs := textinput.DefaultStyles(dark)
	fs.Cursor.Blink = false
	fs.Focused.Prompt = lg.NewStyle().Foreground(m.pal.insert)
	fs.Focused.Text = lg.NewStyle().Foreground(m.pal.text)
	fs.Focused.Placeholder = lg.NewStyle().Foreground(m.pal.grey2)
	m.filter.SetStyles(fs)
}

// Init asks the terminal for its background, loads the fold state, and reads
// the store's head, which starts the first loads and the live follow.
func (m *Model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, m.loadState(), m.start(), m.loadTasks(), m.watchTasks(), m.loadBook(), m.loadClones(), m.loadMissions(), m.watchMissions())
}

func (m *Model) start() tea.Cmd {
	ctx, s := m.ctx, m.store
	return func() tea.Msg {
		rev, err := s.Rev(ctx)
		if err != nil {
			return startMsg{err: err}
		}
		head, err := s.Head(ctx)
		return startMsg{head: head, rev: rev, err: err}
	}
}

// watch waits in the port until the store holds a change newer than after.
// The cursor is read before the first loads, so nothing changed after them
// is missed.
func (m *Model) watch(after int64) tea.Cmd {
	if !m.live {
		return nil
	}
	ctx, s := m.ctx, m.store
	return func() tea.Msg {
		rev, err := bus.WaitSending(ctx, s, after, s.WaitRev)
		if err != nil {
			return liveMsg{err: err}
		}
		head, err := s.Head(ctx)
		return liveMsg{head: head, rev: rev, err: err}
	}
}

func (m *Model) loadState() tea.Cmd {
	path, actor := m.statePath, m.actor
	if path == "" {
		return nil
	}
	return func() tea.Msg {
		st, err := loadActorState(path, actor)
		return stateMsg{state: st, err: err}
	}
}

func (m *Model) saveState() tea.Cmd {
	path, actor := m.statePath, m.actor
	if path == "" {
		return nil
	}
	m.pruneFolds()
	var folded []string
	for p, on := range m.folded {
		if on {
			folded = append(folded, p)
		}
	}
	slices.Sort(folded)
	st := actorState{Folded: folded, Last: m.last, View: m.lastView}
	return func() tea.Msg {
		return savedMsg{err: saveActorState(path, actor, st)}
	}
}

// pruneFolds drops fold keys that name no section of the channel list, so
// holotable.json never keeps a key for a repo that is gone. It reports
// whether any key was dropped. Before the list arrives it drops nothing.
func (m *Model) pruneFolds() bool {
	if !m.listed {
		return false
	}
	keys := map[string]bool{}
	for _, sec := range buildSections(m.channels, m.book) {
		keys[sec.Key] = true
	}
	keys[commsSection] = true
	pruned := false
	for k := range m.folded {
		if !keys[k] {
			delete(m.folded, k)
			pruned = true
		}
	}
	return pruned
}

func (m *Model) loadSidebar() tea.Cmd {
	m.seq++
	ctx, s, actor, seq, cache := m.ctx, m.store, m.actor, m.seq, m.rootCounts
	return func() tea.Msg {
		follows, err := s.Follows(ctx, actor)
		if err != nil {
			return sidebarMsg{seq: seq, err: err}
		}
		channels, err := ownChannels(ctx, s, actor, follows)
		if err != nil {
			return sidebarMsg{seq: seq, err: err}
		}
		counts, err := rootUnread(ctx, s, actor, channels, cache)
		if err != nil {
			return sidebarMsg{seq: seq, err: err}
		}
		inbox, err := chatInbox(ctx, s, bus.InboxQuery{Actor: actor, UnreadOnly: true})
		out := sidebarMsg{seq: seq, channels: channels, unread: len(inbox), counts: counts, err: err}
		if err != nil {
			return out
		}
		if out.watches, err = s.Watches(ctx, actor); err != nil {
			out.err = err
			return out
		}
		snoozed, err := s.Inbox(ctx, bus.InboxQuery{Actor: actor, Snoozed: true})
		if err != nil {
			out.err = err
			return out
		}
		out.snoozed = len(snoozed)
		for _, en := range snoozed {
			if out.wake.IsZero() || en.Snoozed.Before(out.wake) {
				out.wake = *en.Snoozed
			}
		}
		tags, err := chatInbox(ctx, s, bus.InboxQuery{Actor: actor, UnreadOnly: true, Tags: true})
		out.err = err
		roots := map[int64]bool{}
		out.watchedUnread = map[int64]int64{}
		for _, en := range tags {
			out.threadIDs = append(out.threadIDs, en.Message.ID)
			roots[threadRoot(en.Message)] = true
			out.watchedUnread[threadRoot(en.Message)]++
		}
		out.threads = len(roots)
		return out
	}
}

// rootCount is one channel's cached root-unread count: valid while the read
// position and the channel's newest message are what it was counted at.
// more is set when the count stopped at the read bound before reaching the
// read position, so n is a lower bound.
type rootCount struct {
	pos, last int64
	n         int64
	more      bool
}

// rootReadLimit is one page of the backwards read that counts a channel's
// unread roots, and rootReadPages how many pages it reads at most.
const (
	rootReadLimit = 500
	rootReadPages = 4
)

// rootUnread replaces each channel's unread count, which the port counts
// over every message after the read position, replies included, with the
// count of thread roots by others after it, as Slack's badge counts: a reply
// is unread in Threads, not in its channel. Only channels the port counts
// as unread are read, and a channel whose position and newest message match
// cache is not read again. It returns the counts as the next cache; cache
// itself is not changed.
//
// The count reads backwards from the newest message, a page of
// rootReadLimit at a time, and stops at the read position, or at the end of
// the first page that holds a root, or after rootReadPages. Stopping short of the
// position marks the count as a lower bound ("n+"), and a bounded channel
// always counts as unread, at least 1, so its badge, folding and ] see it.
func rootUnread(ctx context.Context, s bus.Store, actor string, channels []bus.Channel, cache map[string]rootCount) (map[string]rootCount, error) {
	out := map[string]rootCount{}
	var positions map[string]int64
	for i, ch := range channels {
		if ch.Unread == 0 {
			continue
		}
		if positions == nil {
			ps, err := s.ReadPositions(ctx, actor)
			if err != nil {
				return nil, err
			}
			positions = map[string]int64{}
			for _, p := range ps {
				positions[p.Channel] = p.LastReadID
			}
		}
		pos := positions[ch.Path]
		c, ok := cache[ch.Path]
		if !ok || c.pos != pos || c.last != ch.LastID {
			var err error
			if c, err = countRoots(ctx, s, actor, ch, pos); err != nil {
				return nil, err
			}
		}
		out[ch.Path] = c
		channels[i].Unread = c.n
		if c.more && c.n == 0 {
			channels[i].Unread = 1
		}
	}
	return out, nil
}

// countRoots counts the roots by others after pos in ch, backwards from its
// newest message; see rootUnread.
func countRoots(ctx context.Context, s bus.Store, actor string, ch bus.Channel, pos int64) (rootCount, error) {
	c := rootCount{pos: pos, last: ch.LastID}
	before := ch.LastID + 1
	for page := 0; ; page++ {
		if page == rootReadPages {
			c.more = true
			return c, nil
		}
		// One more than a page tells a full page from the channel's start.
		msgs, err := s.Read(ctx, bus.ReadFilter{Channel: ch.Path, Before: before, Limit: rootReadLimit + 1})
		if err != nil {
			return c, err
		}
		done := len(msgs) <= rootReadLimit // the channel starts in this page
		if !done {
			msgs = msgs[1:]
		}
		for _, msg := range msgs {
			if msg.ID <= pos {
				done = true
				continue
			}
			if msg.Re == 0 && msg.Author != actor && !hiddenEvent(msg) {
				c.n++
			}
		}
		if done {
			return c, nil
		}
		if c.n > 0 {
			c.more = true // roots found; older pages would only add to them
			return c, nil
		}
		before = msgs[0].ID
	}
}

// unreadMore reports whether a channel's root count stopped at the read
// limit, so its badge says "+".
func (m *Model) unreadMore(path string) bool { return m.rootCounts[path].more }

// loadItems reads the main pane for the open view. A refresh keeps the rows
// on screen until the answer arrives; a fresh load shows "Loading…".
func (m *Model) loadItems(refresh bool) tea.Cmd {
	if !m.opened {
		return nil
	}
	if m.view.kind == entryTasks {
		m.items, m.loading, m.posts = nil, false, nil
		return m.loadTasks()
	}
	if m.view.kind == entryProjects {
		m.items, m.loading, m.posts = nil, false, nil
		return m.loadBook()
	}
	if m.view.kind == entryClones {
		m.items, m.loading, m.posts = nil, false, nil
		return m.loadClones()
	}
	if m.view.kind == entryTickets {
		m.items, m.loading, m.posts = nil, false, nil
		m.keepTicket()
		return m.loadTickets()
	}
	if m.view.kind == entryMissions {
		m.items, m.loading, m.posts = nil, false, nil
		return m.loadMissions()
	}
	if m.view.kind == entryNotes {
		if !refresh {
			m.mainCur = 0
		}
		m.showNotes()
		return m.loadNotes()
	}
	if m.view.kind == entryScheduled {
		if !refresh {
			m.mainCur = 0
		}
		m.showSchedules()
		return m.loadSchedules()
	}
	if !refresh {
		m.items, m.loading, m.mainCur, m.posts, m.marked = nil, true, 0, nil, 0
		m.seenBase, m.seenSet, m.openBase, m.newFrom = 0, map[int64]bool{}, 0, 0
		m.arrivedMain = map[int64]bool{}
	}
	m.seq++
	ctx, s, actor, v, seq := m.ctx, m.store, m.actor, m.view, m.seq
	unread, reason := m.inboxUnread, m.inboxReason
	rf, portReason := msgReadFilter(m.msgChips)
	if portReason == "" {
		portReason = reason
	}
	return func() tea.Msg {
		msg := fetchFiltered(ctx, s, actor, v, portReason)
		if msg.err == nil {
			msg.items, msg.err = narrowItems(ctx, s, v, msg.items, rf)
		}
		if v.kind == entryInbox {
			msg.items = filterInbox(msg.items, unread, reason)
		}
		msg.refresh, msg.seq = refresh, seq
		return msg
	}
}

func hiddenEvent(msg bus.Message) bool {
	return msg.Labels["kind"] == "event"
}

func chatMessages(ctx context.Context, s bus.Store, f bus.ReadFilter) ([]bus.Message, error) {
	msgs, err := s.Read(ctx, f)
	return slices.DeleteFunc(msgs, hiddenEvent), err
}

func chatInbox(ctx context.Context, s bus.Store, q bus.InboxQuery) ([]bus.InboxEntry, error) {
	entries, err := s.Inbox(ctx, q)
	return slices.DeleteFunc(entries, func(en bus.InboxEntry) bool {
		return hiddenEvent(en.Message) && (q.Tags || en.Message.Labels["mission.reason"] == "")
	}), err
}

func fetchItems(ctx context.Context, s bus.Store, actor string, v view) itemsMsg {
	return fetchFiltered(ctx, s, actor, v, "")
}

// fetchFiltered reads a view's rows; reason, for the inbox, is passed to
// the port's inbox query.
func fetchFiltered(ctx context.Context, s bus.Store, actor string, v view, reason string) itemsMsg {
	out := itemsMsg{loc: v.Location()}
	switch v.kind {
	case entryInbox, entryThreads, entryFollowThread:
		return fetchInbox(ctx, s, actor, v, reason)
	}
	positions, err := s.ReadPositions(ctx, actor)
	if err != nil {
		out.err = err
		return out
	}
	for _, p := range positions {
		if p.Channel == v.path {
			out.readPos = p.LastReadID
		}
	}
	msgs, err := chatMessages(ctx, s, bus.ReadFilter{Channel: v.path})
	if err != nil {
		out.err = err
		return out
	}
	out.items = groupThreads(msgs, actor)
	for _, msg := range msgs {
		out.posts = append(out.posts, posted{id: msg.ID, author: msg.Author, reply: msg.Re != 0})
	}
	return out
}

// groupThreads turns a channel's messages, in id order, into its thread
// roots in id order, each with its reply count, last reply time, and the ids
// of replies posted by someone other than actor.
func groupThreads(msgs []bus.Message, actor string) []item {
	at := map[int64]int{}
	var items []item
	for _, msg := range msgs {
		if msg.Re == 0 {
			at[msg.ID] = len(items)
			items = append(items, item{msg: msg})
		}
	}
	for i, it := range items {
		if q := slices.IndexFunc(msgs, func(msg bus.Message) bool { return msg.ID == it.msg.ReplyTo }); q >= 0 {
			items[i].quoted = map[int64]bus.Message{it.msg.ReplyTo: msgs[q]}
		}
	}
	for _, msg := range msgs {
		i, ok := at[msg.Re]
		if msg.Re == 0 || !ok {
			continue
		}
		it := &items[i]
		it.replies++
		if !slices.Contains(it.participants, msg.Author) {
			it.participants = append(it.participants, msg.Author)
		}
		if msg.CreatedAt.After(it.lastReply) {
			it.lastReply = msg.CreatedAt
		}
		if msg.Author != actor {
			it.others = append(it.others, msg.ID)
		}
	}
	return items
}

// loadThread reads the thread of the selected main-pane message. A reply
// being written belongs to the thread it was started in: syncDrafts puts
// the Reply composer on the new thread's own draft.
func (m *Model) loadThread() tea.Cmd {
	if cmd, ok := m.loadCommsThread(); ok {
		return cmd
	}
	m.thread, m.threadCur, m.threadID = nil, 0, 0
	m.arrivedThread = map[int64]bool{}
	if m.view.kind == entryTasks {
		return m.loadDetail()
	}
	if !m.threadOpen || len(m.items) == 0 || m.view.kind == entryScheduled || m.view.kind == entryNotes || m.view.kind == entryProjects || m.view.kind == entryMissions || m.view.kind == entryTickets {
		return nil
	}
	m.threadID = m.items[m.mainCur].msg.ID
	return m.readThread(false)
}

func (m *Model) readThread(refresh bool) tea.Cmd {
	if !m.threadOpen || m.threadID == 0 {
		return nil
	}
	m.seq++
	ctx, s, id, seq := m.ctx, m.store, m.threadID, m.seq
	f := bus.ReadFilter{Thread: id}
	if h := m.commsMission(); h != "" {
		f = bus.ReadFilter{Channel: "m/" + h, Before: math.MaxInt64, Limit: missionPage}
	}
	return func() tea.Msg {
		msgs, err := chatMessages(ctx, s, f)
		return threadMsg{seq: seq, id: id, refresh: refresh, msgs: msgs, err: err}
	}
}

// Update handles resizes, the background report, store results, and keys.
// Every path ends in sync, so View only draws what Update settled; then what
// is on screen counts as seen, and the read position advances over it.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if v, ok := msg.(tea.MouseMotionMsg); ok && !m.gest.down && (m.mode != ModeNormal || m.help || m.actions != nil || !m.hovers(m.hitAt(v.X, v.Y))) {
		return m, nil // the pointer moved over nothing that changes
	}
	switch msg.(type) {
	case tea.KeyPressMsg, tea.MouseClickMsg, tea.MouseWheelMsg:
		m.sentFrom = ""
	}
	cmd := m.update(msg)
	m.settleFound()
	switch msg.(type) {
	case itemsMsg, threadMsg:
		cmd = tea.Batch(cmd, m.richLoads(), m.loadAddressee(false), m.loadAddressee(true))
	}
	m.syncDrafts()
	m.settleOutgoing()
	m.followPosted()
	m.keepFocusVisible()
	m.aim()
	if m.focus != PaneSidebar {
		m.engaged = true // the view is open, not previewed
	}
	if m.navigating {
		m.navigating = false
		m.remember(m.navFrom)
	}
	// The view and channel the actor opens are saved, so the next start
	// opens them; a view only hovered in the sidebar is not.
	if k := viewKey(m.view); m.opened && m.stateLoaded && m.engaged && k != "" &&
		(k != m.lastView || k == "channel" && m.view.path != m.last) {
		m.lastView = k
		if k == "channel" {
			m.last = m.view.path
		}
		cmd = tea.Batch(cmd, m.saveState())
	}
	m.sync()
	if tick := m.startTick(); tick != nil {
		cmd = tea.Batch(cmd, tick)
	}
	if tick := m.typingTick(); tick != nil {
		cmd = tea.Batch(cmd, tick)
	}
	if blink := m.startBlink(); blink != nil {
		cmd = tea.Batch(cmd, blink)
	}
	m.dropDrawnArrivals()
	if m.observe() {
		m.sync() // an "N new" count changed with what was just seen
	}
	if read := m.readThreadInbox(); read != nil {
		cmd = tea.Batch(cmd, read)
	}
	cmd = tea.Batch(cmd, m.markMissionRead())
	if mark := m.markRead(); mark != nil {
		m.sync() // the sidebar count changed
		cmd = tea.Batch(cmd, mark)
	}
	return m, tea.Batch(cmd, m.frame(), m.placement(), m.kittyFlush(), m.followKeyboard())
}

func (m *Model) update(msg tea.Msg) tea.Cmd {
	if cmd, ok := m.updateRich(msg); ok {
		return cmd
	}
	if m.viewer != nil {
		switch v := msg.(type) {
		case tea.KeyPressMsg:
			m.flash = ""
			return m.viewerKey(v)
		case tea.MouseMsg:
			return m.viewerMouse(v)
		}
	}
	if cmd, ok := m.updateTasks(msg); ok {
		return cmd
	}
	if cmd, ok := m.updateTickets(msg); ok {
		return cmd
	}
	if cmd, ok := m.updateMissions(msg); ok {
		return cmd
	}
	if cmd, ok := m.updateCompose(msg); ok {
		return cmd
	}
	if cmd, ok := m.updateSchedules(msg); ok {
		return cmd
	}
	if cmd, ok := m.updateNotes(msg); ok {
		return cmd
	}
	if cmd, ok := m.updateClones(msg); ok {
		return cmd
	}
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		wasDrawer := m.drawer()
		m.keepBottom = m.opened && v.Height < m.rows && v.Width == m.width
		m.width, m.height, m.rows = v.Width, v.Height, v.Height
		if m.drawer() && !wasDrawer && m.focus == PaneSidebar {
			m.focus = PaneMain // as on a phone's start: the drawer shut
		}
		if m.drawer() != wasDrawer && m.listed {
			return m.rebuildSide()
		}
	case tea.BackgroundColorMsg:
		m.setPalette(v.IsDark())
	case frameMsg:
		m.motion.step()
		m.stepCards()
		m.stepFling()
	case blinkMsg:
		m.motion.blinkTicking = false
		if m.motion.off || !m.missionsWorking() {
			m.motion.blinkOn = true
		} else {
			m.motion.blinkOn = !m.motion.blinkOn
		}
	case gestureTickMsg:
		return m.pollGestures()
	case startMsg:
		m.errs[srcLive] = v.err
		m.head, m.rev = v.head, v.rev
		return tea.Batch(m.loadSidebar(), m.loadTypers(), m.loadSchedules(), m.loadNotes(), m.loadAsks(), m.watch(v.rev))
	case heldQuitMsg:
		m.quitting = true
		m.flash = "sending your last message; quit again to drop it"
	case liveMsg:
		return m.applyLive(v)
	case decisionsMsg:
		return m.applyDecisions(v)
	case commsAsksMsg:
		return m.applyAsks(v)
	case decisionContextMsg:
		if m.decisions != nil {
			m.decisions.context[v.id] = v.msgs
		}
	case decisionSentMsg:
		return m.applyDecisionSent(v)
	case notificationMsg:
		m.errs[srcNotify] = v.err
		if v.err == nil && v.mentions > 0 {
			if !m.stateLoaded {
				m.mentionPending = true
				return nil
			}
			return mentionNotification(m.notifications)
		}
	case snoozeWakeMsg:
		return m.applySnoozeWake(v)
	case searchMsg:
		return m.applySearch(v)
	case inboxMarkedMsg:
		m.errs[srcRead] = v.err
		return tea.Batch(m.loadSidebar(), m.loadItems(true))
	case followedMsg:
		m.errs[srcFollow] = v.err
		if v.err == nil && m.view.kind == entryThreads {
			// Mention-only thread membership depends on current follows.
			return tea.Batch(m.loadSidebar(), m.loadItems(true))
		}
		return m.loadSidebar()
	case liveRetryMsg:
		return m.watch(m.rev)
	case stateMsg:
		m.errs[srcState] = v.err
		for _, p := range v.state.Folded {
			m.folded[p] = true
		}
		m.stateLoaded, m.last, m.lastView = true, v.state.Last, v.state.View
		m.notifications = v.state.Notifications
		if v.state.Animations != nil && !*v.state.Animations {
			m.motion.still()
		}
		var notify tea.Cmd
		if m.mentionPending {
			m.mentionPending = false
			notify = mentionNotification(m.notifications)
		}
		return tea.Batch(m.rebuildSide(), m.saveIfPruned(), notify)
	case savedMsg:
		m.errs[srcState] = v.err
	case sidebarMsg:
		if v.seq < m.sideSeq {
			return nil // an older answer that finished late
		}
		m.sideSeq = v.seq
		m.errs[srcSidebar] = v.err
		if v.err != nil {
			return nil
		}
		m.channels, m.inbox, m.listed, m.rootCounts = v.channels, v.unread, true, v.counts
		m.watches, m.watchedUnread, m.snoozed = v.watches, v.watchedUnread, v.snoozed
		m.threadsUnread, m.threadInbox = v.threads, map[int64]bool{}
		for _, id := range v.threadIDs {
			m.threadInbox[id] = true
		}
		var book tea.Cmd
		if m.bookStale() {
			book = m.loadBook()
		}
		return tea.Batch(m.rebuildSide(), m.saveIfPruned(), m.scheduleWake(v.wake), book)
	case bookMsg:
		return m.applyBook(v)
	case projMadeMsg:
		return m.applyMade(v)
	case projImportMsg:
		m.applyImportList(v)
	case archivedMsg:
		return m.applyArchived(v)
	case itemsMsg:
		return m.applyItems(v)
	case threadMsg:
		if v.id != m.threadID || v.seq < m.threadSeqDone {
			return nil
		}
		m.threadSeqDone = v.seq
		m.errs[srcThread] = v.err
		if v.err != nil {
			return nil
		}
		keep := v.id // a reply opens with itself selected
		m.comms.loaded = v.id
		if v.id < 0 && len(v.msgs) > 0 {
			keep = v.msgs[len(v.msgs)-1].ID
		}
		if v.refresh && len(m.thread) > 0 {
			keep = m.thread[m.threadCur].ID
			// At the bottom, the selection follows a new reply down so it
			// is drawn; otherwise it stays and the reply counts as arrived.
			atBottom := m.threadCur == len(m.thread)-1 && m.threadAtBottom()
			newest := m.thread[len(m.thread)-1].ID
			for _, msg := range v.msgs {
				if msg.ID <= newest {
					continue
				}
				m.startReveal(msg)
				if atBottom {
					keep = msg.ID
				} else if msg.Author != m.actor {
					m.arrivedThread[msg.ID] = true
				}
			}
		}
		if !v.refresh && m.wantReply != 0 {
			keep = m.wantReply // g o back to a reply
		} else {
			m.wantThreadAt = nil
		}
		m.wantReply = 0
		m.thread, m.threadCur = v.msgs, 0
		for i, msg := range m.thread {
			if msg.ID == keep {
				m.threadCur = i
			}
		}
	case taskDoneMsg:
		return m.applyTaskDone(v)
	case checkpointDecidedMsg:
		return m.applyDecided(v)
	case commandsRanMsg:
		m.flash = v.result
		if v.err != nil {
			m.flash = v.err.Error()
		}
		return nil
	case agentOpenedMsg:
		return m.applyAgentOpened(v)
	case changedMsg:
		m.errs[srcItems] = v.err
		if v.err != nil {
			m.flash = v.err.Error()
		}
		return tea.Batch(m.loadItems(true), m.readThread(true))
	case markedMsg:
		m.errs[srcRead] = v.err
		if v.err != nil {
			return nil
		}
		return m.loadSidebar()
	case threadReadMsg:
		m.errs[srcRead] = v.err
		if v.err == nil && (m.view.kind == entryInbox || m.view.kind == entryThreads) {
			// t keeps this list open while the flyout marks replies. Refresh
			// flags, filters and counts without replacing the active flyout.
			return tea.Batch(m.loadSidebar(), m.loadItems(true))
		}
		return m.loadSidebar()
	case fileDoneMsg:
		return m.fileDone(v)
	case editSavedMsg:
		return m.applyEditSaved(v)
	case typersMsg:
		return m.applyTypers(v)
	case addresseeMsg:
		m.applyAddressee(v)
		return nil
	case typingSpinMsg:
		m.spinTicking = false
		if !m.motion.off {
			m.spin++
		}
	case typingSentMsg:
		m.errs[srcLive] = v.err
	case tea.KeyPressMsg:
		m.flash = ""
		m.freeMain, m.freeThread, m.pendingTap = nil, nil, nil
		if m.actions != nil {
			return m.sheetKey(v)
		}
		return m.key(v)
	case tea.MouseMsg:
		return m.mouse(v)
	}
	return nil
}

// applyLive re-reads what is on screen after another writer changed the
// store, then waits again. A failed WaitRev rests a second before it is
// tried again.
func (m *Model) applyLive(v liveMsg) tea.Cmd {
	if v.err != nil {
		if m.ctx.Err() != nil || errors.Is(v.err, context.Canceled) {
			return nil
		}
		m.errs[srcLive] = v.err
		return tea.Tick(liveRetry, func(time.Time) tea.Msg { return liveRetryMsg{} })
	}
	m.errs[srcLive] = nil
	after := m.head
	m.head, m.rev = max(m.head, v.head), max(m.rev, v.rev)
	return tea.Batch(m.loadSidebar(), m.loadItems(true), m.readThread(true), m.loadTypers(), m.loadSchedules(), m.loadNotes(), m.watch(m.rev), m.checkMentions(after, m.head), m.loadDecisions(), m.loadAsks())
}

// applyItems installs the main pane's rows. A fresh channel load selects the
// first thread started after the read position, or the newest thread. A
// refresh keeps the selected message, so the cursor and scroll stay put.
func (m *Model) applyItems(v itemsMsg) tea.Cmd {
	if v.loc != m.view.Location() || v.seq < m.itemsSeq {
		return nil // a stale answer: a view the user left, or overtaken
	}
	m.itemsSeq = v.seq
	m.errs[srcItems] = v.err
	if v.err != nil {
		m.loading = false
		return nil
	}
	if m.onComms() {
		v.items = m.withCards(v.items)
	}
	if v.refresh && !m.loading {
		var selected item
		newest := int64(0)
		if len(m.items) > 0 {
			selected, newest = m.items[m.mainCur], m.items[len(m.items)-1].msg.ID
		}
		for _, it := range v.items {
			if m.view.kind == entryChannel && it.msg.ID > newest {
				m.startReveal(it.msg)
			}
		}
		if m.newFrom == 0 && m.view.kind == entryChannel && !m.watchingBottom() {
			for _, it := range v.items {
				if it.msg.ID > newest && it.msg.Author != m.actor {
					m.newFrom = it.msg.ID
					break
				}
			}
		}
		// Watching the newest root, the selection follows new roots down,
		// so a post arrives on screen; otherwise it stays put.
		follow := m.view.kind == entryChannel && len(m.items) > 0 && m.mainCur == len(m.items)-1 && m.watchingBottom()
		if m.view.kind == entryChannel && !follow && len(m.items) > 0 {
			for _, it := range v.items {
				if it.msg.ID > newest && it.msg.Author != m.actor {
					m.arrivedMain[it.msg.ID] = true
				}
			}
		}
		m.items, m.posts = v.items, v.posts
		m.marked = max(m.marked, v.readPos)
		m.seenBase = max(m.seenBase, v.readPos)
		m.mainCur = m.rowFor(selected)
		if follow {
			m.mainCur = len(m.items) - 1
		}
		return nil
	}
	m.items, m.loading, m.posts = v.items, false, v.posts
	m.seenBase, m.marked, m.seenSet, m.openBase, m.newFrom = v.readPos, v.readPos, map[int64]bool{}, v.readPos, 0
	for _, it := range m.items {
		if it.msg.ID > v.readPos && it.msg.Author != m.actor {
			m.newFrom = it.msg.ID
			break
		}
	}
	m.mainCur = 0
	if m.view.kind == entryChannel {
		m.mainCur = max(0, len(m.items)-1)
		for i, it := range m.items {
			if !m.rootSeen(it) || m.newReplies(it) > 0 {
				m.mainCur = i
				break
			}
		}
		if m.wantSel != 0 {
			for i, it := range m.items {
				if it.msg.ID == m.wantSel {
					m.mainCur = i
				}
			}
			if m.wantOpen {
				m.threadOpen, m.focus = true, PaneThread
			}
			m.wantSel, m.wantOpen = 0, false
		}
	}
	if p := m.backTo; p != nil {
		m.backTo = nil
		focus := p.focus
		cmd := m.restoreRows(*p)
		m.focus = focus
		return cmd
	}
	return m.loadThread()
}

// watchingBottom reports whether the newest root's header is on screen in a
// watched main pane, so a post arriving under it is seen as it arrives.
func (m *Model) watchingBottom() bool {
	if !m.watching() || len(m.items) == 0 {
		return m.watching()
	}
	last := len(m.items) - 1
	return m.mainShown() && last < len(m.mainStarts) && onScreen(m.mainVP, m.mainStarts[last])
}

// seen reports whether the actor has seen a root of the open channel: its
// own, at or below the read position, or drawn in this session.
func (m *Model) seen(id int64, author string) bool {
	return author == m.actor || id <= m.seenBase || m.seenSet[id]
}

func (m *Model) rootSeen(it item) bool { return m.seen(it.msg.ID, it.msg.Author) }

// replySeen reports whether a reply is known seen in this session: its own,
// at or below the read position the channel opened with, or drawn in the
// thread pane. The read position may since have passed unseen replies,
// since replies no longer hold it back; they stay new here.
func (m *Model) replySeen(id int64, author string) bool {
	return author == m.actor || id <= m.openBase || m.seenSet[id]
}

// newReplies counts the replies by others in it's thread not seen yet.
func (m *Model) newReplies(it item) int {
	n := 0
	for _, id := range it.others {
		if !m.replySeen(id, "") {
			n++
		}
	}
	return n
}

// marking reports whether drawing the open channel marks it: a channel
// previewed by moving the sidebar cursor marks nothing.
func (m *Model) marking() bool {
	return m.view.kind == entryChannel && !m.loading && m.watching() && m.engaged
}

// watching reports whether the panes are really on screen: not under the
// help overlay and not replaced by the too-small notice.
func (m *Model) watching() bool {
	return !m.help && m.width >= minWidth && m.height >= minHeight
}

// observe records what the visible panes show of the open channel: each main
// row whose header line is on screen, and each thread message whose header
// line is on screen while the thread pane is drawn. It reports whether
// anything was newly seen.
func (m *Model) observe() bool {
	if !m.marking() {
		return false
	}
	changed := false
	see := func(msg bus.Message) {
		if !m.seenSet[msg.ID] && !(msg.Re == 0 && m.seen(msg.ID, msg.Author)) && !(msg.Re != 0 && m.replySeen(msg.ID, msg.Author)) {
			m.seenSet[msg.ID], changed = true, true
		}
	}
	for i, start := range m.mainStarts {
		if i < len(m.items) && m.mainShown() && onScreen(m.mainVP, start) {
			see(m.items[i].msg)
		}
	}
	if _, _, threadW := m.columns(); threadW > 0 && m.threadOpen {
		for i, start := range m.threadStarts {
			if i < len(m.thread) && m.thread[i].Channel == m.view.path && onScreen(m.threadVP, start) {
				see(m.thread[i])
			}
		}
	}
	return changed
}

// mainShown reports whether the main pane is drawn: a narrow thread or a
// full-width card covers it.
func (m *Model) mainShown() bool {
	_, mainW, _ := m.columns()
	return mainW > 0 && !m.covered()
}

func onScreen(vp viewport.Model, line int) bool {
	return line >= vp.YOffset() && line < vp.YOffset()+vp.Height()
}

// markRead advances the actor's read position over the seen roots of the
// channel: to the message before the first root not seen yet, or to the
// newest message when every root is seen. Replies never hold it back, as in
// Slack; their unread lives in Threads and in each thread's "N new".
func (m *Model) markRead() tea.Cmd {
	if !m.marking() {
		return nil
	}
	target := m.marked
	for _, p := range m.posts {
		if p.id <= m.marked {
			continue
		}
		if !p.reply && !m.seen(p.id, p.author) {
			break
		}
		target = p.id
	}
	if target <= m.marked {
		return nil
	}
	m.marked = target
	var unread int64 // the badge counts unseen roots only
	for _, p := range m.posts {
		if p.id > target && !p.reply && p.author != m.actor {
			unread++
		}
	}
	for i := range m.channels {
		if m.channels[i].Path == m.view.path {
			m.channels[i].Unread = unread
		}
	}
	m.rebuildSide()
	ctx, s, actor, path, id := m.ctx, m.store, m.actor, m.view.path, target
	return func() tea.Msg {
		return markedMsg{path: path, id: id, err: s.SetReadPosition(ctx, actor, path, id)}
	}
}

// saveIfPruned saves the fold state when stale keys were dropped, once both
// the saved state and the channel list are in.
func (m *Model) saveIfPruned() tea.Cmd {
	if m.stateLoaded && m.pruneFolds() {
		return m.saveState()
	}
	return nil
}

// rebuildSide redraws the sidebar rows from the last channel list and the
// fold state, keeping the cursor on the same entry. The first build, once
// the saved state and the channel list are in, opens the saved last
// channel, else #general, folded section or not, else the inbox: never a
// channel the actor did not choose, since opening one marks it read.
func (m *Model) rebuildSide() tea.Cmd {
	cursor := sideRow{kind: entryHeading}
	if m.sideCur < len(m.side) {
		cursor = m.side[m.sideCur]
	}
	m.side = nil
	if !m.drawer() {
		m.side = []sideRow{{kind: entryInbox, label: "Inbox", unread: int64(m.inbox)},
			{kind: entryThreads, label: "Tags", unread: int64(m.threadsUnread)},
			{kind: entryTasks, label: "Tasks", count: m.openTaskCount()}}
		if m.projects != nil {
			m.side = append(m.side, sideRow{kind: entryProjects, label: "Projects", count: len(m.book.Projects)})
		}
		if m.clones.src != nil {
			m.side = append(m.side, sideRow{kind: entryClones, label: "Clones", count: m.runningLanes()})
		}
		if m.msn.src != nil {
			m.side = append(m.side, sideRow{kind: entryMissions, label: "Missions", count: m.callCount()})
		}
		if m.tickets.src != nil {
			m.side = append(m.side, sideRow{kind: entryTickets, label: "Tickets"})
		}
	}
	if len(m.schedules) > 0 || m.view.kind == entryScheduled {
		m.side = append(m.side, sideRow{kind: entryScheduled, label: "Scheduled", count: len(m.schedules)})
	}
	if rows := m.commsSide(); len(rows) > 0 {
		if len(m.side) > 0 {
			m.side = append(m.side, sideRow{kind: entryHeading})
		}
		m.side = append(m.side, rows...)
	}
	for _, sec := range m.sections() {
		folded := m.folded[sec.Key]
		if len(m.side) > 0 {
			m.side = append(m.side, sideRow{kind: entryHeading})
		}
		m.side = append(m.side, sideRow{kind: entryGroup, label: sec.Name, path: sec.Key, foldable: true, folded: folded})
		finished := sideRow{kind: entryGroup, path: sec.Key + "#finished", finished: true}
		finished.folded = !m.showFinished[finished.path]
		var live, done []sideRow
		count := 0
		for _, ch := range sec.Channels {
			// A folded section still lists its unread channels and the open
			// one, as Slack does, so folding never hides news.
			following := slices.Contains(m.watches, bus.FollowTarget{Channel: ch.Path})
			kept := following || m.view.kind == entryChannel && m.view.path == ch.Path
			label, unread := "# "+ch.Name, ch.Unread
			if ch.Archived != nil {
				label, unread = archivedLabel(ch), 0
			}
			row := sideRow{kind: entryChannel, label: label, path: ch.Path, unread: unread, private: ch.Private, followed: following,
				archived: ch.Archived != nil, status: ch.Status}
			switch {
			case ch.completed():
				count++
				if kept || !folded && !finished.folded {
					done = append(done, row)
				} else {
					finished.unread += unread
				}
			case !folded || ch.Unread > 0 || kept:
				live = append(live, row)
			}
		}
		m.side = append(m.side, live...)
		if count > 0 && (!folded || finished.unread > 0) {
			finished.label = fmt.Sprintf("%d finished", count)
			m.side = append(m.side, finished)
		}
		m.side = append(m.side, done...)
	}
	for _, f := range m.watches {
		if f.Thread != 0 {
			m.side = append(m.side, sideRow{kind: entryFollowThread, label: fmt.Sprintf("★ thread #%d", f.Thread), path: fmt.Sprint(f.Thread),
				unread: m.watchedUnread[f.Thread]})
		}
	}
	var open tea.Cmd
	if !m.opened && m.listed && (m.stateLoaded || m.statePath == "") {
		first := view{kind: entryInbox}
		for _, want := range []string{"general", m.last} {
			for _, ch := range m.channels {
				if want != "" && ch.Path == want {
					first = view{kind: entryChannel, path: want}
				}
			}
		}
		if last := (view{entryChannel, m.last}); isComms(last) {
			first = last
		}
		// A saved inbox, threads or tasks view opens over the channel.
		for _, v := range []view{{kind: entryInbox}, {kind: entryThreads}, {kind: entryTasks}, {kind: entryMissions}, {kind: entryTickets}} {
			if m.lastView == viewKey(v) {
				first = v
			}
		}
		m.lastView = viewKey(first)
		// It shows with focus in the sidebar, a preview: nothing is marked
		// until enter or focus moving into the main pane. A phone, whose
		// sidebar is a drawer, opens on the conversation instead.
		m.view, m.opened, m.focus, m.engaged = first, true, PaneSidebar, false
		if m.drawer() {
			m.focus = PaneMain
		}
		if first.kind == entryChannel {
			m.last = first.path // opened, not chosen: nothing to save yet
		}
		// The open channel is always listed, even in a folded section.
		m.rebuildSide()
		cursor = sideRow{kind: first.kind, path: first.path}
		open = m.loadItems(false)
	}
	prev := m.sideCur
	m.sideCur = m.rowOf(cursor.kind, cursor.path)
	if cursor.kind == entryChannel && !m.listedRow(cursor.kind, cursor.path) {
		m.sideCur = m.nearestRow(prev)
	}
	return open
}

func (m *Model) listedRow(kind entryKind, path string) bool {
	for _, r := range m.side {
		if r.kind == kind && r.path == path {
			return true
		}
	}
	return false
}

func (m *Model) nearestRow(i int) int {
	i = min(i, len(m.side)-1)
	for j := i; j >= 0; j-- {
		if m.side[j].selectable() {
			return j
		}
	}
	return max(0, i)
}

// rowOf is the sidebar row of an entry, else of the open view, else the first.
func (m *Model) rowOf(kind entryKind, path string) int {
	if kind == entryNotes {
		kind = entryChannel
	}
	for _, want := range []view{{kind, path}, m.view} {
		for i, r := range m.side {
			if r.selectable() && r.kind == want.kind && r.path == want.path {
				return i
			}
		}
	}
	return 0
}

// openView shows v in the main pane and moves the sidebar cursor to it. A
// channel in a folded section stays listed while it is open.
func (m *Model) openView(v view) tea.Cmd {
	m.setView(v)
	m.opened, m.engaged = true, true
	m.rebuildSide()
	m.sideCur = m.rowOf(v.kind, v.path)
	return m.loadItems(false)
}

func (m *Model) key(msg tea.KeyPressMsg) tea.Cmd {
	m.dropAsked = false
	if m.mode == ModeFilter {
		return m.filterKey(msg)
	}
	if m.mode == ModeJump {
		return m.jumpKey(msg)
	}
	if m.mode == ModeLabel && m.schedEdit != nil {
		return m.schedEditKey(msg)
	}
	if m.mode == ModeLabel && m.snoozing != 0 {
		return m.snoozeKey(msg)
	}
	if m.mode == ModeLabel && m.msn.note != nil {
		return m.missionNoteKey(msg)
	}
	if m.mode == ModeLabel && m.acting != nil {
		return m.taskNoteKey(msg)
	}
	if m.mode == ModeLabel && m.deciding != nil {
		return m.decideKey(msg)
	}
	if m.mode == ModeLabel {
		return m.labelKey(msg)
	}
	if m.mode == ModeInsert {
		if msg.String() == "ctrl+c" {
			return tea.Quit
		}
		return m.writeKey(msg)
	}
	if m.picking != nil {
		return m.pickKey(msg)
	}
	if m.confirmDel != 0 {
		return m.confirmKey(msg)
	}
	if m.archiving != nil {
		return m.archiveKey(msg)
	}
	if m.projForm != nil {
		return m.projFormKey(msg)
	}
	if m.projImport != nil {
		return m.projImportKey(msg)
	}
	if m.runPick != nil {
		return m.runPickKey(msg)
	}
	if m.decisions != nil {
		return m.decisionKey(msg)
	}
	if m.msn.pick != nil && m.focus != PaneSidebar && m.onMissions() {
		return m.modelKey(msg)
	}
	act := resolve(m.screen(), msg)
	if m.help {
		return m.helpAct(act)
	}
	if m.historyAct(act) {
		m.navFrom, m.navigating = m.here(), true
	}
	return m.do(act)
}

func (m *Model) helpAct(act action) tea.Cmd {
	switch act {
	case actQuit:
		return tea.Quit
	case actDown:
		m.helpOff++
	case actUp:
		m.helpOff--
	case actHalfDown:
		m.helpOff += m.helpRows() / 2
	case actHalfUp:
		m.helpOff -= m.helpRows() / 2
	case actGo:
		m.helpOff = 0
	case actBottom:
		m.helpOff = 1 << 30
	case actHelp, actEscape:
		m.help = false
	}
	return nil
}

func (m *Model) do(act action) tea.Cmd {
	switch act {
	case actQuit:
		return tea.Quit
	case actHelp:
		m.help, m.helpOff = true, 0
		return nil
	case actMenu:
		m.openMenu()
		return nil
	case actGo:
		m.openGo()
		return nil
	case actEscape:
		return m.back()
	case actFocusNext:
		m.cycleFocus(1)
		return nil
	case actFocusPrev:
		m.cycleFocus(-1)
		return nil
	case actFind:
		return m.startFind()
	}
	switch m.screen() {
	case screenBoard, screenMission, screenEdits:
		return m.missionAct(act)
	case screenClones, screenClonesDay:
		return m.clonesAct(act)
	case screenDrawer:
		switch act {
		case actLeft:
			return m.selectSeg(m.seg - 1)
		case actRight:
			return m.selectSeg(m.seg + 1)
		}
	case screenProjects:
		switch act {
		case actNew:
			return m.startProjForm()
		case actMark:
			m.toggleMark()
			return nil
		}
	case screenTickets, screenTicket:
		if act == actToggleDone {
			return m.toggleFinishedTickets()
		}
	case screenTasks:
		switch act {
		case actLeft:
			m.setTab(m.taskTab - 1)
			return nil
		case actRight:
			m.setTab(m.taskTab + 1)
			return nil
		}
	case screenTaskCard:
		if act == actAnswer {
			return m.taskAction(keyFor(screenTaskCard, actAnswer))
		}
	}
	switch act {
	case actAnswer:
		if m.onComms() && m.screen() != screenThread {
			return m.answerComms()
		}
		return m.answerMessage()
	case actMaximize:
		if m.maxable() {
			m.toggleMax()
		}
	case actSnooze:
		return m.openSnooze()
	case actDone:
		return m.markDone()
	case actInsert:
		return m.insert()
	case actReply:
		return m.startReply(false)
	case actRun:
		return m.startRun()
	case actOpenAgent:
		return m.startOpenAgent()
	case actOpen:
		if cmd, ok := m.enterPreview(); ok {
			return cmd
		}
		return m.open()
	case actNextUnread:
		return m.nextUnread()
	case actDown:
		return m.moveBy(1)
	case actUp:
		return m.moveBy(-1)
	case actTop:
		return m.moveBy(-1 << 30)
	case actBottom:
		m.readAllRoots()
		m.clearArrivals()
		return m.moveBy(1 << 30)
	case actHalfDown:
		return m.moveBy(m.halfPage())
	case actHalfUp:
		return m.moveBy(-m.halfPage())
	}
	return nil
}

func (m *Model) back() tea.Cmd {
	if m.found != nil {
		m.found = nil
		return nil
	}
	switch m.screen() {
	case screenDrawer:
		m.focus = PaneMain
		return nil
	case screenThread, screenTaskCard, screenCommsMission:
		return m.toggleThread()
	case screenNotes:
		return m.goView(view{kind: entryChannel, path: m.view.path})
	case screenEdits:
		m.msn.edits = false
		return nil
	case screenMission:
		m.closeCard()
		return nil
	case screenTicket:
		m.closeTicket()
		return nil
	case screenTickets:
		if m.tickets.filter != "" {
			m.tickets.filter = ""
			m.keepTicket()
			return nil
		}
	case screenClonesDay:
		if m.clones.window != 0 {
			m.clones.dayOn, m.clones.zoomSet = false, false
			return nil
		}
	case screenProjects:
		if len(m.projMarks) > 0 {
			m.projMarks = nil
			return nil
		}
	case screenTasks:
		if len(m.taskChips) > 0 {
			m.taskChips = nil
			m.keepCardSelected("not in this filter")
			load := m.loadItems(false)
			m.noteSeq = m.seq
			return load
		}
	}
	switch {
	case len(m.msgChips) > 0 && m.view.kind != entryTasks:
		return m.clearMsgFilter()
	case m.threadOpen:
		return m.toggleThread()
	}
	m.flash = "nothing to go back from: g goes places, ctrl+c quits"
	return nil
}

func (m *Model) startFind() tea.Cmd {
	switch m.screen() {
	case screenBoard, screenMission, screenEdits:
		return m.startMissionJump()
	case screenTickets, screenTicket:
		return m.filterTickets()
	case screenTasks, screenTaskCard:
		return m.startFilter()
	}
	return m.startSearch("")
}

// insert starts writing in the focused pane's composer.
func (m *Model) insert() tea.Cmd {
	if m.view.kind == entryTasks {
		m.flash = "tasks have no composer: space o opens the task's thread"
		return nil
	}
	// In the thread pane, i writes in its Reply composer, as Slack's
	// flyout does.
	if _, _, threadW := m.settled(); m.focus == PaneThread && m.threadOpen && threadW > 0 {
		return m.startWriting(true)
	}
	if m.mainDraftKey() == "" {
		m.flash = "open a channel to write"
		return nil
	}
	m.showMain()
	m.focus = PaneMain
	return m.startWriting(false)
}

// showMain closes the task card when it covers the main pane, so a mode
// that types into the main pane (insert, filter) types where it is seen.
func (m *Model) showMain() {
	if m.covered() {
		m.threadOpen = false
		m.focus = PaneMain
	}
}

// keepFocusVisible moves focus off a pane that is not drawn: never onto the
// main pane under a full-width card, nor onto a closed thread pane.
func (m *Model) keepFocusVisible() {
	_, _, threadW := m.settled()
	switch {
	case m.focus == PaneMain && m.covered() && threadW > 0:
		m.focus = PaneThread
	case m.focus == PaneThread && (threadW == 0 || !m.threadOpen):
		m.focus = PaneMain
	}
}

func (m *Model) panes() []Pane {
	if m.covered() {
		return []Pane{PaneSidebar, PaneThread}
	}
	if m.threadOpen {
		return []Pane{PaneSidebar, PaneMain, PaneThread}
	}
	return []Pane{PaneSidebar, PaneMain}
}

func (m *Model) cycleFocus(delta int) {
	ps := m.panes()
	for i, p := range ps {
		if p == m.focus {
			m.focus = ps[(i+delta+len(ps))%len(ps)]
			return
		}
	}
	m.focus = PaneMain
}

func (m *Model) maxable() bool {
	return m.threadOpen && m.view.kind != entryTasks && !m.sheet()
}

func (m *Model) toggleMax() {
	m.threadMax = !m.threadMax
	if m.threadMax {
		m.focus = PaneThread
	}
}

func (m *Model) toggleThread() tea.Cmd {
	m.threadOpen = !m.threadOpen
	if !m.threadOpen && m.focus == PaneThread {
		m.focus = PaneMain
	}
	return m.loadThread()
}

func (m *Model) open() tea.Cmd {
	switch m.focus {
	case PaneSidebar:
		if m.sideCur < len(m.side) && m.side[m.sideCur].kind == entryGroup {
			if r := m.side[m.sideCur]; r.finished {
				return m.toggleFinishedChannels(r.path)
			}
			return m.toggleFold(m.side[m.sideCur].path)
		}
		if m.sideCur < len(m.side) && m.side[m.sideCur].kind == entryCommsMission {
			return m.openCommsMission(m.side[m.sideCur].path)
		}
		m.focus = PaneMain
	case PaneMain:
		if m.view.kind == entryProjects {
			return m.openProjRow()
		}
		if m.view.kind == entryTickets {
			m.showTicket()
			return nil
		}
		if m.view.kind == entryTasks {
			if len(m.taskRows) == 0 {
				return nil
			}
			m.threadOpen, m.focus = true, PaneThread
			return m.loadDetail()
		}
		if len(m.items) == 0 {
			return nil
		}
		if m.view.kind == entryNotes {
			return m.openNote()
		}
		if m.view.kind == entryScheduled {
			m.openMenu()
			return nil
		}
		if m.view.kind == entryInbox || m.view.kind == entryThreads || m.view.kind == entryFollowThread {
			return m.openInboxEntry()
		}
		if card := m.items[m.mainCur].card; card != "" {
			return m.openCommsMission(card)
		}
		m.comms.mission = ""
		m.threadOpen, m.focus = true, PaneThread
		return m.loadThread()
	}
	return nil
}

func (m *Model) toggleFold(path string) tea.Cmd {
	if m.folded[path] {
		delete(m.folded, path)
	} else {
		m.folded[path] = true
	}
	m.rebuildSide()
	return m.saveState()
}

func (m *Model) toggleFinishedChannels(path string) tea.Cmd {
	if m.showFinished == nil {
		m.showFinished = map[string]bool{}
	}
	m.showFinished[path] = !m.showFinished[path]
	return m.rebuildSide()
}

func (m *Model) nextUnread() tea.Cmd {
	order := append(m.commsOrder(), channelOrder(m.sections())...)
	n := len(order)
	pos := slices.IndexFunc(order, func(c sectionChannel) bool { return m.view.kind == entryChannel && c.Path == m.view.path })
	for step := 1; step <= n; step++ {
		c := order[(pos+step)%n]
		if c.Unread > 0 && !(m.view.kind == entryChannel && c.Path == m.view.path) {
			m.focus = PaneMain
			return m.openView(view{kind: entryChannel, path: c.Path})
		}
	}
	m.flash = "no other channel has unread messages"
	return nil
}

// halfPage is half the focused pane's visible lines, counted in its rows.
func (m *Model) halfPage() int {
	switch m.focus {
	case PaneMain:
		return max(1, m.mainVP.Height()/2/max(1, m.mainRowLines))
	case PaneThread:
		if m.view.kind == entryTasks {
			return max(1, m.threadVP.Height()/2)
		}
		return max(1, m.threadVP.Height()/2/3)
	}
	return max(1, m.sideVP.Height()/2)
}

func clampMove(pos, delta, n int) int { return max(0, min(n-1, pos+delta)) }

func (m *Model) moveBy(delta int) tea.Cmd {
	m.freeMain, m.freeThread = nil, nil
	switch m.focus {
	case PaneSidebar:
		next := m.sideCur
		step := 1
		if delta < 0 {
			step = -1
		}
		// Walk selectable rows only, as far as delta allows.
		for moved := 0; moved != delta; moved += step {
			i := next + step
			for i >= 0 && i < len(m.side) && !m.side[i].selectable() {
				i += step
			}
			if i < 0 || i >= len(m.side) {
				break
			}
			next = i
		}
		if next == m.sideCur {
			return nil
		}
		return m.moveSide(next)
	case PaneMain:
		if m.view.kind == entryTasks {
			return m.moveTask(delta)
		}
		if m.view.kind == entryProjects {
			return m.moveProj(delta)
		}
		if m.view.kind == entryTickets {
			m.moveTicket(delta)
			return nil
		}
		m.arrivedMain = map[int64]bool{} // scrolling clears "↓ N new"
		before := m.mainCur
		m.mainCur = clampMove(m.mainCur, delta, len(m.items))
		if m.mainCur != before {
			return m.loadThread()
		}
	case PaneThread:
		if m.view.kind == entryTasks {
			m.detail.off = max(0, m.detail.off+delta)
			return nil
		}
		m.arrivedThread = map[int64]bool{}
		m.threadCur = clampMove(m.threadCur, delta, len(m.thread))
	}
	return nil
}

// moveSide moves the sidebar cursor to row next and previews its view.
func (m *Model) moveSide(next int) tea.Cmd {
	m.sideCur = next
	r := m.side[next]
	if r.kind == entryGroup || r.kind == entryCommsMission || r.view() == m.view {
		return nil // a section header only folds; it opens no view
	}
	// A preview closes the thread pane, so it never shows another
	// channel's thread, nor marks one, while the main pane changes.
	if m.threadOpen && m.view.kind != entryTasks {
		m.threadOpen, m.thread, m.threadID = false, nil, 0
	}
	m.setView(r.view())
	return m.loadItems(false)
}

// readAllRoots is G in a channel: every thread root counts as seen, the
// ones G skips included. Replies still count only when drawn in the thread
// pane; gg marks nothing it skips.
func (m *Model) readAllRoots() {
	if m.focus != PaneMain || !m.marking() {
		return
	}
	for _, it := range m.items {
		if !m.rootSeen(it) {
			m.seenSet[it.msg.ID] = true
		}
	}
}

// clearArrivals clears the focused pane's "↓ N new".
func (m *Model) clearArrivals() {
	switch m.focus {
	case PaneMain:
		m.arrivedMain = map[int64]bool{}
	case PaneThread:
		m.arrivedThread = map[int64]bool{}
	}
}

// threadAtBottom reports whether the thread's newest message is drawn in a
// watched thread pane.
func (m *Model) threadAtBottom() bool {
	last := len(m.thread) - 1
	_, _, threadW := m.columns()
	return m.watching() && threadW > 0 && last >= 0 && last < len(m.threadStarts) && onScreen(m.threadVP, m.threadStarts[last])
}

// dropDrawnArrivals forgets the live arrivals whose header is on screen, so
// "↓ N new" counts only what is still below the visible rows.
func (m *Model) dropDrawnArrivals() {
	if !m.watching() {
		return
	}
	for i, start := range m.mainStarts {
		if i < len(m.items) && m.mainShown() && onScreen(m.mainVP, start) {
			delete(m.arrivedMain, m.items[i].msg.ID)
		}
	}
	if _, _, threadW := m.columns(); threadW > 0 && m.threadOpen {
		for i, start := range m.threadStarts {
			if i < len(m.thread) && onScreen(m.threadVP, start) {
				delete(m.arrivedThread, m.thread[i].ID)
			}
		}
	}
}

// threadReadMsg answers readThreadInbox.
type threadReadMsg struct{ err error }

// readThreadInbox marks read the unread thread and mention inbox entries
// of replies drawn in the thread pane, as Slack's Threads clears a thread
// once its replies are seen. Only an engaged view marks: a sidebar preview
// marks nothing. It uses the port's MarkRead in a Cmd.
func (m *Model) readThreadInbox() tea.Cmd {
	if len(m.threadInbox) == 0 || !m.threadOpen || !m.watching() || !m.engaged {
		return nil
	}
	if _, _, threadW := m.columns(); threadW == 0 {
		return nil
	}
	var ids []int64
	for i, start := range m.threadStarts {
		if i < len(m.thread) && m.threadInbox[m.thread[i].ID] && onScreen(m.threadVP, start) {
			ids = append(ids, m.thread[i].ID)
			delete(m.threadInbox, m.thread[i].ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	ctx, s, actor := m.ctx, m.store, m.actor
	return func() tea.Msg {
		_, err := s.MarkRead(ctx, actor, ids)
		return threadReadMsg{err: err}
	}
}

// Location names the open view the way the status bar shows it.
func (m *Model) Location() string {
	if !m.opened {
		return "loading…"
	}
	if m.view.kind == entryTasks {
		return "tasks · " + taskTabs[m.taskTab]
	}
	return m.view.Location()
}

func errorText(err error) string { return fmt.Sprintf("error: %v", err) }

// ownChannels lists the channels for the sidebar: every public channel, and
// the private channels the actor made, posted in, or explicitly follows.
// Private only hides listings; this is not access control.
func ownChannels(ctx context.Context, s bus.Store, actor string, follows []bus.FollowTarget) ([]bus.Channel, error) {
	all, err := s.Channels(ctx, bus.ChannelFilter{Actor: actor, IncludePrivate: true})
	if err != nil {
		return nil, err
	}
	out := all[:0:0]
	for _, ch := range all {
		if ch.Private && ch.CreatedBy != actor && !slices.Contains(follows, bus.FollowTarget{Channel: ch.Path}) {
			mine, err := s.Read(ctx, bus.ReadFilter{Channel: ch.Path, Author: actor, Limit: 1})
			if err != nil {
				return nil, err
			}
			if len(mine) == 0 {
				continue
			}
		}
		out = append(out, ch)
	}
	return out, nil
}

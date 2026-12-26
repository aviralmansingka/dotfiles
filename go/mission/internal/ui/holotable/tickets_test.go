package holotable

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

func ticketsModel(t *testing.T, w, h int) *Model {
	t.Helper()
	m := seeded(t, w, h, WithTickets(NewDemoTickets(time.Now())))
	press(m, "gk")
	return m
}

func seesNone(t *testing.T, m *Model, words ...string) {
	t.Helper()
	for _, w := range words {
		if strings.Contains(screenText(m), w) {
			t.Fatalf("screen shows %q:\n%s", w, screenText(m))
		}
	}
}

func TestTicketsListOpenFilterAndRead(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{160, 45}, {80, 24}, {48, 40}} {
		m := ticketsModel(t, size[0], size[1])
		assertFrame(t, m, size[0], size[1])
		seesAll(t, m, "7 open", "In Progress 1", "SHOP-31", "Todo 2", "◆ Warn when stock", "Backlog 2", "SHOP-12")
		seesNone(t, m, "SHOP-9")
		press(m, "enter")
		assertFrame(t, m, size[0], size[1])
		seesAll(t, m, "▤ SHOP-31", "Checkout loses the discount", "Urgent", "WELCOME10")
		seesNone(t, m, "SHOP-30")
		press(m, "esc", "j", "enter")
		seesAll(t, m, "▤ SHOP-30", "no description")
		press(m, "esc", "d")
		seesAll(t, m, "2 finished", "SHOP-9", "SHOP-4")
		seesNone(t, m, "SHOP-31")
		press(m, "d", "/", "ben high", "enter")
		seesAll(t, m, "2 open of 7", "SHOP-30", "SHOP-28")
		seesNone(t, m, "SHOP-31")
		press(m, "esc")
		seesAll(t, m, "7 open", "SHOP-31")
	}
}

func TestATicketScrollsAndKeepsItsPlace(t *testing.T) {
	t.Parallel()
	m := ticketsModel(t, 48, 16)
	press(m, "enter")
	seesAll(t, m, "Checkout loses")
	press(m, "G")
	seesAll(t, m, "whole order")
	press(m, "gg")
	seesAll(t, m, "Checkout loses")
	press(m, "esc", "G")
	seesAll(t, m, "SHOP-12")
	drain(m, m.loadTickets())
	if tk, _ := m.selectedTicket(); tk.ID != "SHOP-12" {
		t.Fatalf("a refresh moved the selection to %s", tk.ID)
	}
}

func TestTicketsTapAndSwipe(t *testing.T) {
	t.Parallel()
	m := ticketsModel(t, 48, 40)
	touch(t, m, tapSteps(cellOf(t, m, "SHOP-30"))...)
	seesAll(t, m, "▤ SHOP-30", "no description")
	touch(t, m, swipeSteps(10, 20, 15, 150*time.Millisecond)...)
	seesAll(t, m, "7 open")
	touch(t, m, tapSteps(cellOf(t, m, "⌕"))...)
	press(m, "euros", "enter")
	seesAll(t, m, "1 open of 7", "SHOP-33")
}

type brokenTickets struct{}

func (brokenTickets) TrackerTickets(context.Context, bool) ([]mission.TrackerTicket, error) {
	return nil, errors.New("linear: HTTP 500")
}

func TestTicketsSayWhenLinearFails(t *testing.T) {
	t.Parallel()
	m := seeded(t, 140, 40, WithTickets(brokenTickets{}))
	press(m, "gk")
	seesAll(t, m, "Linear could not be read", "HTTP 500")
}

func TestNoTicketsPageWithoutLinear(t *testing.T) {
	t.Parallel()
	m := seeded(t, 140, 40)
	press(m, "gk")
	seesNone(t, m, "▤ Tickets")
}

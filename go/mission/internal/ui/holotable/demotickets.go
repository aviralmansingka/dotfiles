package holotable

import (
	"context"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

type DemoTickets struct{ at time.Time }

func NewDemoTickets(now time.Time) DemoTickets { return DemoTickets{now} }

func (d DemoTickets) TrackerTickets(_ context.Context, finished bool) ([]mission.TrackerTicket, error) {
	ticket := func(id, title, state, kind, priority, assignee string, age time.Duration) mission.TrackerTicket {
		return mission.TrackerTicket{Repo: "shop", ID: id, Title: title, URL: "https://linear.app/demo/issue/" + id, State: state, Kind: kind,
			Priority: priority, Assignee: assignee, Updated: d.at.Add(-age)}
	}
	if finished {
		return []mission.TrackerTicket{
			ticket("SHOP-9", "Send receipts from the new address", "Done", "completed", "", "ana", 26*time.Hour),
			ticket("SHOP-4", "Try a second payment provider", "Canceled", "canceled", "", "", 90*time.Hour),
		}, nil
	}
	checkout := ticket("SHOP-31", "Checkout loses the discount code", "In Progress", "started", "Urgent", "ana", 12*time.Minute)
	checkout.Labels = []string{"bug", "checkout"}
	checkout.Text = "A discount code entered on the cart page is gone after the address step.\n\n## Steps\n\n1. Add anything to the cart\n2. Enter `WELCOME10`\n3. Continue to the address\n\n## Expected\n\n- The total keeps the discount\n- The code stays editable\n\nThe cart sends the code, and the address form **replaces** the whole order."
	stock := ticket("SHOP-28", "Warn when stock runs low", "Todo", "unstarted", "High", "ben", 3*time.Hour)
	stock.Mission, stock.Labels = true, []string{"mission"}
	threshold := ticket("SHOP-29", "Let each product set its own threshold", "Todo", "unstarted", "Medium", "", 5*time.Hour)
	threshold.Parent = "SHOP-28"
	return []mission.TrackerTicket{
		checkout,
		ticket("SHOP-30", "Order page takes four seconds to open", "In Review", "started", "High", "ben", 2*time.Hour),
		stock, threshold,
		ticket("SHOP-33", "Customer asks for invoices in euros", "Triage", "triage", "", "", 40*time.Minute),
		ticket("SHOP-17", "Gift cards", "Backlog", "backlog", "Low", "", 300*time.Hour),
		ticket("SHOP-12", "Store opening hours on the contact page", "Backlog", "backlog", "", "", 700*time.Hour),
	}, nil
}

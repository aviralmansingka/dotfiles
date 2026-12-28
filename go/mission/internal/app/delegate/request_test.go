package delegate

import (
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

func TestHoldsStart(t *testing.T) {
	for _, tc := range []struct {
		held bool
		text []string
	}{
		{false, []string{"Fix the login bug and add a test."}},
		{false, []string{"Fix why agents don't start after a reboot."}},
		{false, []string{"Speed up the tests, but don't launch pi in them."}},
		{false, []string{"File uploads are broken. Fix them."}},
		{false, []string{"Plan a trip page and build it."}},
		{false, []string{"File an issue for the login bug and start it."}},
		{false, []string{"Fix the login bug.\n> don't start it"}},
		{false, []string{"File this, don't start it.", "The web login. Start it now."}},
		{true, []string{"File this, don't start it."}},
		{true, []string{"Just file it."}},
		{true, []string{"Draft a mission for dark mode."}},
		{true, []string{"Fix the login bug. Don’t start yet."}},
		{true, []string{"Add dark mode, but do not start any missions until Monday."}},
		{true, []string{"Write it up without starting it."}},
		{true, []string{"Fix the login bug.", "The web login, but hold off for now."}},
	} {
		var request []bus.Message
		for i, text := range tc.text {
			request = append(request, bus.Message{ID: int64(i + 1), Text: text})
		}
		if _, held := holdsStart(request); held != tc.held {
			t.Errorf("%q held = %v, want %v", tc.text, held, tc.held)
		}
	}
}

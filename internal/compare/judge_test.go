package compare

import "testing"

func TestJudgeOldData(t *testing.T) {
	t.Parallel()

	same := Probe{Ran: true, OK: true, Output: "42", Stdout: "42"}
	other := Probe{Ran: true, OK: true, Output: "43", Stdout: "43"}
	keeps := Facts{Restarted: true, Read: same, ReadAgain: same}
	forgets := Facts{Restarted: true, Read: same, ReadAgain: other}

	for _, test := range []struct {
		name     string
		oldFacts Facts
		result   upgrade
		want     Status
	}{
		{"both read the same", keeps, upgrade{ran: true, read: same}, OK},
		{"only the new image reads something else", keeps, upgrade{ran: true, read: other}, Break},
		{"only the new image does not start", keeps, upgrade{ran: true, startError: "exited"}, Break},
		{"the old image reads something else too", forgets, upgrade{ran: true, read: other}, Skip},
		{"the old image forgets, the new one does not start", forgets, upgrade{ran: true, startError: "exited"}, Break},
		{"the old image does not restart either", Facts{Read: same}, upgrade{ran: true, startError: "exited"}, Skip},
		{"nothing was read", Facts{Restarted: true}, upgrade{ran: true}, Skip},
		{"there was no data", keeps, upgrade{}, Skip},
	} {
		got := judgeOldData(test.oldFacts, Facts{}, test.result, Options{})
		if got.Status != test.want || got.Detail == "" {
			t.Errorf("%s: got %+v, want %s", test.name, got, test.want)
		}
	}
}

package machine_test

import (
	"strings"
	"testing"

	"github.com/dayamjz/assistant/internal/machine"
	"github.com/dayamjz/assistant/internal/machine/vocabtest"
	"github.com/dayamjz/assistant/internal/taskstate"
)

// A task whose stop hold was answered stop resolves Unknown from the process
// tier, and TaskPhrase reads Basis.LeftByStop to say the work was left by
// that answer, never that what is happening to it could not be decided. The
// controls keep today's rows: the same resolution with no stop answered is
// the undecided row, a task still waiting on the stop's hold is the hold
// tier's row, and the basis fact beside another state changes nothing.
func TestATaskLeftByItsStopAnswerIsPhrasedAsLeftNotUndecided(t *testing.T) {
	t.Parallel()
	vocabtest.Control(t)
	key := taskstate.StopHoldKey("t", 1)
	left := machine.Task{State: taskstate.Resolution{
		State: taskstate.Unknown, Source: taskstate.SourceProcess,
		Basis: taskstate.Basis{Process: taskstate.Dead, LeftByStop: key},
	}}
	got := machine.TaskPhrase(left)
	if got != machine.LeftByStop {
		t.Fatalf("a task left by its stop answer is phrased %q, want %q", got, machine.LeftByStop)
	}
	vocabtest.Assert(t, got.String())
	if strings.Contains(got.String(), "could not be decided") {
		t.Fatalf("the row %q still says the work could not be decided", got)
	}

	undecided := left
	undecided.State.Basis.LeftByStop = ""
	if got := machine.TaskPhrase(undecided); got == machine.LeftByStop || !strings.Contains(got.String(), "could not be decided") {
		t.Errorf("a dead terminal nobody decided about is phrased %q, want the undecided row", got)
	}
	held := machine.Task{State: taskstate.Resolution{
		State: taskstate.Held, Source: taskstate.SourceHold, Basis: taskstate.Basis{Hold: key},
	}}
	if got := machine.TaskPhrase(held); got == machine.LeftByStop {
		t.Error("a task still waiting on its stop hold is phrased as left by the answer")
	}
	running := machine.Task{State: taskstate.Resolution{
		State: taskstate.Running, Source: taskstate.SourceProcess, Progress: true,
		Basis: taskstate.Basis{Process: taskstate.Live, LeftByStop: key},
	}}
	if got := machine.TaskPhrase(running); got == machine.LeftByStop {
		t.Error("a task whose terminal is live is phrased as left by a stop answer")
	}
}

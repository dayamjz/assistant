package journey_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/dayamjz/assistant/internal/agents/standin"
	"github.com/dayamjz/assistant/internal/fixture"
	"github.com/dayamjz/assistant/internal/journey"
	"github.com/dayamjz/assistant/internal/machine"
	"github.com/dayamjz/assistant/internal/principles"
	"github.com/dayamjz/assistant/internal/taskstate"
)

// leftByStop is what the binary said about two tasks whose workers were
// stopped: one whose stop hold was answered stop, and one whose stop hold
// was left open, the control.
type leftByStop struct {
	// answered is whether the stop answer exited successfully, and
	// stopKey the key of the hold the stop on the left task registered.
	answered bool
	stopKey  string
	// left and open are what assistant --json coordinator tasks answered
	// for each task.
	left, open machine.Task
	// leftLine and openLine are each task's line from assistant tasks as a
	// person reads it, found by the project the task was created for.
	leftLine, openLine string
}

// TestAWorkerStoppedAndLeftReadsAsLeftNotUndecided is issue #791's
// acceptance, driven through the binary that ships. Two tasks' workers are
// launched for real and stopped through the coordinator client, which opens
// a stop hold on each. One hold is answered stop, "leave it where it
// stopped"; the other is left open as the control.
//
// The left task still resolves Unknown from the process tier, because PRD
// section 6's relaunch row has stop leave the task where its records put it
// and the state is computed from those records (P8); the structured answer
// also names, in its basis, the stop hold the answer closed. The line a
// person reads says the work was stopped and left by that answer and what
// can still be done with it, and not that what is happening to it could not
// be decided. The task whose stop hold is still open keeps today's answer:
// Held from the hold, no such basis fact, and not the new line.
func TestAWorkerStoppedAndLeftReadsAsLeftNotUndecided(t *testing.T) {
	requiresIdentifiedPeer(t)
	principles.Cite(t, principles.P8)

	scenario, primary := cloned(t)
	agent := standin.New(t, standin.Script{
		Worker: &standin.WorkerScript{Exchanges: []standin.Exchange{{Contains: workerInstructions, Reply: "on it"}}},
	})
	j := open(t, scenario, func(o *journey.Options) { o.Dir = primary; o.AgentArguments = agent.Arguments() })
	var initialized machine.Init
	if err := succeeds(t, j.Command("init", "--default-branch", fixture.DefaultBranch)).Decode(&initialized); err != nil {
		t.Fatalf("reading what init answered: %v", err)
	}
	serve(t, j)

	const leftProject, openProject = "left-by-stop", "stop-still-open"
	stop := func(project string) (string, machine.TaskStopped) {
		t.Helper()
		var created machine.TaskCreated
		if err := succeeds(t, j.Command("coordinator", "create", "--shape", "delivery", "--project", project,
			"--repository", initialized.Repository.ID, "--branch", "task/"+project,
			"--instructions", workerInstructions)).Decode(&created); err != nil {
			t.Fatalf("reading what create answered: %v", err)
		}
		id := created.Record.ID
		awaitTask(t, j, id, func(task machine.Task) bool {
			return task.State.State == taskstate.Running && task.State.Source == taskstate.SourceProcess
		})
		var stopped machine.TaskStopped
		if err := succeeds(t, j.Command("coordinator", "stop", id)).Decode(&stopped); err != nil {
			t.Fatalf("reading what stop answered: %v", err)
		}
		if !stopped.Hold.Open() {
			t.Fatalf("the stop opened no hold: %+v", stopped)
		}
		return id, stopped
	}
	leftID, leftStop := stop(leftProject)
	openID, _ := stop(openProject)

	var observed leftByStop
	observed.stopKey = leftStop.Hold.Key
	observed.answered = j.Command(append(machine.TaskAnswering(leftID).Args, machine.AnswerStop)...).Code == machine.ExitOK
	awaitTask(t, j, leftID, func(task machine.Task) bool { return task.State.Source != taskstate.SourceHold })

	for _, read := range []struct {
		id   string
		into *machine.Task
	}{{leftID, &observed.left}, {openID, &observed.open}} {
		if err := succeeds(t, j.Command("coordinator", "tasks", read.id)).Decode(read.into); err != nil {
			t.Fatalf("reading task %s through the coordinator: %v", read.id, err)
		}
	}
	plain := j.CommandPlainBounded(j.Dir(), 0, "tasks")
	if plain.Code != machine.ExitOK {
		t.Fatalf("assistant tasks exited %s:\n%s", plain.Code, plain)
	}
	t.Logf("assistant tasks:\n%s", plain.Stdout)
	for _, line := range lines(plain.Stdout) {
		switch {
		case strings.HasPrefix(line, leftProject+": "):
			observed.leftLine = line
		case strings.HasPrefix(line, openProject+": "):
			observed.openLine = line
		}
	}

	undecided := machine.TaskPhrase(machine.Task{State: taskstate.Resolution{
		State: taskstate.Unknown, Source: taskstate.SourceProcess, Basis: taskstate.Basis{Process: taskstate.Dead},
	}}).Outcome
	check := journey.Check[leftByStop]{
		What: "#791: a stopped worker left by its stop answer reads as left",
		Clauses: []journey.Clause[leftByStop]{
			{States: "the stop answer exited successfully", Holds: func(o leftByStop) error {
				if !o.answered {
					return errors.New("the answer stop was refused")
				}
				return nil
			}},
			{States: "the coordinator reads the left task as unknown from its ended terminal, the state its records put it in", Holds: func(o leftByStop) error {
				if s := o.left.State; s.State != taskstate.Unknown || s.Source != taskstate.SourceProcess || s.Basis.Process != taskstate.Dead {
					return fmt.Errorf("the left task reads %s from %s with its terminal %s", s.State, s.Source, s.Basis.Process)
				}
				return nil
			}},
			{States: "the coordinator's answer names the stop hold the answer closed", Holds: func(o leftByStop) error {
				if o.stopKey == "" || o.left.State.Basis.LeftByStop != o.stopKey {
					return fmt.Errorf("the basis names %q as left by stop, and the stop registered %q", o.left.State.Basis.LeftByStop, o.stopKey)
				}
				return nil
			}},
			{States: "the left task's line says it was stopped and left by the answer, and what can still be done", Holds: func(o leftByStop) error {
				if o.leftLine != leftProject+": "+machine.LeftByStop.String() {
					return fmt.Errorf("the left task's line is %q", o.leftLine)
				}
				return nil
			}},
			{States: "the left task's line does not say what is happening could not be decided", Absence: true,
				Possible: func(o leftByStop) error {
					if o.leftLine == "" {
						return errors.New("assistant tasks printed no line for the left task")
					}
					return nil
				},
				Holds: func(o leftByStop) error {
					if strings.Contains(o.leftLine, undecided) {
						return fmt.Errorf("the left task's line is %q", o.leftLine)
					}
					return nil
				}},
			{States: "the control, a task whose stop hold is still open, reads held from the hold with no stop answer in its basis", Holds: func(o leftByStop) error {
				if s := o.open.State; s.State != taskstate.Held || s.Source != taskstate.SourceHold || s.Basis.LeftByStop != "" {
					return fmt.Errorf("the control reads %s from %s, left by stop %q", s.State, s.Source, s.Basis.LeftByStop)
				}
				return nil
			}},
			{States: "the control's line keeps today's phrase for a task waiting on its answer", Holds: func(o leftByStop) error {
				if o.openLine != openProject+": "+machine.TaskPhrase(o.open).String() || strings.Contains(o.openLine, machine.LeftByStop.Outcome) {
					return fmt.Errorf("the control's line is %q", o.openLine)
				}
				return nil
			}},
		},
		Counterfeits: []journey.Counterfeit[leftByStop]{
			{Named: "the stop answer was refused", Break: func(o leftByStop) leftByStop {
				o.answered = false
				return o
			}},
			{Named: "the left task was given a state of its own", Break: func(o leftByStop) leftByStop {
				o.left.State.State = taskstate.Failed
				return o
			}},
			{Named: "the basis named no stop answer", Break: func(o leftByStop) leftByStop {
				o.left.State.Basis.LeftByStop = ""
				return o
			}},
			{Named: "the left task's line was today's undecided phrase", Break: func(o leftByStop) leftByStop {
				o.leftLine = leftProject + ": " + machine.TaskPhrase(machine.Task{State: taskstate.Resolution{
					State: taskstate.Unknown, Source: taskstate.SourceProcess,
				}}).String()
				return o
			}},
			{Named: "the left task's line carried the new phrase after the undecided one", Break: func(o leftByStop) leftByStop {
				o.leftLine = leftProject + ": " + undecided + " " + machine.LeftByStop.String()
				return o
			}},
			{Named: "the control was read as left by a stop answer", Break: func(o leftByStop) leftByStop {
				o.open.State.Basis.LeftByStop = o.stopKey
				return o
			}},
			{Named: "the control's line was the new phrase", Break: func(o leftByStop) leftByStop {
				o.openLine = openProject + ": " + machine.LeftByStop.String()
				return o
			}},
		},
	}
	if err := check.Verify(observed); err != nil {
		t.Fatalf("%v\n%s", err, j.ServiceLog())
	}
}

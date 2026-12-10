package taskstate

import (
	"testing"
	"time"

	"github.com/dayamjz/assistant/internal/store"
)

// stopHold is the stop's hold for task "t" and the attempt, open, or
// answered with the word when answer is not empty.
func stopHold(attempt int64, answer string) store.Hold {
	h := store.Hold{Key: StopHoldKey("t", attempt), TaskID: store.Known("t"),
		Subject: "whether to begin this work again", OpenedAt: epoch}
	if answer != "" {
		h.Resolution, h.ResolvedAt = store.Known(answer), store.Known(epoch.Add(time.Hour))
	}
	return h
}

// A task whose stop hold for its latest attempt was answered stop still
// resolves Unknown from the process tier once its terminal is dead, PRD
// section 6's relaunch row ("stop leaves the task where its records put
// it"), and its basis names the hold, so a reader can tell it from a task
// nobody decided about. Every row beside it is a control that changes one
// fact and leaves the basis empty: the hold still open (Held, today's
// answer), answered retry, keyed by an earlier attempt than the latest,
// naming another task, and a hold of another key space answered stop.
func TestAStopAnsweredStopIsRecordedBesideTheStateItLeaves(t *testing.T) {
	delivery := store.Task{ID: "t", Shape: store.TaskDelivery}
	other := stopHold(1, store.AnswerStop)
	other.Key, other.TaskID = StopHoldKey("u", 1), store.Known("u")
	bound := stopHold(1, store.AnswerStop)
	bound.Key = "task/t/relaunch-bound/1"
	cases := []struct {
		name    string
		attempt int64
		hold    store.Hold
		state   State
		source  Source
		left    string
	}{
		{"answered stop for the latest attempt", 1, stopHold(1, store.AnswerStop), Unknown, SourceProcess, StopHoldKey("t", 1)},
		{"still open", 1, stopHold(1, ""), Held, SourceHold, ""},
		{"answered retry", 1, stopHold(1, "retry"), Unknown, SourceProcess, ""},
		{"answered stop for an earlier attempt", 2, stopHold(1, store.AnswerStop), Unknown, SourceProcess, ""},
		{"naming another task", 1, other, Unknown, SourceProcess, ""},
		{"another key space answered stop", 1, bound, Unknown, SourceProcess, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Resolve(Inputs{Task: delivery, Attempt: c.attempt, Holds: []store.Hold{c.hold}, Process: Dead})
			if got.State != c.state || got.Source != c.source {
				t.Fatalf("resolved %s from %s, want %s from %s", got.State, got.Source, c.state, c.source)
			}
			if got.Basis.LeftByStop != c.left {
				t.Fatalf("the basis says left by stop %q, want %q", got.Basis.LeftByStop, c.left)
			}
		})
	}
}

// InputsOf carries the latest attempt's sequence, so a snapshot read from
// the store reaches the stop hold of the attempt it ended with.
func TestInputsOfCarriesTheLatestAttempt(t *testing.T) {
	snap := store.TaskSnapshot{Task: store.Task{ID: "t"}, Attempts: []store.TaskAttempt{
		{TaskID: "t", Sequence: 1}, {TaskID: "t", Sequence: 2},
	}}
	if got := InputsOf(snap).Attempt; got != 2 {
		t.Fatalf("InputsOf carries attempt %d, want 2", got)
	}
	if got := InputsOf(store.TaskSnapshot{Task: store.Task{ID: "t"}}).Attempt; got != 0 {
		t.Fatalf("a task never launched carries attempt %d, want 0", got)
	}
}

// ParseStopHold reads back exactly what StopHoldKey writes and nothing else.
func TestAStopHoldKeyReadsBackAndNothingElseDoes(t *testing.T) {
	task, attempt, ok := ParseStopHold(StopHoldKey("abc123", 7))
	if !ok || task != "abc123" || attempt != 7 {
		t.Fatalf("read back %q %d %t", task, attempt, ok)
	}
	for _, key := range []string{
		"", "task/abc/stopped/", "task/abc/stopped/0", "task/abc/stopped/-1", "task/abc/stopped/07",
		"task/abc/stopped/1x", "task//stopped/1", "abc/stopped/1", "task/abc/relaunch-bound/1",
	} {
		if _, _, ok := ParseStopHold(key); ok {
			t.Errorf("%q parsed as a stop hold", key)
		}
	}
}

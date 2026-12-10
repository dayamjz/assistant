package machine

import (
	"sort"
	"strconv"

	"github.com/dayamjz/assistant/internal/store"
	"github.com/dayamjz/assistant/internal/supervisor"
	"github.com/dayamjz/assistant/internal/taskstate"
)

// CoordinatorCatchUp is assistant coordinator catch-up: the arm verdict, queued
// wakes, open decisions, every task's state and open kept work, as compact rows
// a session with no memory of the fleet acts from; it hands out, answers and
// marks nothing. Each list holds at most CatchUpRows rows, its More count
// exactly how many were left out; CoordinatorCatchUpOf owns which are kept.
type CoordinatorCatchUp struct {
	// Supervision is the verdict assistant coordinator supervision gives.
	Supervision supervisor.Arm `json:"supervision"`
	Wakes       []WakeRow      `json:"wakes"`
	MoreWakes   int            `json:"more_wakes"`
	Holds       []HoldRow      `json:"holds"`
	MoreHolds   int            `json:"more_holds"`
	Tasks       []TaskRow      `json:"tasks"`
	MoreTasks   int            `json:"more_tasks"`
	Kept        []KeptRow      `json:"kept"`
	MoreKept    int            `json:"more_kept"`
}

// CatchUpRows bounds each list of CoordinatorCatchUp; it is not a setting.
const CatchUpRows = 50

// WakeRow is one queued wake, as catch-up lists it and a drain answers it
// (DrainedWakes), built by wakeRows alone: ID its number in its shape, Acknowledge the one
// argument acknowledge takes for it, Line the phrase table's row, and the rest
// what its shape is acted on by (a task's marker holds a terminal-gone's session).
type WakeRow struct {
	ID          int64  `json:"id"`
	Acknowledge string `json:"acknowledge"`
	Task        string `json:"task,omitempty"`
	Kind        string `json:"kind"`
	Marker      string `json:"marker,omitempty"`
	Domain      string `json:"domain,omitempty"`
	KeptWork    int64  `json:"kept_work,omitempty"`
	Repository  string `json:"repository,omitempty"`
	Pass        string `json:"pass,omitempty"`
	Detail      string `json:"detail,omitempty"`
	Line        string `json:"line"`
}

// HoldRow is one open decision, a hold record or a held run (Run, no Key),
// with Answer, the existing answer path. A held run's Subject is its question
// and Decision its checkpoint's decision, the stage's findings among them.
type HoldRow struct {
	Key      string    `json:"key,omitempty"`
	Task     string    `json:"task,omitempty"`
	Run      string    `json:"run,omitempty"`
	Subject  string    `json:"subject"`
	Detail   string    `json:"detail,omitempty"`
	Decision *Decision `json:"decision,omitempty"`
	Answer   Answering `json:"answer"`
}

// TaskRow is one task's resolved state; Line is TaskPhrase's reading of it.
type TaskRow struct {
	ID      string          `json:"id"`
	Project string          `json:"project"`
	Branch  string          `json:"branch,omitempty"`
	State   taskstate.State `json:"state"`
	Line    string          `json:"line"`
}

// KeptRow is one open kept work entry; --hold names its Key, given --task or --run.
type KeptRow struct {
	ID     int64  `json:"id"`
	Key    string `json:"key"`
	Task   string `json:"task,omitempty"`
	Run    string `json:"run,omitempty"`
	Branch string `json:"branch,omitempty"`
	Reason string `json:"reason"`
}

// CoordinatorCatchUpOf compacts and bounds what the service resolved; wakes,
// holds and kept work keep their order. Tasks a listed row names come first,
// then unfinished ones newest first, then Landed and Complete ones newest
// first, and the cut at CatchUpRows takes from the end, so a named task is
// cut only when more than CatchUpRows are named.
func CoordinatorCatchUpOf(arm supervisor.Arm, queued QueuedWakes, waiting []Waiting, tasks []Task, kept []store.KeptWork) CoordinatorCatchUp {
	out := CoordinatorCatchUp{Supervision: arm, Wakes: []WakeRow{}, Holds: []HoldRow{}, Tasks: []TaskRow{}, Kept: []KeptRow{}}
	tasked := make([]store.Wake, len(queued.Wakes))
	for i, w := range queued.Wakes {
		tasked[i] = w.Wake
	}
	wakes := wakeRows(tasked, queued.DomainWakes, queued.KeptWorkWakes, queued.HousekeepingWakes)
	out.Wakes, out.MoreWakes = cut(out.Wakes, wakes)

	var holds []HoldRow
	for _, w := range waiting {
		switch {
		case w.Hold != nil:
			holds = append(holds, HoldRow{Key: w.Hold.Key, Task: w.Hold.TaskID.Or(""), Run: w.Hold.RunID.Or(""),
				Subject: w.Hold.Subject, Detail: w.Hold.Detail, Answer: w.Answer})
		case w.Run != nil:
			row := HoldRow{Run: w.Run.Record.ID, Subject: w.Run.Phrase().String(), Decision: w.Run.Decision, Answer: w.Answer}
			if w.Run.Decision != nil {
				row.Subject = w.Run.Decision.Question
			}
			holds = append(holds, row)
		}
	}
	out.Holds, out.MoreHolds = cut(out.Holds, holds)

	var keptRows []KeptRow
	for _, k := range kept {
		keptRows = append(keptRows, KeptRow{ID: k.ID, Key: k.Key(), Task: k.TaskID.Or(""), Run: k.RunID.Or(""),
			Branch: k.Branch.Or(""), Reason: k.Reason})
	}
	out.Kept, out.MoreKept = cut(out.Kept, keptRows)

	named := map[string]bool{}
	for _, w := range out.Wakes {
		named[w.Task] = true
	}
	for _, h := range out.Holds {
		named[h.Task] = true
	}
	for _, k := range out.Kept {
		named[k.Task] = true
	}
	rank := func(t Task) int {
		if named[t.Record.ID] {
			return 0
		}
		if t.State.State == taskstate.Landed || t.State.State == taskstate.Complete {
			return 2
		}
		return 1
	}
	ordered := append([]Task(nil), tasks...)
	sort.SliceStable(ordered, func(i, j int) bool {
		ri, rj := rank(ordered[i]), rank(ordered[j])
		if ri != rj {
			return ri < rj
		}
		if a, b := ordered[i].Record.CreatedAt, ordered[j].Record.CreatedAt; !a.Equal(b) {
			return a.After(b)
		}
		return ordered[i].Record.ID < ordered[j].Record.ID
	})
	for i, t := range ordered {
		if i >= CatchUpRows {
			out.MoreTasks = len(ordered) - i
			break
		}
		out.Tasks = append(out.Tasks, TaskRow{ID: t.Record.ID, Project: t.Record.Project, Branch: t.Record.Branch.Or(""),
			State: t.State.State, Line: TaskPhrase(t).String()})
	}
	return out
}

// DrainedWakes is a drain as the coordinator reads it, the --json answer of
// assistant coordinator wakes and await: every row the drain handed out, as
// the WakeRow coordinator catch-up lists a queued wake as, the task rows,
// then the domain, kept-work and housekeeping rows, each shape oldest
// first. An empty list is a drain nothing was on offer to. Left out, and
// kept on Wakes, the service's answer this is made from: every row's
// creation, handled and acknowledged-by fields and its handout count and
// time; the marker of every row but a task's; a domain row's delegation;
// and a kept-work row's project and branch. Who a drain handed a row to,
// and under which attachment, stays in the store's record and is on
// neither. A housekeeping row keeps its repository, pass and detail. The
// coordinator reads a task in full when it acts on one.
type DrainedWakes struct {
	Wakes []WakeRow `json:"wakes"`
}

// DrainedWakesOf compacts a drain into the rows catch-up lists, through the
// one constructor both call, so the two cannot drift apart.
func DrainedWakesOf(w Wakes) DrainedWakes {
	return DrainedWakes{Wakes: wakeRows(w.Wakes, w.DomainWakes, w.KeptWorkWakes, w.HousekeepingWakes)}
}

// wakeRows is the one constructor of WakeRow: each queued row of every shape,
// in the order given, with the argument acknowledge takes for it and the
// phrase table's row for its kind as its line. A task's row reads the same
// whatever project the task is in, so the project is not asked for.
func wakeRows(tasks []store.Wake, domains []store.DomainWake, kept []store.KeptWorkWake, housekeeping []store.HousekeepingWake) []WakeRow {
	rows := make([]WakeRow, 0, len(tasks)+len(domains)+len(kept)+len(housekeeping))
	typed := func(shape store.WakeShape, id int64, row WakeRow) WakeRow {
		row.ID, row.Acknowledge = id, "--"+acknowledgeFlags[shape]+"="+strconv.FormatInt(id, 10)
		return row
	}
	for _, w := range tasks {
		rows = append(rows, typed(store.WakeShapeTask, w.ID, WakeRow{Task: w.TaskID, Kind: w.Kind,
			Marker: w.Marker, Line: QueuedWakePhrase(QueuedWake{Wake: w}).Outcome}))
	}
	for _, w := range domains {
		rows = append(rows, typed(store.WakeShapeDomain, w.ID, WakeRow{Kind: w.Kind, Domain: w.Domain,
			Line: w.Domain + ": " + QueuedDomainWakePhrase(w).Outcome}))
	}
	for _, w := range kept {
		rows = append(rows, typed(store.WakeShapeKeptWork, w.ID, WakeRow{Kind: w.Kind, KeptWork: w.KeptWork,
			Line: QueuedKeptWorkWakePhrase(w).Outcome}))
	}
	for _, w := range housekeeping {
		rows = append(rows, typed(store.WakeShapeHousekeeping, w.ID, WakeRow{Kind: w.Kind, Repository: w.Repository,
			Pass: w.Pass.Or(""), Detail: w.Detail, Line: w.Repository + ": " + QueuedHousekeepingWakePhrase(w).Outcome}))
	}
	return rows
}

// cut appends at most CatchUpRows of rows to into and counts the rest.
func cut[T any](into, rows []T) ([]T, int) {
	if len(rows) > CatchUpRows {
		return append(into, rows[:CatchUpRows]...), len(rows) - CatchUpRows
	}
	return append(into, rows...), 0
}

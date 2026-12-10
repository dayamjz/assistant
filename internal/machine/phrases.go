package machine

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/dayamjz/assistant/internal/gate"
	"github.com/dayamjz/assistant/internal/pipeline"
	"github.com/dayamjz/assistant/internal/store"
	"github.com/dayamjz/assistant/internal/supervisor"
	"github.com/dayamjz/assistant/internal/taskstate"
)

// Phrase is one row of the vocabulary a person is spoken to in: what happened
// to their work, what it costs them, and what they decide next, as three
// sentences a renderer prints together. P13 asks for all three, and holding
// each in a field of its own is what makes that half of the rule structural
// rather than a substring somebody remembered to check: a row with an empty
// field fails the vocabulary test without anyone reading the prose.
//
// A row carries no task identifier, path, stage name, state label or watcher's
// word. The vocabulary test derives that forbidden set from the packages that
// own each kind of word and holds every row Phrases lists to it.
type Phrase struct {
	// Outcome is what happened to the person's work.
	Outcome string
	// Consequence is what that costs them, or that it costs nothing.
	Consequence string
	// Decision is what they decide next, or that there is nothing to decide.
	Decision string
}

// String is the phrase as a person reads it: the three sentences in order,
// separated by a space.
func (p Phrase) String() string {
	return strings.Join([]string{p.Outcome, p.Consequence, p.Decision}, " ")
}

// The pull guard's rows, composed as the string constants vocabulary.go
// exports and the guard's callers compare against.
var (
	phraseServiceDown = Phrase{
		Outcome:     "Work is under way and nothing is watching it,",
		Consequence: "so a worker that stops or needs a decision will go unnoticed until the service is up.",
		Decision:    "Run assistant service start.",
	}
	phraseServiceNotWatching = Phrase{
		Outcome:     "Work is under way and the service is up, but nothing in it is watching the fleet,",
		Consequence: "so a worker that stops or needs a decision will go unnoticed.",
		Decision:    "Run assistant service restart.",
	}
	phraseUndecided = Phrase{
		Outcome:     "Whether work is under way could not be decided, because this home could not be read,",
		Consequence: "so a worker that stops or needs a decision may go unnoticed.",
		Decision:    "Run assistant doctor.",
	}
)

// The stop guard's rows, composed as the string constants host.go exports
// and the host hook relays. Each is the first half of a composite: the host's
// message is the turn row followed by the pull guard's row for the verdict,
// through HostStopOf, so the turn row carries the outcome and the consequence
// and its Decision names no step of its own. It says the concrete next step
// is the sentence after it, which is the pull guard's row, so one message
// never carries two competing decisions and the two tables cannot say
// different things about one situation.
var (
	phraseTurnBlocked = Phrase{
		Outcome:     "This turn cannot end yet, because work is under way and nothing is watching it.",
		Consequence: "Ending it now would leave that work unwatched.",
		Decision:    "What to do next is the sentence after this one, and it comes before ending the turn.",
	}
	phraseTurnReEntered = Phrase{
		Outcome:     "This turn may end although work is under way and nothing is watching it, because the host re-entered it after a block.",
		Consequence: "The next turn is judged afresh.",
		Decision:    "What to do next is the sentence after this one.",
	}
)

// The stop guard installer's rows, one per result and one per refusal,
// chosen by HostInstallPhrase. None names the file or the line: both are
// machine text a person copies exactly, so the renderer prints them beside
// the row as they are. None says when the host reads its settings either,
// because that is the host's behaviour and nothing here establishes it; the
// rows say what this command did to the file and nothing past it.
var (
	phraseHostInstallPrinted = Phrase{
		Outcome:     "The line below is what the coordinator's host needs in the settings file named below to check, as each turn ends, whether work would be left unwatched.",
		Consequence: "Nothing was written, so the host's settings are as they were.",
		Decision:    "Add the line to that file yourself, beside any hooks it already has, or run this again with --write to have it added for you.",
	}
	phraseHostInstallWritten = Phrase{
		Outcome:     "The settings file named below now holds the line the coordinator's host needs to check, as each turn ends, whether work would be left unwatched.",
		Consequence: "Every other setting in the file was kept, in its order, though the file is laid out afresh.",
		Decision:    "Nothing to decide.",
	}
	phraseHostInstallPresent = Phrase{
		Outcome:     "The settings file named below already holds the line the coordinator's host needs.",
		Consequence: "Nothing was written, so the file is as it was.",
		Decision:    "Nothing to decide.",
	}
	phraseHostInstallConflict = Phrase{
		Outcome:     "The line was not added, because the settings file named below already runs this program's turn-end check with a different command, shown after the line.",
		Consequence: "Nothing was written, so the file is as it was; adding a second check would judge another binary or another home.",
		Decision:    "Decide which of the two the host should run, edit the file yourself, and run this again with --write if you still want the line below.",
	}
	phraseHostInstallAsync = Phrase{
		Outcome:     "The line was not added, because the settings file named below already runs this program's turn-end check in the background, and a background check cannot keep the turn open.",
		Consequence: "Nothing was written, so the file is as it was.",
		Decision:    "Edit that check so it is not marked to run in the background, and run this again with --write if you still want the line below.",
	}
	phraseHostInstallUnreadable = Phrase{
		Outcome:     "The line was not added, because the settings file named below could not be read as settings the line can be merged into.",
		Consequence: "Nothing was written, so the file is as it was.",
		Decision:    "Repair the file, or add the line below yourself, and run this again with --write if you still want it added for you.",
	}
	phraseHostInstallChanged = Phrase{
		Outcome:     "The line was not added, because the settings file named below changed while it was being merged.",
		Consequence: "Nothing was written, so whatever changed it was kept.",
		Decision:    "Run this again with --write.",
	}
)

// The host wake's rows: the notice typed, and beside the installer's own
// row, the wake offered or one of two reasons none was. None names the pane, the command
// or the key: they are machine text printed beside the row.
var (
	phraseHostWakeTyped = Phrase{
		Outcome:     "A notice about the fleet was typed into the coordinator's pane.",
		Consequence: "Nothing else was typed, and nothing was handed out or acknowledged.",
		Decision:    "Nothing to decide.",
	}
	phraseHostWakeOffered = Phrase{
		Outcome:     "The command below, set as the configuration key named below in this home's configuration file, has the service type a notice into this pane whenever something needs the coordinator.",
		Consequence: "Nothing was written to the configuration file, so the service does not type into this pane until you add it.",
		Decision:    "Add it yourself if this pane is where the coordinator works; it replaces any command that key already names.",
	}
	phraseHostWakeAbsent = Phrase{
		Outcome:     "No command to type a notice into the coordinator's pane was offered, because this was not run inside a tmux pane that could be read.",
		Consequence: "The service reaches the coordinator only when the coordinator asks it for news.",
		Decision:    "Run this from inside the coordinator's tmux pane if you want the service to type a notice there.",
	}
	phraseHostWakeInstallerForeground = Phrase{
		Outcome:     "No command to type a notice into the coordinator's pane was offered, because this command ran in the pane's foreground, so tmux named it, and not the coordinator's host, as the pane's program.",
		Consequence: "The service reaches the coordinator only when the coordinator asks it for news.",
		Decision:    "Start the host in this pane and run this through the host's own shell tool, or in Claude Code type ! before it, so the host stays in the pane's foreground.",
	}
)

// HostInstallPhrase is what a person reads about a request to install the
// stop guard's hook: the row for the result, and for a refusal the row for
// why. A refused answer whose refusal is not one HostInstallRefusals lists
// reads as unreadable, which says nothing was written; it never reads as
// written.
func HostInstallPhrase(h HostInstall) Phrase {
	switch h.Result {
	case HostInstallPrinted:
		return phraseHostInstallPrinted
	case HostInstallWritten:
		return phraseHostInstallWritten
	case HostInstallPresent:
		return phraseHostInstallPresent
	}
	switch h.Refusal {
	case HostInstallConflict:
		if h.Command != "" && h.Conflict == h.Command {
			return phraseHostInstallAsync
		}
		return phraseHostInstallConflict
	case HostInstallChanged:
		return phraseHostInstallChanged
	}
	return phraseHostInstallUnreadable
}

// phraseByState is the one table from a task's resolved state to what a person
// reads about it. Every state internal/taskstate can resolve has a row, which
// the vocabulary test derives from taskstate.States and checks, so a state
// added there fails that test until it is phrased here. Three states are
// translated from more than the word: Paused is never shown as a word, which
// PRD section 6 and its translation row require, and renders as what the
// worker said it is waiting on through WaitingPhrase; Unknown after a
// note the program appended, a promotion or a relaunch, is not a failure
// but a worker that has not reported yet, which NoWordYet says; Unknown
// from an ended terminal whose stop hold was answered stop is a decision
// already made, which LeftByStop says; and Running
// is this table's row only with a live terminal behind it, and
// phraseWorkerUnseen without one. TaskPhrase is the one reader, and it is
// where those translations are chosen.
//
// No row carries an outcome word. A task's state is PRD section 6's own
// vocabulary and not a second rendering of a run's outcome, so a task with no
// run shows its phrase and nothing from the outcome set, which the vocabulary
// test holds every row here to.
var phraseByState = map[taskstate.State]Phrase{
	taskstate.Queued: {
		Outcome:     "This work is waiting its turn behind other work on the same branch.",
		Consequence: "Nothing happens to it until that work is out of the way.",
		Decision:    "Nothing to decide; it starts on its own.",
	},
	taskstate.Dispatched: {
		Outcome:     "A worker is being launched on this work.",
		Consequence: "It has said nothing yet.",
		Decision:    "Nothing to decide yet.",
	},
	taskstate.Running: {
		Outcome:     "A worker is on this work.",
		Consequence: "It has not asked you for anything.",
		Decision:    "Nothing to decide yet.",
	},
	taskstate.Held: {
		Outcome:     "This work is waiting on you.",
		Consequence: "Nothing moves until you answer.",
		Decision:    "Answer it to let the work continue.",
	},
	taskstate.Paused: {
		// The row is a template: TaskPhrase fills the worker's own words in
		// through WaitingPhrase, and this is what the table lists for the
		// vocabulary test.
		Outcome:     waitingOutcome(waitingPlaceholder),
		Consequence: waitingConsequence,
		Decision:    waitingDecision,
	},
	taskstate.Validating: {
		Outcome:     "The work is committed and is being validated.",
		Consequence: "It reaches a shared branch only if every check clears.",
		Decision:    "Nothing to decide until a check asks you.",
	},
	taskstate.Ready: {
		Outcome:     "The work was validated and can be merged.",
		Consequence: "It is not on the shared branch until you merge it.",
		Decision:    "Decide whether to merge it.",
	},
	taskstate.Landed: {
		Outcome:     "The work is merged.",
		Consequence: "Its local copy stays until removing it is proven safe.",
		Decision:    "Nothing to decide.",
	},
	taskstate.Reported: {
		Outcome:     "The worker finished and its report is in.",
		Consequence: "Nothing more happens on its own.",
		Decision:    "Read the report with assistant --json tasks and the work's identifier, then decide whether to promote it or record that you handed its findings on.",
	},
	taskstate.Complete: {
		Outcome:     "This work is finished and its local copy is gone.",
		Consequence: "Nothing of it is left here.",
		Decision:    "Nothing to decide.",
	},
	taskstate.Failed: {
		Outcome:     "This work stopped and cannot go on by itself.",
		Consequence: "Nothing more happens until it is picked up.",
		Decision:    "Read what stopped it, then launch it again or let it go.",
	},
	taskstate.Unknown: {
		Outcome:     "What is happening to this work could not be decided.",
		Consequence: "It may be moving or stuck without anyone noticing.",
		Decision:    "Look at it directly, or run assistant doctor.",
	},
}

// phraseTaskLandedLocally is the row for a task its local landing record
// landed: PRD section 6's local posture, which starts no run, so the row words
// it as a change made on this machine without validation and never with the
// words a run that cleared the gate uses. TaskPhrase chooses it from
// Basis.LandedLocally when the terminal tier answered Landed.
var phraseTaskLandedLocally = Phrase{
	Outcome:     "This change was made on your machine without validation: your local default branch was moved to it.",
	Consequence: "Nothing was shared, and its local copy stays until removing it is proven safe.",
	Decision:    "Nothing to decide.",
}

// phraseTaskNothingToDeliver is the row for a task its run's
// nothing-to-deliver record landed, PRD section 6's "nothing left to
// deliver": the change was already on the shared branch and nothing was
// delivered. It never says the work merged or was validated, because no
// check ran on it.
var phraseTaskNothingToDeliver = Phrase{
	Outcome:     "This change was already on the shared branch, so nothing was delivered.",
	Consequence: "Another change made the same edit first, and nothing was validated or merged for this one; its local copy stays until removing it is proven safe.",
	Decision:    "Nothing to decide.",
}

// phraseLandedLocallyNow is the row for an approval whose fast-forward was
// made, AnswerLanded, on phraseTaskLandedLocally's terms.
var phraseLandedLocallyNow = Phrase{
	Outcome:     "Your approval was taken, and your local default branch was moved to the change without validation.",
	Consequence: "Nothing was shared, and nothing checked the change before it moved.",
	Decision:    "Nothing to decide.",
}

// phraseTaskWaitsOnKeptWork is the row for a task the program dispatched and
// kept work that stands where it would start holds, PRD section 6's "it waits, naming the kept
// work and the three answers": Task.KeptWork names the entries, which the
// structured rendering carries and this row points at, and the row names
// the three answers. It says what this build does: the task starts once
// every entry is decided or its work turns up somewhere safe; the answers
// are given on section 9's hold answer, and a discard removes the copy on
// confirmation for a task's clone or a run's worktree.
var phraseTaskWaitsOnKeptWork = Phrase{
	Outcome:     "This work has not begun, because work kept in a local copy, standing where this work would start, is waiting on your decision first.",
	Consequence: "It begins on its own once that copy's work is decided or turns up somewhere safe; your own pushes and work already under way go ahead regardless.",
	Decision:    "Read which copy with assistant --json tasks and the work's identifier; its answers are land, carry on or discard, given with --answer and --hold naming the entry's key; discard removes the copy on --confirm with the digest shown.",
}

// phraseTaskKeptWorkUnread is the row for a task the program dispatched
// whose answer could not read whether kept work holds it
// (Task.KeptWorkUnread). It claims neither that a worker is being launched
// nor that the task waits, since either may be true, and says what each
// would mean.
var phraseTaskKeptWorkUnread = Phrase{
	Outcome:     "This work has not been seen to begin, and whether work kept in a local copy, standing where this work would start, is holding it could not be read just now.",
	Consequence: "If nothing holds it, a worker is launched on its own; if work kept in a local copy, standing where this work would start, holds it, it begins once that work is decided or turns up somewhere safe.",
	Decision:    "Nothing to decide yet; ask again for a current answer.",
}

// phraseTaskHeld is the row for a task internal/taskstate resolved Held from
// its hold tier: an open hold names the task itself, so it is answered given
// the task, with --task and --answer, rather than from a branch as a run's
// decision is. The identifier is the structured rendering's, which P13 keeps
// off this line, so the row says where to read it. The tier outranks every
// run, so this is the row whatever the task's run or terminal says.
var phraseTaskHeld = Phrase{
	Outcome:     "This work is waiting on an answer from you.",
	Consequence: "Nothing more is done with it until you answer.",
	Decision:    taskAnswerDecision,
}

// phraseTaskStallHeld is phraseTaskHeld for a task whose hold tier answered
// from a stall hold, PRD section 6's: the decision is the same kind and is
// answered the same way, but the hold ends nothing, so the work is not said
// to stop.
var phraseTaskStallHeld = Phrase{
	Outcome:     "This work is waiting on an answer from you about a worker whose screen has not changed through repeated inspections.",
	Consequence: "Nothing has been ended: its worker carries on and stays watched until you answer.",
	Decision:    taskAnswerDecision,
}

// taskAnswerDecision is how a hold naming a task is answered, which the task
// row above and HoldPhrase's open row for such a hold share, so the two
// cannot name different commands. --hold and --note are optional: --hold
// chooses among several open holds, and --note records what was decided.
// --run is not named here; it answers the task's run rather than a hold of
// the task's own, and is not required to close one.
const taskAnswerDecision = "Answer it with assistant --task and the work's identifier, which assistant tasks --json shows, " +
	"followed by --answer and your answer; --hold names which open hold when there are several, and --note records what was decided."

// The rows for an answer given a task that reaches no run's decision, which
// internal/service's refusal carries after the identifiers it names. An
// answer given a task closes the task's own decision while one is open, and
// otherwise the decision its current validation is waiting on; these say why
// neither was answered, and the decision says what to read before answering
// again, since the identifiers are the refusal's and not the row's.
var (
	// PhraseTaskOwnHoldFirst is the row for an answer meant for the task's
	// run, refused because the task has a decision of its own open, which
	// is answered first.
	PhraseTaskOwnHoldFirst = Phrase{
		Outcome:     "Nothing was answered, because this work is waiting on a decision of its own, and that one is answered before anything its validation waits on.",
		Consequence: "Both decisions stay open, and the work does not move until you answer.",
		Decision:    "Answer the work's own decision first, the same way and without the options only a fix round takes, then give this answer again.",
	}
	// PhraseTaskNothingWaiting is the row for an answer given a task when
	// neither the task nor its current validation is waiting on one.
	PhraseTaskNothingWaiting = Phrase{
		Outcome:     "Nothing was answered, because neither this work nor a validation of it is waiting on a decision.",
		Consequence: "Nothing changed.",
		Decision:    "Read where the work stands with assistant tasks, and answer when it waits on you.",
	}
	// PhraseSeveralHoldsUnnamed is the row for an answer that named no
	// decision when the task has more than one of its own open. The keys
	// and finding ids are the refusal's, not this row's.
	PhraseSeveralHoldsUnnamed = Phrase{
		Outcome:     "Nothing was answered, because more than one decision is open and the answer named none of them.",
		Consequence: "Every one of them stays open.",
		Decision:    "Name the one to answer with --hold. The refusal lists each one.",
	}
)

// phraseWorkerUnseen is Running without Resolution.Progress: the worker's
// own newest word says it is on the work, and no live terminal was observed
// on this read, because the terminal was gone from view, belongs to another
// home, or could not be probed. internal/taskstate sets Progress for Running
// only from a terminal observed live, so this row is the one a worker that
// is offline or unknown reads as, and it never says the work is moving.
// phraseByState's Running row is the one with that evidence behind it.
var phraseWorkerUnseen = Phrase{
	Outcome:     "The worker last said it is on this work, but it was not seen at it just now.",
	Consequence: "Nothing here shows the work is moving.",
	Decision:    "Check on the worker before counting on this work.",
}

// NoWordYet is the row for a task whose newest history entry is a note the
// program appended, a promotion or a relaunch, and which therefore resolves
// Unknown: the worker was launched, or launched again, and has not reported
// since. It is not a failure and is not phrased as one.
var NoWordYet = Phrase{
	Outcome:     "There is no word from the worker yet.",
	Consequence: "It was launched, or launched again, and has said nothing since.",
	Decision:    "Nothing to decide until it does.",
}

// LeftByStop is the row for a task whose worker a stop ended and whose stop
// hold for its latest attempt was answered stop: taskstate's
// Basis.LeftByStop. The task still resolves Unknown from the process tier,
// PRD section 6's relaunch row leaving it where its records put it, but
// nothing about it is undecided: its stop's hold was answered stop, so the
// row says so rather than sending anyone to find out what it is doing. It
// does not say who answered: every answer is recorded as coming from the
// machine interface, which the coordinator reaches too, and a retire answer
// writes stop on the same holds, so nothing here can tell a person's answer
// from another. It says
// what is still true and still possible: nothing launches it again, since
// both reconciliation and the coordinator's relaunch read the answer as no
// relaunch for that attempt; the copy keeps what the worker wrote (P6); and
// it still stands on its branch, since internal/tasks' Live keeps an Unknown
// task holding its branch against a new one.
var LeftByStop = Phrase{
	Outcome:     "Its worker was ended and its stop was answered stop, so the work was left where it stopped.",
	Consequence: "Nothing starts it again; what the worker wrote stays in its local copy, and new work on the same branch waits behind it.",
	Decision:    "To take it up yourself, find its local copy with assistant --json tasks and the work's identifier.",
}

// The Paused translation. The worker's own words are filled into the outcome,
// because PRD section 6 has the state shown as what the worker said it is
// waiting on and never as the word.
const (
	waitingPlaceholder = "something it named"
	waitingConsequence = "Nothing moves until that clears."
	waitingDecision    = "Nothing to decide unless you can clear it."
)

func waitingOutcome(on string) string {
	return "The worker is waiting on something outside this work: " + on + "."
}

// WaitingPhrase is the Paused row filled in with what the worker said it is
// waiting on. The text is the worker's and is relayed as the one thing a
// person needs to know about the wait; a renderer escapes it as it does every
// line an agent wrote. A worker that said nothing is phrased with the
// placeholder the table lists, so the row never reads as waiting on nothing.
func WaitingPhrase(on string) Phrase {
	if strings.TrimSpace(on) == "" {
		on = waitingPlaceholder
	}
	return Phrase{Outcome: waitingOutcome(on), Consequence: waitingConsequence, Decision: waitingDecision}
}

// TaskPhrase is the one translation from a task's resolved state to what a
// person reads. It is phraseByState's row for the state, with the two
// translations that row table describes: Paused is WaitingPhrase over
// Task.Waiting, and Unknown resolved at the event tier from a note the
// program appended is NoWordYet. Running without Resolution.Progress is
// phraseWorkerUnseen, so a worker no live terminal was observed for is
// never read as a worker at its work. Held resolved from the hold tier is
// phraseTaskHeld, which says how a hold naming the task is answered, or
// phraseTaskStallHeld when that hold is a stall hold, which stops nothing; Held
// from a run or from the worker's own history keeps the table's row.
// Dispatched carrying Task.KeptWork is phraseTaskWaitsOnKeptWork, because
// that task is waiting on kept work and no worker is being launched, and
// Dispatched with Task.KeptWorkUnread is phraseTaskKeptWorkUnread, because
// which of the two holds could not be read.
// Unknown from the process tier whose basis carries LeftByStop is
// LeftByStop, because the stop's hold was answered to leave the work where
// it stopped, and nothing about it is undecided.
// Reported points at assistant --json tasks for the stored report and never
// carries its summary or findings, which Task.Report holds for the
// structured answer (P13). A state outside the table, which the
// vocabulary test keeps from being one of internal/taskstate's, reads as the
// Unknown row rather than as nothing.
func TaskPhrase(t Task) Phrase {
	state := t.State.State
	switch {
	case state == taskstate.Paused:
		return WaitingPhrase(t.Waiting)
	case unconfirmed(t):
		return phraseWorkerUnseen
	case state == taskstate.Held && t.State.Source == taskstate.SourceHold && isStallHold(t.State.Basis.Hold):
		return phraseTaskStallHeld
	case state == taskstate.Held && t.State.Source == taskstate.SourceHold:
		return phraseTaskHeld
	case state == taskstate.Dispatched && len(t.KeptWork) > 0:
		return phraseTaskWaitsOnKeptWork
	case state == taskstate.Dispatched && t.KeptWorkUnread:
		return phraseTaskKeptWorkUnread
	case state == taskstate.Landed && t.State.Source == taskstate.SourceRecord && t.State.Basis.LandedRun == "" &&
		t.State.Basis.LandedLocally != "":
		return phraseTaskLandedLocally
	case state == taskstate.Landed && t.State.Source == taskstate.SourceRecord && t.State.Basis.NothingToDeliver:
		return phraseTaskNothingToDeliver
	case state == taskstate.Unknown && t.State.Source == taskstate.SourceNone && noteTailed(t.State.Basis.EventKind):
		return NoWordYet
	case state == taskstate.Unknown && t.State.Source == taskstate.SourceProcess && t.State.Basis.LeftByStop != "":
		return LeftByStop
	}
	if p, ok := phraseByState[state]; ok {
		return p
	}
	return phraseByState[taskstate.Unknown]
}

// UncertaintiesPhrase is the row counting the uncertainties an
// investigation's stored report names. It carries the count and never a
// remark's text, which is the worker's and reaches a person only through
// the structured answer it points at (P13). An uncertainty holds nothing,
// which the row says, because one that needs a decision is filed as an ask
// and is answered as the task's hold.
func UncertaintiesPhrase(n int) Phrase {
	return Phrase{
		Outcome:     fmt.Sprintf("Its report names %d question(s) the worker could not settle.", n),
		Consequence: "None of them is waiting on you; anything that needs your decision is asked of you separately.",
		Decision:    "Read them with assistant --json tasks and the work's identifier.",
	}
}

// FollowUpsPhrase is the row counting the follow-ups an investigation's
// stored report recommends, on UncertaintiesPhrase's terms: the count and
// never the text. A follow-up starts nothing, which the row says.
func FollowUpsPhrase(n int) Phrase {
	return Phrase{
		Outcome:     fmt.Sprintf("Its report recommends %d piece(s) of further work.", n),
		Consequence: "Nothing starts from them on its own.",
		Decision:    "Read them with assistant --json tasks and the work's identifier, then decide whether to take any of them up.",
	}
}

// ReportRemarkPhrases is the rows a person reads below a task's line about
// its stored report's remarks: UncertaintiesPhrase when the report names
// any, then FollowUpsPhrase when it recommends any. A task with no stored
// report, or a report with neither, has none.
func ReportRemarkPhrases(t Task) []Phrase {
	if t.Report == nil {
		return nil
	}
	var out []Phrase
	if n := len(t.Report.Uncertainties); n > 0 {
		out = append(out, UncertaintiesPhrase(n))
	}
	if n := len(t.Report.FollowUps); n > 0 {
		out = append(out, FollowUpsPhrase(n))
	}
	return out
}

// noteTailed reports whether kind is one of internal/taskstate's note kinds the
// program appends about its own decisions: a kind that claims no state and
// that a worker may not write. A worker's own note is a different thing, a
// worker that is reporting, and is not read as no word yet.
func noteTailed(kind string) bool {
	row, ok := taskstate.Lookup(kind)
	return ok && row.Role == taskstate.RoleNote && row.Writer == taskstate.WriterProgram
}

// phraseByOutcome is the one table from a run's outcome to what a person reads
// about it. Every member of the closed set has a row, which the vocabulary
// test derives from Outcomes and checks. OutcomeExecuting covers three runs an
// outcome alone cannot tell apart, on Run.Advancing's and Execution's terms,
// so it has three rows beside this one: RunPhrase chooses between them from
// the same Standing NextActionOf reads, and this table's row is the weaker
// claim that holds for all three, which is what a record read with no
// standing beside it says.
var phraseByOutcome = map[Outcome]Phrase{
	OutcomeChecksPassed: {
		Outcome:     "This change cleared the gate.",
		Consequence: "It is not on the shared branch until it is merged.",
		Decision:    "Decide whether to merge it.",
	},
	OutcomePassed: {
		Outcome:     "This change is merged.",
		Consequence: "Nothing more happens to it here.",
		Decision:    "Nothing to decide.",
	},
	OutcomePushed: {
		Outcome:     "This change cleared the gate and is on the remote.",
		Consequence: "There is no code host here, so no pull request was opened and no checks ran.",
		Decision:    "Merge it on the remote yourself.",
	},
	OutcomeFailed: {
		Outcome:     "The gate could not reach a verdict on this change.",
		Consequence: "Nothing moves until it is picked up.",
		Decision:    "Read what stopped it; then submit a fix, or carry the run on with more room.",
	},
	OutcomeCancelled: {
		Outcome:     "This run was ended before the gate reached a verdict.",
		Consequence: "Nothing was undone.",
		Decision:    "Start a fresh run when the change is fit to go again.",
	},
	OutcomeDecision: {
		Outcome:     "This change is waiting on a decision from you.",
		Consequence: "Nothing moves until you answer.",
		Decision:    "Answer it with assistant --answer from the change's branch.",
	},
	OutcomeExecuting: {
		Outcome:     "This change is in validation.",
		Consequence: "It has not reached a verdict.",
		Decision:    "Ask assistant status from its branch for where it stands.",
	},
}

// The three rows OutcomeExecuting splits into when the standing is known:
// a run a service is advancing, a run standing at a position nothing is
// advancing, and a run with no recorded position at all. They are the
// person's reading of the three next actions NextActionOf chooses between,
// and RunPhrase chooses between them on the same facts.
var (
	phraseRunAdvancing = Phrase{
		Outcome:     "This change is being validated now.",
		Consequence: "It stops at the next decision or at the end of the gate.",
		Decision:    "Nothing to decide yet; ask again in a while.",
	}
	phraseRunStalled = Phrase{
		Outcome:     "Validation of this change stopped partway and nothing is carrying it on.",
		Consequence: "It stays where it is until something resumes it.",
		Decision:    "Run assistant from the change's branch to carry it on.",
	}
	phraseRunUnrecorded = Phrase{
		Outcome:     "Validation of this change was begun and left no record of where it got to.",
		Consequence: "There is nothing to carry it on from.",
		Decision:    "End it with assistant --cancel and start a fresh run.",
	}
)

// phraseByPark is what a person reads about a run whose record names the
// bound that parked it, one row per bound in store.ParkBounds, which the
// vocabulary test derives and checks. They sharpen OutcomeFailed's row the way
// the executing rows sharpen that outcome's: the failed row has to cover a run
// that could not proceed as well as all four parks, and a person deciding
// what to do about a park needs to know which bound it was, because what
// changes the outcome differs by bound. ParkAction is the driving agent's
// reading of the same four, with the stage and the key a row may not name.
var phraseByPark = map[store.ParkBound]Phrase{
	store.ParkRoundLimit: {
		Outcome:     "Automatic fixing of this change reached its round limit with findings still to fix.",
		Consequence: "Nothing more is done with it, and what the last check found stays with the run.",
		Decision:    "Fix those findings and send the change again, or allow more fix rounds and send it again.",
	},
	store.ParkConvergence: {
		Outcome:     "Automatic fixing of this change was stopped because its last round changed nothing.",
		Consequence: "Another round would change nothing either, and what the last check found stays with the run.",
		Decision:    "Fix those findings yourself and send the change again.",
	},
	store.ParkStepBudget: {
		Outcome:     "This run used its whole step budget before the gate reached a verdict.",
		Consequence: "Nothing more is done with it, and nothing was undone.",
		Decision:    "Allow a larger step budget and send the change again.",
	},
	store.ParkUsageBudget: {
		Outcome:     "This run reached its usage budget, the agent use one run is allowed, before the gate reached a verdict.",
		Consequence: "Nothing more is done with it and nothing was undone; the run's answer gives its budget and what its agents spent, and the usage view lists its calls under the run.",
		Decision:    "Allow a larger usage budget per run and send the change again, or find what spends so much.",
	},
}

// RunPhrase is the one translation from a run's standing to what a person
// reads: phraseByOutcome's row for OutcomeOf the standing, sharpened for
// OutcomeExecuting into the three rows above on the facts NextActionOf reads,
// and for a failed run whose record names its park into that bound's row, so
// the phrase and the next action a driving agent is given cannot describe
// different runs. Run.Phrase makes the same choice from an answer already
// decided, through the same chooser.
func RunPhrase(s Standing) Phrase {
	return outcomePhrase(OutcomeOf(s), s.Park, s.Advancing, s.Execution.Recorded())
}

// Phrase is what a person reads about this run, chosen from the outcome,
// the park its record names, the advancing fact and whether a position was
// recorded, which is what Decide wrote and Progress carries, through the
// chooser RunPhrase uses.
func (r Run) Phrase() Phrase {
	return outcomePhrase(r.Outcome, r.Record.Park, r.Advancing, r.Progress != nil)
}

// outcomePhrase is the one chooser behind RunPhrase and Run.Phrase. An outcome outside the set, which the vocabulary test keeps
// from being one of Outcomes, reads as the failed row, on OutcomeOf's own
// terms for a standing it cannot interpret.
func outcomePhrase(outcome Outcome, park store.Optional[store.RunPark], advancing, recorded bool) Phrase {
	if row, ok := parkPhrase(outcome, park); ok {
		return row
	}
	if outcome == OutcomeExecuting {
		switch {
		case advancing:
			return phraseRunAdvancing
		case !recorded:
			return phraseRunUnrecorded
		default:
			return phraseRunStalled
		}
	}
	if p, ok := phraseByOutcome[outcome]; ok {
		return p
	}
	return phraseByOutcome[OutcomeFailed]
}

// RecordPhrase is what a person reads about a run of which only the record is
// in hand: a run's state travelling as an event, a listed run whose standing
// the service could not read (Runs.PhraseOf), or a lifecycle refusal's
// active runs. The record
// carries its status, the park that ended it if a bound did, and whether begin
// settled no code host, and no merge record, no checkpoint and no advancing
// fact, so this is the row for the record read through OutcomeOf with the
// execution unrecorded, and OutcomeExecuting is left at the weaker row rather
// than sharpened on facts the caller does not have. A terminated record naming
// a park reads as that bound's row, as RunPhrase reads it. A passed record
// with NoCodeHost known true reads as pushed; without that flag a passed
// record still reads as having cleared the gate (checks-passed), which is
// also true of a merged one, and RunPhrase is where the merge record settles
// that. A terminated record parked before the park record existed reads as
// ended before a verdict.
func RecordPhrase(r store.Run) Phrase {
	outcome := OutcomeOf(Standing{
		Record: r.Status, Park: r.Park, NoCodeHost: r.NoCodeHost,
		Execution: ExecutionUnrecorded(),
	})
	if p, ok := parkPhrase(outcome, r.Park); ok {
		return p
	}
	if p, ok := phraseByOutcome[outcome]; ok {
		return p
	}
	return phraseByOutcome[OutcomeFailed]
}

// PhraseOf is what a person reads about record as this listing lists it:
// the run's standing, when the answer carries one for it, read through the
// chooser RunPhrase and Run.Phrase use, so a run waiting on a decision lists
// as waiting on one and an executing run is sharpened as its own answer
// sharpens it; and RecordPhrase's weaker row for a record the answer carries
// no standing for. The park is read off the record on either path, as both
// of those read it.
func (r Runs) PhraseOf(record store.Run) Phrase {
	for _, listed := range r.Standings {
		if listed.Run == record.ID {
			return outcomePhrase(listed.Outcome, record.Park, listed.Advancing, listed.Recorded)
		}
	}
	return RecordPhrase(record)
}

// parkPhrase is the bound's row for a failed run whose record names its park,
// and false for any other run. It is the one place that choice is made, for
// outcomePhrase and RecordPhrase both.
func parkPhrase(outcome Outcome, park store.Optional[store.RunPark]) (Phrase, bool) {
	p, ok := park.Get()
	if !ok || outcome != OutcomeFailed {
		return Phrase{}, false
	}
	if p.Bound == store.ParkUsageBudget && p.Unreported > 0 {
		return phraseUsageUnweighed, true
	}
	row, ok := phraseByPark[p.Bound]
	return row, ok
}

// phraseUsageUnweighed is what a person reads about a run the usage budget
// parked because some of its agent calls reported no count, so what it spent
// is not known. It is chosen from the park's own unreported figure rather than
// the bound alone, because the budget was not reached and a larger one would
// park the run again: any budget parks a run whose spend is unknown.
var phraseUsageUnweighed = Phrase{
	Outcome:     "This run was stopped by its usage budget because some of its agent calls did not report what they spent.",
	Consequence: "Nothing more is done with it and nothing was undone; a larger budget would stop it the same way, since what it spent is not known.",
	Decision:    "Turn the usage budget per run off, or use an agent that reports what it spends, and send the change again.",
}

// Hold rows, with the decision's subject filled in: the subject is the
// program's own sentence about what is being decided, never a worker's text.
const holdPlaceholder = "a decision"

// HoldPhrase is what a person reads about a hold as it stands: one row while
// it is open, which is a decision waiting on them, and one once it carries a
// resolution. The subject is filled into the outcome; a hold with no subject,
// which internal/store refuses to register, is phrased with a placeholder so
// the row never reads as waiting on nothing. An open hold naming a task and
// no run, which internal/service answers given the task, says how: with
// --task and --answer, as phraseTaskHeld does. An open stall hold, PRD
// section 6's, holds no work still: its worker carries on and is watched, and
// its row says so rather than that the work does not move.
func HoldPhrase(h store.Hold) Phrase {
	subject := strings.TrimSpace(h.Subject)
	if subject == "" {
		subject = holdPlaceholder
	}
	if h.Open() {
		decision := "Answer it to let that work continue."
		if h.TaskID.IsKnown() && !h.RunID.IsKnown() {
			decision = taskAnswerDecision
		}
		consequence := "The work it holds does not move until you answer."
		if isStallHold(h.Key) {
			consequence = "Nothing has been ended: its worker carries on and stays watched until you answer."
		}
		return Phrase{
			Outcome:     "A decision is waiting on you: " + subject + ".",
			Consequence: consequence,
			Decision:    decision,
		}
	}
	return Phrase{
		Outcome:     "A decision was answered: " + subject + ".",
		Consequence: "The work it was holding carries on.",
		Decision:    "Nothing to decide.",
	}
}

// The rows for an answer to a task's hold that did more than close it: a
// retry that began the work again where it left off, one that began it
// again in its copy as it stands, one recorded and not acted on yet, one
// that raised a further decision, one the check that keeps the work apart
// refused, one whose record cannot be used to begin the work, and a stop. A hold whose answer acts on nothing further reads as
// HoldPhrase's answered row. Each row claims only what its effect's doc in
// wire.go says the mechanism does: the deferred row promises nothing about
// the next start, because what that start does depends on why the work was
// not begun now, and the row for a dispatch says nothing
// about carrying on, because a dispatch gives the worker no note.
var (
	phraseRetried = Phrase{
		Outcome:     "Your answer was taken, and the work was begun again where it left off.",
		Consequence: "It carries on from what was already done there.",
		Decision:    "Nothing to decide unless it ends again without finishing, which asks you again.",
	}
	phraseRedispatched = Phrase{
		Outcome:     "Your answer was taken, and the work was begun again in its local copy as that copy stands.",
		Consequence: "The new worker is told nothing about the earlier attempt or what it may have left there.",
		Decision:    "Nothing to decide now; run assistant tasks to see how it goes.",
	}
	phraseRetryDeferred = Phrase{
		Outcome:     "Your answer was recorded, and the work could not be begun again just now.",
		Consequence: "The service looks at this work again the next time it comes up, and that may or may not begin it.",
		Decision:    "Repeat the command with --json to read why, and run assistant service restart once that is dealt with.",
	}
	phraseRetryHeld = Phrase{
		Outcome:     "Your answer was recorded, and the work needs one more decision from you before it is begun again.",
		Consequence: "Nothing here can check that the earlier attempt left no process behind where the work is kept, so it waits on you.",
		Decision:    "Answer the new decision to begin the work again anyway, or to leave it as it is.",
	}
	phraseRetryAtBound = Phrase{
		Outcome:     "Your answer was recorded, and the work needs one more decision from you before it is begun again.",
		Consequence: "It has already been begun again as many times as the program does on its own.",
		Decision:    "Answer the new decision to begin the work again anyway, or to leave it as it is.",
	}
	phraseRetryRefused = Phrase{
		Outcome:     "Your answer was recorded, and the work was not begun again: its local copy did not pass the check that keeps the work apart.",
		Consequence: "Nothing begins it again on its own.",
		Decision:    "Repeat the command with --json to read what the check found, then decide whether to start this work afresh or let it go.",
	}
	phraseRetryUndispatchable = Phrase{
		Outcome:     "Your answer was recorded, and the work was not begun again: what this task was recorded with cannot be used to begin it.",
		Consequence: "Nothing will begin it until that record is changed.",
		Decision:    "Repeat the command with --json to read what in the record was refused, then decide whether to put it right or let this work go.",
	}
	phraseNotRetried = Phrase{
		Outcome:     "Your answer was recorded, and the work will not be begun again.",
		Consequence: "It stays as it was left, and nothing more is done with it.",
		Decision:    "Nothing to decide.",
	}
)

// TaskAnsweredPhrase is what a person reads about an answer to a task's
// hold: the row for what the answer did, and HoldPhrase's answered row for
// an answer that only closed the hold.
func TaskAnsweredPhrase(a TaskAnswered) Phrase {
	if a.Domain != "" {
		return DomainAnsweredPhrase(a)
	}
	switch a.Effect {
	case AnswerRelaunched:
		return phraseRetried
	case AnswerRedispatched:
		return phraseRedispatched
	case AnswerRetryDeferred:
		return phraseRetryDeferred
	case AnswerRetryHeld:
		return phraseRetryHeld
	case AnswerRetryAtBound:
		return phraseRetryAtBound
	case AnswerRetryRefused:
		return phraseRetryRefused
	case AnswerRetryUndispatchable:
		return phraseRetryUndispatchable
	case AnswerStopped:
		return phraseNotRetried
	case AnswerWorkerStopped:
		return phraseWorkerStopped
	case AnswerLanded:
		return phraseLandedLocallyNow
	case AnswerRetired:
		return phraseRetired
	}
	return HoldPhrase(a.Hold)
}

// The steering rows, PRD section 6's "what you hear": a message as its
// record stands, a stopped worker waiting on a decision, and a stop that
// could not be shown to have ended the worker. None relays the message's
// text or the worker's output, which are evidence and never relayed (P13).
var (
	phraseMessageUnread = Phrase{
		Outcome:     "Your message reached the worker, which has not yet said it read it.",
		Consequence: "Nothing sends it again; if it stays unread for a while, you are told once.",
		Decision:    "Nothing to decide unless you are told it went unread.",
	}
	phraseMessageRead = Phrase{
		Outcome:     "The worker said it read your message.",
		Consequence: "What it does with it shows in its work.",
		Decision:    "Nothing to decide.",
	}
	phraseMessageRefused = Phrase{
		Outcome:     "Your message did not reach the worker.",
		Consequence: "Nothing sends it again.",
		Decision:    "Send it again while a worker is on the work, or end the worker and begin the work again with a note.",
	}
	phraseMessageUnknown = Phrase{
		Outcome:     "Whether your message reached the worker is not known.",
		Consequence: "Nothing sends it again.",
		Decision:    "Look at the work directly before sending it again.",
	}
	phraseWorkerStopped = Phrase{
		Outcome:     "The worker was ended, and what it had done was left where it was.",
		Consequence: "Nothing more is done with the work until you answer, and nothing begins it again on its own.",
		Decision:    taskAnswerDecision,
	}
	phraseFinishedWorkerStopped = Phrase{
		Outcome:     "The worker was ended after its work was already finished.",
		Consequence: "No decision was opened and nothing begins it again; its local copy is removed only once that is proven safe.",
		Decision:    "Nothing to decide.",
	}
	phraseTurnInterrupted = Phrase{
		Outcome:     "The worker's turn was cut short, and the worker carries on.",
		Consequence: "It waits for its next message and does nothing more with the work until one arrives.",
		Decision:    "Send it a message saying what to do instead.",
	}
	phraseNoTurnRunning = Phrase{
		Outcome:     "The worker had nothing under way, so nothing was cut short.",
		Consequence: "It carries on and waits for its next message.",
		Decision:    "Send it a message if it needs one.",
	}
	// PhraseStopUnverified is the row for a stop whose end the program could
	// not show: the worker may still be running, and no decision was opened.
	PhraseStopUnverified = Phrase{
		Outcome:     "The worker could not be shown to have ended.",
		Consequence: "No decision was opened, so the work is as it was and may still be moving.",
		Decision:    "Look at the work directly, then ask for the stop again.",
	}
)

// MessagePhrase is what a person reads about a message as its record
// stands: read, once the worker acknowledged it; otherwise by its delivery,
// written and not yet read, refused, or not known.
func MessagePhrase(m store.Message) Phrase {
	switch {
	case m.Acknowledged():
		return phraseMessageRead
	case m.Delivery() == store.DeliveryWritten:
		return phraseMessageUnread
	case m.Delivery() == store.DeliveryRefused:
		return phraseMessageRefused
	}
	return phraseMessageUnknown
}

// StopPhrase is what a person reads about a stop that ended the worker: the
// row for the hold it registered, or, for a task whose work was already
// finished and so was owed no hold, the row saying nothing waits on them.
func StopPhrase(stopped TaskStopped) Phrase {
	if stopped.Finished != "" {
		return phraseFinishedWorkerStopped
	}
	return phraseWorkerStopped
}

// InterruptPhrase is what a person reads about an interrupt the worker was
// shown to survive: its turn cut short, or no turn under way to cut.
func InterruptPhrase(interrupted TaskInterrupted) Phrase {
	if interrupted.Interrupted {
		return phraseTurnInterrupted
	}
	return phraseNoTurnRunning
}

// The stream's own rows: what a person reads when the fleet view is told
// something about the channel rather than about the work.
var (
	// PhraseUpdatesMissed is the row for a gap in the stream: some updates
	// were discarded, and what was shown before them may be stale.
	PhraseUpdatesMissed = Phrase{
		Outcome:     "Some updates were missed.",
		Consequence: "What was shown before them may be out of date.",
		Decision:    "Run assistant tasks for the current picture.",
	}
	// PhraseServiceStopping is the row for the service going away under the
	// view.
	PhraseServiceStopping = Phrase{
		Outcome:     "The service is stopping.",
		Consequence: "This view ends with it, and work under way goes unwatched until it is back.",
		Decision:    "Run assistant service start to resume.",
	}
	// PhraseWorkerSpoke is the row for a worker appending to its history:
	// the entry is history and its words are not relayed, and what the task
	// now resolves to is the listing's to say once it has been read.
	PhraseWorkerSpoke = Phrase{
		Outcome:     "A worker added to its history.",
		Consequence: "What that means for its work shows once it has been read.",
		Decision:    "Nothing to decide until it does.",
	}
	// PhraseNoticeQueued is the row for a wake pushed on the coordinator's
	// wake stream: a notice is waiting, and it stays waiting until it is
	// acknowledged, because neither the push nor a drain closes it. Which
	// work it is about and its kind are the structured rendering's.
	PhraseNoticeQueued = Phrase{
		Outcome:     "A notice about the fleet is waiting to be handled.",
		Consequence: "It stays waiting until it is acknowledged after it is acted on.",
		Decision:    "Run assistant --json coordinator wakes to take it, act on it, then acknowledge it.",
	}
	// PhraseActivity is the row for a worker's or a stage's output arriving
	// on the stream. P13 makes that output something to read and never
	// something to relay, so the row says that something was produced and
	// relays none of it.
	PhraseActivity = Phrase{
		Outcome:     "A worker produced some output.",
		Consequence: "It is kept to be read, not shown here.",
		Decision:    "Nothing to decide.",
	}
	// PhraseUnfamiliarUpdate is the row for an update of a kind this view
	// cannot describe: one a newer peer added, which the stream retained
	// rather than dropped, or one this build names and nothing here yet
	// produces, so no shape for it is owned.
	PhraseUnfamiliarUpdate = Phrase{
		Outcome:     "Something changed that this view cannot describe.",
		Consequence: "The picture here may be behind.",
		Decision:    "Run assistant tasks for the current picture.",
	}
)

// The catching-up rows: what a person reads of PRD section 9's catch-up
// read, one heading per part with a row for the part when it is empty, the
// rows for a landed record and for the landed records a read left out, and
// the rows for a mark. Each heading is a row rather than a label, because a
// part's name is not a sentence P13 lets reach a person on its own, and the
// landed part's name is a state's word besides.
var (
	phraseWaitingOnYou = Phrase{
		Outcome:     "These decisions are waiting on you, oldest first.",
		Consequence: "The work each one holds does not move until it is answered.",
		Decision:    "Answer each as its line says.",
	}
	phraseNothingWaiting = Phrase{
		Outcome:     "Nothing is waiting on you.",
		Consequence: "No work is stopped for an answer of yours.",
		Decision:    "Nothing to decide.",
	}
	phraseLandedSince = Phrase{
		Outcome:     "This work was merged, found already on the shared branch, or cleared away since you last marked what you had seen, newest first.",
		Consequence: "It is shown here until you mark it as seen.",
		Decision:    "Once you have read it, run assistant watch --mark-seen to mark it.",
	}
	phraseNothingLanded = Phrase{
		Outcome:     "Nothing was merged, found already on the shared branch, or cleared away since you last marked what you had seen.",
		Consequence: "There is nothing new to read here.",
		Decision:    "Nothing to decide.",
	}
	phraseUnderWay = Phrase{
		Outcome:     "This work is under way.",
		Consequence: "It moves without an answer from you, unless its line says otherwise.",
		Decision:    "Nothing to decide unless a line says so.",
	}
	phraseNothingUnderWay = Phrase{
		Outcome:     "Nothing is under way.",
		Consequence: "No work is moving right now.",
		Decision:    "Nothing to decide.",
	}
	phraseStoppedUndecided = Phrase{
		Outcome:     "This work stopped without asking you anything.",
		Consequence: "Nothing more happens to it until it is picked up or let go.",
		Decision:    "Read each line for what to do with it.",
	}
	phraseNothingStopped = Phrase{
		Outcome:     "No work stopped without asking you anything.",
		Consequence: "Nothing is left stuck without a decision.",
		Decision:    "Nothing to decide.",
	}
	phraseWasMerged = Phrase{
		Outcome:     "This work was merged.",
		Consequence: "It is on the shared branch.",
		Decision:    "Nothing to decide.",
	}
	phraseCopyCleared = Phrase{
		Outcome:     "This work's local copy was removed after it was merged.",
		Consequence: "Nothing of it is left here, and nothing was lost.",
		Decision:    "Nothing to decide.",
	}
	phraseAlreadyShared = Phrase{
		Outcome:     "This work was already on the shared branch, so nothing was delivered.",
		Consequence: "Another change made the same edit first; nothing was validated or merged for this one.",
		Decision:    "Nothing to decide.",
	}
	phraseCopyClearedAlreadyShared = Phrase{
		Outcome:     "This work's local copy was removed, because the same change was already on the shared branch.",
		Consequence: "Nothing of it is left here, and nothing was lost.",
		Decision:    "Nothing to decide.",
	}
	phraseNothingMarked = Phrase{
		Outcome:     "Nothing was marked as seen, because nothing merged, found already on the shared branch, or cleared away was shown.",
		Consequence: "What you marked before stands.",
		Decision:    "Nothing to decide.",
	}
)

// CatchUpPhrases is what a person reads at the head of each of the catch-up
// read's four parts, in the order the read gives them: the row for the
// part, or the part's empty row when it lists nothing. MoreLanded is not a
// part and has a row of its own, LandedMorePhrase.
func CatchUpPhrases(c CatchUp) (waiting, landed, underWay, stopped Phrase) {
	waiting, landed, underWay, stopped = phraseWaitingOnYou, phraseLandedSince, phraseUnderWay, phraseStoppedUndecided
	if len(c.Waiting) == 0 {
		waiting = phraseNothingWaiting
	}
	if len(c.Landed) == 0 {
		landed = phraseNothingLanded
	}
	if len(c.UnderWay.Tasks)+len(c.UnderWay.Runs) == 0 {
		underWay = phraseNothingUnderWay
	}
	if len(c.Stopped) == 0 {
		stopped = phraseNothingStopped
	}
	return waiting, landed, underWay, stopped
}

// DigestPhrase is the catch-up read's digest line unless a pull-guard
// supervision warning precedes it, in which case it is second: its four
// parts in counts, as CatchUp.Digest computed them. A digest with nothing in
// any part is the quiet row. Otherwise the outcome counts each part, the
// consequence says how much of the work under way no worker was seen at
// (Digest.Unconfirmed) or that the lines below are what is counted, and the
// decision names the most urgent thing the counts show: a decision waiting
// on the person, then work that stopped, then work no worker was seen at.
// It names no task, run or record; the lines below and the structured
// answer do.
func DigestPhrase(d Digest) Phrase {
	if d == (Digest{}) {
		return phraseDigestQuiet
	}
	p := Phrase{
		Outcome: fmt.Sprintf("In short: %d decision(s) are waiting on you, %d item(s) were merged, found already on the shared branch, or cleared away since you last marked what you had seen, "+
			"%d piece(s) of work are under way, %d change(s) are being validated now, and %d piece(s) of work stopped without asking you anything.",
			d.Waiting, d.Landed, d.UnderWay, d.Advancing, d.Stopped),
		Consequence: "Each count is of the lines below.",
		Decision:    "Nothing to decide.",
	}
	if d.Unconfirmed > 0 {
		p.Consequence = fmt.Sprintf("For %d of the work under way, the worker last said it is on it but was not seen at it just now, so that work is not counted as moving.", d.Unconfirmed)
	}
	switch {
	case d.Waiting > 0:
		p.Decision = "Answer what waits on you first, as its line says."
	case d.Stopped > 0:
		p.Decision = "Read what stopped and decide whether to pick it up or let it go."
	case d.Unconfirmed > 0:
		p.Decision = "Check on the work no worker was seen at."
	case d.Landed > 0:
		p.Decision = "Once you have read what was merged, found already on the shared branch, or cleared away, run assistant watch --mark-seen to mark it."
	}
	return p
}

// digestRows is DigestPhrase's rows for the table, one per decision it can
// choose and each consequence, with sample counts standing in for a read's.
func digestRows() []Phrase {
	return []Phrase{
		DigestPhrase(Digest{}),
		DigestPhrase(Digest{Waiting: 1, Landed: 1, UnderWay: 1, Advancing: 1, Stopped: 1}),
		DigestPhrase(Digest{Stopped: 1, UnderWay: 1, Unconfirmed: 1}),
		DigestPhrase(Digest{UnderWay: 2, Unconfirmed: 1}),
		DigestPhrase(Digest{Landed: 1}),
		DigestPhrase(Digest{UnderWay: 1, Advancing: 1}),
	}
}

// phraseDigestQuiet is the digest of a read with nothing in any part.
var phraseDigestQuiet = Phrase{
	Outcome:     "In short: nothing waits on you, nothing new was merged, found already on the shared branch, or cleared away, and nothing is under way or stopped.",
	Consequence: "Nothing here needs you right now.",
	Decision:    "Nothing to decide.",
}

// LandedPhrase is what a person reads about one landed record: the merge
// row for a merge record, the already-shared row for a nothing-to-deliver
// record, and the cleared-away row for a cleanup record, worded for the
// record the task landed on. It is the record's row and not the task's, so a
// task whose copy was removed after it merged reads as merged on its merge
// record's line, and a task whose change was already on the shared branch
// is never read as merged on any line.
func LandedPhrase(l Landed) Phrase {
	switch {
	case l.NothingToDeliver != nil:
		return phraseAlreadyShared
	case l.Cleanup != nil && l.Merge == nil && l.Task.State.Basis.NothingToDeliver:
		return phraseCopyClearedAlreadyShared
	case l.Cleanup != nil && l.Merge == nil:
		return phraseCopyCleared
	}
	return phraseWasMerged
}

// LandedMorePhrase is the row for the landed records a read counted and did
// not show, because LandedLimit bounds a read. They stay unseen, so marking
// what was shown is what brings them into the next read.
func LandedMorePhrase(more int) Phrase {
	return Phrase{
		Outcome:     fmt.Sprintf("And %d more were merged, found already on the shared branch, or cleared away that are not shown here.", more),
		Consequence: "They stay unseen, and are shown once those above are marked as seen.",
		Decision:    "Mark those above as seen to read the rest.",
	}
}

// MarkedPhrase is what a person reads once a mark was made: how many of
// the records the read showed are now marked, or that nothing was, because
// a read that showed nothing landed has nothing to mark.
func MarkedPhrase(m Marked) Phrase {
	if len(m.Marks) == 0 {
		return phraseNothingMarked
	}
	return Phrase{
		Outcome:     fmt.Sprintf("What was shown above as merged, found already on the shared branch, or cleared away, %d item(s), is now marked as seen.", len(m.Marks)),
		Consequence: "It is not shown here again; anything that arrived after this read still is.",
		Decision:    "Nothing to decide.",
	}
}

// Cleanup rows, for a run's cleanup record: the copy was kept on a refusal,
// or removed on a proof. A record with a proof and no removal yet is the
// proof awaiting its removal, which no row phrases because nothing a person
// decides turns on it.
var (
	phraseCopyKept = Phrase{
		Outcome:     "The local copy of this run's work was kept.",
		Consequence: "Nothing yet proves the work is safely somewhere else, so removing it could lose it.",
		Decision:    "Nothing to do; it is removed once the work lands.",
	}
	phraseCopyRemoved = Phrase{
		Outcome:     "The local copy of this run's work was removed.",
		Consequence: "The work is safely somewhere else, so nothing was lost.",
		Decision:    "Nothing to decide.",
	}
)

// CleanupPhrase is what a person reads about a run's cleanup record, and
// false for a record no row phrases: the kept-copy line for a refusal, which
// is where a person learns a local copy stays because its work is not yet
// safely elsewhere, and the removed line once the proof's removal is
// recorded.
func CleanupPhrase(c store.RunCleanup) (Phrase, bool) {
	switch {
	case c.Kept():
		return phraseCopyKept, true
	case c.RemovedAt.IsKnown():
		return phraseCopyRemoved, true
	default:
		return Phrase{}, false
	}
}

// The repair rows, for a run whose checks a fix round repaired after its
// work reached the pull request: the repair was reviewed again and has been
// added to the pull request since, or it has not been added yet. A run with
// no repair has no row, because nothing about it changed.
var (
	phraseRepairAdded = Phrase{
		Outcome:     "A check on the pull request did not pass, and this run repaired it and had the repair reviewed again before adding it to the pull request.",
		Consequence: "The pull request now carries the repair, so its checks are read on the repaired work.",
		Decision:    "Nothing to decide.",
	}
	phraseRepairNotYetAdded = Phrase{
		Outcome:     "A check on the pull request did not pass, and this run repaired it, but the repair has not been added to the pull request.",
		Consequence: "It is added only once it has been reviewed again, so until then the pull request carries the work as it stood before the repair.",
		Decision:    "Nothing to decide about the repair itself; anything this run needs from you is said with it.",
	}
)

// RepairPhrase is what a person reads about the repairs a run's checks stage
// sent back for review after the push, and false for a run that sent none.
// It reads the last one, because that is the one the pull request stands in
// relation to now: added once pipeline.Repair.Republished says the push stage
// has forwarded another commit since, which it does only behind a completed
// review on the path a repair takes, and not yet added otherwise. The commits
// and the count are the structured rendering's.
func RepairPhrase(repairs []pipeline.Repair) (Phrase, bool) {
	if len(repairs) == 0 {
		return Phrase{}, false
	}
	if repairs[len(repairs)-1].Republished {
		return phraseRepairAdded, true
	}
	return phraseRepairNotYetAdded, true
}

// The copy sweep row, for the record of the latest sweep of a run's local
// copy that did not establish the copy clear: the platform has no sweep, the
// sweep could not be made, or it left something it could not end. A cleared
// sweep and a run with no copy standing have no row, because nothing a person
// decides turns on either.
var phraseCopyNotSwept = Phrase{
	Outcome:     "Something this run set going may still be at work in its local copy after the run ended.",
	Consequence: "It could keep using this machine or changing the files left there.",
	Decision:    "Look at what this machine has going and stop anything left in that copy that should not be.",
}

// CopySweepPhrase is what a person reads about the latest sweep of a run's
// local copy, and false for an outcome no row phrases: the one line for a
// sweep that did not establish the copy clear, whichever of the three ways
// that happened, because what a person does about each is the same. Which
// way, and the counts, are the structured rendering's.
func CopySweepPhrase(w store.RunCopySweep) (Phrase, bool) {
	switch w.Outcome {
	case store.SweepUnsupported, store.SweepFailed, store.SweepNotCleared:
		return phraseCopyNotSwept, true
	default:
		return Phrase{}, false
	}
}

// Status rows: the parts of assistant status that are not a run.
var (
	// PhraseServiceUp is the row for a service that answered.
	PhraseServiceUp = Phrase{
		Outcome:     "The service is up.",
		Consequence: "Work under way is watched and a change sent to the gate is validated.",
		Decision:    "Nothing to do.",
	}
	// PhraseServiceAbsent is the row for a home no service answered for.
	PhraseServiceAbsent = Phrase{
		Outcome:     "No service is up for this home.",
		Consequence: "Nothing is validated or watched until one is.",
		Decision:    "Run assistant service start.",
	}
	// PhraseServiceCannotServe is the row for a home no service can be up
	// for, because its socket path is too long for a local socket.
	PhraseServiceCannotServe = Phrase{
		Outcome:     "No service can be up for this home, because its path is too long for this computer to serve it from.",
		Consequence: "Nothing is validated or watched until a home with a shorter path is used.",
		Decision:    "Choose a home with a shorter path, with --home or ASSISTANT_HOME; assistant service start names the limit.",
	}
	// PhraseGated is the row for a working copy bound to a gate.
	PhraseGated = Phrase{
		Outcome:     "This checkout sends its changes through a gate.",
		Consequence: "A change sent to it is validated before it goes anywhere.",
		Decision:    "Nothing to do.",
	}
	// PhraseUngated is the row for a working copy bound to no gate, or with
	// no repository record at all; either way the next decision is the same.
	PhraseUngated = Phrase{
		Outcome:     "This checkout is not bound to a gate.",
		Consequence: "Nothing validates a change sent from here.",
		Decision:    "Run assistant init here.",
	}
	// PhraseNoRun is the row for a branch with no run in flight.
	PhraseNoRun = Phrase{
		Outcome:     "No run is in flight for this branch.",
		Consequence: "Nothing is being validated.",
		Decision:    "Send a change to the gate to start one.",
	}
	// PhraseNoRuns is the row for a repository with no run recorded.
	PhraseNoRuns = Phrase{
		Outcome:     "No run is recorded for this repository.",
		Consequence: "Nothing has been validated here yet.",
		Decision:    "Send a change to the gate to start one.",
	}
	// PhraseNoFleetWork is the row for a home with no task recorded.
	PhraseNoFleetWork = Phrase{
		Outcome:     "No fleet work is recorded.",
		Consequence: "There is nothing to watch.",
		Decision:    "Nothing to decide.",
	}
)

// Decision rows: what a person reads about a hold a run stopped at. The
// halt point's own question is not one of them, because internal/pipeline
// writes it naming the stage that holds and a stage's name is mechanics; the
// question stays on the structured rendering. The options are filled in,
// because they are the words a person types to answer and an answer the
// command line takes is not a word P13 keeps from them.
const optionsPlaceholder = "one of the answers it offers"

// DecisionPhrase is what a person reads about a decision a run is waiting
// on: that it waits on them, that nothing moves until they answer, and the
// answers it takes. A decision listing no options, which a halt point the
// engine accepts does not produce, is phrased with a placeholder rather than
// as an answer with nothing after it.
func DecisionPhrase(d Decision) Phrase {
	options := strings.Join(d.Options, ", ")
	if strings.TrimSpace(options) == "" {
		options = optionsPlaceholder
	}
	return Phrase{
		Outcome:     "Waiting on you: a decision about this change.",
		Consequence: "Nothing about it moves until you answer.",
		Decision:    "Answer it with assistant --answer followed by one of: " + options + ".",
	}
}

// FixRoundPhrase is the row for a hold that also takes a request for a fix
// round, with the answer that asks for one filled in. It points at the
// structured rendering for the findings it does not list, because only the
// findings holding the change are relayed beneath it and --select takes any
// the stage reported.
func FixRoundPhrase(option string) Phrase {
	return Phrase{
		Outcome:     "You may ask for a fix round instead of deciding.",
		Consequence: "Only the findings holding this change are listed below; every finding behind it, with the name to select it by, is in assistant --json status.",
		Decision:    "Ask with assistant --answer " + option + " --select and the findings to fix, separated by commas; --note and --finding add your own words.",
	}
}

// The usage ceiling's rows. The digest rows are the line the usage view
// prints about the ceiling, one per CeilingStanding; the hold rows are what a
// person reads at a decision the ceiling raised, one per standing that
// refuses a start. None names the configuration key or the counts: the exact
// figures follow a row in the evidence it sits in, UsageCeiling.Figures, and
// the rows claim only what internal/service's refusal does, which is that no
// further agent call starts. Neither kind says when room comes back, because
// that depends on calls ageing out of the window, which no row can see.
var (
	phraseByCeiling = map[CeilingStanding]Phrase{
		CeilingOff: {
			Outcome:     "No ceiling on agent use is set for this home.",
			Consequence: "Agent calls start whatever the record says they have used.",
			Decision:    "Nothing to decide; a ceiling in your own configuration would bound them.",
		},
		CeilingUnder: {
			Outcome:     "Agent use recorded for this home is under the ceiling you set.",
			Consequence: "Agent calls go on starting until it is reached.",
			Decision:    "Nothing to decide.",
		},
		CeilingReached: {
			Outcome:     "Agent use recorded for this home has reached the ceiling you set.",
			Consequence: "No further agent call starts, so work that needs one waits on you.",
			Decision:    "Raise the ceiling in your own configuration and restart the service, or let that use age out of its window.",
		},
		CeilingUnestablished: {
			Outcome:     "Agent use recorded for this home could not be weighed against the ceiling you set, because some calls did not report a count it is set on.",
			Consequence: "A count nobody gave is not read as none, so no further agent call starts.",
			Decision:    "Set the ceiling on counts every agent reports and restart the service, or let those calls age out of its window.",
		},
		CeilingUnread: {
			Outcome:     "The record of agent use could not be read, so whether the ceiling you set is reached is not known.",
			Consequence: "No further agent call starts while it cannot be read.",
			Decision:    "Run assistant doctor.",
		},
	}
	phraseCeilingHeld = map[CeilingStanding]Phrase{
		CeilingReached: {
			Outcome:     "This step did not start the agent call it needed, because agent use recorded for this home has reached the ceiling you set.",
			Consequence: "Nothing was checked by that call, so approving carries the change past a check that did not happen.",
			Decision:    "Once recorded use has aged out of the ceiling's window, or you have raised the ceiling in your own configuration and restarted the service, answer retry to run this step again; or answer to go on without the check.",
		},
		CeilingUnestablished: {
			Outcome:     "This step did not start the agent call it needed, because some recorded calls did not report a count the ceiling you set is on, so the ceiling could not be weighed.",
			Consequence: "Nothing was checked by that call, so approving carries the change past a check that did not happen.",
			Decision:    "Once those calls have aged out of the ceiling's window, or you have set the ceiling on counts every agent reports and restarted the service, answer retry to run this step again; or answer to go on without the check.",
		},
		CeilingUnread: {
			Outcome:     "This step did not start the agent call it needed, because the record of agent use could not be read to weigh against the ceiling you set.",
			Consequence: "Nothing was checked by that call, so approving carries the change past a check that did not happen.",
			Decision:    "Run assistant doctor, and once the record can be read, answer retry to run this step again; or answer to go on without the check.",
		},
	}
)

// CeilingPhrase is the usage view's line about the ceiling. A standing
// outside the set reads as unread, which says no further call starts; it
// never reads as room.
func CeilingPhrase(standing CeilingStanding) Phrase {
	if p, ok := phraseByCeiling[standing]; ok {
		return p
	}
	return phraseByCeiling[CeilingUnread]
}

// CeilingHoldPhrase is what a person reads at a decision the ceiling raised.
// A standing that does not refuse raises none, and one outside the set reads
// as unread, so the row never claims a ceiling was reached that was not.
func CeilingHoldPhrase(standing CeilingStanding) Phrase {
	if p, ok := phraseCeilingHeld[standing]; ok {
		return p
	}
	return phraseCeilingHeld[CeilingUnread]
}

// Evidence rows: the message that points a person at one of the two
// detailed evidence documents PRD section 9 names, the two notices about a
// request and the one about the run's standing consent that sit beside a
// run's evidence without being part of it. P13
// lets an evidence document keep exact identifiers and stage names and keeps
// the message that points at one phrased, so these rows are what a person
// reads before the evidence, and the evidence itself is not a row here.
var (
	// PhraseRunRecordFollows points at a run's own record: the detail view's
	// evidence, which names where execution stands and each stage as this
	// build records them.
	PhraseRunRecordFollows = Phrase{
		Outcome:     "This run's own record follows, in the exact terms it was kept in.",
		Consequence: "It is there to be read and changes nothing said above.",
		Decision:    "Nothing to decide from it alone.",
	}
	// PhraseFindingsFollow points at the findings holding a decision, which
	// are relayed in full beneath it with their exact names and locations,
	// because a finding a person is asked to decide on is relayed unsummarized.
	PhraseFindingsFollow = Phrase{
		Outcome:     "The findings holding this decision follow in full, as they were written.",
		Consequence: "Each keeps its exact name and, where it has one, its location, so nothing in them was summarized away.",
		Decision:    "Decide with them in view.",
	}
	// PhraseUsageFollows points at section 9's usage view, an evidence
	// document whose groups carry agent names, model identifiers, purposes,
	// run identifiers and stage names as the invocation record holds them.
	// It says what the view leaves out, because the view is read as a cost
	// and a cost that silently omits a worker's turns or reads a missing
	// count as nothing would be read wrong.
	PhraseUsageFollows = Phrase{
		Outcome:     "What the agent calls made to vet your changes cost follows, in the exact terms each call was recorded in.",
		Consequence: "It counts those calls and nothing else: a worker's own turns are not in it, it carries no price, and a count the agent did not report is shown as unreported rather than as nothing.",
		Decision:    "Nothing to decide from it alone.",
	}
	// PhraseStageLogFollows points at the end of one stage's log in one run,
	// an evidence document of its own: what the stage and its agent calls
	// wrote, with each call's account and its full reply, under the exact
	// names the log was written with. It says the text is cut to its end and
	// has had credentials removed, because a reader who took either for the
	// whole verbatim output would read it wrong.
	PhraseStageLogFollows = Phrase{
		Outcome:     "What this step of the run wrote while it worked follows, in the exact words it was recorded in.",
		Consequence: "Only its end is shown, with a line saying where the whole of it is, and credentials were removed before it was kept.",
		Decision:    "Nothing to decide from it alone.",
	}
	// PhraseDumpFollows points at section 9's dump, an evidence document of
	// the home's records as of one read: every task snapshot the resolver
	// reads, the task wakes and the kept work entries. It says the dump is a
	// copy and not the source of truth, and that credentials were removed on
	// the way out of free-text fields, because a reader who took the file for
	// live state or for a full scrub would read it wrong.
	PhraseDumpFollows = Phrase{
		Outcome:     "A copy of this home's records follows, in the exact terms each was kept in.",
		Consequence: "It is a snapshot taken after the fact for reading, not the live store, and credentials were removed from text fields on the way out.",
		Decision:    "Nothing to decide from it alone.",
	}
	// PhraseInputsNotApplied is the row for a request whose run-starting
	// inputs went to no run, because the branch already had one and the
	// request attached to it. Which inputs they were is the structured
	// rendering's.
	PhraseInputsNotApplied = Phrase{
		Outcome:     "What you gave to start a run with was not used, because this branch already had a run and this is that run.",
		Consequence: "That run goes on as it was begun, without it.",
		Decision:    "Give it again when this branch next starts a run; assistant --json names what was not used.",
	}
	// PhraseStandingConsent is the row beside a run whose record says it was
	// put under standing consent: the program answered the decisions about
	// findings that come before the change is sent upstream, each answer is
	// recorded as the program's, and the decisions it never answers still
	// come to the person. When consent was given is the structured
	// rendering's.
	PhraseStandingConsent = Phrase{
		Outcome:     "This change runs under standing consent, so the program itself answers the decisions about its findings that come before it is sent upstream.",
		Consequence: "Each of those answers is recorded as the program's rather than yours, and a decision about sending the change, its pull request or its checks still comes to you.",
		Decision:    "Nothing to decide from it alone; assistant --json says when consent was given.",
	}
	// PhraseAnswerNotApplied is the row for an answer the service did not
	// apply because the decision it answered had been closed first, on a
	// re-read of the run's pull request. The service's own sentence for why
	// is the structured rendering's.
	PhraseAnswerNotApplied = Phrase{
		Outcome:     "Your answer was not applied, because the decision it answered was closed first when the pull request was read again.",
		Consequence: "The run ended on that, as said above, so there was nothing left for the answer to act on.",
		Decision:    "Nothing to decide; assistant --json says why it was closed.",
	}
)

// The checks assistant doctor makes, by the name Check carries. The names are
// the structured rendering's and travel as they always have; they are
// constants here so that the command that makes a check and the row that
// phrases it name it from one place. A check made under a name with no row
// reads as phraseCheckUnfamiliar here, and internal/cli's command-line test
// fails on it, because it reads the checks assistant doctor actually made and
// holds each name to CheckNames.
const (
	// CheckHome is whether the home can be used.
	CheckHome = "home"
	// CheckDatabase is whether the home's records can be opened.
	CheckDatabase = "database"
	// CheckGit is whether the git this build runs can be started, which
	// every read of a checkout and every gate needs.
	CheckGit = "git"
	// CheckWorkingCopy is whether the command was run inside a checkout.
	CheckWorkingCopy = "working copy"
	// CheckGate is whether the checkout is bound to a gate and has the
	// repository record a run is resolved against.
	CheckGate = "gate"
	// CheckCommitIdentity is whether git names an author and a committer
	// for a commit made in the checkout's gate, which is where a run's copy
	// takes its identity from.
	CheckCommitIdentity = "commit identity"
	// CheckService is whether a service answered for the home.
	CheckService = "service"
	// CheckAgent is whether a coding agent resolves for a run.
	CheckAgent = "agent"
	// CheckNamedOnlyAgents is whether any adapter resolves that a run uses
	// only when configuration names it.
	CheckNamedOnlyAgents = "named-only agents"
	// CheckSessionProvider is whether the operator's chosen terminal session
	// provider can host workers on this machine: auto, the default, always
	// can (tmux where it can host the worker, a pipe otherwise), pipe always
	// can, and an explicit tmux needs a tmux binary and an agent that can
	// start a terminal worker here (terminal_workers, and for Claude a
	// credential and a complete git identity).
	CheckSessionProvider = "session provider"
	// CheckCodeHost is whether what a run needs to reach the code host is
	// here: the gh command line for a github.com upstream, and an access token
	// for a gitlab.com one.
	CheckCodeHost = "code host"
	// CheckUpstream is how this checkout's upstream treats pull
	// requests: on github.com, on gitlab.com, local with no code host, or an
	// unsupported host.
	CheckUpstream = "upstream"

	// UpstreamKindGitHub is a Check.Kind for CheckUpstream when pull requests
	// open on github.com.
	UpstreamKindGitHub = "upstream-github"
	// UpstreamKindGitLab is a Check.Kind for CheckUpstream when merge
	// requests open on gitlab.com.
	UpstreamKindGitLab = "upstream-gitlab"
	// UpstreamKindLocal is a Check.Kind for CheckUpstream when the upstream
	// has no code host and a run cannot open a pull request.
	UpstreamKindLocal = "upstream-local"
	// UpstreamKindUnsupported is a Check.Kind for CheckUpstream when the
	// upstream names a host this build does not address.
	UpstreamKindUnsupported = "upstream-unsupported"
	// UpstreamKindUnrecorded is a Check.Kind for CheckUpstream when neither
	// a repository record nor origin names where validated changes go.
	UpstreamKindUnrecorded = "upstream-unrecorded"
	// UpstreamKindUnreadable is a Check.Kind for CheckUpstream when what
	// names where validated changes go, the repository record or origin,
	// could not be read. The check's detail carries what failed.
	UpstreamKindUnreadable = "upstream-unreadable"
	// CheckStages is whether every stage has an implementation in this build.
	CheckStages = "stages"
)

// CheckNames is every check name phraseByCheck has rows for, in the order
// assistant doctor makes them. The result is a copy.
func CheckNames() []string {
	return []string{CheckHome, CheckDatabase, CheckGit, CheckWorkingCopy, CheckGate, CheckCommitIdentity, CheckService,
		CheckAgent, CheckNamedOnlyAgents, CheckSessionProvider, CheckCodeHost, CheckUpstream, CheckStages}
}

// readDoctor is the decision every row for a check that found something
// points at when what was found is the thing to read: the detail is a path
// or an error, which is the structured rendering's.
const readDoctor = "Run assistant --json doctor for what was found."

// phraseByCheck is the one table from a check and its result to what a person
// reads, the passing row first. The detail a check carries - a path, a
// socket, an error, an agent's name - is mechanics, and the structured
// rendering keeps it; a row that needs it to be acted on says so.
var phraseByCheck = map[string][2]Phrase{
	CheckHome: {
		{Outcome: "This home can be used.", Consequence: "What is recorded about your work is kept in it.", Decision: "Nothing to do."},
		{Outcome: "This home cannot be used.", Consequence: "Nothing can be recorded or validated until it can.", Decision: readDoctor},
	},
	CheckDatabase: {
		{Outcome: "This home's records can be read.", Consequence: "Runs and fleet work can be recorded.", Decision: "Nothing to do."},
		{Outcome: "This home's records could not be opened.", Consequence: "Nothing can be recorded, so no run can start.", Decision: readDoctor},
	},
	CheckGit: {
		{Outcome: "Git can be run here.", Consequence: "A checkout can be read and a gate can take what you send.", Decision: "Nothing to do."},
		{Outcome: "Git could not be run here.", Consequence: "No checkout can be read and nothing can be validated until it can.", Decision: "Install git so that it is on this PATH, then run assistant doctor again; " + readDoctor},
	},
	CheckWorkingCopy: {
		{Outcome: "This directory is inside a checkout.", Consequence: "There is a change here a run can validate.", Decision: "Nothing to do."},
		{Outcome: "This directory is not inside a checkout.", Consequence: "There is nothing here for a run to validate.", Decision: "Run assistant from inside the checkout you want validated."},
	},
	CheckGate: {
		{Outcome: "This checkout is set up for validation.", Consequence: "A change sent from here is validated before it goes anywhere.", Decision: "Nothing to do."},
		{Outcome: "This checkout is not set up for validation.", Consequence: "A run cannot start from it.", Decision: "Run assistant init here."},
	},
	CheckCommitIdentity: {
		{Outcome: "Git names who a change made during a run is recorded under.", Consequence: "A step that has to record a change can do so.", Decision: "Nothing to do."},
		{Outcome: "Git could not name who a change made during a run is recorded under.",
			Consequence: "A run can still start, and a step that has to record a change, such as a fix round or bringing your branch up to date, fails until git has both.",
			Decision: `Run git config --global user.name "Your Name" and git config --global user.email "you@example.com", then run assistant doctor again; ` +
				"if both are already set, run assistant --json doctor for what git said."},
	},
	CheckService: {PhraseServiceUp, PhraseServiceAbsent},
	CheckAgent: {
		{Outcome: "A coding agent this build can drive is available.", Consequence: "A run has an agent to examine and fix the change with.", Decision: "Nothing to do."},
		{Outcome: "No coding agent this build can drive is available here.", Consequence: "A run cannot start without one.", Decision: readDoctor},
	},
	CheckNamedOnlyAgents: {
		{Outcome: "No agent is installed here that is used only when named.", Consequence: "A run uses the agent it chooses on its own.", Decision: "Nothing to do."},
		{Outcome: "Some agents installed here are used only when your configuration names them.", Consequence: "A run never chooses one on its own, and nothing here has checked them against their own command lines.", Decision: "Name one in your configuration only if you mean to try it."},
	},
	CheckSessionProvider: {
		{Outcome: "The terminal session provider this home is configured for can host workers here.",
			Consequence: "Fleet work can start a worker under that provider.",
			Decision:    "Nothing to do."},
		{Outcome: "The terminal session provider this home is configured for cannot host workers here.",
			Consequence: "Every worker launch is refused and fleet work waits without a worker until the provider can.",
			Decision:    "Install tmux on the service's PATH, choose an agent that can start a terminal worker here (for Claude: a credential and a git name and email), or set session_provider back to pipe; " + readDoctor},
	},
	CheckCodeHost: {
		{Outcome: "What a run needs to reach the code host was found here.", Consequence: "Whether it can reach your repository is learned when a run first needs it.", Decision: "Nothing to do."},
		{Outcome: "What a run needs to reach the code host was not found here.", Consequence: "A run can still start, and a step that needs the code host stops and says so.", Decision: readDoctor},
	},
	CheckStages: {
		{Outcome: "Every step of the gate has an implementation in this build.", Consequence: "No step stops for your decision only for want of one.", Decision: "Nothing to do."},
		{Outcome: "Some steps of the gate have no implementation in this build.", Consequence: "A run stops for your decision at each of them, and what they would check is not checked.", Decision: "Answer each as it comes, and run assistant --json doctor for which they are."},
	},
}

// The upstream check's rows, one per kind assistant doctor reports.
var (
	phraseUpstreamGitHub = Phrase{
		Outcome:     "This checkout's upstream can open a pull request.",
		Consequence: "A run proposes on the code host after the change is on the remote.",
		Decision:    "Nothing to do.",
	}
	phraseUpstreamGitLab = Phrase{
		Outcome:     "This checkout's upstream can open a merge request on GitLab.",
		Consequence: "A run proposes on the code host after the change is on the remote, and reads the merge request's pipelines as its checks.",
		Decision:    "Nothing to do.",
	}
	phraseUpstreamLocal = Phrase{
		Outcome:     "This checkout's upstream has no code host, so a run cannot open a pull request.",
		Consequence: "The pull request and checks stages are passed over with the reason recorded, and the run ends once the change is on the remote.",
		Decision:    "Nothing to do.",
	}
	phraseUpstreamUnsupported = Phrase{
		Outcome:     "This checkout's upstream names a host this build does not address.",
		Consequence: "A run cannot start here until the upstream is github.com, gitlab.com, a local path, or a file:// remote.",
		Decision:    "Point the repository's upstream at github.com, gitlab.com, a local path, or a file:// remote, then run assistant init again.",
	}
	phraseUpstreamUnrecorded = Phrase{
		Outcome:     "This checkout has no repository record yet and no remote named origin to learn where validated changes go from.",
		Consequence: "A run cannot start from it until assistant init records the upstream.",
		Decision:    "Run assistant init here.",
	}
	phraseUpstreamUnreadable = Phrase{
		Outcome:     "Where validated changes from this checkout go could not be read from its repository record or its origin.",
		Consequence: "Whether a run from here can open a pull request cannot be said until it can be read.",
		Decision:    "Run assistant --json doctor for what could not be read and why, put it right, then run assistant doctor again.",
	}
)

// phraseByUpstreamKind is the one table from an upstream check's kind to what
// a person reads.
var phraseByUpstreamKind = map[string]Phrase{
	UpstreamKindGitHub:      phraseUpstreamGitHub,
	UpstreamKindGitLab:      phraseUpstreamGitLab,
	UpstreamKindLocal:       phraseUpstreamLocal,
	UpstreamKindUnsupported: phraseUpstreamUnsupported,
	UpstreamKindUnrecorded:  phraseUpstreamUnrecorded,
	UpstreamKindUnreadable:  phraseUpstreamUnreadable,
}

// phraseCheckUnfamiliar is the row for a check under a name the table has
// none for, which internal/cli's command-line test keeps assistant doctor
// from making.
var phraseCheckUnfamiliar = Phrase{
	Outcome:     "Something this build checked is not one it can describe.",
	Consequence: "Whether it stops a run is in the verdict below.",
	Decision:    readDoctor,
}

// CheckPhrase is what a person reads about one check: phraseByCheck's row for
// its name and result, or the unfamiliar row for a name it has none for.
func CheckPhrase(c Check) Phrase {
	if c.Name == CheckUpstream {
		if p, ok := phraseByUpstreamKind[c.Kind]; ok {
			return p
		}
		return phraseCheckUnfamiliar
	}
	rows, ok := phraseByCheck[c.Name]
	if !ok {
		return phraseCheckUnfamiliar
	}
	if c.OK {
		return rows[0]
	}
	return rows[1]
}

// The doctor's verdict, which is the decision PRD section 9 asks it to make.
var (
	phraseRunCanStart = Phrase{
		Outcome:     "A run can start here.",
		Consequence: "Everything a run needs is in place.",
		Decision:    "Nothing to do.",
	}
	phraseRunCannotStart = Phrase{
		Outcome:     "A run cannot start here.",
		Consequence: "Something it needs is missing, as the lines above say.",
		Decision:    "Do what the first of them says, then run assistant doctor again.",
	}
)

// DoctorPhrase is the doctor's verdict as a person reads it, read off the
// decision the report carries rather than inferred from its checks. When a
// run can start and the report carries where the change stands, the verdict
// points at the change's row rather than saying there is nothing to do.
func DoctorPhrase(d Doctor) Phrase {
	if d.CanStartRun {
		if d.Change != nil {
			return phraseRunCanStartChange
		}
		return phraseRunCanStart
	}
	return phraseRunCannotStart
}

// Lifecycle rows: what a person reads when they asked the service to stop or
// restart. A restart is answered only once the replacement has answered a
// readiness check, so its row says the service is back rather than going.
var (
	phraseServiceRestarted = Phrase{
		Outcome:     "The service restarted and is answering again.",
		Consequence: "A change sent to the gate is validated as before.",
		Decision:    "Nothing to do.",
	}
	phraseServiceStopped = Phrase{
		Outcome:     "The service is stopping.",
		Consequence: "Nothing is validated or watched until it is brought back up.",
		Decision:    "Run assistant service start when you want it back.",
	}
	phraseRestartConfigurationRefused = Phrase{
		Outcome:     "The service was left up and not restarted, because its replacement would refuse to start on this home's configuration file.",
		Consequence: "The service that is up keeps serving on the configuration it read when it came up.",
		Decision:    "Correct the file as the refusal after this says, then repeat the command.",
	}
	// PhraseStartConfigurationRefused is a start refused before anything was
	// launched, because the service would refuse to start on the home's
	// configuration file. The refusal itself is printed after it.
	PhraseStartConfigurationRefused = Phrase{
		Outcome:     "No service was brought up, because it would refuse to start on this home's configuration file.",
		Consequence: "Nothing is validated or watched until a service is up.",
		Decision:    "Correct the file as the refusal after this says, then run assistant service start.",
	}
	// PhraseStartSocketPathTooLong is a start refused before anything was
	// launched, because the home's socket path is longer than a local socket
	// on this platform allows. The refusal, naming the path, its length and
	// the limit, is printed after it.
	PhraseStartSocketPathTooLong = Phrase{
		Outcome:     "No service was brought up, because this home's path is too long for this computer to serve it from.",
		Consequence: "Nothing is validated or watched until a service is up.",
		Decision:    "Choose a home with a shorter path, within the limit the refusal after this names, with --home or ASSISTANT_HOME, then run assistant service start.",
	}
)

// LifecyclePhrase is what a person reads about a request to stop or restart
// the service: the restarted or stopping row when it was accepted, the row for
// a restart refused on the home's configuration file, whose refusal is the
// renderer's to print after it, and when it was refused because runs are under
// way, a row counting them. The runs themselves are the renderer's to list
// beside it, each by its branch.
func LifecyclePhrase(l Lifecycle) Phrase {
	switch {
	case l.Accepted && l.Restarting:
		return phraseServiceRestarted
	case l.Accepted:
		return phraseServiceStopped
	case l.ConfigurationRefused:
		return phraseRestartConfigurationRefused
	}
	return Phrase{
		Outcome:     fmt.Sprintf("The service was left up, because %d run(s) are under way.", len(l.Active)),
		Consequence: "Stopping it now would interrupt them.",
		Decision:    "Let them finish, or repeat the command with --force to interrupt them anyway.",
	}
}

// subcommandsPlaceholder stands in for a command's subcommands in
// SubcommandPhrase's row when it is listed without them, as TablePhrases
// lists it.
const subcommandsPlaceholder = "the subcommands it takes"

// SubcommandPhrase is what a person reads when a command that does its work
// through a subcommand was given none of its subcommands: given says whether
// a word stood where one belongs, and subcommands are the ones it takes, in
// the order the command's table holds them. The decision names them, because
// they are the words a person types next, and says --help lists what each
// one does. It is the refusal's sentence and decides nothing about the exit
// code, which is the caller's.
func SubcommandPhrase(given bool, subcommands []string) Phrase {
	listed := strings.Join(subcommands, ", ")
	if strings.TrimSpace(listed) == "" {
		listed = subcommandsPlaceholder
	}
	outcome := "Nothing was done, because this command needs a subcommand to say what to do and was given none."
	if given {
		outcome = "Nothing was done, because this command needs a subcommand to say what to do and none it takes was given."
	}
	return Phrase{
		Outcome:     outcome,
		Consequence: "Nothing changed.",
		Decision:    "Repeat it with one of " + listed + " right after the command; --help lists what each one does.",
	}
}

// The rows for a rerun refused because the checkout stands at a commit other
// than the one the rerun would validate, chosen by RerunMoved.Phrase. Which
// two commits, and the commands for the remedy, are RerunMoved's to print
// beside the row.
var (
	// phraseRerunMoved is RerunMovedElsewhere's row: the remedy validates the
	// person's own commit.
	phraseRerunMoved = Phrase{
		Outcome:     "No run was begun, because the commit this checkout stands at is not the one a fresh run of its branch would validate.",
		Consequence: "A fresh run would vet the commit the gate last recorded for this branch rather than yours, so none was begun and nothing in this checkout was changed.",
		Decision:    "Send your commit to the gate, or start a run on it with the command named after this.",
	}
	// phraseRerunBehind is RerunMovedBehind's row: the commit a rerun would
	// validate is the last run's work and already contains the person's, so
	// the remedy brings that work into the checkout rather than validating
	// the older commit.
	phraseRerunBehind = Phrase{
		Outcome:     "No run was begun, because this checkout is behind: the last run's work goes past the commit it stands at.",
		Consequence: "A fresh run would vet that work rather than what you have here, so none was begun and nothing in this checkout was changed.",
		Decision:    "Bring the last run's work into this checkout with the command named after this, which shows its plan before it changes anything.",
	}
)

// The rows for a cancellation refused because there was nothing to end,
// chosen by CancelRefused.Phrase. Which run was named, and the status an
// ended one was recorded in, are CancelRefused's to print beside the row.
var (
	// phraseCancelUnknown is CancelUnknownRun's row.
	phraseCancelUnknown = Phrase{
		Outcome:     "Nothing was ended, because no run in this home has the identifier you gave.",
		Consequence: "Nothing changed.",
		Decision:    "Check the identifier, which assistant runs prints beside each run it lists, and repeat the command with it.",
	}
	// phraseCancelEnded is CancelRunEnded's row.
	phraseCancelEnded = Phrase{
		Outcome:     "Nothing was ended, because the run you named had already ended.",
		Consequence: "What it recorded stands as it was, and nothing changed.",
		Decision:    "There is nothing to end; to validate the change again, start a fresh run of its branch.",
	}
)

// InitPhrase is what a person reads once a gate was created, reattached, or
// set up again for their checkout, chosen by what internal/gate answered:
// Created for a gate this init made, Reattached for one carried across a
// move, and otherwise the row for a gate the checkout already had. The next
// decision names the remote a change is sent to, which is internal/gate's,
// because sending a branch there is how a person starts a run and nothing
// else on the line says so.
func InitPhrase(i Init) Phrase {
	decision := "Send your branch to the remote named " + gate.RemoteName + " to have it validated."
	if !i.Created && !i.Reattached {
		row := phraseInitRefreshed
		row.Decision = decision
		return row
	}
	if i.Reattached {
		return Phrase{
			Outcome:     "This checkout was reattached to the gate it had before.",
			Consequence: "The runs recorded through it carried over, and a change sent to it is validated before it goes anywhere.",
			Decision:    decision,
		}
	}
	return Phrase{
		Outcome:     "This checkout now sends its changes through a new gate.",
		Consequence: "A change sent to it is validated before it goes anywhere, and nothing has been validated through it yet.",
		Decision:    decision,
	}
}

// EjectPhrase is what a person reads once a gate was removed, with how many
// run records went with it. An answer that removed nothing, which eject does
// not return, reads as nothing removed rather than as a removal.
func EjectPhrase(e Eject) Phrase {
	if !e.Removed {
		return Phrase{
			Outcome:     "Nothing was removed.",
			Consequence: "The gate and its records are as they were.",
			Decision:    "Nothing to decide.",
		}
	}
	return Phrase{
		Outcome:     fmt.Sprintf("The gate was removed from this checkout, with %d recorded run(s).", e.Runs),
		Consequence: "Nothing sent from here is validated any more.",
		Decision:    "Run assistant init here to set one up again.",
	}
}

// HealthPhrase is what a person reads about a readiness answer: a service
// that answered is the status row for one that is up, and anything else the
// row for one that is not.
func HealthPhrase(h Health) Phrase {
	if h.Ready {
		return PhraseServiceUp
	}
	return PhraseServiceAbsent
}

// The gate's rows: what a person sending a change reads, relayed by git from
// the gate's hooks. The references and branches beside them are the person's
// own names; the gate's identifier, a run's and the commit are the structured
// rendering's.
var (
	// PhraseAdmitted is the row for a change the gate let in.
	PhraseAdmitted = Phrase{
		Outcome:     "The gate let this change in.",
		Consequence: "It is validated before it goes anywhere.",
		Decision:    "Nothing to decide yet.",
	}
	// PhraseValidationBegun is the row for a branch a change started a run
	// for. The run goes on in the service, which is why the command that
	// sent the change returns at once.
	PhraseValidationBegun = Phrase{
		Outcome:     "Validation of this change has begun.",
		Consequence: "It goes on in the service, so nothing here waits for it.",
		Decision:    "Ask assistant status from its branch for where it stands.",
	}
	// PhraseSupersededEarlier is the row for a run of the same branch the new
	// one displaced. It says what the record says and no more: the earlier
	// run is recorded as ended, which is the only verdict it gives.
	PhraseSupersededEarlier = Phrase{
		Outcome:     "The earlier version of this branch that was being validated was set aside for this one.",
		Consequence: "Its run is recorded as ended and gives no verdict.",
		Decision:    "Nothing to decide.",
	}
	// PhraseNothingStartedFor is the row for a reference a change carried
	// that started no run: one that is not a branch, or a branch being
	// deleted. A run that branch already had is left as it was, which is
	// the one thing a person might want to act on.
	PhraseNothingStartedFor = Phrase{
		Outcome:     "No run was begun for this, because the gate begins one only for a branch moved to a new commit.",
		Consequence: "Nothing new is validated, and a run already under way for it carries on.",
		Decision:    "If that run should not carry on, end it with assistant --cancel from its branch.",
	}
	// PhraseCopyBusy is the row for a change that arrived while a run's
	// copy was being set up or cleaned up in the gate, and is held back,
	// for internal/gate's bound at most, until that is done. Git shows it
	// to the person sending the change as it happens, so a pause is never
	// silent.
	PhraseCopyBusy = Phrase{
		Outcome:     "A local copy for a run is being set up or cleaned up where this change is received.",
		Consequence: "The change is taken in once that is done, within a bounded time, and nothing you sent is lost meanwhile.",
		Decision:    "Nothing to decide yet.",
	}
	// PhraseCopyStillBusy is the row for a change refused because a run's
	// copy was still being set up or cleaned up when the bound ran out. It
	// names that state, because the person sending did nothing wrong and
	// the cure is to send again.
	PhraseCopyStillBusy = Phrase{
		Outcome:     "A local copy for a run was still being set up or cleaned up when the time allowed for it ran out, so this change was not taken in.",
		Consequence: "Nothing was received, and your branch is as you left it.",
		Decision:    "Send it again in a moment.",
	}
	// PhraseSenderUnplaced is the row for a change refused because the gate
	// could place the process that sent it as neither a task's worker nor a
	// shell at a terminal: the sending process and everything above it in
	// the process tree is a daemon, a job with no terminal, or a process
	// whose starter exited. Nothing moved, and the cure is to send from a
	// shell at a terminal; the process chain the service read follows the
	// row, because the person can act on which process it was.
	PhraseSenderUnplaced = Phrase{
		Outcome:     "The gate could not tell who sent this change, because the process that sent it is neither a task's worker nor a shell at a terminal, so it was not let in.",
		Consequence: "Nothing was received, and your branch is as you left it.",
		Decision:    "Send it again from your own shell at a terminal, in the foreground; a process with no terminal above it, such as a daemon, a cron job or an ssh session without one, cannot send through the gate.",
	}
	// PhraseCoordinatorUnplaced is the row for a coordinator command refused
	// because the service could place the process that made it as neither a
	// task's worker, nor a subordinate coordinator, nor a shell at a
	// terminal: the process and everything above it in the process tree is
	// a daemon, a job with no terminal, or a process whose starter exited,
	// a command a worker detached among them. Nothing was recorded, and the
	// cure is to run it from a shell at a terminal; the process chain the
	// service read follows the row.
	PhraseCoordinatorUnplaced = Phrase{
		Outcome:     "The service could not tell who ran this command, because the process that ran it is neither a task's worker nor a shell at a terminal, so it was not carried out.",
		Consequence: "Nothing was recorded or changed.",
		Decision:    "Run it again from your own shell at a terminal, or from the agent you coordinate with while it runs in one; a process with no terminal above it, such as a detached command, a daemon, a cron job or an ssh session without one, cannot coordinate.",
	}
	// PhraseNothingSent is the row for a change that moved no reference at
	// all.
	PhraseNothingSent = Phrase{
		Outcome:     "Nothing that was sent moved a branch, so no run was begun.",
		Consequence: "Nothing is validated.",
		Decision:    "Nothing to decide.",
	}
)

// PhraseNoReading is what a person reads when an answer reaches the human
// rendering with no renderer for its type. It is a refusal rather than a
// guess: printing the value as Go prints it would hand a person this build's
// field names and identifiers, which is what P13 keeps from them.
var PhraseNoReading = Phrase{
	Outcome:     "This answer has no reading for a person in this build.",
	Consequence: "Nothing was printed in its place rather than a guess at what it meant.",
	Decision:    "Repeat the command with --json to read it.",
}

// TablePhrases returns every row this table holds, as a person reads each,
// which is what the vocabulary test walks: the pull guard's three rows, the
// stop guard's two turn rows, a row per task state, the hold tier's row,
// NoWordYet, the local landing row and the two rows for an answer given a
// task that reached no decision, LeftByStop, the two rows counting a stored report's
// uncertainties and follow-ups, a row per outcome and the three OutcomeExecuting splits into,
// the three hold rows (open, answered, and open naming a task), the six
// rows for an answer to a task's hold and the two cleanup rows, the row for
// a turn-end check that would run in the background, the host wake's four
// (a notice typed, a wake offered, none offered outside a readable pane, and
// none offered to an installer in the pane's foreground), the
// stream's four, the status rows, and the rows for the rest of the command
// surface: a decision and a fix round's offer, a row per doctor check and
// result and the verdict, the service lifecycle, the two rows for a command
// given none of its subcommands, the two rows for a rerun refused because
// the checkout moved, a gate created, reattached and removed, a row per source of the
// default branch an init recorded with the row for an answer naming none and
// a row per refusal to record one, the row for an init that could not learn
// where changes go, a row per refusal of a fork and the row for one
// recorded, a row per refusal internal/managed makes, the refusal of an
// install beside a service that is up, and the rows for a managed service
// set up, removed and ending for a restart, the gate's own rows, and the rows pointing
// at a run's evidence
// and the three notices beside it, and the catch-up read's: a heading and an
// empty row per part, a row per kind of landed record, the row for what a
// read left out, and the two rows for a mark, the rows for where a change
// stands on the way to a run, one per step and one per kind of uncommitted
// work, with the verdict that points at them, and custody's: a row per class
// planned and carried out and as status prints it, a row per refusal, and a
// row per step, and the coordinator client's: a created task begun and one
// recorded behind other work, a promotion, a relaunch, a drain with and
// without notices, an acknowledgement, arm verification's three, and catch-up's counts rows. A templated row is listed with its
// placeholder filled in. The result is a copy. Phrases is the same list as
// strings.
func TablePhrases() []Phrase {
	out := []Phrase{phraseServiceDown, phraseServiceNotWatching, phraseUndecided}
	out = append(out, phraseTurnBlocked, phraseTurnReEntered)
	for _, result := range HostInstallResults() {
		if result != HostInstallRefused {
			out = append(out, HostInstallPhrase(HostInstall{Result: result}))
		}
	}
	for _, refusal := range HostInstallRefusals() {
		out = append(out, HostInstallPhrase(HostInstall{Result: HostInstallRefused, Refusal: refusal}))
	}
	out = append(out, phraseHostInstallAsync, phraseHostWakeTyped, phraseHostWakeOffered, phraseHostWakeAbsent, phraseHostWakeInstallerForeground)
	for _, state := range taskstate.States() {
		if p, ok := phraseByState[state]; ok {
			out = append(out, p)
		}
	}
	out = append(out, phraseTaskHeld, phraseTaskWaitsOnKeptWork, phraseTaskKeptWorkUnread, phraseTaskStallHeld, NoWordYet, LeftByStop, phraseWorkerUnseen, phraseTaskLandedLocally, phraseTaskNothingToDeliver, PhraseTaskOwnHoldFirst, PhraseTaskNothingWaiting, PhraseSeveralHoldsUnnamed)
	out = append(out, UncertaintiesPhrase(2), FollowUpsPhrase(1))
	for _, outcome := range Outcomes() {
		if p, ok := phraseByOutcome[outcome]; ok {
			out = append(out, p)
		}
	}
	out = append(out, phraseRunAdvancing, phraseRunStalled, phraseRunUnrecorded)
	for _, bound := range store.ParkBounds() {
		if p, ok := phraseByPark[bound]; ok {
			out = append(out, p)
		}
	}
	out = append(out, phraseUsageUnweighed)
	out = append(out, HoldPhrase(store.Hold{Subject: holdPlaceholder}), HoldPhrase(store.Hold{Subject: holdPlaceholder, Resolution: store.Known("answered")}))
	out = append(out, HoldPhrase(store.Hold{Subject: holdPlaceholder, TaskID: store.Known("a task")}))
	out = append(out, phraseRetried, phraseRedispatched, phraseRetryDeferred, phraseRetryHeld, phraseRetryAtBound, phraseRetryRefused, phraseRetryUndispatchable, phraseNotRetried, phraseLandedLocallyNow)
	out = append(out, phraseMessageUnread, phraseMessageRead, phraseMessageRefused, phraseMessageUnknown,
		phraseWorkerStopped, phraseFinishedWorkerStopped, PhraseStopUnverified, phraseTurnInterrupted, phraseNoTurnRunning)
	out = append(out, phraseCopyKept, phraseCopyRemoved, phraseCopyNotSwept, phraseRepairAdded, phraseRepairNotYetAdded)
	out = append(out, keptWorkRows()...)
	out = append(out, housekeepingRows()...)
	out = append(out, keptAnswerRows()...)
	out = append(out, cleanupRows()...)
	out = append(out, PhraseUpdatesMissed, PhraseServiceStopping, PhraseWorkerSpoke, PhraseNoticeQueued, PhraseActivity, PhraseUnfamiliarUpdate)
	out = append(out, PhraseServiceUp, PhraseServiceAbsent, PhraseServiceCannotServe, PhraseGated, PhraseUngated, PhraseNoRun, PhraseNoRuns, PhraseNoFleetWork)
	out = append(out, DecisionPhrase(Decision{}), FixRoundPhrase(string(pipeline.OutcomeFixRequested)))
	for _, name := range CheckNames() {
		if name == CheckUpstream {
			for _, kind := range slices.Sorted(maps.Keys(phraseByUpstreamKind)) {
				out = append(out, CheckPhrase(Check{Name: name, Kind: kind}))
			}
			continue
		}
		out = append(out, CheckPhrase(Check{Name: name, OK: true}), CheckPhrase(Check{Name: name}))
	}
	out = append(out, phraseCheckUnfamiliar, phraseRunCanStart, phraseRunCannotStart)
	out = append(out, LifecyclePhrase(Lifecycle{Accepted: true, Restarting: true}), LifecyclePhrase(Lifecycle{Accepted: true}), LifecyclePhrase(Lifecycle{}),
		LifecyclePhrase(Lifecycle{ConfigurationRefused: true}), PhraseStartConfigurationRefused, PhraseStartSocketPathTooLong)
	out = append(out, SubcommandPhrase(false, nil), SubcommandPhrase(true, nil), phraseRerunMoved, phraseRerunBehind,
		phraseCancelUnknown, phraseCancelEnded)
	out = append(out, InitPhrase(Init{Created: true}), InitPhrase(Init{Reattached: true}), EjectPhrase(Eject{Removed: true}), EjectPhrase(Eject{}))
	out = append(out, PhraseAdmitted, PhraseValidationBegun, PhraseSupersededEarlier, PhraseNothingStartedFor, PhraseNothingSent, PhraseNoReading)
	out = append(out, PhraseCopyBusy, PhraseCopyStillBusy, PhraseSenderUnplaced, PhraseCoordinatorUnplaced)
	for _, standing := range CeilingStandings() {
		out = append(out, CeilingPhrase(standing))
		if standing.Refuses() {
			out = append(out, CeilingHoldPhrase(standing))
		}
	}
	out = append(out, PhraseRunRecordFollows, PhraseFindingsFollow, PhraseUsageFollows, PhraseStageLogFollows, PhraseDumpFollows, PhraseInputsNotApplied, PhraseAnswerNotApplied,
		PhraseStandingConsent)
	out = append(out, phraseWaitingOnYou, phraseNothingWaiting, phraseLandedSince, phraseNothingLanded,
		phraseUnderWay, phraseNothingUnderWay, phraseStoppedUndecided, phraseNothingStopped)
	out = append(out, phraseWasMerged, phraseCopyCleared, phraseAlreadyShared, phraseCopyClearedAlreadyShared, LandedMorePhrase(LandedLimit), MarkedPhrase(Marked{}),
		MarkedPhrase(Marked{Marks: []store.SeenMark{{}}}))
	out = append(out, digestRows()...)
	out = append(out, defaultBranchRows()...)
	out = append(out, upstreamRows()...)
	out = append(out, registrationRows()...)
	out = append(out, forkRows()...)
	out = append(out, managedRows()...)
	out = append(out, commandsRows()...)
	out = append(out, changeRows()...)
	out = append(out, custodyRows()...)
	return append(out, coordinatorRows()...)
}

// isStallHold reports whether key is a stall hold's, PRD section 6's, on
// internal/supervisor's key space, the one owner of that composition.
func isStallHold(key string) bool {
	_, ok := supervisor.ParseStallHold(key)
	return ok
}

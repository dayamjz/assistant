package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dayamjz/assistant/internal/ipc"
	"github.com/dayamjz/assistant/internal/machine"
	"github.com/dayamjz/assistant/internal/supervisor"
)

// coordinatorVerbName is the third command this binary answers to that PRD
// section 9's table does not name. The owner decided on #227 that the
// coordinator's service methods get a client dispatched beside the table,
// as gateVerbName and hostVerbName are, rather than rows in it; section 9
// says so beside the table.
//
// It is the interface the coordinator agent requires, and the one command
// a subordinate coordinator's grant allows. The methods it calls are
// internal/ipc's and internal/service decides every one of them, for the
// caller the service places from the credentials the socket reports and
// the caller's process ancestry, never from anything this command sends.
// Every subcommand but tasks calls a restricted method: a caller placed
// inside a task's worker group is refused every one of those; one placed as
// a domain's subordinate coordinator is admitted the ones it holds over its
// domain and refused the rest; one placed as neither is the coordinator
// while a terminal's foreground is on its chain, and is refused every one
// of them otherwise.
// tasks calls tasks.list and task.get, which internal/ipc's method table
// makes open, the same reads assistant tasks makes for anyone: a worker is
// answered them as any caller is, and a subordinate is answered its own
// domain's tasks alone, which the service scopes. So this
// command decides nothing about who may call it and holds no second copy
// of that rule; a refusal arrives typed, ipc.ErrWorker, ipc.ErrSubordinate,
// ipc.ErrOutsideDomain or ipc.ErrUnplaced, and exits as an operational
// failure through failureExit like every other refusal.
//
// The refusal is only as good as that placement, which internal/service
// owns: it walks the caller's parent chain to the first process a worker
// set, a subordinate set, or the survivors a restart adopted answer for,
// so a descendant in a group of its own is still placed as its parent's,
// and a chain it cannot read is refused rather than served. What that
// placement does not cover, a chain the kernel rewrote among it, is
// internal/service's to state: placement.go and subordinates.go name the
// gaps, and this comment does not restate them. What a worker may run at
// all is its grant's, which allows git without asking and denies nothing
// else. A subordinate runs under agents.GrantSubordinate, which the
// delegation path selects through agents.OpenSubordinate and never a
// caller: editing and git are denied, this verb's prefix is allowed, and
// any other command is what the agent's own settings allow, which
// internal/agents' claudeGrantFlags names as that grant's residual gap.
//
// It is one verb rather than one per method, so the door beside the table
// is one door: the subcommands are coordinatorActions, the one owner of
// which there are. tasks and answer are here as well as in section 9's
// table, as assistant tasks and --answer given --task, because a
// subordinate reaches the program through this verb alone and needs both;
// the service decides each the same way whichever spelling asks.
const coordinatorVerbName = "coordinator"

// coordinatorActions are the coordinator's subcommands. The list is the one
// owner of which there are, on gateHooks' terms: it names the subcommand,
// the operands it takes, what it does, and the function that runs it.
var coordinatorActions = []struct {
	name     string
	operands string
	summary  string
	run      func(context.Context, *invocation) (any, error)
}{
	{"create", "", "Record a new task through intake; a task nothing blocks has its worker begun after the answer.", coordinatorCreate},
	{"tasks", "[<task>]", "List fleet work with its resolved current state, or one task when it is named, as assistant tasks does.", coordinatorTasks},
	{"message", "<task>", "Send the worker of a running task a message, recorded before it is written.", coordinatorMessage},
	{"interrupt", "<task>", "Cut short the turn a task's worker is running and keep the worker, where its agent and terminal allow.", coordinatorInterrupt},
	{"stop", "<task>", "End a task's worker, prove it ended, and hold the task for an answer.", coordinatorStop},
	{"peek", "<task>", "Read a task's worker's recent output, redacted and bounded, and how to attach to its terminal.", coordinatorPeek},
	{"relaunch", "<task>", "Begin a new attempt of a task whose worker is gone, in its own copy.", coordinatorRelaunch},
	{"promote", "<task>", "Turn an investigation task into a delivery on a branch, in its own copy.", coordinatorPromote},
	{"relayed", "<task>", "Record that a reported investigation's findings were relayed, which finishes it.", coordinatorRelayed},
	{"answer", "<task>", "Answer the hold a task is waiting on, as assistant --task --answer does; a subordinate's ask is handed up.", coordinatorAnswer},
	{"wakes", "", "With --json, drain the queued wakes, oldest first: hand them out, closing none; without it, list them and take none.", coordinatorWakes},
	{"await", "", "Block until a wake is on offer or the bound elapses, then drain the queued wakes.", coordinatorAwait},
	{"listen", "", "Hold the wake stream: print each wake as it is queued, until interrupted, handing out none.", coordinatorListen},
	{"acknowledge", "[<wake>...]", "Record that the named wakes were acted on, which closes them, so no drain hands them out again; name each by its shape's flag.", coordinatorAcknowledge},
	{"supervision", "", "Verify that this home's service is watching the fleet.", coordinatorSupervision},
	{"catch-up", "", "Read in one bounded document what a fresh session acts from: supervision, waiting notices, open decisions, every task's state and kept work; it hands out nothing.", coordinatorCatchUp},
	{"delegate", "<domain>", "Delegate a named domain of tasks to a coordinator of its own, begun by the service under the posture given.", coordinatorDelegate},
	{"end-delegation", "<domain>", "End a domain's delegation, so its notices come back to you and its coordinator is ended.", coordinatorEndDelegation},
}

// coordinatorRoute is the route the service gives a domain's subordinate
// coordinator: this program's absolute path, --home naming root, and this
// verb, composed as workerRoute composes the worker's. It is the one
// composition of that text; cli's service start passes it to
// internal/service, which hands it to the grant and the subordinate's
// instructions alike, so the commands a subordinate is told it may run and
// the prefix its grant allows are one text. What the service then admits
// of each subcommand is decided there from the caller's placement.
func coordinatorRoute(executable, root string) string {
	return shellQuote(executable) + " --" + homeFlagName + " " + shellQuote(root) + " " + coordinatorVerbName
}

// coordinatorVerb runs the subcommand the command line names, which has to
// be the first thing after the verb, for gateVerb's reason: several
// subcommands take flags with values, so a scan that took the subcommand
// from wherever it stood would read "--text stop" as naming stop. --json
// and --home written before the verb are already read by parseGlobal, and
// written after the subcommand they reach its own flag set.
//
// --help where the subcommand belongs is answered with the subcommand
// table, and anything else there, or nothing, is incorrect usage on
// gateVerb's terms.
func coordinatorVerb(ctx context.Context, in *invocation) (any, error) {
	if len(in.args) > 0 {
		named := in.args[0]
		for _, action := range coordinatorActions {
			if named != action.name {
				continue
			}
			in.args = in.args[1:]
			answer, err := action.run(ctx, in)
			// A subcommand's help is its flag set read out, which knows
			// nothing of operands, so the usage line is given the ones the
			// table names.
			var help helpAnswer
			if action.operands != "" && errors.As(err, &help) {
				help.text = strings.Replace(help.text, " [flags]", " "+action.operands+" [flags]", 1)
				return nil, help
			}
			return answer, err
		}
		if isHelp(named) {
			return nil, subcommandHelp(coordinatorVerbName, coordinatorUsage())
		}
	}
	return nil, subcommandRefusal(coordinatorVerbName, in.args, coordinatorActionNames())
}

// coordinatorActionNames is the subcommands read out, for a refusal that
// says what was expected.
func coordinatorActionNames() []string {
	names := make([]string, 0, len(coordinatorActions))
	for _, action := range coordinatorActions {
		names = append(names, action.name)
	}
	return names
}

// coordinatorUsage is the subcommands read out under a heading saying who
// runs them, built from coordinatorActions so a subcommand added there is
// one this describes.
func coordinatorUsage() string {
	var b strings.Builder
	b.WriteString("\nRun by the coordinator to drive the fleet, and refused by the service for a task's worker:\n")
	for _, action := range coordinatorActions {
		fmt.Fprintf(&b, "  %s %-11s %-9s %s\n", coordinatorVerbName, action.name, action.operands, action.summary)
	}
	return strings.TrimRight(b.String(), "\n")
}

// coordinatorCommand is how a subcommand names itself to the flag set and
// in its own help.
func coordinatorCommand(action string) string {
	return coordinatorVerbName + " " + action
}

// coordinatorCreate is task.create: what intake records is internal/tasks',
// and which combinations it refuses are intake's too, answered as
// ipc.ErrInvalidRequest and so as incorrect usage. The one thing decided
// here is where the instructions come from: --instructions or
// --instructions-file, at most one, because a command line that gave both
// would leave which one the worker reads to an order nobody wrote down.
// --housekeeping is the housekeeping mark, and its instructions are the
// coordinator's notes, which intake puts after the program's part.
func coordinatorCreate(ctx context.Context, in *invocation) (any, error) {
	var request machine.TaskCreateRequest
	var instructions, instructionsFile string
	err := in.parseFlags(coordinatorCommand("create"), func(set *flag.FlagSet) {
		set.StringVar(&request.Shape, "shape", "", `"delivery" or "investigation"`)
		set.StringVar(&request.Project, "project", "", "what the task is for")
		set.StringVar(&instructions, "instructions", "", "what the worker is launched with")
		set.StringVar(&instructionsFile, "instructions-file", "", "a file holding what the worker is launched with, in place of --instructions")
		set.StringVar(&request.Mode, "mode", "", "how the worker is to be launched, recorded as given")
		set.StringVar(&request.Repository, "repository", "", "the repository record's identifier, which assistant --json status shows")
		set.StringVar(&request.Branch, "branch", "", "the branch a delivery task works on")
		set.StringVar(&request.Overlaps, "overlaps", "", "a task this one overlaps, or empty for a claim of independence")
		set.StringVar(&request.Delivery, "delivery", "", `"gated" or "local" in place of the project's posture, never lighter than it`)
		set.StringVar(&request.Role, "role", "", "the configured role the worker runs under; empty means worker")
		set.BoolVar(&request.Housekeeping, "housekeeping", false,
			"create the repository's housekeeping pass; the instructions are your notes after the program's part")
	})
	if err != nil {
		return nil, err
	}
	if request.Instructions, err = in.textOrFile("instructions", instructions, instructionsFile); err != nil {
		return nil, err
	}
	var created machine.TaskCreated
	err = in.callService(ctx, ipc.MethodTaskCreate, request, &created)
	return created, err
}

// coordinatorMessage is task.message: the text goes to the worker of the
// task's latest attempt, which the service reads and this does not name.
// Who sent it is derived by the service from the surface it arrived on.
func coordinatorMessage(ctx context.Context, in *invocation) (any, error) {
	var text, textFile string
	task, err := in.taskOperand(coordinatorCommand("message"), func(set *flag.FlagSet) {
		set.StringVar(&text, "text", "", "what the worker is sent")
		set.StringVar(&textFile, "text-file", "", "a file holding what the worker is sent, in place of --text")
	})
	if err != nil {
		return nil, err
	}
	request := machine.TaskMessageRequest{Task: task}
	if request.Text, err = in.textOrFile("text", text, textFile); err != nil {
		return nil, err
	}
	var messaged machine.TaskMessaged
	err = in.callService(ctx, ipc.MethodTaskMessage, request, &messaged)
	return messaged, err
}

// coordinatorStop is task.stop. It answers once the probe read the worker
// dead; a stop the probe did not prove is the service's refusal, and no
// hold is registered for it.
func coordinatorStop(ctx context.Context, in *invocation) (any, error) {
	task, err := in.taskOperand(coordinatorCommand("stop"), func(*flag.FlagSet) {})
	if err != nil {
		return nil, err
	}
	var stopped machine.TaskStopped
	err = in.callService(ctx, ipc.MethodTaskStop, machine.TaskRequest{Task: task}, &stopped)
	return stopped, err
}

// coordinatorInterrupt is task.interrupt: the turn the worker of the task's
// latest attempt is running is ended and the worker kept, which the service
// answers only once it read the turn ended and the worker alive, and
// refuses, typed, where the worker's agent declares no interrupt or its
// session provider has no terminal to type one into.
func coordinatorInterrupt(ctx context.Context, in *invocation) (any, error) {
	task, err := in.taskOperand(coordinatorCommand("interrupt"), func(*flag.FlagSet) {})
	if err != nil {
		return nil, err
	}
	var interrupted machine.TaskInterrupted
	err = in.callService(ctx, ipc.MethodTaskInterrupt, machine.TaskRequest{Task: task}, &interrupted)
	return interrupted, err
}

// coordinatorPeek is task.peek: the recent output of the worker of the
// task's latest attempt, redacted and bounded by the service, and the
// command a person attaches to its terminal with where the service's
// session provider hosts it in one. The output is in the structured answer
// only, beside the command; what a person reads is PeekPhrase, because a
// worker's output is never relayed to a person (P13) and the command names
// a path under the home.
func coordinatorPeek(ctx context.Context, in *invocation) (any, error) {
	task, err := in.taskOperand(coordinatorCommand("peek"), func(*flag.FlagSet) {})
	if err != nil {
		return nil, err
	}
	var peeked machine.TaskPeek
	err = in.callService(ctx, ipc.MethodTaskPeek, machine.TaskRequest{Task: task}, &peeked)
	return peeked, err
}

// coordinatorRelaunch is task.relaunch, through the one anchored relaunch
// PRD section 11's reconciliation uses. A task whose worker is still live,
// and one a stop holds, are refused by the service: the relaunch after a
// stop is the answer to the stop's hold, given with --task and --answer.
func coordinatorRelaunch(ctx context.Context, in *invocation) (any, error) {
	task, err := in.taskOperand(coordinatorCommand("relaunch"), func(*flag.FlagSet) {})
	if err != nil {
		return nil, err
	}
	var relaunched machine.TaskRelaunched
	err = in.callService(ctx, ipc.MethodTaskRelaunch, machine.TaskRequest{Task: task}, &relaunched)
	return relaunched, err
}

// coordinatorPromote is task.promote: the investigation named becomes a
// delivery on the branch given, in place. What promotion checks is
// internal/tasks'; the intent comes from --intent or --intent-file on
// coordinatorCreate's terms.
func coordinatorPromote(ctx context.Context, in *invocation) (any, error) {
	var request machine.TaskPromoteRequest
	var intent, intentFile string
	task, err := in.taskOperand(coordinatorCommand("promote"), func(set *flag.FlagSet) {
		set.StringVar(&request.Repository, "repository", "", "the repository record's identifier, the one the task's copy was cut from")
		set.StringVar(&request.Branch, "branch", "", "the branch the delivery works on")
		set.StringVar(&intent, "intent", "", "what the delivery is to do")
		set.StringVar(&intentFile, "intent-file", "", "a file holding what the delivery is to do, in place of --intent")
		set.StringVar(&request.Delivery, "delivery", "", `"gated" or "local" in place of the project's posture, never lighter than it`)
	})
	if err != nil {
		return nil, err
	}
	request.Task = task
	if request.Intent, err = in.textOrFile("intent", intent, intentFile); err != nil {
		return nil, err
	}
	var promoted machine.TaskPromoted
	err = in.callService(ctx, ipc.MethodTaskPromote, request, &promoted)
	return promoted, err
}

// coordinatorTasks is tasks.list, or task.get when a task is named: the
// listing assistant tasks answers, under the coordinator verb so that a
// subordinate coordinator, whose grant allows this verb's prefix alone,
// reads its domain's tasks; the service scopes the listing to the caller's
// domain from its placement and the request names none.
func coordinatorTasks(ctx context.Context, in *invocation) (any, error) {
	if err := in.parseArgs(coordinatorCommand("tasks"), 1, func(*flag.FlagSet) {}); err != nil {
		return nil, err
	}
	if len(in.args) == 1 {
		var task machine.Task
		err := in.callService(ctx, ipc.MethodTaskGet, machine.TaskRequest{Task: in.args[0]}, &task)
		return task, err
	}
	var tasks machine.Tasks
	err := in.callService(ctx, ipc.MethodTasksList, nil, &tasks)
	return tasks, err
}

// coordinatorAnswer is task.respond for the task named, the answer
// assistant --task --answer gives, under the coordinator verb for
// coordinatorTasks' reason: a subordinate coordinator asking it is refused
// by the service and its ask recorded as a decision handed up, which is
// the one way it asks for a hold's answer. --answer is required, --hold
// names one hold where more than one is open, and --note rides on the
// resolution; what an answer means is the service's, as it is for the
// flag.
func coordinatorAnswer(ctx context.Context, in *invocation) (any, error) {
	var answer, hold, note string
	task, err := in.taskOperand(coordinatorCommand("answer"), func(set *flag.FlagSet) {
		set.StringVar(&answer, "answer", "", "the answer to the hold the task is waiting on")
		set.StringVar(&hold, "hold", "", "which open hold is answered, by key or finding id, where more than one is open")
		set.StringVar(&note, "note", "", "a note recorded with the resolution")
	})
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(answer) == "" {
		return nil, usagef("assistant %s names the answer with --answer", coordinatorCommand("answer"))
	}
	return in.answerTask(ctx, task, answer, hold, note)
}

// coordinatorRelayed is task.relay: the coordinator's record that it relayed
// the findings of the investigation named, PRD section 6's Reported to
// Complete edge. Whether the task has findings to relay, an investigation
// that reads Reported from its stored report, is the service's to decide,
// and a task that does not is its refusal.
func coordinatorRelayed(ctx context.Context, in *invocation) (any, error) {
	task, err := in.taskOperand(coordinatorCommand("relayed"), func(*flag.FlagSet) {})
	if err != nil {
		return nil, err
	}
	var relayed machine.TaskRelayed
	err = in.callService(ctx, ipc.MethodTaskRelay, machine.TaskRequest{Task: task}, &relayed)
	return relayed, err
}

// coordinatorWakes is two readings of the queue, chosen by the rendering
// the invocation asked for. With --json it is wakes.list, PRD section 8's
// drain, which is the coordinator's: the rows it lists are handed out to the
// coordinator and stay queued until coordinatorAcknowledge closes them, and
// a row not acknowledged is handed out again once the coordinator it was
// handed to is no longer attached. The service answers the full rows, and
// this prints them as machine.DrainedWakesOf compacts them, the rows
// coordinator catch-up lists, so a long queue costs the coordinator one
// row per wake. Without --json it is wakes.peek, a
// person's listing, which hands out and acknowledges nothing, so a person
// who runs it to look takes nothing from the coordinator.
func coordinatorWakes(ctx context.Context, in *invocation) (any, error) {
	var request machine.WakesRequest
	err := in.parseFlags(coordinatorCommand("wakes"), func(set *flag.FlagSet) {
		set.IntVar(&request.Limit, "limit", 0, fmt.Sprintf("at most this many wakes, oldest first; 0 is %d", machine.DefaultWakesLimit))
	})
	if err != nil {
		return nil, err
	}
	if request.Limit < 0 {
		return nil, usagef("assistant %s --limit is %d, and a limit is never negative", coordinatorCommand("wakes"), request.Limit)
	}
	if !in.json {
		var queued machine.QueuedWakes
		err = in.callService(ctx, ipc.MethodWakesPeek, request, &queued)
		return queued, err
	}
	var wakes machine.Wakes
	if err := in.callService(ctx, ipc.MethodWakesList, request, &wakes); err != nil {
		return nil, err
	}
	return machine.DrainedWakesOf(wakes), nil
}

// coordinatorAwait is wakes.wait, named await rather than wait because a
// subcommand name reaches a person in the refusal that lists the
// subcommands, and internal/machine/vocabtest's Forbidden set, which
// internal/cli's P13 tests hold that text to, derives a term from every row
// of internal/supervisor's wake-kind table, its kind and its class:
// supervisor.ClassWait is the bare word "wait".
//
// It is one call that blocks until the queue holds a wake on offer or the
// bound elapses, answered as coordinatorWakes' --json answer is, in the
// rows machine.DrainedWakesOf compacts, and draining as it does, so an empty
// list is the bound elapsing, and a row it lists stays queued until it is
// acknowledged. It drains in either rendering: a wait is the coordinator's,
// and a person reads the queue with coordinatorWakes. Without --json it is
// read as the phrase table's count of the drain, which names the rows by
// the acknowledge arguments alone.
//
// --timeout is a duration in whole seconds, and its range and default are
// machine.WakeWaitRequest.Bounds', which is checked here before the service
// is asked and again by the service: a bound outside the range, a fraction
// of a second, and a negative limit are incorrect usage, never clamped. A
// wait the service ends before its bound, because the service stopped, is
// an operational failure, and arming it again is the caller's to do.
func coordinatorAwait(ctx context.Context, in *invocation) (any, error) {
	name := coordinatorCommand("await")
	var request machine.WakeWaitRequest
	var timeout time.Duration
	err := in.parseFlags(name, func(set *flag.FlagSet) {
		set.DurationVar(&timeout, "timeout", 0, fmt.Sprintf("how long to block, in whole seconds from %s to %s; 0 is %s",
			machine.MinWakeWaitTimeout, machine.MaxWakeWaitTimeout, machine.DefaultWakeWaitTimeout))
		set.IntVar(&request.Limit, "limit", 0, fmt.Sprintf("at most this many wakes, oldest first; 0 is %d", machine.DefaultWakesLimit))
	})
	if err != nil {
		return nil, err
	}
	if timeout%time.Second != 0 {
		return nil, usagef("assistant %s --timeout is %s, and the bound is a whole number of seconds", name, timeout)
	}
	request.TimeoutSeconds = int(timeout / time.Second)
	if _, _, err := request.Bounds(); err != nil {
		return nil, usagef("assistant %s: %v", name, err)
	}
	var wakes machine.Wakes
	if err := in.callService(ctx, ipc.MethodWakesWait, request, &wakes); err != nil {
		return nil, err
	}
	if !in.json {
		return wakes, nil
	}
	return machine.DrainedWakesOf(wakes), nil
}

// coordinatorAcknowledge is wakes.acknowledge, naming the wakes as
// operands and flags: the coordinator saying it acted on them, which is
// what closes a row, one a drain handed it or one coordinatorListen
// printed. Each shape numbers its rows apart, so a wake is named by its
// shape's flag (--task, --domain, --kept, --housekeeping, each once per
// row) or, for the three shapes beside a task's, its prefix; a number given
// alone is sent as the request's Bare, which the store takes as a task
// wake only when no row of another shape carries it. Who acknowledged is
// derived by the service from the surface and is not something this
// sends. A batch naming a wake no row has, one already acknowledged, or a
// bare number another shape carries is the store's refusal of the whole
// batch, answered as ipc.ErrInvalidRequest.
func coordinatorAcknowledge(ctx context.Context, in *invocation) (any, error) {
	name := coordinatorCommand("acknowledge")
	request := machine.AcknowledgeRequest{Wakes: []int64{}}
	typed := func(into *[]int64) func(string) error {
		return func(text string) error {
			id, err := strconv.ParseInt(text, 10, 64)
			if err != nil {
				return fmt.Errorf("takes a wake's number, and %q is not one", printable(text))
			}
			*into = append(*into, id)
			return nil
		}
	}
	if err := in.parseArgs(name, math.MaxInt, func(set *flag.FlagSet) {
		set.Func(machine.AcknowledgeTaskFlag, "a task's wake, by its number; give it once per wake", typed(&request.Wakes))
		set.Func(machine.AcknowledgeDomainFlag, "a wake about a domain, by its number; give it once per wake", typed(&request.DomainWakes))
		set.Func(machine.AcknowledgeKeptWorkFlag, "a wake about kept work no task names, by its number; give it once per wake", typed(&request.KeptWorkWakes))
		set.Func(machine.AcknowledgeHousekeepingFlag, "a wake about a repository's housekeeping, by its number; give it once per wake", typed(&request.HousekeepingWakes))
	}); err != nil {
		return nil, err
	}
	for _, arg := range in.args {
		// A wake about a domain, a kept work entry no task names, or a
		// repository's housekeeping may be named with its shape's prefix,
		// machine's, as well as its flag.
		text, domain := strings.CutPrefix(arg, machine.DomainWakePrefix)
		text, kept := strings.CutPrefix(text, machine.KeptWorkWakePrefix)
		text, housekeeping := strings.CutPrefix(text, machine.HousekeepingWakePrefix)
		id, err := strconv.ParseInt(text, 10, 64)
		prefixes := 0
		for _, had := range []bool{domain, kept, housekeeping} {
			if had {
				prefixes++
			}
		}
		if err != nil || prefixes > 1 {
			return nil, usagef("assistant %s takes wake identifiers, as --%s, --%s, --%s or --%s with a number, %sNUMBER for a notice about a domain, %sNUMBER for one about kept work no task names, %sNUMBER for one about a repository's housekeeping, or a number alone for a task's wake no other shape's number matches, and %q is not one",
				name, machine.AcknowledgeTaskFlag, machine.AcknowledgeDomainFlag, machine.AcknowledgeKeptWorkFlag, machine.AcknowledgeHousekeepingFlag,
				machine.DomainWakePrefix, machine.KeptWorkWakePrefix, machine.HousekeepingWakePrefix, printable(arg))
		}
		switch {
		case domain:
			request.DomainWakes = append(request.DomainWakes, id)
		case kept:
			request.KeptWorkWakes = append(request.KeptWorkWakes, id)
		case housekeeping:
			request.HousekeepingWakes = append(request.HousekeepingWakes, id)
		default:
			request.Bare = append(request.Bare, id)
		}
	}
	if len(request.Bare)+len(request.Wakes)+len(request.DomainWakes)+len(request.KeptWorkWakes)+len(request.HousekeepingWakes) == 0 {
		return nil, usagef("assistant %s names the wakes it acknowledges, as assistant %s --json lists them", name, coordinatorCommand("wakes"))
	}
	var acknowledged machine.Acknowledged
	err := in.callService(ctx, ipc.MethodWakesAcknowledge, request, &acknowledged)
	return acknowledged, err
}

// coordinatorListen is wakes.subscribe, the coordinator's wake stream: the
// service pushes each wake as the supervisor queues it, PRD section 5's
// "then wake the coordinator", and this prints each one as it arrives, in
// the rendering the invocation asked for, until it is interrupted. It is
// for a coordinator whose host can run a command in the background and
// start a turn on what it prints; a coordinator that cannot uses await.
//
// It hands out and records nothing, because a push is not a drain: a wake it
// prints stays queued until coordinatorAcknowledge names it. Holding it is
// what the service reads as the coordinator being attached, so a row a
// drain hands out while it runs is not handed out again until it ends. It
// holds the stream under the service's lease, which internal/ipc's client
// renews by beating while the process runs: a listen stopped for the
// lease's expiry is detached and ended, and a second listen ends the first.
// The stream opens with a gap, and a gap later on means wakes were missed;
// either is the coordinator's signal to drain, which gives back everything
// still queued that it was not already handed.
//
// An interrupt ends it with success. The stream ending any other way, the
// service stopping under it, its lease expiring or another listen replacing
// it included, is an operational failure, so a host watching it sees that it
// has to be armed again rather than a quiet exit.
func coordinatorListen(ctx context.Context, in *invocation) (any, error) {
	if err := in.parseFlags(coordinatorCommand("listen"), func(*flag.FlagSet) {}); err != nil {
		return nil, err
	}
	client, err := in.connect(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = client.Close() }()
	stream, err := client.SubscribeTo(ctx, ipc.MethodWakesSubscribe, nil)
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	in.progressf("listening for notices about the fleet; interrupt to stop")
	for {
		event, err := stream.Recv(ctx)
		switch {
		case err == nil:
			in.report(event)
		case ctx.Err() != nil:
			return nil, nil
		case errors.Is(err, ipc.ErrStreamClosed):
			return nil, fmt.Errorf("%w: the service ended the stream of notices; run assistant %s again once it is back",
				ipc.ErrUnavailable, coordinatorCommand("listen"))
		case errors.Is(err, ipc.ErrLeaseExpired):
			return nil, fmt.Errorf("%w; the service detached this listen and offers again what was handed out under it, so run assistant %s again and drain",
				err, coordinatorCommand("listen"))
		case errors.Is(err, ipc.ErrStreamReplaced):
			return nil, fmt.Errorf("%w; another listen holds the stream of notices now, so this one ended", err)
		default:
			return nil, err
		}
	}
}

// coordinatorSupervision is supervision.assert, PRD section 5's arm
// verification. The answer is internal/supervisor's Arm as it stands, and
// one that could not establish a live loop exits as an operational failure
// through exitFor, so a coordinator's session start reads it from the code.
func coordinatorSupervision(ctx context.Context, in *invocation) (any, error) {
	if err := in.parseFlags(coordinatorCommand("supervision"), func(*flag.FlagSet) {}); err != nil {
		return nil, err
	}
	var arm supervisor.Arm
	err := in.callService(ctx, ipc.MethodSupervisionAssert, nil, &arm)
	return arm, err
}

// coordinatorCatchUp is coordinator.catchup; who may read it is the service's.
func coordinatorCatchUp(ctx context.Context, in *invocation) (any, error) {
	if err := in.parseFlags(coordinatorCommand("catch-up"), func(*flag.FlagSet) {}); err != nil {
		return nil, err
	}
	var read machine.CoordinatorCatchUp
	err := in.callService(ctx, ipc.MethodCoordinatorCatchUp, nil, &read)
	return read, err
}

// coordinatorDelegate is domain.delegate: the domain named as the operand,
// the posture its tasks take, and what its coordinator is started with,
// from --instructions or --instructions-file on coordinatorCreate's terms.
// Which names and postures the service accepts is its own; a request it
// cannot read is incorrect usage, and a domain already delegated is its
// refusal. The answer comes once the delegation is recorded and before the
// domain's coordinator exists.
func coordinatorDelegate(ctx context.Context, in *invocation) (any, error) {
	var request machine.DomainDelegateRequest
	var instructions, instructionsFile string
	domain, err := in.taskOperand(coordinatorCommand("delegate"), func(set *flag.FlagSet) {
		set.StringVar(&request.Delivery, "delivery", "", `"gated" or "local": the posture every task of the domain takes`)
		set.StringVar(&instructions, "instructions", "", "what the domain's coordinator is started with")
		set.StringVar(&instructionsFile, "instructions-file", "", "a file holding what the domain's coordinator is started with, in place of --instructions")
	})
	if err != nil {
		return nil, err
	}
	request.Domain = domain
	if request.Instructions, err = in.textOrFile("instructions", instructions, instructionsFile); err != nil {
		return nil, err
	}
	var delegated machine.Delegated
	err = in.callService(ctx, ipc.MethodDomainDelegate, request, &delegated)
	return delegated, err
}

// coordinatorEndDelegation is domain.end: the domain named as the operand.
// A domain with no standing delegation is the service's refusal.
func coordinatorEndDelegation(ctx context.Context, in *invocation) (any, error) {
	domain, err := in.taskOperand(coordinatorCommand("end-delegation"), func(*flag.FlagSet) {})
	if err != nil {
		return nil, err
	}
	var ended machine.DelegationEnded
	err = in.callService(ctx, ipc.MethodDomainEnd, machine.DomainEndRequest{Domain: domain}, &ended)
	return ended, err
}

// taskOperand parses a subcommand that names exactly one task as its
// operand, and returns it. A domain is parsed on the same terms, since both
// are one word the service decides the meaning of.
func (in *invocation) taskOperand(name string, declare func(*flag.FlagSet)) (string, error) {
	if err := in.parseArgs(name, 1, declare); err != nil {
		return "", err
	}
	if len(in.args) != 1 || strings.TrimSpace(in.args[0]) == "" {
		return "", usagef("assistant %s names the task it acts on, as assistant tasks --json lists it", name)
	}
	return in.args[0], nil
}

// textOrFile is the text a flag gave, or the contents of the file its -file
// sibling named, resolved against the directory the command was run in. Both
// is incorrect usage, and so is a file that cannot be read; neither is
// passed on, so what the service checks is the text alone.
func (in *invocation) textOrFile(flagName, text, file string) (string, error) {
	switch {
	case text != "" && file != "":
		return "", usagef("--%s and --%s-file were both given; give one", flagName, flagName)
	case file == "":
		return text, nil
	}
	if !filepath.IsAbs(file) {
		file = filepath.Join(in.env.WorkingDir, file)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return "", usagef("--%s-file could not be read: %v", flagName, err)
	}
	return string(raw), nil
}

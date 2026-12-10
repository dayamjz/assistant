package taskstate

import (
	"strconv"
	"strings"
)

// stopHoldInfix separates a stop hold key's task from its attempt.
const stopHoldInfix = "/stopped/"

// StopHoldKey is the key of the hold PRD section 6's stop registers once the
// probe read a task's worker dead: one per task and attempt, a key space of
// its own beside the relaunch holds', so answering one never answers another,
// and keyed by the attempt so it is the same hold across a restart and a new
// one for a later attempt. internal/service's task.stop registers it and its
// hold answer reads it back; this package owns the key because Resolve reads
// it too, for Basis.LeftByStop, and a second spelling of the key space would
// be a second owner (P14).
func StopHoldKey(task string, attempt int64) string {
	return "task/" + task + stopHoldInfix + strconv.FormatInt(attempt, 10)
}

// ParseStopHold is StopHoldKey read back: the task and attempt a stop hold's
// key names, and false for a key that is not one. Only a key StopHoldKey
// could have produced parses: a positive attempt in its decimal form.
func ParseStopHold(key string) (task string, attempt int64, ok bool) {
	rest, found := strings.CutPrefix(key, "task/")
	if !found {
		return "", 0, false
	}
	i := strings.LastIndex(rest, stopHoldInfix)
	if i <= 0 {
		return "", 0, false
	}
	task, number := rest[:i], rest[i+len(stopHoldInfix):]
	attempt, err := strconv.ParseInt(number, 10, 64)
	if err != nil || attempt <= 0 || strconv.FormatInt(attempt, 10) != number {
		return "", 0, false
	}
	return task, attempt, true
}

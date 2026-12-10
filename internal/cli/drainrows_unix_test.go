//go:build unix

package cli_test

import (
	"bytes"
	"encoding/json"
	"slices"
	"strconv"
	"testing"

	"github.com/dayamjz/assistant/internal/config"
	"github.com/dayamjz/assistant/internal/store"
	"github.com/dayamjz/assistant/internal/supervisor"
)

// A drain answers the coordinator with the rows coordinator catch-up lists
// its queued wakes as, one compact row per wake, and nothing else: a
// coordinator draining a long queue reads which work, what kind and one
// line for each, and reads a task in full only when it acts on it. Twenty
// task wakes and one domain wake are queued; the catch-up read, the
// --json drain and an await armed before any is acknowledged each list
// exactly twenty-one rows, and every row the drain and the wait print is
// byte for byte the row catch-up printed for the same wake, so the two
// shapes cannot drift apart. The drain's document holds the one list.
func TestADrainPrintsOneCatchUpRowPerWake(t *testing.T) {
	t.Parallel()
	requiresIdentifiedPeer(t)
	h := newHome(t)
	subject := newSubject(t)
	records := openStore(t, h)
	ctx := t.Context()
	if _, err := records.UpsertRepository(ctx, store.Repository{ID: "subject", WorkingPath: t.TempDir(),
		UpstreamURL: "/nowhere/upstream.git", DefaultBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	// The task is complete and its copy removed, so the loop raises
	// nothing more about it and the queue holds the rows this test put there.
	landTask(t, records, "subject", "drainedtasks", "the indexer", true)
	inc, err := records.BeginIncarnation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const taskWakes = 20
	for i := range taskWakes {
		if _, err := records.AppendWakeWithMarkers(ctx, inc, store.WakeRequest{TaskID: "drainedtasks",
			Kind: string(supervisor.KindTerminalGone), Marker: "drained:" + strconv.Itoa(i)}, store.MarkerAdvance{}); err != nil {
			t.Fatal(err)
		}
	}
	d, err := records.Delegate(ctx, store.DelegationRequest{Domain: "alpha", Delivery: config.DeliveryGated})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := records.AppendDomainWakeWithMarkers(ctx, inc,
		store.DomainWakeRequest{Delegation: d.ID, Kind: string(supervisor.KindSubordinateGone), Marker: "gone:1"},
		store.DelegationMarkerAdvance{}); err != nil {
		t.Fatal(err)
	}
	// Ended, so the service's open starts no subordinate for it and the
	// domain wake stays queued for the first coordinator.
	if _, _, err := records.EndDelegation(ctx, d.ID, store.EndedByCoordinator(), store.DelegationEndClosure{}); err != nil {
		t.Fatal(err)
	}
	if err := records.Close(); err != nil {
		t.Fatal(err)
	}
	serve(t, h)

	var read struct {
		Wakes []json.RawMessage `json:"wakes"`
	}
	coordinate(t, h, subject, &read, "catch-up")
	if len(read.Wakes) != taskWakes+1 {
		t.Fatalf("catch-up lists %d wakes, want %d", len(read.Wakes), taskWakes+1)
	}
	for _, args := range [][]string{{"wakes", "--limit", "100"}, {"await", "--timeout", "1s"}} {
		var drained map[string]json.RawMessage
		coordinate(t, h, subject, &drained, args...)
		if keys := mapKeys(drained); !slices.Equal(keys, []string{"wakes"}) {
			t.Fatalf("assistant --json coordinator %v answered the keys %v, want the one list of rows", args, keys)
		}
		var rows []json.RawMessage
		if err := json.Unmarshal(drained["wakes"], &rows); err != nil {
			t.Fatal(err)
		}
		if len(rows) != len(read.Wakes) {
			t.Fatalf("assistant --json coordinator %v printed %d rows, want one per queued wake, %d:\n%s", args, len(rows), len(read.Wakes), drained["wakes"])
		}
		for i, row := range rows {
			if !bytes.Equal(row, read.Wakes[i]) {
				t.Fatalf("assistant --json coordinator %v printed row %d as\n%s\nand catch-up printed it as\n%s", args, i, row, read.Wakes[i])
			}
		}
	}
}

// mapKeys is a decoded document's member names, sorted.
func mapKeys(m map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

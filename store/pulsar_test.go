package store

import (
	"errors"
	"strings"
	"testing"
)

func TestPulsarRoutine_CreateGetListUpdate(t *testing.T) {
	s := openTestStore(t)

	id, err := s.CreatePulsarRoutine("Daily news", "Give me today's tech news", "deepseek", "researcher", false, true, "daily", "", "07:00")
	if err != nil {
		t.Fatalf("CreatePulsarRoutine: %v", err)
	}

	r, err := s.GetPulsarRoutine(id)
	if err != nil {
		t.Fatalf("GetPulsarRoutine: %v", err)
	}
	if r.Name != "Daily news" || r.ScheduleType != "daily" || r.TimeOfDay != "07:00" || r.DeepResearch || !r.UseOracle {
		t.Errorf("GetPulsarRoutine returned %+v, want the values just written", r)
	}
	if r.LastRunAt != nil {
		t.Errorf("LastRunAt should be unset for a brand-new routine, got %+v", r.LastRunAt)
	}
	if r.ArchivedAt != nil {
		t.Errorf("ArchivedAt should be unset for a new routine, got %+v", r.ArchivedAt)
	}

	if _, err := s.CreatePulsarRoutine("GW3 weekly", "Guild Wars 3 news roundup", "deepseek", "", true, false, "weekly", "monday", "09:00"); err != nil {
		t.Fatalf("CreatePulsarRoutine (second): %v", err)
	}

	active, err := s.ListActivePulsarRoutines()
	if err != nil {
		t.Fatalf("ListActivePulsarRoutines: %v", err)
	}
	if len(active) != 2 {
		t.Fatalf("got %d active routines, want 2: %+v", len(active), active)
	}

	if err := s.UpdatePulsarRoutine(id, "Daily tech news", "Give me today's tech news, brief", "luna", "brief", false, false, "daily", "", "08:00"); err != nil {
		t.Fatalf("UpdatePulsarRoutine: %v", err)
	}
	r, err = s.GetPulsarRoutine(id)
	if err != nil {
		t.Fatalf("GetPulsarRoutine after update: %v", err)
	}
	if r.Name != "Daily tech news" || r.Model != "luna" || r.FocusMode != "brief" || r.TimeOfDay != "08:00" {
		t.Errorf("GetPulsarRoutine after update returned %+v, want the edited values", r)
	}
	if r.UseOracle {
		t.Errorf("UseOracle = true after update to false, want false")
	}

	// The list path scans use_oracle too, not just GetPulsarRoutine.
	listed, err := s.ListActivePulsarRoutines()
	if err != nil {
		t.Fatalf("ListActivePulsarRoutines after update: %v", err)
	}
	for _, lr := range listed {
		if lr.UseOracle {
			t.Errorf("listed routine %q has UseOracle = true, want false (both routines were written false)", lr.Name)
		}
	}

	if _, err := s.GetPulsarRoutine(999999); !errors.Is(err, ErrPulsarRoutineNotFound) {
		t.Errorf("GetPulsarRoutine(missing id) = %v, want ErrPulsarRoutineNotFound", err)
	}
}

func TestPulsarRoutine_ArchiveUnarchive(t *testing.T) {
	s := openTestStore(t)

	id, err := s.CreatePulsarRoutine("openclaw repo", "Any news on the openclaw repo?", "deepseek", "", false, true, "daily", "", "07:00")
	if err != nil {
		t.Fatalf("CreatePulsarRoutine: %v", err)
	}

	if err := s.ArchivePulsarRoutine(id); err != nil {
		t.Fatalf("ArchivePulsarRoutine: %v", err)
	}

	active, err := s.ListActivePulsarRoutines()
	if err != nil {
		t.Fatalf("ListActivePulsarRoutines: %v", err)
	}
	if len(active) != 0 {
		t.Errorf("got %d active routines after archiving the only one, want 0: %+v", len(active), active)
	}

	archived, err := s.ListArchivedPulsarRoutines()
	if err != nil {
		t.Fatalf("ListArchivedPulsarRoutines: %v", err)
	}
	if len(archived) != 1 || archived[0].ID != id {
		t.Fatalf("got archived %+v, want exactly the routine just archived", archived)
	}
	if archived[0].ArchivedAt == nil {
		t.Errorf("archived routine's ArchivedAt should be set, got %+v", archived[0].ArchivedAt)
	}

	// Archiving again is a no-op, not an error — see ArchivePulsarRoutine's
	// doc comment.
	if err := s.ArchivePulsarRoutine(id); err != nil {
		t.Errorf("archiving an already-archived routine should not error, got %v", err)
	}

	if err := s.UnarchivePulsarRoutine(id); err != nil {
		t.Fatalf("UnarchivePulsarRoutine: %v", err)
	}
	active, err = s.ListActivePulsarRoutines()
	if err != nil {
		t.Fatalf("ListActivePulsarRoutines after unarchive: %v", err)
	}
	if len(active) != 1 || active[0].ID != id {
		t.Fatalf("got active %+v after unarchive, want exactly the routine back", active)
	}

	if err := s.ArchivePulsarRoutine(999999); !errors.Is(err, ErrPulsarRoutineNotFound) {
		t.Errorf("ArchivePulsarRoutine(missing id) = %v, want ErrPulsarRoutineNotFound", err)
	}
}

func TestPulsarRoutine_LastRun(t *testing.T) {
	s := openTestStore(t)

	id, err := s.CreatePulsarRoutine("Daily news", "news", "deepseek", "", false, true, "daily", "", "07:00")
	if err != nil {
		t.Fatalf("CreatePulsarRoutine: %v", err)
	}

	if err := s.SetPulsarRoutineLastRun(id, "2026-09-03 07:00:00"); err != nil {
		t.Fatalf("SetPulsarRoutineLastRun: %v", err)
	}
	r, err := s.GetPulsarRoutine(id)
	if err != nil {
		t.Fatalf("GetPulsarRoutine: %v", err)
	}
	if r.LastRunAt == nil {
		t.Fatalf("LastRunAt should be set after SetPulsarRoutineLastRun, got %+v", r.LastRunAt)
	}

	if err := s.SetPulsarRoutineLastRun(999999, "2026-09-03 07:00:00"); !errors.Is(err, ErrPulsarRoutineNotFound) {
		t.Errorf("SetPulsarRoutineLastRun(missing id) = %v, want ErrPulsarRoutineNotFound", err)
	}
}

func TestPulsarPulses_ListAndUnreadCounts(t *testing.T) {
	s := openTestStore(t)

	routineID, err := s.CreatePulsarRoutine("Daily news", "news", "deepseek", "", false, true, "daily", "", "07:00")
	if err != nil {
		t.Fatalf("CreatePulsarRoutine: %v", err)
	}

	if err := s.CreateThread("pulse-1", "Daily news — Sept 3", "deepseek", "pulsar"); err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	if _, err := s.db.Exec(`UPDATE threads SET pulsar_routine_id = ? WHERE id = ?`, routineID, "pulse-1"); err != nil {
		t.Fatalf("linking pulse-1 to routine: %v", err)
	}
	if err := s.CreateThread("pulse-2", "Daily news — Sept 4", "deepseek", "pulsar"); err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	if _, err := s.db.Exec(`UPDATE threads SET pulsar_routine_id = ? WHERE id = ?`, routineID, "pulse-2"); err != nil {
		t.Fatalf("linking pulse-2 to routine: %v", err)
	}

	pulses, err := s.ListPulsarPulses(routineID)
	if err != nil {
		t.Fatalf("ListPulsarPulses: %v", err)
	}
	if len(pulses) != 2 {
		t.Fatalf("got %d pulses, want 2: %+v", len(pulses), pulses)
	}
	for _, p := range pulses {
		if p.Seen {
			t.Errorf("pulse %+v should start unseen", p)
		}
	}

	counts, err := s.UnreadPulseCounts()
	if err != nil {
		t.Fatalf("UnreadPulseCounts: %v", err)
	}
	if counts[routineID] != 2 {
		t.Errorf("UnreadPulseCounts[%d] = %d, want 2: %+v", routineID, counts[routineID], counts)
	}

	if err := s.MarkPulseSeen("pulse-1"); err != nil {
		t.Fatalf("MarkPulseSeen: %v", err)
	}
	counts, err = s.UnreadPulseCounts()
	if err != nil {
		t.Fatalf("UnreadPulseCounts after marking one seen: %v", err)
	}
	if counts[routineID] != 1 {
		t.Errorf("UnreadPulseCounts[%d] after marking one seen = %d, want 1: %+v", routineID, counts[routineID], counts)
	}
}

func TestLatestPulseReport(t *testing.T) {
	s := openTestStore(t)

	routineID, err := s.CreatePulsarRoutine("GW3 weekly", "Guild Wars 3 news", "deepseek", "", false, true, "weekly", "monday", "09:00")
	if err != nil {
		t.Fatalf("CreatePulsarRoutine: %v", err)
	}

	if _, _, ok := mustLatestPulseReport(t, s, routineID); ok {
		t.Fatalf("LatestPulseReport on a routine with no pulses should return ok=false")
	}

	// Oldest pulse, backdated so ordering is unambiguous regardless of how
	// fast the test runs — CreateThread's created_at defaults to
	// CURRENT_TIMESTAMP, which two inserts in the same test could tie on
	// at second resolution.
	if err := s.CreateThread("pulse-old", "GW3 weekly — Aug 26", "deepseek", "pulsar"); err != nil {
		t.Fatalf("CreateThread(pulse-old): %v", err)
	}
	if _, err := s.db.Exec(`UPDATE threads SET pulsar_routine_id = ?, created_at = '2026-08-26 09:00:00' WHERE id = ?`, routineID, "pulse-old"); err != nil {
		t.Fatalf("backdating pulse-old: %v", err)
	}
	if _, err := s.AddMessage("pulse-old", "assistant", "Beta weekend announced for late August.", "[]", "[]", 0, "t1"); err != nil {
		t.Fatalf("AddMessage(pulse-old): %v", err)
	}

	report, at, ok, err := s.LatestPulseReport(routineID)
	if err != nil {
		t.Fatalf("LatestPulseReport: %v", err)
	}
	if !ok || report != "Beta weekend announced for late August." || !strings.HasPrefix(at, "2026-08-26") {
		t.Errorf("LatestPulseReport = (%q, %q, %v), want the single existing pulse's report", report, at, ok)
	}

	// A newer pulse that never produced an answer (e.g. it errored out
	// mid-turn) shouldn't shadow the last one that actually did.
	if err := s.CreateThread("pulse-failed", "GW3 weekly — Sept 2", "deepseek", "pulsar"); err != nil {
		t.Fatalf("CreateThread(pulse-failed): %v", err)
	}
	if _, err := s.db.Exec(`UPDATE threads SET pulsar_routine_id = ?, created_at = '2026-09-02 09:00:00' WHERE id = ?`, routineID, "pulse-failed"); err != nil {
		t.Fatalf("backdating pulse-failed: %v", err)
	}
	if _, err := s.AddMessage("pulse-failed", "user", "Guild Wars 3 news", "[]", "[]", 0, "t2"); err != nil {
		t.Fatalf("AddMessage(pulse-failed user): %v", err)
	}

	report, _, ok, err = s.LatestPulseReport(routineID)
	if err != nil {
		t.Fatalf("LatestPulseReport after a failed newer pulse: %v", err)
	}
	if !ok || report != "Beta weekend announced for late August." {
		t.Errorf("LatestPulseReport should still return the older completed pulse, got (%q, %v)", report, ok)
	}

	// The newest pulse that actually completed wins.
	if err := s.CreateThread("pulse-new", "GW3 weekly — Sept 9", "deepseek", "pulsar"); err != nil {
		t.Fatalf("CreateThread(pulse-new): %v", err)
	}
	if _, err := s.db.Exec(`UPDATE threads SET pulsar_routine_id = ?, created_at = '2026-09-09 09:00:00' WHERE id = ?`, routineID, "pulse-new"); err != nil {
		t.Fatalf("backdating pulse-new: %v", err)
	}
	if _, err := s.AddMessage("pulse-new", "assistant", "No major changes since the beta weekend.", "[]", "[]", 0, "t3"); err != nil {
		t.Fatalf("AddMessage(pulse-new): %v", err)
	}

	report, at, ok, err = s.LatestPulseReport(routineID)
	if err != nil {
		t.Fatalf("LatestPulseReport after a newer completed pulse: %v", err)
	}
	if !ok || report != "No major changes since the beta weekend." || !strings.HasPrefix(at, "2026-09-09") {
		t.Errorf("LatestPulseReport = (%q, %q, %v), want the newest completed pulse's report", report, at, ok)
	}
}

func mustLatestPulseReport(t *testing.T, s *Store, routineID int64) (report string, at string, ok bool) {
	t.Helper()
	report, at, ok, err := s.LatestPulseReport(routineID)
	if err != nil {
		t.Fatalf("LatestPulseReport: %v", err)
	}
	return report, at, ok
}

func TestPulsarAlert_FlagsPulseAndClearsWithSeen(t *testing.T) {
	s := openTestStore(t)

	routineID, err := s.CreatePulsarRoutine("Markets", "markets", "deepseek", "", false, true, "daily", "", "07:00")
	if err != nil {
		t.Fatalf("CreatePulsarRoutine: %v", err)
	}
	for _, id := range []string{"quiet", "loud"} {
		if err := s.CreateThread(id, id, "deepseek", "pulsar"); err != nil {
			t.Fatalf("CreateThread: %v", err)
		}
		if err := s.SetThreadPulsarRoutine(id, routineID); err != nil {
			t.Fatalf("SetThreadPulsarRoutine: %v", err)
		}
	}
	// An ordinary chat thread must never be markable.
	if err := s.CreateThread("chat", "chat", "deepseek", "web"); err != nil {
		t.Fatalf("CreateThread: %v", err)
	}

	if err := s.SetThreadAlert("loud", "Fed cut rates 50bp"); err != nil {
		t.Fatalf("SetThreadAlert: %v", err)
	}
	if err := s.SetThreadAlert("chat", "should not stick"); err != nil {
		t.Fatalf("SetThreadAlert(chat): %v", err)
	}

	pulses, err := s.ListPulsarPulses(routineID)
	if err != nil {
		t.Fatalf("ListPulsarPulses: %v", err)
	}
	reasons := map[string]string{}
	for _, p := range pulses {
		reasons[p.ThreadID] = p.AlertReason
	}
	if reasons["loud"] != "Fed cut rates 50bp" || reasons["quiet"] != "" {
		t.Errorf("alert reasons = %+v, want only loud flagged", reasons)
	}
	var chatReason string
	if err := s.db.QueryRow(`SELECT alert_reason FROM threads WHERE id = 'chat'`).Scan(&chatReason); err != nil || chatReason != "" {
		t.Errorf("non-pulsar thread alert_reason = %q (err %v), want empty", chatReason, err)
	}

	counts, err := s.UnreadAlertPulseCounts()
	if err != nil {
		t.Fatalf("UnreadAlertPulseCounts: %v", err)
	}
	if counts[routineID] != 1 {
		t.Errorf("alert count = %d, want 1 (quiet pulse must not count)", counts[routineID])
	}

	// Opening the pulse clears the unread indicator but keeps the reason.
	if err := s.MarkPulseSeen("loud"); err != nil {
		t.Fatalf("MarkPulseSeen: %v", err)
	}
	counts, _ = s.UnreadAlertPulseCounts()
	if counts[routineID] != 0 {
		t.Errorf("alert count after seen = %d, want 0", counts[routineID])
	}
	pulses, _ = s.ListPulsarPulses(routineID)
	for _, p := range pulses {
		if p.ThreadID == "loud" && p.AlertReason == "" {
			t.Errorf("alert_reason should persist after the pulse is opened")
		}
	}
}

func TestDeleteArchivedPulsarRoutine(t *testing.T) {
	s := openTestStore(t)

	id, err := s.CreatePulsarRoutine("Doomed", "prompt", "deepseek", "", false, true, "daily", "", "07:00")
	if err != nil {
		t.Fatalf("CreatePulsarRoutine: %v", err)
	}
	keepID, err := s.CreatePulsarRoutine("Keeper", "prompt", "deepseek", "", false, true, "daily", "", "07:00")
	if err != nil {
		t.Fatalf("CreatePulsarRoutine(keeper): %v", err)
	}
	for _, th := range []struct {
		id      string
		routine int64
	}{{"doomed-pulse", id}, {"kept-pulse", keepID}} {
		if err := s.CreateThread(th.id, th.id, "deepseek", "pulsar"); err != nil {
			t.Fatalf("CreateThread(%s): %v", th.id, err)
		}
		if err := s.SetThreadPulsarRoutine(th.id, th.routine); err != nil {
			t.Fatalf("SetThreadPulsarRoutine(%s): %v", th.id, err)
		}
	}
	// The case that would make a naive thread DELETE fail: Weaver already
	// processed this pulse, so FK rows without ON DELETE CASCADE point at it.
	starID, err := s.CreateStar(Star{Title: "From a pulse"})
	if err != nil {
		t.Fatalf("CreateStar: %v", err)
	}
	if err := s.LinkStarSource(starID, "doomed-pulse"); err != nil {
		t.Fatalf("LinkStarSource: %v", err)
	}
	if _, err := s.StartShootingStarRun("doomed-pulse", 0); err != nil {
		t.Fatalf("StartShootingStarRun: %v", err)
	}

	// Active routines can't be hard-deleted — only the archive's second step.
	if _, err := s.DeleteArchivedPulsarRoutine(id); !errors.Is(err, ErrPulsarRoutineNotArchived) {
		t.Fatalf("delete of active routine = %v, want ErrPulsarRoutineNotArchived", err)
	}
	if _, err := s.DeleteArchivedPulsarRoutine(999999); !errors.Is(err, ErrPulsarRoutineNotFound) {
		t.Fatalf("delete of missing routine = %v, want ErrPulsarRoutineNotFound", err)
	}

	if err := s.ArchivePulsarRoutine(id); err != nil {
		t.Fatalf("ArchivePulsarRoutine: %v", err)
	}
	ids, err := s.DeleteArchivedPulsarRoutine(id)
	if err != nil {
		t.Fatalf("DeleteArchivedPulsarRoutine: %v", err)
	}
	if len(ids) != 1 || ids[0] != "doomed-pulse" {
		t.Errorf("deleted thread ids = %v, want [doomed-pulse]", ids)
	}
	if _, err := s.GetPulsarRoutine(id); !errors.Is(err, ErrPulsarRoutineNotFound) {
		t.Errorf("routine still present after delete: %v", err)
	}
	if _, err := s.GetThreadRaw("doomed-pulse"); err == nil {
		t.Error("pulse thread still present after routine delete")
	}
	if _, err := s.GetThreadRaw("kept-pulse"); err != nil {
		t.Errorf("another routine's pulse was deleted: %v", err)
	}
	if _, err := s.GetPulsarRoutine(keepID); err != nil {
		t.Errorf("another routine was deleted: %v", err)
	}
}

package sessions

import (
	"reflect"
	"testing"
	"time"
)

func TestUsageRowsListTheirSessions(t *testing.T) {
	at := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	point := func(model string, t time.Time) UsagePoint { return UsagePoint{Time: t, Model: model} }
	entryFor := func(source, id string, archived bool, pts ...UsagePoint) *entry {
		return &entry{source: source, summary: Summary{ID: id, Project: "p", Archived: archived}, points: pts}
	}
	ix := &Index{entries: map[string]*entry{
		"a/1": entryFor("a", "1", false, point("m", at), point("m", at.Add(time.Minute))),
		"b/1": entryFor("b", "1", false, point("m", at)), // same id from another source
		"a/2": entryFor("a", "2", false, point("m", at.AddDate(0, 0, 1))),
		"a/3": entryFor("a", "3", true, point(ArchivedModel, at)),
	}}
	res := ix.Usage(UsageQuery{From: at.Add(-time.Hour), To: at.AddDate(0, 0, 2), Bucket: "day", Group: "project", Loc: time.UTC})
	if len(res.Rows) != 2 {
		t.Fatalf("got %d rows, want 2: %+v", len(res.Rows), res.Rows)
	}
	day := res.Rows[0]
	if want := []string{"a/1", "b/1"}; !reflect.DeepEqual(day.SessionIDs, want) {
		t.Errorf("SessionIDs = %v, want %v", day.SessionIDs, want)
	}
	if want := []string{"a/3"}; !reflect.DeepEqual(day.ArchivedIDs, want) {
		t.Errorf("ArchivedIDs = %v, want %v", day.ArchivedIDs, want)
	}
	if day.Sessions != 3 {
		t.Errorf("Sessions = %d, want 3", day.Sessions)
	}
	// A session only appears in buckets where it has usage, even if its span covers others.
	if want := []string{"a/2"}; !reflect.DeepEqual(res.Rows[1].SessionIDs, want) {
		t.Errorf("next day SessionIDs = %v, want %v", res.Rows[1].SessionIDs, want)
	}
}

package clean

import (
	"testing"
	"time"
)

// Named ids select only those ids; --older / --expired select an
// interrupted delete only when its manifest gives a matching age; one of
// unknown age only by its id or by plain empty.
func TestPlanEmptySelection(t *testing.T) {
	now := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	old := now.Add(-30 * 24 * time.Hour)
	fresh := now.Add(-time.Hour)
	bs := []Batch{{ID: "20261121T000000Z", Created: old}, {ID: "20261220T230000Z", Created: fresh}}
	ints := []Interrupted{
		{ID: "20261101T000000Z", Created: old, AgeKnown: true, ItemsKnown: true},
		{ID: "20261220T220000Z", Created: fresh, AgeKnown: true, ItemsKnown: true},
		{ID: "20200101T000000Z"}, // age unknown
	}
	ids := func(p EmptyPlan) (b, in []string) {
		for _, x := range p.Batches {
			b = append(b, x.ID)
		}
		for _, x := range p.Interrupted {
			in = append(in, x.ID)
		}
		return
	}
	b, in := ids(PlanEmpty(bs, ints, EmptySelect{Now: now}))
	if len(b) != 2 || len(in) != 3 {
		t.Fatalf("plain: %v %v", b, in)
	}
	b, in = ids(PlanEmpty(bs, ints, EmptySelect{Now: now, Older: 7 * 24 * time.Hour}))
	if len(b) != 1 || b[0] != "20261121T000000Z" || len(in) != 1 || in[0] != "20261101T000000Z" {
		t.Fatalf("--older 7d: %v %v", b, in)
	}
	b, in = ids(PlanEmpty(bs, ints, EmptySelect{Now: now, Expired: true, ExpiredDays: 14}))
	if len(b) != 1 || len(in) != 1 || in[0] != "20261101T000000Z" {
		t.Fatalf("--expired: %v %v", b, in)
	}
	p := PlanEmpty(bs, ints, EmptySelect{Now: now, IDs: []string{"20200101T000000Z"}})
	b, in = ids(p)
	if len(b) != 0 || len(in) != 1 || in[0] != "20200101T000000Z" || len(p.Missing) != 0 {
		t.Fatalf("named unknown-age: %v %v", b, in)
	}
	p = PlanEmpty(bs, ints, EmptySelect{Now: now, IDs: []string{"20261220T230000Z", "20991231T000000Z"}})
	b, in = ids(p)
	if len(b) != 1 || len(in) != 0 || len(p.Missing) != 1 {
		t.Fatalf("named: %v %v %v", b, in, p.Missing)
	}
}

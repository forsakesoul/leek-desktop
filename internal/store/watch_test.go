package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"leek-desktop/internal/watch"
)

func mine() Data {
	return Data{
		Version:    version,
		Stocks:     []string{"sh600519", "hk00700", "usr_aapl"},
		FundGroups: []Group{{"甲", []string{"110022", "000001"}}, {"乙", []string{"000002"}}},
		MenuBar:    "hk00700",
		Top:        []string{"hk00700", "000001"},
		Panel:      []string{"hk00700", "usr_aapl"},
		Sort:       "hand",
	}
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestWatchlistHasNothingPrivate(t *testing.T) {
	d := mine()
	d.Holdings = map[string]Holding{"hk00700": {Quantity: 31337, Cost: 271.828}}
	d.Alerts.Rules = d.Clone().Alerts.Rules
	if err := d.SetAlias("usr_aapl", "secretalias"); err != nil {
		t.Fatal(err)
	}
	b, err := watch.Encode(d.Watchlist(Kept{}))
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"31337", "271.828", "secretalias", "holdings", "alerts", "panel", "menuBar", "fresh"} {
		if strings.Contains(string(b), private) {
			t.Errorf("%s in %s", private, b)
		}
	}
}

func list(stocks, top []string, groups ...watch.Group) watch.List {
	return watch.List{Stocks: stocks, Top: top, Groups: groups, Sort: "hand"}
}

func TestApplyWhatWasSharedChangesNothing(t *testing.T) {
	d := mine()
	before := asJSON(t, d)
	kept, removed, _ := d.Apply(d.Watchlist(Kept{}), Kept{})
	if asJSON(t, d) != before || len(removed)+len(kept.Codes)+len(kept.Groups) != 0 {
		t.Errorf("%s %+v %v", asJSON(t, d), kept, removed)
	}
}

func TestApplyKeepsWhatIsHeldOrWatched(t *testing.T) {
	d := mine()
	d.Holdings = map[string]Holding{"hk00700": {1, 2}}
	d.Alerts.Rules = rules("000001")
	d.Aliases = map[string]string{"usr_aapl": "a"}
	// hk00700 and both funds of 甲 are gone elsewhere, and so is 甲.
	kept, removed, _ := d.Apply(list([]string{"usr_aapl", "sh600519"}, []string{"sh600519"},
		watch.Group{Name: "乙", Codes: []string{"000002"}}), Kept{})
	want := mine()
	want.Stocks = []string{"usr_aapl", "sh600519", "hk00700"} // after the one it followed
	want.FundGroups = []Group{{"甲", []string{"000001"}}, {"乙", []string{"000002"}}}
	want.Top = []string{"hk00700", "000001", "sh600519"}
	want.Holdings = map[string]Holding{"hk00700": {1, 2}}
	want.Alerts.Rules = rules("000001")
	want.Aliases = map[string]string{"usr_aapl": "a"}
	if got := asJSON(t, d); got != asJSON(t, want) {
		t.Errorf("got  %s\nwant %s", got, asJSON(t, want))
	}
	if !slices.Equal(removed, []string{"110022"}) || !slices.Equal(kept.Codes, []string{"hk00700", "000001"}) ||
		!slices.Equal(kept.Groups, []string{"甲"}) {
		t.Errorf("kept %+v, removed %v", kept, removed)
	}

	// None of it is shared, the group neither.
	shared := d.Watchlist(kept)
	if got, want := asJSON(t, shared), asJSON(t, list([]string{"usr_aapl", "sh600519"}, []string{"sh600519"},
		watch.Group{Name: "乙", Codes: []string{"000002"}})); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	before := asJSON(t, d)
	again, removed, _ := d.Apply(shared, kept)
	if asJSON(t, d) != before || asJSON(t, again) != asJSON(t, kept) || removed != nil {
		t.Errorf("not stable: %s %+v %v", asJSON(t, d), again, removed)
	}

	// Kept stays kept after the holding is gone: only the user deletes it.
	d.SetHolding("hk00700", Holding{})
	if again, removed, _ = d.Apply(shared, kept); removed != nil || !slices.Contains(again.Codes, "hk00700") {
		t.Errorf("%+v %v", again, removed)
	}

	// A fund of the user's own in the kept group takes the group along.
	if err := d.AddFund(0, "000003"); err != nil {
		t.Fatal(err)
	}
	shared = d.Watchlist(kept)
	if len(shared.Groups) != 2 || shared.Groups[0].Name != "甲" || !slices.Equal(shared.Groups[0].Codes, []string{"000003"}) {
		t.Errorf("%+v", shared.Groups)
	}
	if again, _, _ = d.Apply(shared, kept); len(again.Groups) != 0 || !slices.Contains(again.Codes, "000001") {
		t.Errorf("%+v", again)
	}
}

func rules(code string) map[string][]Rule { return map[string][]Rule{code: {{}}} }

func TestAppliedCodesComeBackOrAreDeleted(t *testing.T) {
	d := mine()
	d.Holdings = map[string]Holding{"hk00700": {1, 2}, "000002": {1, 2}}
	kept, _, _ := d.Apply(list([]string{"sh600519", "usr_aapl"}, nil,
		watch.Group{Name: "甲", Codes: []string{"110022", "000001"}}), Kept{})
	if !slices.Equal(kept.Codes, []string{"hk00700", "000002"}) || !slices.Equal(kept.Groups, []string{"乙"}) {
		t.Fatalf("%+v", kept)
	}
	// Both listed again elsewhere: no longer kept.
	back := d.Clone()
	next, _, _ := back.Apply(list([]string{"hk00700"}, nil, watch.Group{Name: "乙", Codes: []string{"000002"}}), kept)
	if len(next.Codes)+len(next.Groups) != 0 || !slices.Equal(back.Stocks, []string{"hk00700"}) {
		t.Errorf("%+v %v", next, back.Stocks)
	}

	d.RemoveStock("hk00700")
	if err := d.RemoveFund(1, "000002"); err != nil {
		t.Fatal(err)
	}
	pruned := kept.Listed(d)
	if len(pruned.Codes) != 0 || !slices.Equal(pruned.Groups, []string{"乙"}) {
		t.Errorf("%+v", pruned)
	}
	// The group left empty was the account's to delete.
	if l := d.Watchlist(pruned); len(l.Groups) != 1 {
		t.Errorf("%+v", l.Groups)
	}
	if err := d.RemoveGroup(1); err != nil {
		t.Fatal(err)
	}
	if got := pruned.Listed(d); len(got.Groups) != 0 {
		t.Errorf("%+v", got)
	}
}

func TestApplyFundMovedOrInOneGroupLess(t *testing.T) {
	d := mine()
	d.Holdings = map[string]Holding{"000001": {1, 2}}
	kept, removed, _ := d.Apply(list(d.Stocks, nil,
		watch.Group{Name: "甲", Codes: []string{"110022"}}, watch.Group{Name: "乙", Codes: []string{"000002", "000001"}}), Kept{})
	if len(kept.Codes) != 0 || removed != nil || !slices.Equal(d.FundGroups[0].Codes, []string{"110022"}) {
		t.Errorf("%+v %v %+v", kept, removed, d.FundGroups)
	}
}

func TestApplyTheLastOne(t *testing.T) {
	d := mine()
	kept, removed, _ := d.Apply(watch.List{}, Kept{})
	if len(d.Codes()) != 0 || d.MenuBar != "" || len(d.Top)+len(d.Panel)+len(d.FundGroups) != 0 ||
		len(removed) != 6 || len(kept.Codes) != 0 {
		t.Errorf("%s %v", asJSON(t, d), removed)
	}
	// As Open has them, not null.
	if got := asJSON(t, d); !strings.Contains(got, `"stocks":[],"fundGroups":[]`) {
		t.Error(got)
	}
}

func TestApplyMenuBarAndPanel(t *testing.T) {
	d := mine()
	d.Apply(list([]string{"usr_aapl", "sh600519"}, nil), Kept{})
	if d.MenuBar != "usr_aapl" || !slices.Equal(d.Panel, []string{"usr_aapl"}) {
		t.Errorf("%q %v", d.MenuBar, d.Panel)
	}
}

func TestUntouched(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	save := func() {
		t.Helper()
		if err := s.Save(); err != nil {
			t.Fatal(err)
		}
	}
	if !s.Untouched() {
		t.Fatal("a new install")
	}
	s.Theme, s.MenuBar = "x", "hk00700"
	save()
	if s = Open(dir); !s.Untouched() {
		t.Fatal("settings are no change to the lists")
	}
	s.Holdings = map[string]Holding{"hk00700": {1, 2}}
	if s.Untouched() {
		t.Error("held")
	}
	s.Holdings, s.Alerts.Rules = nil, rules("hk00700")
	if s.Untouched() {
		t.Error("watched")
	}
	s.Alerts.Rules = nil
	if _, err := s.Data.Export(time.Now()); err != nil || strings.Contains(asJSON(t, s.Data.Lists()), "fresh") {
		t.Error("in a backup", err)
	}

	for name, change := range map[string]func(){
		"stocks": func() { s.RemoveStock("hk00700") },
		"groups": func() { s.FundGroups[0].Name = "别的" },
		"top":    func() { s.Top = []string{"hk00700"} },
		"sort":   func() { s.Sort = "low" },
		"restore": func() {
			from := s.Data.Clone()
			from.Stocks = []string{"hk00700"}
			s.SetLists(from)
		},
	} {
		dir = t.TempDir()
		s = Open(dir)
		was := s.Data.Clone()
		change()
		save()
		if s.Untouched() {
			t.Errorf("%s: untouched", name)
		}
		s.SetLists(was)
		s.Sort = was.Sort
		save()
		if s = Open(dir); s.Untouched() || !s.listsDefaults() {
			t.Errorf("%s: changed back", name)
		}
	}
}

func TestOldDataIsNotUntouched(t *testing.T) {
	dir := t.TempDir()
	old := defaults()
	if err := os.WriteFile(filepath.Join(dir, "data.json"), []byte(asJSON(t, old)), 0o600); err != nil {
		t.Fatal(err)
	}
	s := Open(dir)
	if s.Broken != nil || s.Untouched() {
		t.Error(s.Broken)
	}
	if err := s.Save(); err != nil || Open(dir).Untouched() {
		t.Error("marked by a save", err)
	}
}

// The account's names may be spaced; one here must not pass for another.
func TestGroupNamesAlikeButForSpaces(t *testing.T) {
	d := mine()
	d.FundGroups = []Group{{" A ", []string{"110022"}}}
	d.Top, d.Panel = nil, nil
	d.Holdings = map[string]Holding{"110022": {1, 2}}
	kept, _, err := d.Apply(list(d.Stocks, nil), Kept{})
	if err != nil || !slices.Equal(kept.Groups, []string{"A"}) {
		t.Fatalf("%+v %v", kept, err)
	}
	if err := d.AddGroup("A"); !errors.Is(err, ErrSameName) {
		t.Errorf("add: %v", err)
		d.FundGroups = d.FundGroups[:1]
	}
	if err := d.AddGroup("B"); err != nil {
		t.Fatal(err)
	}
	if err := d.RenameGroup(1, "A "); !errors.Is(err, ErrSameName) {
		t.Errorf("rename: %v", err)
	}
	if d.FundGroups[0].Name != " A " {
		t.Errorf("renamed %q", d.FundGroups[0].Name)
	}
}

func TestConflictsAlreadyThereAreRefused(t *testing.T) {
	// As an import, a restore or an edit by hand may leave it.
	for name, c := range map[string]struct {
		spoil func(d *Data)
		want  error
	}{
		"groups": {func(d *Data) { d.FundGroups = []Group{{" A ", []string{"110022"}}, {"A", []string{"000001"}}} }, ErrSameName},
		"stock":  {func(d *Data) { d.Stocks = append(d.Stocks, "hk00700") }, ErrDuplicate},
		"fund":   {func(d *Data) { d.FundGroups[0].Codes = append(d.FundGroups[0].Codes, "110022") }, ErrDuplicate},
		"pin":    {func(d *Data) { d.Top = append(d.Top, "hk00700") }, ErrDuplicate},
	} {
		d := mine()
		c.spoil(&d)
		d.Holdings = map[string]Holding{"110022": {1, 2}}
		// The first group is here only for what is held.
		kept := Kept{Codes: []string{"110022"}, Groups: []string{"A"}}
		if name == "groups" {
			if _, err := watch.Encode(d.Watchlist(kept)); !errors.Is(err, watch.ErrInvalid) {
				t.Errorf("%s: shared, %v", name, err)
			}
		}
		before := asJSON(t, d)
		next, removed, err := d.Apply(list([]string{"sh600519"}, nil, watch.Group{Name: "A", Codes: []string{"000001"}}), kept)
		if !errors.Is(err, c.want) || removed != nil || asJSON(t, next) != asJSON(t, kept) {
			t.Errorf("%s: %v %+v %v", name, err, next, removed)
		}
		if after := asJSON(t, d); after != before {
			t.Errorf("%s: changed\n%s\n%s", name, before, after)
		}
	}
}

func TestApplyRefusesAListNotValid(t *testing.T) {
	d := mine()
	before := asJSON(t, d)
	twice := watch.Group{Name: "A", Codes: []string{"000001"}}
	if _, _, err := d.Apply(list(nil, nil, twice, twice), Kept{}); !errors.Is(err, watch.ErrInvalid) || asJSON(t, d) != before {
		t.Error(err)
	}
}

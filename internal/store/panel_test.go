package store

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The file 0.0.3 writes reads as it is, with every new setting at its default.
func TestAnOlderFileIsReadAndLeft(t *testing.T) {
	dir := t.TempDir()
	old := `{"version":4,"stocks":["sh600519","hk00700"],"fundGroups":[{"name":"g","codes":["110022"]}],"menuBar":"hk00700","theme":"paper"}`
	path := filepath.Join(dir, "data.json")
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	s := Open(dir)
	if s.Broken != nil || !slices.Equal(s.PanelCodes(), []string{"sh600519", "hk00700", "110022"}) ||
		s.QuietClosed || s.PrevKey != "" || s.NextKey != "" || s.Tones != "" || s.NoChart || s.NoList {
		t.Errorf("%v %+v", s.Broken, s.Data)
	}
	if b, _ := os.ReadFile(path); string(b) != old {
		t.Error("rewritten on opening")
	}
}

func TestWhatThePanelsShow(t *testing.T) {
	s := Open(t.TempDir())
	s.Stocks, s.FundGroups = []string{"sh600519", "hk00700", "nf_IF0"}, []Group{{Name: "g", Codes: []string{"110022"}}}
	s.Panel = []string{"110022", "gone", "hk00700"}
	s.QuietClosed, s.PrevKey, s.NextKey, s.Tones, s.NoChart, s.NoList = true, "a", "b", "none", true, true
	shows := func(want ...string) {
		t.Helper()
		if got := s.PanelCodes(); !slices.Equal(got, want) {
			t.Errorf("%v, want %v", got, want)
		}
	}
	shows("hk00700", "110022") // in the order listed
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	if k := Open(s.Dir()); !slices.Equal(k.Panel, s.Panel) || !k.QuietClosed || k.PrevKey != "a" || k.NextKey != "b" || k.Tones != "none" || !k.NoChart || !k.NoList {
		t.Errorf("kept %+v", k.Data)
	}
	c := s.Clone()
	s.Panel[0] = "x"
	if c.Panel[0] != "110022" {
		t.Error("the clone shares the panel")
	}
	s.Panel[0] = "110022"
	s.RemoveStock("hk00700")
	if !slices.Equal(s.Panel, []string{"110022", "gone"}) {
		t.Errorf("removed stock stays: %v", s.Panel)
	}
	shows("110022")
	if err := s.RemoveFund(0, "110022"); err != nil {
		t.Fatal(err)
	}
	shows("sh600519", "nf_IF0") // all of those picked are gone
}

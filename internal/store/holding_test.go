package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestHoldings(t *testing.T) {
	dir := t.TempDir()
	// A file of the first version reads, and is written as the current one.
	if err := os.WriteFile(filepath.Join(dir, "data.json"), []byte(`{"version":1,"stocks":["sh600519"],"fundGroups":[{"name":"a","codes":["110022"]},{"name":"b","codes":["110022"]}],"menuBar":"sh600519"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := Open(dir)
	if s.Broken != nil || len(s.Stocks) != 1 {
		t.Fatal(s.Broken)
	}
	for _, bad := range [][2]string{{"", "1"}, {"1", "0"}, {"-1", "1"}, {"x", "1"}, {"NaN", "1"}, {"Inf", "1"}} {
		if _, err := ParseHolding(bad[0], bad[1]); !errors.Is(err, ErrHolding) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	h, err := ParseHolding(" 1,200 ", "2.5")
	if err != nil || h != (Holding{1200, 2.5}) {
		t.Fatal(h, err)
	}
	s.SetHolding("sh600519", h)
	s.SetHolding("110022", h)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	s = Open(dir)
	if s.Version != version || s.Holdings["110022"] != h {
		t.Fatalf("%+v", s.Data)
	}
	// A fund keeps its holding while any group lists it.
	if err := s.RemoveFund(0, "110022"); err != nil || len(s.Holdings) != 2 {
		t.Error(err, s.Holdings)
	}
	if err := s.RemoveFund(1, "110022"); err != nil || len(s.Holdings) != 1 {
		t.Error(err, s.Holdings)
	}
	s.RemoveStock("sh600519")
	if len(s.Holdings) != 0 {
		t.Error(s.Holdings)
	}
}

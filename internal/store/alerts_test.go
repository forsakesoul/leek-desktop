package store

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestAlertsOfEveryVersion(t *testing.T) {
	read := func(body string) *Store {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "data.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		s := Open(dir)
		if s.Broken != nil {
			t.Fatal(s.Broken)
		}
		return s
	}
	if s := read(`{"version":1,"stocks":["sh600000"]}`); s.Alerts.Off || len(s.Alerts.Rules) != 0 {
		t.Errorf("version 1: %+v", s.Alerts)
	}
	s := read(`{"version":2,"stocks":["sh600000"],"alerts":{"on":false,"stocks":{"sh600000":{"price":["10.5","-9.8",0,"x"],"percent":[5,"-3"]},"IF0":{"price":["+4000"]}}}}`)
	want := Alerts{Off: true, Rules: map[string][]Rule{
		"sh600000": {{Target: 10.5}, {Below: true, Target: 9.8}, {Change: true, Target: 5}, {Change: true, Below: true, Target: -3}},
		"nf_IF0":   {{Target: 4000}},
	}}
	if !reflect.DeepEqual(s.Alerts, want) {
		t.Fatalf("version 2: %+v", s.Alerts)
	}
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	if again := Open(s.Dir()); again.Version != version || !reflect.DeepEqual(again.Alerts, want) {
		t.Errorf("written again: %d %+v", again.Version, again.Alerts)
	}

	for _, bad := range []struct {
		change bool
		value  string
	}{{false, "0"}, {false, "-1"}, {false, "x"}, {true, "0"}, {true, "Inf"}} {
		if r, err := ParseRule(bad.change, false, bad.value); err == nil {
			t.Errorf("%+v gave %+v", bad, r)
		}
	}
	if r, err := ParseRule(true, true, " -3% "); err != nil || r != (Rule{Change: true, Below: true, Target: -3}) {
		t.Error(r, err)
	}
	// Rules go with the code they are of.
	s.RemoveStock("sh600000")
	if len(s.Alerts.Rules["sh600000"]) != 0 {
		t.Error("kept the rules of a removed stock")
	}
}

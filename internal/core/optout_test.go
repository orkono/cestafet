package core

import "testing"

func TestDisabledValue(t *testing.T) {
	for v, want := range map[string]bool{
		"1": true, "true": true, "TRUE": true, " True ": true,
		"": false, "0": false, "false": false, "yes": false, "on": false, "2": false,
	} {
		if got := DisabledValue(v); got != want {
			t.Errorf("DisabledValue(%q) = %v, want %v", v, got, want)
		}
	}
}

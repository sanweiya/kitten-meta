package app

import "testing"

func TestDesktopShouldOpenTUI(t *testing.T) {
	cases := []struct {
		page   string
		silent bool
		want   bool
	}{
		{"", true, false},
		{"", false, true},
		{"settings", true, true},
		{"settings", false, true},
	}
	for _, c := range cases {
		if got := desktopShouldOpenTUI(c.page, c.silent); got != c.want {
			t.Fatalf("page=%q silent=%v got=%v want=%v", c.page, c.silent, got, c.want)
		}
	}
}

package app

import "testing"

func TestDesktopShouldOpenTUI(t *testing.T) {
	cases := []struct {
		page   string
		show   bool
		silent bool
		want   bool
	}{
		{"", false, true, false},
		{"", false, false, true},
		{"", true, true, true},
		{"settings", false, true, true},
		{"settings", false, false, true},
	}
	for _, c := range cases {
		if got := desktopShouldOpenTUI(c.page, c.show, c.silent); got != c.want {
			t.Fatalf("page=%q show=%v silent=%v got=%v want=%v", c.page, c.show, c.silent, got, c.want)
		}
	}
}

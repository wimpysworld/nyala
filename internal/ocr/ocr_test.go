package ocr

import "testing"

func TestCER(t *testing.T) {
	cases := []struct {
		truth, got string
		want       float64
	}{
		{"hello", "hello", 0},
		{"", "", 0},
		{"", "x", 1},
		{"abcd", "abxd", 0.25},
		{"abcd", "abxcd", 0.25},
		{"abc", "", 1},
		{"cafe", "café", 0.25},
	}
	for _, c := range cases {
		if got := CER(c.truth, c.got); got != c.want {
			t.Errorf("CER(%q,%q) = %v, want %v", c.truth, c.got, got, c.want)
		}
	}
}

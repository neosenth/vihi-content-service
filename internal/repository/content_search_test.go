package repository

import "testing"

func TestBuildPrefixTSQuery(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"single term prefix", "plumb", "plumb:*"},
		{"full word still prefixes", "plumbing", "plumbing:*"},
		{"multi word AND-joined", "Plumbing job", "plumbing:* & job:*"},
		{"strips punctuation/operators", "plumbing!  & job", "plumbing:* & job:*"},
		{"digits kept", "covid19", "covid19:*"},
		{"empty / punctuation only", "  ?! ", ""},
		{"mixed case lowercased", "PLUMBER", "plumber:*"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := buildPrefixTSQuery(tc.in); got != tc.want {
				t.Errorf("buildPrefixTSQuery(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

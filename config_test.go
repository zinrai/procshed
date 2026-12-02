package main

import "testing"

func TestValidName(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"web", true},
		{"web.1", true},
		{"", false},
		{".", false},
		{"..", false},
		{"../web", false},
		{"web/rootfs", false},
		{"/web", false},
	}

	for _, tt := range tests {
		if got := validName(tt.name); got != tt.want {
			t.Errorf("validName(%q) = %v, want %v", tt.name, got, tt.want)
		}
	}
}

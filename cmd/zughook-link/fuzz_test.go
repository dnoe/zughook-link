package main

import (
	"strings"
	"testing"
)

func FuzzReorderFlags(f *testing.F) {
	f.Add("file.json\n--json")
	f.Add("-\n--scrub\n-o\noutdir\n--profile\nxrechnung-3.0")
	f.Add("--profile=zugferd-2.5\ninvoice.json")
	f.Add("-o")

	f.Fuzz(func(t *testing.T, raw string) {
		var args []string
		if raw != "" {
			args = strings.Split(raw, "\n")
		}
		out := reorderFlags(args)
		if len(out) != len(args) {
			t.Fatalf("token count mismatch: in=%d out=%d args=%q out=%q", len(args), len(out), args, out)
		}
	})
}

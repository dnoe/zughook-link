package scrub

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func FuzzScrubJSON(f *testing.F) {
	if files, err := filepath.Glob("../../testdata/*.json"); err == nil {
		for _, path := range files {
			if raw, err := os.ReadFile(path); err == nil {
				f.Add(raw)
			}
		}
	}
	f.Add([]byte(`{}`))
	f.Add([]byte(`["cus_1","a@b.de"]`))
	f.Add([]byte(`"plain string"`))
	f.Add([]byte(`12345`))
	f.Add([]byte(`{"metadata":{"zh_vat_id":"1","x":true}}`))

	f.Fuzz(func(t *testing.T, data []byte) {
		out1, err1 := ScrubJSON(data)
		out2, err2 := ScrubJSON(data)
		if (err1 == nil) != (err2 == nil) {
			t.Fatalf("non-deterministic error on ScrubJSON: %v vs %v", err1, err2)
		}
		if err1 != nil {
			return
		}
		if !bytes.Equal(out1, out2) {
			t.Fatalf("ScrubJSON non-deterministic output")
		}
		if !json.Valid(out1) {
			t.Fatalf("ScrubJSON produced invalid JSON: %s", out1)
		}
	})
}

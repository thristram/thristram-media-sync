package hash

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBLAKE3Vectors(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		want string
	}{
		{"empty", []byte(""), "af1349b9f5f9a1a6a0404dea36dcc9499bcb25c9adc112b7cc9a93cae41f3262"},
		{"abc", []byte("abc"), "6437b3ac38465133ffb63b75273a8db548c558465d79db03fd359c6cd5bd9d85"},
		{"old_lf", []byte("old\n"), "87b86a9f9e06007dc88bef0b92d8f046e2795cbdb25c211a4f2326570e2b820c"},
		{"default_rule", []byte("{}"), "6e46dd10defc9b56c29a6ec56b508c21f54c08192194e4df25bf36f0c9c3c279"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := BLAKE3Hex(tc.data); got != tc.want {
				t.Fatalf("BLAKE3Hex(%q) = %s, want %s", tc.data, got, tc.want)
			}
			// Also verify streaming HashFileVerified matches for each vector.
			p := filepath.Join(t.TempDir(), "vec.bin")
			if err := os.WriteFile(p, tc.data, 0o600); err != nil {
				t.Fatal(err)
			}
			sum, id, unstable, err := HashFileVerified(p)
			if err != nil {
				t.Fatalf("HashFileVerified err: %v", err)
			}
			if unstable {
				t.Fatalf("HashFileVerified unexpectedly marked stable file unstable")
			}
			if id.Size != int64(len(tc.data)) {
				t.Fatalf("size = %d, want %d", id.Size, len(tc.data))
			}
			if got := BLAKE3Hex(tc.data); got != tc.want {
				t.Fatalf("mismatch %s != %s", got, tc.want)
			}
			wantSum := BLAKE3Bytes(tc.data)
			if sum != wantSum {
				t.Fatalf("sum mismatch: %x != %x", sum, wantSum)
			}
		})
	}
}

package manager

import "testing"

func TestHashScreen(t *testing.T) {
	a := HashScreen("Allow command `go test`? [y/N]\r\n")
	b := HashScreen("  Allow command `go test`? [y/N]\n  ")
	c := HashScreen("Allow command `rm -rf`? [y/N]\n")

	if len(a) != 16 {
		t.Fatalf("HashScreen length = %d; want 16 hex chars", len(a))
	}
	if a != b {
		t.Fatalf("HashScreen should ignore CRLF and outer whitespace: %q != %q", a, b)
	}
	if a == c {
		t.Fatalf("HashScreen must distinguish different prompts: %q == %q", a, c)
	}
}

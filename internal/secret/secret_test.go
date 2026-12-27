package secret

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "s.dat")
	var missing map[string]string
	if err := ReadJSON(path, &missing); err != nil || missing != nil {
		t.Fatalf("missing file: %v %v", missing, err)
	}
	if err := WriteJSON(path, map[string]string{"k": "very-secret"}); err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err := ReadJSON(path, &got); err != nil || got["k"] != "very-secret" {
		t.Fatalf("got %v, %v", got, err)
	}
	raw, _ := os.ReadFile(path)
	if runtime.GOOS == "windows" && bytes.Contains(raw, []byte("very-secret")) {
		t.Fatal("stored in plaintext")
	}
	if fi, _ := os.Stat(path); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
}
